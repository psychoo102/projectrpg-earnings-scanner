package main

import "testing"

func feedTrade(ts *tradeState, stats map[string]*dayStats, date string, lines ...string) {
	for _, l := range lines {
		ts.processLine(date, l, stats)
	}
}

func TestTradeSuccessCountsCash(t *testing.T) {
	stats := map[string]*dayStats{}
	var ts tradeState
	feedTrade(&ts, stats, "2026-12-01",
		"ⓘ Otrzymałeś:",
		"  -- Punkty Premium: 500PP",
		"ⓘ Oddając:",
		"  -- Gotówkę: 6,500$",
		"✔ Wymiana zakończona sukcesem.",
	)
	d := stats["2026-12-01"]
	if d == nil || d.income != 0 || d.expense != 6500 {
		t.Fatalf("oczekiwano income=0 expense=6500, otrzymano %+v", d)
	}
}

func TestTradeCancelledIsNotCounted(t *testing.T) {
	stats := map[string]*dayStats{}
	var ts tradeState
	feedTrade(&ts, stats, "2026-12-01",
		"ⓘ Otrzymałeś:",
		"  -- Gotówkę: 3,900 $",
	)
	if len(stats) != 0 {
		t.Fatalf("niepotwierdzona wymiana nie powinna nic zapisać, mamy %+v", stats)
	}
}

// Regresja: kwoty z anulowanej wymiany wyciekały do następnej, udanej.
func TestTradeCancelledDoesNotLeakIntoNext(t *testing.T) {
	stats := map[string]*dayStats{}
	var ts tradeState
	feedTrade(&ts, stats, "2026-12-01",
		// anulowana — brak "Wymiana zakończona sukcesem."
		"ⓘ Otrzymałeś:",
		"  -- Gotówkę: 1,000$",
		"ⓘ Oddając:",
		"  -- Gotówkę: 200$",
		// kolejna, udana
		"ⓘ Otrzymałeś:",
		"  -- Punkty Premium: 5PP",
		"ⓘ Oddając:",
		"  -- Gotówkę: 50$",
		"✔ Wymiana zakończona sukcesem.",
	)
	d := stats["2026-12-01"]
	if d == nil || d.income != 0 || d.expense != 50 {
		t.Fatalf("oczekiwano income=0 expense=50, otrzymano %+v", d)
	}
}

func TestTradeGivingOnlyStartsNewTrade(t *testing.T) {
	stats := map[string]*dayStats{}
	var ts tradeState
	feedTrade(&ts, stats, "2026-12-01",
		"ⓘ Oddając:",
		"  -- Gotówkę: 300$",
		// anulowana, potem nowa wymiana tylko z oddawaniem
		"ⓘ Oddając:",
		"  -- Gotówkę: 40$",
		"✔ Wymiana zakończona sukcesem.",
	)
	if d := stats["2026-12-01"]; d == nil || d.expense != 40 {
		t.Fatalf("oczekiwano expense=40, otrzymano %+v", d)
	}
}

func TestTradeIgnoresChatQuotes(t *testing.T) {
	stats := map[string]*dayStats{}
	var ts tradeState
	feedTrade(&ts, stats, "2026-12-01",
		"[Output] : G> Gracz123: Otrzymałeś:",
		"[Output] : G> Gracz123: -- Gotówkę: 9,999$",
		"[Output] : G> Gracz123: Wymiana zakończona sukcesem.",
	)
	if len(stats) != 0 {
		t.Fatalf("cytaty z czatu nie powinny być liczone, mamy %+v", stats)
	}
}
