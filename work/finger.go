package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	fingerSlop = 8                      // how far, in DIPs, a finger held still or tapping wanders
	fingerHold = 400 * time.Millisecond // how long it is held to put the crosshair up
	flingTau   = 325 * time.Millisecond // how a chart flung slows, as TradingView's app
	flingLeast = 0.15                   // the speed, in DIPs a millisecond, that flings it
	flingMost  = 6
)

// chartFingers is what fingers do on a chart of a phone or tablet. One pans
// it, and flings it on; held still it puts the crosshair up, which it then
// moves, that finger and the next ones, until a tap. Two zoom and pan it
// together. MyGo's own long press ends the finger's press, so that it could
// not go on to move the crosshair without lifting: this waits for its own.
type chartFingers struct {
	a  *application
	cl *cell
	c  *ui.Context
	// The crosshair, and whether it shows: the chart's own pointer.
	hx, hy *float32
	over   *bool
	redraw func(was view) // tells of what an event changed

	down, moved, held bool    // on the chart; past the slop; long enough for the crosshair
	x, y              float32 // where it landed
	crossX, crossY    float32 // where the crosshair was then
	stopHold          func()
	trail             []fingerAt
	pinchX, pinchY    float32
	pinchAt, twoAt    time.Time // the last pinch; when two fingers were last on it
}

type fingerAt struct {
	ms float64
	x  float32
}

func (f *chartFingers) endHold() {
	if f.stopHold != nil {
		f.stopHold()
		f.stopHold = nil
	}
}

// pointer takes one finger's events; false for a mouse's or trackpad's.
func (f *chartFingers) pointer(ev ui.PointerEvent) bool {
	if ev.Pointer != ui.PointerTouch && !f.down {
		return false
	}
	a, cl := f.a, f.cl
	var was view
	a.on(cl, func() {
		was = a.view
		switch ev.Kind {
		case ui.PointerPress:
			f.press(ev)
		case ui.PointerMove:
			f.move(ev)
		case ui.PointerRelease, ui.PointerCancel:
			f.lift(ev)
		}
	})
	if ev.Kind != ui.PointerMove {
		a.publishUI()
	}
	f.redraw(was)
	return true
}

func (f *chartFingers) press(ev ui.PointerEvent) {
	a := f.a
	f.endHold()
	f.down, f.moved, f.held = true, false, false
	f.x, f.y, f.trail = ev.X, ev.Y, f.trail[:0]
	if a.tracking {
		f.crossX, f.crossY = *f.hx, *f.hy
		return
	}
	*f.hx, *f.hy = ev.X, ev.Y
	a.menuDrawing, a.tapped = 0, 0
	a.chartInput(ev)
	*f.over = a.fingerDraws()
	if a.drag == dragChart && !a.inking() && ev.X < a.plotW && ev.Y < a.boxH-timeH {
		f.stopHold = f.c.After(fingerHold, f.crosshair)
	}
}

// crosshair is the finger held still: the chart lets go, the crosshair comes
// up under it.
func (f *chartFingers) crosshair() {
	f.stopHold = nil
	a, cl := f.a, f.cl
	if !f.down || f.moved || !cl.chartEl.Valid() {
		return
	}
	a.on(cl, func() {
		a.chartInput(ui.PointerEvent{Kind: ui.PointerCancel, X: f.x, Y: f.y})
		a.tracking, f.held, *f.over = true, true, true
		f.crossX, f.crossY = f.x, f.y
		if a.replay.picking {
			a.markPick(*f.hx)
		}
	})
	a.haptic()
	a.publishUI()
	f.redraw(cl.view)
}

func (f *chartFingers) move(ev ui.PointerEvent) {
	a := f.a
	if !f.moved && math.Hypot(float64(ev.X-f.x), float64(ev.Y-f.y)) > fingerSlop {
		f.moved = true
		f.endHold()
		if a.drag == dragChart { // from here on: it does not jump by the slop
			a.dragX, a.dragY = ev.X, ev.Y
		}
	}
	if a.tracking {
		if f.held || f.moved { // by as much as the finger, which need not cover it
			*f.hx = min(max(f.crossX+ev.X-f.x, 0), a.plotW-1)
			*f.hy = min(max(f.crossY+ev.Y-f.y, 0), a.boxH-timeH-1)
			if a.replay.picking { // the cut goes where the crosshair does
				a.markPick(*f.hx)
			}
		}
		return
	}
	if a.drag == dragChart && !f.moved {
		return
	}
	*f.hx, *f.hy = ev.X, ev.Y
	a.chartInput(ev)
	*f.over = a.fingerDraws()
	f.trail = append(f.trail, fingerAt{f.ms(ev), ev.X})
	for len(f.trail) > 2 && f.trail[len(f.trail)-1].ms-f.trail[0].ms > 100 {
		f.trail = f.trail[1:]
	}
}

