package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func noSyncDelay(t *testing.T) {
	before := syncDelay
	syncDelay = 0
	t.Cleanup(func() { syncDelay = before })
}

// syncMachine is a machine with an empty watchlist, syncing through dir as
// soon as it is given one.
func syncMachine(t *testing.T, dir string) *application {
	t.Helper()
	a := testApp()
	a.indDir, a.file = t.TempDir(), filepath.Join(t.TempDir(), "settings.json")
	a.spawn = spawnSync
	a.set.Watch = nil
	if dir != "" {
		a.chooseSyncDir(dir)
	}
	return a
}

// spawnSync runs the sync's work at once and nothing else's: a feed followed
// would never return.
func spawnSync(f func()) {
	pc, _, _, _ := runtime.Caller(1)
	name := runtime.FuncForPC(pc).Name()
	for _, own := range []string{"pushSoon", "pullSync", "setSyncPassword", "googleSignIn"} {
		if strings.Contains(name, own) {
			f()
		}
	}
}

func lineAt(id int64, price float64) drawing {
	return drawing{ID: id, Kind: "hline", Pts: []point{{T: 1, P: price}}}
}

func linePrices(a *application, sym string) (out []float64) {
	for _, d := range a.set.Drawings[sym] {
		out = append(out, d.Pts[0].P)
	}
	slices.Sort(out)
	return out
}

// What two machines change apart, neither having seen the other's, is kept
// from both, a deletion too; a chart moved on one moves on the other.
func TestSyncMergesChangesMadeApart(t *testing.T) {
	noSyncDelay(t)
	dir, away := t.TempDir(), t.TempDir()
	a := syncMachine(t, "")
	a.set.Watch = []string{"BTCUSDT", "ETHUSDT"}
	a.set.WatchDecks = []watchDeck{{Name: "A/B", Groups: []watchGroup{{Name: "主力", Symbols: []string{"BTCUSDT"}}}}}
	a.set.Drawings = map[string][]drawing{"BTCUSDT": {lineAt(a.newID(), 1), lineAt(a.newID(), 2)}}
	a.chooseSyncDir(dir)
	b := syncMachine(t, dir)
	b.cells[0].symbol = "SOLUSDT"
	if got := linePrices(b, "BTCUSDT"); !slices.Equal(got, []float64{1, 2}) {
		t.Fatalf("b joined with %v", got)
	}

	file, offline := filepath.Join(dir, syncFile), filepath.Join(away, syncFile)
	os.Rename(file, offline)
	a.set.SyncDir, b.set.SyncDir = "", "" // both offline
	a.set.Watch = append(a.set.Watch, "XRPUSDT")
	a.set.WatchDecks[0].Groups[0].Symbols = []string{"BTCUSDT", "XRPUSDT"}
	a.set.Drawings["BTCUSDT"] = a.set.Drawings["BTCUSDT"][1:] // the line at 1 deleted
	a.addAlert(priceAlert{Symbol: "BTCUSDT", Price: 5, Cond: "up"})
	a.addNote("BTCUSDT", "a", "")
	b.set.Watch = []string{"BTCUSDT", "DOGEUSDT"} // ETHUSDT out, DOGEUSDT in
	b.set.WatchDecks[0].Groups[0].Symbols = []string{"BTCUSDT", "DOGEUSDT"}
	b.set.Drawings["BTCUSDT"] = append(b.set.Drawings["BTCUSDT"], lineAt(b.newID(), 3))
	b.addAlert(priceAlert{Symbol: "BTCUSDT", Price: 6, Cond: "up"})
	b.addNote("BTCUSDT", "b", "")
	os.Rename(offline, file)
	a.set.SyncDir, b.set.SyncDir = dir, dir
	a.pullSync()
	b.pullSync()
	a.pullSync()

	for name, m := range map[string]*application{"a": a, "b": b} {
		watch, deck := slices.Sorted(slices.Values(m.set.Watch)), slices.Sorted(slices.Values(m.set.WatchDecks[0].Groups[0].Symbols))
		if !slices.Equal(watch, []string{"BTCUSDT", "DOGEUSDT", "XRPUSDT"}) || !slices.Equal(deck, watch) || m.set.WatchDecks[0].Name != "A/B" {
			t.Errorf("%s watches %v, and in its list %v", name, watch, deck)
		}
		if got := linePrices(m, "BTCUSDT"); !slices.Equal(got, []float64{2, 3}) {
			t.Errorf("%s has the lines at %v", name, got)
		}
		if len(m.set.Alerts) != 2 || len(m.set.Notes["BTCUSDT"]) != 2 {
			t.Errorf("%s has %d alerts and %d notes", name, len(m.set.Alerts), len(m.set.Notes["BTCUSDT"]))
		}
	}
	if !slices.Equal(a.set.Watch, b.set.Watch) {
		t.Errorf("the orders differ: %v, %v", a.set.Watch, b.set.Watch)
	}
	if a.cells[0].symbol != "SOLUSDT" || b.cells[0].symbol != "SOLUSDT" {
		t.Errorf("the charts are of %s and %s", a.cells[0].symbol, b.cells[0].symbol)
	}
	held, _ := os.ReadFile(file)
	for range 2 {
		a.save()
		b.save()
	}
	if now, _ := os.ReadFile(file); string(now) != string(held) {
		t.Error("two machines alike keep writing the folder")
	}
}

