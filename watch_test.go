package main

import (
	"os"
	"path/filepath"
	"testing"
)

const earnLine = "[2026-12-01 10:00:00] [Output] : Otrzymałeś 10.00$ +1 XP\n"

func appendFile(t *testing.T, path, s string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(s); err != nil {
		t.Fatal(err)
	}
}

// startWatch symuluje main(): pełny skan wszystkich plików + kursor
// bieżącego console.log, od którego startuje obserwacja.
func startWatch(t *testing.T, dir string) (*watchState, map[string]*dayStats, []compiledMoneyRule) {
	t.Helper()
	stats := map[string]*dayStats{}
	rules := compileMoneyRules(defaultMoneyRules())
	files, err := getLogFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	st := &watchState{}
	for _, f := range files {
		_, cur, err := parseFile(f, stats, rules, nil)
		if err != nil {
			t.Fatal(err)
		}
		if filepath.Base(f) == currentLogName {
			st.logCursor = cur
		}
	}
	return st, stats, rules
}

func poll(t *testing.T, dir string, st *watchState, stats map[string]*dayStats, rules []compiledMoneyRule) {
	t.Helper()
	if _, err := pollLog(dir, st, stats, rules, nil); err != nil {
		t.Fatal(err)
	}
}

func income(stats map[string]*dayStats, date string) float64 {
	if d := stats[date]; d != nil {
		return d.income
	}
	return 0
}

func TestWatchContinuesAfterScanWithoutGap(t *testing.T) {
	dir := t.TempDir()
	cur := filepath.Join(dir, "console.log")
	appendFile(t, cur, earnLine)
	st, stats, rules := startWatch(t, dir)

	appendFile(t, cur, earnLine) // dopisane np. gdy użytkownik był w menu
	poll(t, dir, st, stats, rules)
	poll(t, dir, st, stats, rules) // ponowny odczyt nie dubluje

	if got := income(stats, "2026-12-01"); got != 20 {
		t.Fatalf("oczekiwano 20.00$, otrzymano %.2f$", got)
	}
}

// Regresja: niedokończona linia była liczona bez XP, a jej reszta ginęła.
func TestWatchWaitsForCompleteLine(t *testing.T) {
	dir := t.TempDir()
	cur := filepath.Join(dir, "console.log")
	appendFile(t, cur, "[2026-12-01 09:59:59] start\n")
	st, stats, rules := startWatch(t, dir)

	appendFile(t, cur, "[2026-12-01 10:00:01] [Output] : Otrzymałeś 55.20$ [+119%]")
	poll(t, dir, st, stats, rules)
	if len(stats) != 0 {
		t.Fatalf("niedokończona linia nie powinna być jeszcze liczona: %+v", stats["2026-12-01"])
	}

	appendFile(t, cur, " +119 XP\n")
	poll(t, dir, st, stats, rules)
	d := stats["2026-12-01"]
	if d == nil || d.income != 55.20 || d.xp != 119 {
		t.Fatalf("oczekiwano 55.20$ i 119 XP, otrzymano %+v", d)
	}
}

// Regresja: po rotacji (restart gry) stare offsety trafiały na inne pliki
// i ta sama treść była liczona drugi raz.
func TestWatchRotationNoDoubleCount(t *testing.T) {
	dir := t.TempDir()
	cur := filepath.Join(dir, "console.log")
	r1 := filepath.Join(dir, "console.log.1")
	appendFile(t, r1, earnLine)
	appendFile(t, cur, earnLine+earnLine)
	st, stats, rules := startWatch(t, dir)
	if got := income(stats, "2026-12-01"); got != 30 {
		t.Fatalf("pełny skan: oczekiwano 30.00$, otrzymano %.2f$", got)
	}

	// Ostatnia linia starej sesji dopisana tuż przed zamknięciem gry,
	// zanim zdążyliśmy ją odczytać.
	appendFile(t, cur, earnLine)
	// Restart gry: .1 -> .2, console.log -> .1, nowy console.log.
	if err := os.Rename(r1, filepath.Join(dir, "console.log.2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(cur, r1); err != nil {
		t.Fatal(err)
	}
	appendFile(t, cur, "[2026-12-01 11:00:00] nowa sesja, dłuższa niż stary offset............................................................................................................\n")
	poll(t, dir, st, stats, rules)
	if got := income(stats, "2026-12-01"); got != 40 {
		t.Fatalf("po rotacji: oczekiwano 40.00$ (30 + ogon starej sesji), otrzymano %.2f$", got)
	}

	appendFile(t, cur, earnLine)
	poll(t, dir, st, stats, rules)
	poll(t, dir, st, stats, rules)
	if got := income(stats, "2026-12-01"); got != 50 {
		t.Fatalf("nowa sesja: oczekiwano 50.00$, otrzymano %.2f$", got)
	}
}

func TestWatchLogCreatedLater(t *testing.T) {
	dir := t.TempDir()
	st, stats, rules := startWatch(t, dir) // brak console.log
	poll(t, dir, st, stats, rules)

	appendFile(t, filepath.Join(dir, "console.log"), earnLine)
	poll(t, dir, st, stats, rules)
	if got := income(stats, "2026-12-01"); got != 10 {
		t.Fatalf("oczekiwano 10.00$ z nowo utworzonego loga, otrzymano %.2f$", got)
	}
}