func (f *chartFingers) lift(ev ui.PointerEvent) {
	a := f.a
	f.endHold()
	f.down = false
	let := ev.Kind == ui.PointerRelease
	if a.tracking {
		if let && !f.held && !f.moved {
			a.tracking, *f.over = false, false
		}
		return
	}
	if !let {
		f.pinchAt, f.twoAt = time.Time{}, f.c.Now() // a second finger landed, or the system took this one
	} else if !f.moved { // a tap is where it landed
		ev.X, ev.Y = f.x, f.y
	}
	panned := a.drag == dragChart
	a.chartInput(ev)
	*f.over = false
	switch {
	case !let || !panned:
	case f.moved:
		a.fling(f.speed(f.ms(ev)), f.c.Now())
	case a.tool == "" && a.creating == nil:
		a.sel = a.tapped
	}
}

// pinch takes two fingers', or a trackpad's: the bars under them stay under
// them as they part, close and move.
func (f *chartFingers) pinch(p ui.Pinch) {
	a, cl := f.a, f.cl
	var was view
	a.on(cl, func() {
		was = a.view
		a.glide = glide{}
		now := f.c.Now()
		dx, dy := p.X-f.pinchX, p.Y-f.pinchY
		// After a pause, or as another finger lands, they start anew.
		follows := now.Sub(f.pinchAt) < 120*time.Millisecond && math.Hypot(float64(dx), float64(dy)) < 60
		f.pinchX, f.pinchY, f.pinchAt, f.twoAt = p.X, p.Y, now, now
		if follows && p.X <= a.plotW {
			a.view.pan(dx)
			if a.scale.manual && p.Y < a.plotH {
				a.scale.pan(dy, a.axis)
			}
		}
		if p.Scale > 0 {
			a.chartZoom(p.X, p.Y, float64(p.Scale))
		}
	})
	*f.over = cl.tracking
	f.redraw(was)
}

// pinching is whether two fingers are, or just were, on the chart: MyGo moves
// the pointer between them, which is none the user has.
func (f *chartFingers) pinching() bool {
	return f.c.Now().Sub(f.twoAt) < time.Second
}

// ms is when ev was, by the touch screen's clock where it tells.
func (f *chartFingers) ms(ev ui.PointerEvent) float64 {
	if ev.Time > 0 {
		return ev.Time
	}
	return float64(f.c.Now().UnixMicro()) / 1000
}

// speed is how fast the finger went as it lifted at now, in DIPs a
// millisecond; 0 when it had stopped.
func (f *chartFingers) speed(now float64) float64 {
	if len(f.trail) < 2 {
		return 0
	}
	first, last := f.trail[0], f.trail[len(f.trail)-1]
	if now-last.ms > 60 || last.ms-first.ms < 5 {
		return 0
	}
	return float64(last.x-first.x) / (last.ms - first.ms)
}

// fling has the chart go on at speed, in DIPs a millisecond, and slow down.
func (a *application) fling(speed float64, now time.Time) {
	if math.Abs(speed) < flingLeast {
		return
	}
	speed = min(max(speed, -flingMost), flingMost)
	a.glide = glide{pan: float32(speed * float64(flingTau.Milliseconds())), at: now, last: a.view, tau: flingTau}
}

// fingerDraws is whether the finger places or drags what the chart shows
// under it; panning, it has no crosshair.
func (a *application) fingerDraws() bool {
	return a.creating != nil || a.drag == dragDrawing || a.drag == dragCreate || a.drag == dragMeasure
}

// gripW is how wide, across, the edge a pointer drags is: w, or for a finger
// enough to take.
func (a *application) gripW(w float32) float32 {
	if a.mobile {
		return 14
	}
	return w
}