// A machine that wrote over another's change, as when a cloud drive took
// both at once, gets it back from the machine that made it, and is not taken
// to have deleted it.
func TestSyncOverwrittenFileHeals(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a := syncMachine(t, dir)
	b := syncMachine(t, dir)
	file := filepath.Join(dir, syncFile)
	before, _ := os.ReadFile(file)
	a.set.Watch = []string{"AAA"}
	a.save()
	write(t, file, string(before)) // a's write lost
	b.set.Watch = []string{"BBB"}
	b.save()
	a.pullSync()
	b.pullSync()
	for _, m := range []*application{a, b} {
		if !slices.Equal(slices.Sorted(slices.Values(m.set.Watch)), []string{"AAA", "BBB"}) {
			t.Fatalf("watches %v", m.set.Watch)
		}
	}
}

// Joining a folder makes this machine what the folder holds, not a mix of the
// two: its own setup goes to a backup and nothing of it to the folder.
func TestSyncJoinTakesTheFolders(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	own := func(sym string, price float64) *application {
		a := syncMachine(t, "")
		a.set.Watch = []string{sym}
		a.set.Drawings = map[string][]drawing{"BTCUSDT": {lineAt(1, price)}}
		a.set.Alerts = []priceAlert{{ID: 1, Symbol: "BTCUSDT", Price: price, Cond: "cross", Drawing: 1, Active: true}}
		a.on(a.activeCell(), func() { a.open(sym, "1h") })
		return a
	}
	a, b := own("AAAUSDT", 10), own("BBBUSDT", 20)
	b.addTab(tabSettings{Charts: []chartSettings{{Symbol: "CCCUSDT", Interval: "1h"}}})
	a.chooseSyncDir(dir)
	b.chooseSyncDir(dir)
	a.pullSync()
	for name, m := range map[string]*application{"a": a, "b": b} {
		if got := linePrices(m, "BTCUSDT"); !slices.Equal(got, []float64{10}) || len(m.set.Alerts) != 1 || m.set.Alerts[0].Price != 10 ||
			!slices.Equal(m.set.Watch, []string{"AAAUSDT"}) || len(m.tabs) != 1 || m.activeCell().symbol != "AAAUSDT" {
			t.Errorf("%s: lines %v, %d alerts, watching %v, %d tabs, on %s", name, got, len(m.set.Alerts), m.set.Watch, len(m.tabs), m.activeCell().symbol)
		}
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(b.file), "OpenBar-backup.json"))
	if err != nil || !strings.Contains(string(data), "BBBUSDT") {
		t.Error("no backup of the setup before it joined:", err)
	}
}

