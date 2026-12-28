package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"candle/market"
)

// replayAPI is a layout of two markets by the hour, served over the API.
func replayAPI(t *testing.T) (a *application, onMain func(func()), base string, bars []market.Bar) {
	a, tt, onMain, base := drawingTestApp(t)
	onMain(func() {
		a.set.Chart.Zone = "UTC"
		a.setLayout("2h")
		bars = fakeBars(600, hourMs)
		for i, sym := range []string{"BTCUSDT", "ETHUSDT"} {
			c := a.cells[i]
			a.on(c, func() { a.open(sym, "1h") })
			c.loading, c.atStart, c.stream, c.bars = false, true, live, fakeBars(600, hourMs)
		}
		tt.Frame()
	})
	return a, onMain, base, bars
}

// An agent opens the replay at a moment, walks on by bars and to a time, and
// leaves it: both markets show only what had closed by then.
func TestAgentReplay(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	if out := capabilityOK(t, base, "", "replay_state", nil); out["active"] != false {
		t.Fatalf("before: %v", out)
	}
	at := time.UnixMilli(bars[500].T).UTC()
	check := func(out map[string]any, i int) {
		t.Helper()
		if out["active"] != true || out["loading"] != false || out["until"] != float64(bars[i].T+hourMs) {
			t.Fatalf("until %v, want %d: %v", out["until"], bars[i].T+hourMs, out)
		}
		for _, c := range out["charts"].([]any) {
			if c := c.(map[string]any); c["barOpen"] != float64(bars[i].T) {
				t.Fatalf("chart %v, want the bar at %d", c, bars[i].T)
			}
		}
	}
	// New York's clock, and a time inside a bar: that bar had not closed.
	ny, _ := time.LoadLocation("America/New_York")
	out := capabilityOK(t, base, "", "replay_start", map[string]any{"time": at.Add(30 * time.Minute).In(ny).Format("2006-01-02 15:04"), "timezone": "America/New_York"})
	check(out, 499)
	check(capabilityOK(t, base, "", "replay_step", nil), 500)
	check(capabilityOK(t, base, "", "replay_step", map[string]any{"bars": -3}), 497)
	out = capabilityOK(t, base, "", "replay_step", map[string]any{"time": bars[520].T})
	check(out, 519)
	if out["stepped"] != float64(22) {
		t.Fatalf("stepped %v", out["stepped"])
	}
	// On the chart following too, and what chart_bars reads of it.
	capabilityOK(t, base, "", "chart_select", map[string]any{"chartId": 2})
	check(capabilityOK(t, base, "", "replay_step", nil), 520)
	got := capabilityOK(t, base, "", "chart_bars", map[string]any{"limit": 1})
	if got["symbol"] != "ETHUSDT" || got["bars"].([]any)[0].(map[string]any)["t"] != float64(bars[520].T) {
		t.Fatalf("bars of the chart selected: %v", got)
	}
	if out := capabilityOK(t, base, "", "replay_stop", nil); out["active"] != false {
		t.Fatalf("after: %v", out)
	}
	onMain(func() {
		if len(a.cells[0].bars) != 600 || len(a.cells[1].bars) != 600 {
			t.Errorf("after: %d and %d bars", len(a.cells[0].bars), len(a.cells[1].bars))
		}
	})
}

// The user's paper trades in a replay are not thrown away unasked.
func TestAgentReplayKeepsPaperTrades(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	start := map[string]any{"time": bars[400].T}
	capabilityOK(t, base, "", "replay_start", start)
	onMain(func() { a.on(a.cells[0], func() { a.replayOrder(1) }) })
	for name, args := range map[string]map[string]any{"replay_start": start, "replay_stop": {}} {
		if out, code := capabilityHTTP(t, base, "", name, args); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "discardTrades") {
			t.Fatalf("%s: %d %v", name, code, out)
		}
	}
	if out := capabilityOK(t, base, "", "replay_state", nil); out["paperPositions"] != float64(1) {
		t.Fatalf("the position is gone: %v", out)
	}
	if out := capabilityOK(t, base, "", "replay_stop", map[string]any{"discardTrades": true}); out["active"] != false {
		t.Fatalf("told to: %v", out)
	}
}

// Going to a time centers its bar.
func TestAgentGoto(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	out := capabilityOK(t, base, "", "chart_goto", map[string]any{"time": bars[300].T, "chartId": 2})
	if out["loading"] != false || out["symbol"] != "ETHUSDT" {
		t.Fatalf("goto: %v", out)
	}
	onMain(func() {
		a.on(a.cells[1], func() {
			if i := int(a.view.index(a.plotW/2, a.plotW, len(a.bars)) + 0.5); i < 299 || i > 301 {
				t.Errorf("bar %d in the middle, want 300", i)
			}
		})
	})
}

// A replay before the bars loaded asks for older ones, and a market with
// none that far back says so instead of showing later ones.
func TestAgentReplayLoadsOlder(t *testing.T) {
	a, onMain, base, bars := replayAPI(t)
	var later func()
	onMain(func() {
		a.setLayout("")
		c := a.cells[0]
		c.bars, c.atStart = append([]market.Bar{}, bars[500:]...), false
		a.spawn = func(func()) { // the page before, answered below
			later = func() {
				a.on(c, func() { a.older = false; a.replayOlderCame(append([]market.Bar{}, bars[300:500]...), nil) })
			}
		}
	})
	done := make(chan apiReplayState, 1)
	go func() {
		raw, _ := json.Marshal(bars[400].T)
		out, _ := a.apiReplayStart(context.Background(), apiMoment{Time: raw}, 0, false)
		done <- out
	}()
	for ready := false; !ready; time.Sleep(5 * time.Millisecond) {
		onMain(func() { ready = later != nil })
	}
	if out := capabilityOK(t, base, "", "replay_state", nil); out["loading"] != true || out["charts"].([]any)[0].(map[string]any)["barOpen"] != nil {
		t.Fatalf("while loading: %v", out)
	}
	onMain(later)
	if out := <-done; !out.Active || out.Until != bars[400].T {
		t.Fatalf("loaded: %+v", out)
	}
	onMain(func() { a.cells[0].atStart = true })
	if out, code := capabilityHTTP(t, base, "", "replay_start", map[string]any{"time": bars[100].T}); code != http.StatusBadRequest || !strings.Contains(out["error"].(string), "no bars back") {
		t.Fatalf("too far back: %d %v", code, out)
	}
}

func TestAgentReplayRefuses(t *testing.T) {
	_, _, base, bars := replayAPI(t)
	for name, args := range map[string]map[string]any{
		"replay_step":  {},
		"replay_start": {"time": bars[599].T + 1},
		"chart_goto":   {"time": "soon"},
		"chart_select": {"chartId": 3},
	} {
		if out, code := capabilityHTTP(t, base, "", name, args); code != http.StatusBadRequest {
			t.Errorf("%s %v: %d %v", name, args, code, out)
		}
	}
	if _, code := capabilityHTTP(t, base, "", "replay_start", map[string]any{"time": "2026-12-02", "timezone": "Mars/Base"}); code != http.StatusBadRequest {
		t.Errorf("a timezone of no place: %d", code)
	}
}
