package main

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChatQuoteIsIgnored(t *testing.T) {
	stats := map[string]*dayStats{}
	rules := compileMoneyRules(defaultMoneyRules())
	trackers := compileTrackers(defaultTrackers())
	for _, rest := range []string{
		"[Output] : OG > (24) CzajKA: Otrzymałeś 999.00$ +5 XP",
		"[Output] : << [124] kxaf: Otrzymałeś 60 $ za codzienne logowanie, oby tak dalej! (Dzień 7)",
	} {
		if processLine("2026-12-01", rest, stats, rules, trackers) {
			t.Errorf("linia z czatu nie powinna być dopasowana: %q", rest)
		}
	}
	if len(stats) != 0 {
		t.Fatalf("czat nie powinien zmieniać statystyk: %+v", stats)
	}
}

func TestDailyRewardTrackerDetail(t *testing.T) {
	stats := map[string]*dayStats{}
	trackers := compileTrackers(defaultTrackers())
	processLine("2026-08-08",
		"[Output] : ⓘ Otrzymałeś 100 reputacji za codzienne logowanie, oby tak dalej! (Dzień 12)",
		stats, nil, trackers)
	got := trackerStatus(stats["2026-08-08"], "Nagroda dzienna")
	if got != "TAK (12)" {
		t.Fatalf("oczekiwano \"TAK (12)\", otrzymano %q", got)
	}
}

func TestMoneyRulesThousandsSeparatorAndExpense(t *testing.T) {
	stats := map[string]*dayStats{}
	rules := compileMoneyRules(defaultMoneyRules())
	processLine("2026-08-09", "Sprzedano 760 kg trawy za 6,748.80$", stats, rules, nil)
	processLine("2026-08-09", "Pomyślnie zatankowano 9.52l Pb 95 za kwotę 31.89$", stats, rules, nil)
	processLine("2026-08-09", "Zrzucono 20.00 kg trawy na stos (+3 XP)", stats, rules, nil)
	d := stats["2026-08-09"]
	if d.income != 6748.80 || d.expense != 31.89 || d.xp != 3 {
		t.Fatalf("oczekiwano income=6748.80 expense=31.89 xp=3, otrzymano %+v", d)
	}
}

func TestLogFilesNaturalOrder(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"console.log.10", "console.log.2", "console.log", "console.log.bak", "other.log"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	files, err := getLogFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	want := "console.log,console.log.2,console.log.10,console.log.bak"
	if got := strings.Join(names, ","); got != want {
		t.Fatalf("oczekiwano %s, otrzymano %s", want, got)
	}
}

func TestDecodeLineMixedEncodings(t *testing.T) {
	// "Otrzymałeś" w Windows-1250: ł=0xB3, ś=0x9C
	cp := []byte("Otrzyma\xb3e\x9c")
	if got := decodeLine(cp); got != "Otrzymałeś" {
		t.Fatalf("CP1250: oczekiwano Otrzymałeś, otrzymano %q", got)
	}
	if got := decodeLine([]byte("Otrzymałeś")); got != "Otrzymałeś" {
		t.Fatalf("UTF-8: oczekiwano Otrzymałeś, otrzymano %q", got)
	}
}

// Regresja: przy zamkniętym stdin (np. harmonogram zadań) pętla pytania
// o ścieżkę kręciła się w nieskończoność.
func TestPromptForPathEOF(t *testing.T) {
	if _, err := promptForPath(bufio.NewReader(strings.NewReader(""))); err == nil {
		t.Fatal("oczekiwano błędu przy EOF")
	}
	dir := t.TempDir()
	got, err := promptForPath(bufio.NewReader(strings.NewReader("\"" + dir + "\"\n")))
	if err != nil || got != dir {
		t.Fatalf("oczekiwano %q, otrzymano %q (%v)", dir, got, err)
	}
}

func TestCSVReport(t *testing.T) {
	stats := map[string]*dayStats{
		"2026-08-08": {income: 1234.5, expense: 0.5, xp: 7, trackers: map[string]*trackerHit{"Nagroda dzienna": {Detected: true, Detail: "1"}}},
		"2026-08-09": {income: 10, trackers: map[string]*trackerHit{}},
	}
	path := filepath.Join(t.TempDir(), "r.csv")
	if err := writeCSVReport(path, stats, []string{"Nagroda dzienna"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(path)
	want := "\ufeffData;Przychod;Wydatki;Netto;XP;Nagroda dzienna\n" +
		"2026-08-09;10,00;0,00;10,00;0;NIE\n" +
		"2026-08-08;1234,50;0,50;1234,00;7;TAK (1)\n" +
		"SUMA;1244,50;0,50;1244,00;7;1/2 dni\n"
	if string(b) != want {
		t.Fatalf("CSV różni się od oczekiwanego:\n%s", b)
	}
}

func TestWriteReportReportsErrors(t *testing.T) {
	// Katalog zamiast pliku — zapis musi zwrócić błąd, a nie udawać sukces.
	if err := writeReport(t.TempDir(), map[string]*dayStats{}, nil); err == nil {
		t.Fatal("oczekiwano błędu zapisu")
	}
}