// Settings put back from before the last sync are not taken for the user
// having deleted what came since.
func TestSyncAfterOldSettingsDeletesNothing(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a := syncMachine(t, dir)
	a.set.Watch = []string{"AAA"}
	a.save()
	old := loadSettings(a.file)
	a.set.Watch = []string{"AAA", "BBB"}
	a.set.Drawings = map[string][]drawing{"AAA": {lineAt(a.newID(), 1)}}
	a.save()

	c := testAppFrom(old)
	c.indDir, c.file, c.spawn = a.indDir, a.file, a.spawn // the same machine, started again on them
	c.pullSync()
	if !slices.Equal(c.set.Watch, []string{"AAA", "BBB"}) || len(c.set.Drawings["AAA"]) != 1 {
		t.Fatalf("after old settings: %v, %v", c.set.Watch, c.set.Drawings)
	}
}

// A folder from before items holds a whole setup: it comes along once, and
// what a machine still on that version writes later adds to it without
// putting old values back.
func TestSyncTakesTheOldFormat(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	file := filepath.Join(dir, syncFile)
	old := syncMachine(t, "")
	old.set.Watch = []string{"AAA"}
	old.set.Drawings = map[string][]drawing{"AAA": {lineAt(1, 1)}}
	bundle := func(saved time.Time) {
		data, err := old.bundle(saved)
		if err != nil {
			t.Fatal(err)
		}
		write(t, file, string(data))
	}
	at := time.Now().Add(-time.Hour).UTC()
	bundle(at)

	a := testAppFrom(old.set) // that machine, updated; it moved the line since
	a.indDir, a.file, a.spawn = t.TempDir(), filepath.Join(t.TempDir(), "settings.json"), old.spawn
	a.set.Drawings = map[string][]drawing{"AAA": {lineAt(1, 2)}}
	a.set.SyncDir, a.set.SyncAt = dir, at
	a.pullSync()
	if got := linePrices(a, "AAA"); !slices.Equal(got, []float64{2}) {
		t.Fatalf("the change made before the update became %v", got)
	}

	old.set.Watch = []string{"AAA", "BBB"}
	bundle(time.Now().Add(time.Hour))
	a.pullSync()
	if got := linePrices(a, "AAA"); !slices.Equal(got, []float64{2}) || !slices.Equal(a.set.Watch, []string{"AAA", "BBB"}) {
		t.Fatalf("after the old version wrote: the line at %v, watching %v", got, a.set.Watch)
	}
	var doc syncDoc
	if data, _ := os.ReadFile(file); json.Unmarshal(data, &doc) != nil || doc.Version != syncVersion {
		t.Fatal("the folder was left in the old format")
	}
}

// A script deleted on one machine goes to the other's backup folder; one
// machine's scripts folder gone deletes nothing on the other.
func TestSyncScripts(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	const src = "//@version=6\nindicator(\"X\")\nplot(close)\n"
	a := syncMachine(t, "")
	write(t, filepath.Join(a.indDir, "One.pine"), src)
	write(t, filepath.Join(a.indDir, "Two.pine"), src)
	a.chooseSyncDir(dir)
	b := syncMachine(t, dir)
	os.Remove(filepath.Join(a.indDir, "One.pine"))
	a.save()
	b.pullSync()
	if _, err := os.Stat(filepath.Join(b.indDir, "One.pine")); err == nil {
		t.Fatal("the script deleted is still there")
	}
	if kept, _ := filepath.Glob(filepath.Join(b.indDir, backupDir, "One *.pine")); len(kept) != 1 {
		t.Fatalf("the script deleted elsewhere was not kept: %v", kept)
	}
	os.RemoveAll(a.indDir)
	a.save()
	b.pullSync()
	if _, err := os.Stat(filepath.Join(b.indDir, "Two.pine")); err != nil {
		t.Fatal("a scripts folder gone deleted the other's script:", err)
	}
}

