package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/trading"
)

func phoneApp(w, h float32) (*application, *ui.Tester) {
	a := testApp()
	a.mobile, a.set.DrawTools = true, false
	tt := ui.NewTester(func() { a.render() }, w, h)
	tt.Frame()
	tt.Frame()
	return a, tt
}

// The phone's shell is for a phone's screen: an iPad keeps the desktop's.
func TestPhoneShellOnlyOnAPhone(t *testing.T) {
	for _, c := range []struct {
		name  string
		w, h  float32
		phone bool
	}{
		{"iPhone", 393, 759, true},
		{"iPhone on its side", 734, 372, true},
		{"iPad mini", 744, 1089, false},
		{"iPad", 1210, 790, false},
	} {
		_, tt := phoneApp(c.w, c.h)
		_, tabs := tt.Find("自选")
		_, toolbar := tt.Find("自选列表的位置")
		if tabs != c.phone || toolbar == c.phone {
			t.Errorf("%s: phone tabs %v, desktop toolbar %v", c.name, tabs, toolbar)
		}
	}
}

func TestPhoneWatchlistPicksAMarketAndShowsItsChart(t *testing.T) {
	a, tt := phoneApp(393, 759)
	if err := tt.Click("自选"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	row, ok := tt.Find("ETH")
	if !ok {
		t.Fatal("no ETH row in the watchlist")
	}
	tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	if a.symbol != "ETHUSDT" || a.phoneWatch {
		t.Fatalf("symbol %s, watchlist still up %v", a.symbol, a.phoneWatch)
	}
	// The market already shown, and one the search picks, show their chart too.
	for name, pick := range map[string]func(){
		"the row of the market shown": func() {
			row, _ := tt.Find("ETH")
			tt.ClickAt(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
		},
		"a search result": func() { a.choose("SOLUSDT") },
	} {
		a.showPhoneWatch(true)
		tt.Frame()
		pick()
		tt.Frame()
		if a.phoneWatch {
			t.Errorf("%s: the watchlist is still up", name)
		}
	}
}

// A finger held still puts the crosshair up, which then follows a drag that
// would have panned the chart, until a tap.
func TestPhoneLongPressMovesTheCrosshair(t *testing.T) {
	a, tt := phoneApp(393, 759)
	drag := func() {
		tt.FingerDown(ui.Point{X: 220, Y: 330})
		tt.FingerMove(ui.Point{X: 160, Y: 320})
		tt.FingerMove(ui.Point{X: 100, Y: 300})
		tt.FingerUp(ui.Point{X: 100, Y: 300})
		tt.Frame()
	}
	tt.FingerDown(ui.Point{X: 220, Y: 330})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 330})
	tt.Frame()
	offset, read := a.cells[0].view.offset, a.cells[0].hoveredBar.Peek()
	drag()
	if !a.cells[0].tracking || a.cells[0].view.offset != offset {
		t.Fatalf("tracking %v, offset %v from %v: the drag panned", a.cells[0].tracking, a.cells[0].view.offset, offset)
	}
	if got := a.cells[0].hoveredBar.Peek(); got >= read {
		t.Fatalf("legend reads bar %d, was %d: the crosshair did not follow the finger left", got, read)
	}
	tt.ClickAt(ui.Point{X: 200, Y: 300})
	tt.Frame()
	drag()
	if a.cells[0].tracking || a.cells[0].view.offset == offset {
		t.Fatalf("after a tap: tracking %v, offset %v: a drag should pan again", a.cells[0].tracking, a.cells[0].view.offset)
	}
	// Leaving the chart puts the crosshair away.
	tt.FingerDown(ui.Point{X: 220, Y: 330})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 330})
	a.showPhoneWatch(true)
	tt.Frame()
	if a.cells[0].tracking {
		t.Error("the crosshair stayed up behind the watchlist")
	}
}

