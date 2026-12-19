package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// watchPollInterval określa, jak często sprawdzamy plik logu pod kątem
// nowych linii w trybie --watch. MTA dopisuje do loga na bieżąco, więc
// zwykłe odpytywanie o rozmiar pliku (bez zewnętrznych zależności typu
// fsnotify) w zupełności wystarcza.
const watchPollInterval = 2 * time.Second

const (
	// currentLogName to plik, do którego MTA pisze w bieżącej sesji gry.
	// Tylko jego śledzimy na żywo — zrotowane console.log.N są zamknięte
	// i zostały już przetworzone przez pełny skan w main().
	currentLogName = "console.log"
	// rotatedLogName to nazwa, pod którą MTA przenosi poprzedni console.log
	// przy starcie nowej sesji gry.
	rotatedLogName = "console.log.1"
	// fingerprintSize to liczba bajtów z początku pliku, po których
	// rozpoznajemy, czy console.log to wciąż TEN SAM plik. Pierwsze linie
	// loga zawierają znaczniki czasu startu sesji, więc nowy plik po
	// restarcie gry ma inny początek — nawet jeśli zdążył urosnąć powyżej
	// zapamiętanego offsetu (samo porównanie rozmiaru by tego nie wykryło).
	fingerprintSize = 512
)

// logCursor pamięta, dokąd przeczytaliśmy dany plik ("tail -f") oraz jego
// "odcisk" (pierwsze bajty), żeby wykryć podmianę pliku przez rotację.
type logCursor struct {
	offset      int64
	fingerprint []byte
}

// newLogCursor tworzy kursor dla treści, która została już przetworzona
// (np. przez pełny skan w main()).
func newLogCursor(data []byte) logCursor {
	n := len(data)
	if n > fingerprintSize {
		n = fingerprintSize
	}
	return logCursor{offset: int64(len(data)), fingerprint: bytes.Clone(data[:n])}
}

// watchState to kursor bieżącego console.log plus stan sekwencji wymiany
// P2P (tradeState) — sekwencja ta może zostać dopisana w kilku kolejnych
// odczytach, więc jej stan musi przetrwać między nimi.
type watchState struct {
	logCursor
	trade tradeState
}

// runWatch uruchamia się w pętli: co watchPollInterval doczytuje nowe linie
// z console.log i na bieżąco aktualizuje stats oraz raport. Powiadamia
// w konsoli o każdym wykrytym zdarzeniu.
//
// start to kursor z pełnego skanu w main() — dzięki niemu linie dopisane
// między skanem a startem obserwacji (np. gdy użytkownik siedział w menu)
// nie przepadają.
//
// Działa w pętli nieskończonej — zatrzymanie przez Ctrl+C.
func runWatch(logDir string, start logCursor, stats map[string]*dayStats, moneyRules []compiledMoneyRule, trackers []compiledTracker, reportPath string) error {
	st := &watchState{logCursor: start}
	trackerNames := trackerNamesFrom(trackers)

	fmt.Println("Tryb obserwacji uruchomiony (Ctrl+C aby zakończyć).")
	fmt.Printf("Sprawdzam zmiany w logach co %s...\n\n", watchPollInterval)

	for {
		matched, err := pollLog(logDir, st, stats, moneyRules, trackers)
		if err != nil {
			fmt.Printf("Błąd odczytu logów: %v\n", err)
		}
		if matched {
			if err := writeReport(reportPath, stats, trackerNames); err != nil {
				fmt.Printf("Błąd zapisu raportu: %v\n", err)
			} else {
				fmt.Printf("[%s] %s zaktualizowany\n", time.Now().Format("15:04:05"), reportPath)
			}
		}
		time.Sleep(watchPollInterval)
	}
}

// pollLog wykonuje jedno sprawdzenie console.log. Jeśli wykryje, że plik
// został podmieniony (restart gry => rotacja), najpierw dokańcza czytanie
// starego pliku (już jako console.log.1), a potem czyta nowy od początku.
func pollLog(logDir string, st *watchState, stats map[string]*dayStats, moneyRules []compiledMoneyRule, trackers []compiledTracker) (bool, error) {
	path := filepath.Join(logDir, currentLogName)
	info, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil // gra jeszcze nie utworzyła loga
		}
		return false, err
	}

	matchedAny := false
	if isReplaced(path, info.Size(), st.logCursor) {
		// Doczytujemy ogon poprzedniej sesji, jeśli MTA przeniosło stary
		// plik pod console.log.1 i rozpoznajemy go po odcisku.
		oldPath := filepath.Join(logDir, rotatedLogName)
		if len(st.fingerprint) > 0 && hasPrefix(oldPath, st.fingerprint) {
			if m, err := consumeNewLines(oldPath, st, stats, moneyRules, trackers, true); err == nil && m {
				matchedAny = true
			}
		}
		fmt.Println("Wykryto nową sesję gry (nowy console.log) — czytam go od początku.")
		*st = watchState{}
	}

	m, err := consumeNewLines(path, st, stats, moneyRules, trackers, false)
	return matchedAny || m, err
}

