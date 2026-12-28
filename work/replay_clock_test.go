package main

import (
	"testing"
	"time"

	"candle/market"
)

// The clock under the charts tells the replay's time on whichever chart of it
// is active, moving with its steps, and the time now again after it.
func TestReplayClock(t *testing.T) {
	a, quarters, _ := syncApp("3h")
	qc, hc := a.cells[0], a.cells[1]
	tt := newTester(a, true)
	if _, ok := a.replayClock(); ok {
		t.Fatal("a replay's clock without one")
	}
	q := len(quarters) - 30
	a.on(qc, func() { a.cutAt(q) })
	a.publishUI()
	for i := range 3 {
		tt.Frame()
		want := time.UnixMilli(quarters[q+i].T + quarterMs)
		for n := range 2 { // the hours of the same market follow
			a.setActive(n)
			if got, ok := a.replayClock(); !ok || !got.Equal(want) {
				t.Fatalf("chart %d, step %d: %v %v, want %v", n, i, got, ok, want)
			}
		}
		a.on(hc, func() { a.replayStep(1) })
	}
	tt.Frame()
	shot(t, tt, "replay-clock")
	a.on(qc, a.exitReplay)
	if _, ok := a.replayClock(); ok {
		t.Fatal("the clock stays in the replay")
	}
}

// Before a gap in the market the clock stops where its last bar closed.
func TestReplayClockAtGap(t *testing.T) {
	a, _, hours := syncApp("3h")
	hc := a.cells[1]
	k := len(hours) - 100
	hc.bars = append(append([]market.Bar{}, hours[:k+1]...), hours[k+49:]...)
	a.setActive(1)
	a.on(hc, func() { a.cutAt(k) })
	if got, _ := a.replayClock(); got.UnixMilli() != hours[k].T+hourMs {
		t.Fatalf("clock at %v, want %v", got, time.UnixMilli(hours[k].T+hourMs))
	}
}