// An item a newer version wrote that this one cannot draw stays in the
// folder, and no name in it leads out of the scripts folder.
func TestSyncFileFromElsewhere(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	file := filepath.Join(dir, syncFile)
	a := syncMachine(t, dir)
	change := func(key, value string) {
		var doc syncDoc
		data, _ := os.ReadFile(file)
		json.Unmarshal(data, &doc)
		doc.Items[key] = syncItem{json.RawMessage(value), time.Now().UnixMilli()}
		data, _ = json.Marshal(doc)
		write(t, file, string(data))
	}
	change("draw/AAA/9", `{"ID":9,"Kind":"hologram","Pts":[]}`)
	a.pullSync()
	a.set.Watch = []string{"AAA"}
	a.save()
	if data, _ := os.ReadFile(file); !strings.Contains(string(data), "hologram") || !strings.Contains(string(data), "watch/AAA") || len(a.set.Drawings["AAA"]) != 0 {
		t.Fatalf("the newer version's drawing was lost:\n%s", data)
	}
	change("script/..%2Fevil.pine", `"x"`)
	a.pullSync()
	if _, err := os.Stat(filepath.Join(filepath.Dir(a.indDir), "evil.pine")); err == nil || a.syncer.err == "" {
		t.Fatalf("a script's name led out of its folder: %q", a.syncer.err)
	}
}

// No account, key, address or this machine's own choice is in the folder.
func TestSyncLeavesAccounts(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a := syncMachine(t, "")
	a.set.TqUser, a.set.TqPass = "SECRET", "SECRET"
	a.set.Oanda = oandaSettings{Token: "SECRET", Account: "SECRET"}
	a.set.TwelveData.Key, a.set.LocalAPIKey = "SECRET", "SECRET"
	a.set.Mail.User, a.set.Mail.Pass = "SECRET", "SECRET"
	a.set.Proxy.Pass = "SECRET"
	a.set.TradeNotify.Webhook, a.set.AutoTrade.SignalWebhook = "SECRET", "SECRET"
	a.set.AutoTrade.AccountID = "SECRET"
	a.set.Alerts = []priceAlert{{ID: 1, Symbol: "AAA", Price: 1, Cond: "up", Webhook: "https://SECRET"}}
	a.set.Chart.WatchW = 432.1
	a.chooseSyncDir(dir)
	data, err := os.ReadFile(filepath.Join(dir, syncFile))
	if err != nil || strings.Contains(string(data), "SECRET") || strings.Contains(string(data), "432.1") {
		t.Fatalf("%v\n%s", err, data)
	}
}

// IDs given on one machine rise, and fit a JavaScript number.
func TestNextID(t *testing.T) {
	var last int64
	for range 10000 {
		id := nextID(last)
		if id <= last || id >= 1<<53 {
			t.Fatalf("%d after %d", id, last)
		}
		last = id
	}
}

// lookOf is what the tabs of m show, the one shown marked.
func lookOf(m *application) string {
	var out []string
	for i, t := range m.current().Tabs {
		line := cmp.Or(t.Layout, "s")
		for _, c := range t.Charts[:layoutCells(t.Layout)] {
			line += " " + c.Symbol + "@" + c.Interval
			for _, ind := range c.Indicators {
				line += "+" + ind.Kind
			}
		}
		if i == m.set.Tab {
			line += fmt.Sprint(" *", m.active)
		}
		out = append(out, line)
	}
	return strings.Join(out, " | ")
}