// Every dialog a phone can open has its close button on the screen, clear of
// the status bar.
func TestPhoneDialogsFitTheScreen(t *testing.T) {
	for _, d := range []struct {
		close string
		open  func(*application)
	}{
		{"关闭搜索", func(a *application) { a.openSymSearch("") }},
		{"关闭指标列表", func(a *application) { a.indList = true; a.publishUI() }},
		{"关闭设置", func(a *application) { a.openSettings() }},
		{"关闭指标设置", func(a *application) {
			k, _ := kindOf("ma")
			a.chooseKind(k)
			a.indList = false
			a.openIndicator(a.indicators[len(a.indicators)-1].ID)
		}},
	} {
		a, tt := phoneApp(393, 852)
		tt.SetInsets(59, 0, 34, 0) // a status bar and a home indicator
		d.open(a)
		tt.Frame()
		tt.Frame()
		r, ok := tt.Find(d.close)
		if !ok || r.X < 0 || r.X+r.W > 393 || r.Y < 59 {
			t.Errorf("%s: at %+v, found %v", d.close, r, ok)
		}
	}
}

// A window that reaches a phone's size after its first frame, as an app
// starting on one or narrowed beside another does, has none of the desktop's
// floating tools left over the chart.
func TestPhoneSizeArrivingLate(t *testing.T) {
	for _, first := range []ui.Point{{X: 0, Y: 0}, {X: 1210, Y: 790}} {
		a := testApp()
		a.mobile, a.set.DrawTools = true, false
		tt := ui.NewTester(func() { a.render() }, first.X, first.Y)
		tt.Frame()
		tt.Resize(393, 852)
		tt.Frame()
		tt.Frame()
		if r, ok := tt.Find("常用工具栏"); ok {
			t.Errorf("from %vx%v: the floating drawing tools are over the chart at %+v", first.X, first.Y, r)
		}
		if _, ok := tt.Find("自选"); !ok {
			t.Errorf("from %vx%v: no phone tabs", first.X, first.Y)
		}
	}
}