// isReplaced sprawdza, czy pod ścieżką leży już inny plik niż ten, który
// śledził kursor: plik się skurczył albo zmienił mu się początek.
func isReplaced(path string, size int64, c logCursor) bool {
	if size < c.offset {
		return true
	}
	return len(c.fingerprint) > 0 && !hasPrefix(path, c.fingerprint)
}

// hasPrefix sprawdza, czy plik zaczyna się dokładnie od podanych bajtów.
func hasPrefix(path string, prefix []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(prefix))
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	return bytes.Equal(buf, prefix)
}

// consumeNewLines doczytuje fragment pliku od st.offset i przepuszcza nowe
// linie przez processLine oraz parser wymian. Zwraca true, jeśli którakolwiek
// nowa linia coś dopasowała.
//
// Jeśli final == false (plik wciąż jest zapisywany przez grę), przetwarzamy
// tylko PEŁNE linie zakończone '\n'. Ostatnia, niedokończona linia zostaje
// na następny odczyt — inaczej np. "Otrzymałeś 55.20$ [+119%]" złapane
// w trakcie zapisu zostałoby policzone bez dopisywanego chwilę później
// "+119 XP", a reszta linii przepadłaby jako linia bez znacznika czasu.
func consumeNewLines(path string, st *watchState, stats map[string]*dayStats, moneyRules []compiledMoneyRule, trackers []compiledTracker, final bool) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()

	if _, err := file.Seek(st.offset, io.SeekStart); err != nil {
		return false, err
	}
	raw, err := io.ReadAll(file)
	if err != nil {
		return false, err
	}
	if !final {
		end := bytes.LastIndexByte(raw, '\n')
		if end < 0 {
			return false, nil // brak pełnej nowej linii
		}
		raw = raw[:end+1]
	}
	if len(raw) == 0 {
		return false, nil
	}

	// Dekodujemy kodowanie fragmentu (patrz encoding.go) — Windows-1250 jest
	// jednobajtowe, a UTF-8 rozpoznajemy linia po linii, więc dekodowanie
	// samego fragmentu jest bezpieczne.
	data := raw
	if st.offset == 0 {
		data = decodeFileBytes(raw)
	}

	matchedAny := false
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 1024), 1024*1024)
	for scanner.Scan() {
		line := decodeLine(scanner.Bytes())
		date, rest, dateOK := matchDate(line)
		if !dateOK {
			continue
		}
		ruleOK := processLine(date, rest, stats, moneyRules, trackers)

		var tradeNotify string
		if strings.Contains(rest, tradeSuccessHint) && st.trade.active {
			tradeNotify = fmt.Sprintf("  🤝 Wymiana zakończona (przychód: %.2f$, wydatek: %.2f$)\n", st.trade.income, st.trade.expense)
		}
		tradeOK := st.trade.processLine(date, rest, stats)

		if ruleOK || tradeOK {
			matchedAny = true
			if tradeNotify != "" {
				fmt.Print(tradeNotify)
			} else {
				notifyMatch(rest, moneyRules, trackers)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return matchedAny, err
	}

	// Uzupełniamy odcisk, dopóki plik jest krótszy niż fingerprintSize.
	if len(st.fingerprint) < fingerprintSize {
		need := fingerprintSize - len(st.fingerprint)
		if need > len(raw) {
			need = len(raw)
		}
		if int64(len(st.fingerprint)) == st.offset {
			st.fingerprint = append(st.fingerprint, raw[:need]...)
		}
	}
	st.offset += int64(len(raw))
	return matchedAny, nil
}

// notifyMatch wypisuje na konsoli krótkie powiadomienie, gdy linia (już bez
// znacznika czasu) pasuje do któregoś z trackerów lub reguł pieniężnych,
// np. "💰 Sprzedaż towaru (6748.80$)" albo "🎉 Wykryto: Nagroda dzienna".
func notifyMatch(rest string, moneyRules []compiledMoneyRule, trackers []compiledTracker) {
	for _, r := range moneyRules {
		rm := r.Re.FindStringSubmatch(rest)
		if rm == nil {
			continue
		}
		icon := "💰"
		if r.Kind == "expense" {
			icon = "💸"
		}
		detail := ""
		if amtStr, ok := namedGroup(r.Re, rm, "amount"); ok {
			detail = fmt.Sprintf(" (%.2f$)", parseMoneyAmount(amtStr))
		}
		fmt.Printf("  %s %s%s\n", icon, r.Name, detail)
		break // ta sama zasada co w processLine: pierwsze dopasowanie wygrywa
	}

	for _, t := range trackers {
		if t.Re.MatchString(rest) {
			fmt.Printf("  🎉 Wykryto: %s\n", t.Name)
		}
	}
}