// Every machine shows the same charts: a market, a bar size, indicators, a
// layout and tabs changed on either are the other's.
func TestSyncCharts(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a, b := syncMachine(t, dir), syncMachine(t, dir)
	ema := indicator{ID: 1, Kind: "ema"}
	rsi := indicator{ID: 2, Kind: "rsi"}
	step := func(from, to *application, want string, change func()) {
		t.Helper()
		change()
		from.save()
		to.pullSync()
		if x, y := lookOf(from), lookOf(to); x != want || y != want {
			t.Fatalf("changed to %q, the other %q, want %q", x, y, want)
		}
	}
	step(a, b, "s ETHUSDT@4h *0", func() { a.open("ETHUSDT", "4h") })
	step(b, a, "s ETHUSDT@4h+ema+rsi *0", func() { b.indicators = fixIndicators([]indicator{ema, rsi}) })
	step(a, b, "s ETHUSDT@4h+rsi *0", func() { a.indicators = fixIndicators([]indicator{rsi}) })
	step(b, a, "2h ETHUSDT@4h+rsi SOLUSDT@1h+rsi *1", func() {
		b.setLayout("2h")
		b.setActive(1)
		b.open("SOLUSDT", "1h")
	})
	step(a, b, "2h ETHUSDT@4h+rsi SOLUSDT@1h+rsi | s BTCUSDT@1h *0", func() {
		a.addTab(tabSettings{Charts: []chartSettings{{Symbol: "BTCUSDT", Interval: "1h"}}})
	})
	step(b, a, "s BTCUSDT@1h | 2h ETHUSDT@4h+rsi SOLUSDT@1h+rsi *1", func() {
		b.moveTab(1, 0)
		b.showTab(1)
	})
	step(a, b, "2h ETHUSDT@4h+rsi SOLUSDT@1h+rsi *1", func() { a.closeTab(0) })
	step(b, a, "s ETHUSDT@4h+rsi *0", func() { b.setLayout("") })
	if len(a.feeds) != 1 || len(b.feeds) != 1 {
		t.Errorf("%d and %d markets still followed for one chart", len(a.feeds), len(b.feeds))
	}
	held, _ := os.ReadFile(filepath.Join(dir, syncFile))
	for range 2 {
		a.pullSync()
		b.pullSync()
	}
	if now, _ := os.ReadFile(filepath.Join(dir, syncFile)); string(now) != string(held) {
		t.Error("alike, they go on writing")
	}
}

// With the order bar open no other machine changes the market under it, nor
// a chart in a replay or trading by itself; it catches up after.
func TestSyncChartsWait(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a, b := syncMachine(t, dir), syncMachine(t, dir)
	for name, busy := range map[string]func(on bool){
		"order bar": func(on bool) { b.realTrade.On = on },
		"replay":    func(on bool) { b.activeCell().replay.active = on },
		"auto": func(on bool) {
			b.autoTrade = autoTradeRuntime{Key: "run", Symbol: b.symbol, Interval: b.interval, On: on}
		},
	} {
		was := b.symbol
		to := "ETHUSDT"
		if was == to {
			to = "SOLUSDT"
		}
		busy(true)
		a.set.Watch = append(a.set.Watch, name)
		a.open(to, "1h")
		a.save()
		b.pullSync()
		if b.symbol != was || !b.syncer.waits || !slices.Contains(b.set.Watch, name) {
			t.Fatalf("%s: on %s, waits %v, watching %v", name, b.symbol, b.syncer.waits, b.set.Watch)
		}
		b.syncer.watching = true
		b.updateSyncWatch()
		if b.syncer.folder == nil || *b.syncer.folder.mod.Load() != "" {
			t.Fatalf("%s: it does not look again until it is over", name)
		}
		b.syncer.unwatch()
		b.syncer.watching = false
		b.save()
		a.pullSync()
		if a.symbol != to {
			t.Fatalf("%s: the one waiting put the other back on %s", name, a.symbol)
		}
		busy(false)
		b.pullSync()
		if b.symbol != to || b.syncer.waits {
			t.Fatalf("%s over: on %s, waits %v", name, b.symbol, b.syncer.waits)
		}
	}
}

// 以这台为准, asked twice, makes the others what this machine is; what they
// had is in a file 导入 takes.
func TestSyncFromHere(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a := syncMachine(t, "")
	a.set.Watch = []string{"OLD"}
	a.chooseSyncDir(dir)
	b := syncMachine(t, dir)
	b.set.SyncDir = "" // away for a while
	b.set.Watch = []string{"MINE"}
	b.open("ETHUSDT", "1h")
	a.set.Watch = []string{"OLD", "NEWER"}
	a.set.Drawings = map[string][]drawing{"OLD": {lineAt(a.newID(), 1)}}
	a.save()
	b.set.SyncDir = dir

	tb := syncPageOf(t, b)
	click(t, tb, "以这台为准")
	if b.syncer.override || !tb.HasText("全部换成这台") {
		t.Fatalf("not asked first: %v", tb.Texts())
	}
	shot(t, tb, "sync-from-here")
	click(t, tb, "全部换成这台")
	a.pullSync()
	for name, m := range map[string]*application{"a": a, "b": b} {
		if !slices.Equal(m.set.Watch, []string{"MINE"}) || len(m.set.Drawings["OLD"]) != 0 || m.symbol != "ETHUSDT" {
			t.Errorf("%s: watching %v, on %s", name, m.set.Watch, m.symbol)
		}
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(b.file), "OpenBar-synced-backup.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, s, err := parseBundle(data); err != nil || !slices.Equal(s.Watch, []string{"OLD", "NEWER"}) || len(s.Drawings["OLD"]) != 1 {
		t.Errorf("the backup: %v, watching %v", err, s.Watch)
	}
}