func TestPhoneMoreMenuReachesTheTools(t *testing.T) {
	for label, opened := range map[string]func(*application) bool{
		"价格警报": func(a *application) bool { return a.alertsOpen },
		"回放":   func(a *application) bool { return a.replay.picking },
		"模拟交易": func(a *application) bool { return a.set.Paper.On },
		"真实交易": func(a *application) bool { return a.trading.Open }, // with no API set up, its page
	} {
		a, tt := phoneApp(393, 759)
		if err := tt.Click("更多功能"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if err := tt.Click(label); err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		tt.Frame()
		if !opened(a) {
			t.Errorf("%s: picked in the menu, nothing opened", label)
		}
	}
}

// Drawing with a finger: a tool from the row under the chart, a drag for its
// two points, however long the finger rested first, and 完成 to leave.
func TestPhoneDrawsWithAFinger(t *testing.T) {
	a, tt := phoneApp(393, 759)
	click := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	click("更多功能")
	click("画图")
	click("趋势线")
	offset := a.cells[0].view.offset
	tt.FingerDown(ui.Point{X: 80, Y: 400})
	tt.Advance(time.Second)
	tt.FingerMove(ui.Point{X: 150, Y: 360})
	tt.FingerMove(ui.Point{X: 240, Y: 300})
	tt.FingerUp(ui.Point{X: 240, Y: 300})
	tt.Frame()
	ds := a.set.Drawings["BTCUSDT"]
	if len(ds) != 1 || ds[0].Kind != "trend" || ds[0].Pts[0] == ds[0].Pts[1] {
		t.Fatalf("after a drag with the trend line: %+v", ds)
	}
	if a.cells[0].tracking || a.cells[0].view.offset != offset {
		t.Fatalf("tracking %v, offset %v from %v: the drag was not the line's", a.cells[0].tracking, a.cells[0].view.offset, offset)
	}
	// A finger 12 DIPs off the line still takes it.
	a.sel = 0
	tt.FingerDown(ui.Point{X: 160, Y: 362})
	tt.FingerUp(ui.Point{X: 160, Y: 362})
	tt.Frame()
	if a.sel != ds[0].ID {
		t.Fatalf("a tap beside the line selected %d, want %d", a.sel, ds[0].ID)
	}
	click("完成")
	if _, up := tt.Find("完成"); up || a.tool != "" || a.sel != 0 {
		t.Fatalf("after 完成: row still up %v, tool %q, selected %d", up, a.tool, a.sel)
	}
	// The long press is the crosshair's again.
	tt.FingerDown(ui.Point{X: 220, Y: 330})
	tt.Advance(time.Second)
	tt.FingerUp(ui.Point{X: 220, Y: 330})
	tt.Frame()
	if !a.cells[0].tracking {
		t.Fatal("no crosshair after leaving the drawing mode")
	}
}

// The paper bar lies on the screen with its order buttons, and one trade bar
// shows at a time.
func TestPhonePaperTrades(t *testing.T) {
	a, tt := phoneApp(393, 759)
	pick := func(label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Frame()
	}
	pick("更多功能")
	pick("模拟交易")
	for _, label := range []string{"买入", "卖出", "关闭模拟交易"} {
		if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > 393 {
			t.Errorf("%s: at %+v, found %v", label, r, ok)
		}
	}
	pick("买入")
	if len(a.set.Paper.Acct.Positions) != 1 {
		t.Fatalf("after 买入: %+v", a.set.Paper.Acct.Positions)
	}
	for _, label := range []string{"平仓", "反手"} { // words on a phone, not two crosses
		if !tt.HasText(label) {
			t.Errorf("the held position's %s has no word", label)
		}
	}
	a.trading.Profiles = []trading.Config{{ID: "a", Default: true, Exchange: trading.Binance, Market: trading.Spot, APIKey: "k", Secret: "s"}}
	a.trading.Config = a.trading.Profiles[0]
	pick("更多功能")
	pick("真实交易")
	if !a.realTrade.On || a.set.Paper.On {
		t.Fatalf("live on %v, paper on %v: want the live bar alone", a.realTrade.On, a.set.Paper.On)
	}
}

// What the exchange pages and the live report offer is on the screen.
func TestPhoneTradingPagesFit(t *testing.T) {
	cfg := trading.Config{ID: "a", Default: true, Exchange: trading.Binance, Market: trading.Perpetual, APIKey: "k", Secret: "s"}
	order := trading.Order{ID: "1", Symbol: "BTCUSDT", Side: "buy", Type: "limit", Amount: "0.015", Price: "79000.5", Status: "open"}
	for name, c := range map[string]struct {
		open  func(*application)
		shown []string
	}{
		"orders": {func(a *application) {
			a.openTrading()
			a.trading.Config, a.trading.Tab = cfg, "orders"
			a.syncTradingIdentity() // a change of account clears the results
			a.trading.OrderDone, a.trading.Orders = true, []trading.Order{order}
		}, []string{"刷新查询", "撤单"}},
		"accounts": {func(a *application) { a.openTrading() }, []string{"关闭交易面板", "新增 API 账户"}},
		"live report": {func(a *application) {
			a.trading.Profiles, a.trading.Config = []trading.Config{cfg}, cfg
			a.toggleRealTrading()
			a.realTrade.Orders, a.realTrade.ReportOpen = []trading.Order{order}, true
		}, []string{"关闭真实交易统计"}},
	} {
		a, tt := phoneApp(393, 852)
		a.file = filepath.Join(t.TempDir(), "settings.json")
		c.open(a)
		a.publishUI()
		tt.Frame()
		tt.Frame()
		for _, label := range c.shown {
			if r, ok := tt.Find(label); !ok || r.X < 0 || r.X+r.W > 393 {
				t.Errorf("%s, %s: at %+v, found %v", name, label, r, ok)
			}
		}
	}
}