// Machines that synced before tabs did take the charts of the first updated.
func TestSyncChartsAfterUpdate(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a, b := syncMachine(t, dir), syncMachine(t, dir)
	b.pullSync()
	for _, m := range []*application{a, b} {
		st := m.lastSync()
		maps.DeleteFunc(st.Items, func(key string, _ syncItem) bool { return ofTabs(key) })
		maps.DeleteFunc(st.Held, func(key, _ string) bool { return ofTabs(key) })
	}
	file := filepath.Join(dir, syncFile)
	doc, _, _ := parseSync([]byte(readText(t, file)))
	maps.DeleteFunc(doc.Items, func(key string, _ syncItem) bool { return ofTabs(key) })
	data, _ := json.Marshal(doc)
	write(t, file, string(data))
	a.symbol, b.symbol = "ETHUSDT", "SOLUSDT"
	a.save()
	b.pullSync()
	a.pullSync()
	if x, y := lookOf(a), lookOf(b); x != "s ETHUSDT@1h *0" || x != y {
		t.Fatalf("after the update: %q and %q", x, y)
	}
}

func readText(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// A strategy picked to trade never becomes another under the same ID; the
// signals' webhook is switched on by machine.
func TestSyncLeavesThePickedStrategy(t *testing.T) {
	a := syncMachine(t, "")
	var strategies []string
	for i := range indKinds {
		if strategyKindUsable(&indKinds[i]) {
			strategies = append(strategies, indKinds[i].key)
		}
	}
	a.indicators = fixIndicators([]indicator{{ID: 1, Kind: strategies[0]}})
	a.set.AutoTrade.IndID = 1
	tab := a.current().Tabs[0]
	tab.Charts = []chartSettings{{Symbol: a.symbol, Interval: a.interval, Indicators: []indicator{{ID: 1, Kind: strategies[1]}}}}
	data, _ := json.Marshal(tabItem(tab))
	if wait := a.applyTabs(map[string]syncItem{tabPrefix + idName(tab.ID): {V: data, T: 1}}); !wait || a.indicators[0].Kind != strategies[0] {
		t.Fatalf("the strategy picked became %s", a.indicators[0].Kind)
	}

	a.set.AutoTrade.SignalHook, a.set.AutoTrade.SignalWebhook = true, "https://example.com/hook"
	items, _ := a.secretsNow()
	if auto := string(items["secret/set/auto"]); !strings.Contains(auto, "example.com") || strings.Contains(auto, `"SignalHook":true`) {
		t.Fatalf("sent %s", auto)
	}
	if err := a.applySecrets(map[string][]byte{"secret/set/auto": []byte(`{"AutoTrade":{"SignalWebhook":"https://example.com/new"}}`)}); err != nil || !a.set.AutoTrade.SignalHook || a.set.AutoTrade.SignalWebhook != "https://example.com/new" {
		t.Fatalf("took %+v, %v", a.set.AutoTrade, err)
	}
}

// A phone shows one chart of a computer's several.
func TestSyncedLayoutOnPhone(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	a := syncMachine(t, dir)
	a.setLayout("2h")
	a.setActive(1)
	a.open("ETHUSDT", "1h")
	a.save()
	b, tt := phoneApp(393, 759)
	b.indDir, b.file, b.spawn = t.TempDir(), filepath.Join(t.TempDir(), "settings.json"), spawnSync
	b.chooseSyncDir(dir)
	tt.Frame()
	if b.maxed != 1 || b.symbol != "ETHUSDT" || !tt.HasText("ETH") {
		t.Fatalf("chart %d alone, on %s: %v", b.maxed, b.symbol, tt.Texts())
	}
	shot(t, tt, "phone-synced")
}
