package main

import (
	"encoding/json"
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
// from both, a deletion too; the charts each has open stay.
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
	if a.cells[0].symbol != "BTCUSDT" || b.cells[0].symbol != "SOLUSDT" {
		t.Errorf("the charts moved to %s and %s", a.cells[0].symbol, b.cells[0].symbol)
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

// Joining a folder keeps both sides' drawings, alerts and notes though each
// machine counted its own from 1, an alert staying with its line; the watchlist
// a new install starts with adds nothing.
func TestSyncJoinKeepsBothSides(t *testing.T) {
	noSyncDelay(t)
	dir := t.TempDir()
	own := func(price float64) *application {
		a := syncMachine(t, "")
		a.set.Drawings = map[string][]drawing{"BTCUSDT": {lineAt(1, price)}}
		a.set.Alerts = []priceAlert{{ID: 1, Symbol: "BTCUSDT", Price: price, Cond: "cross", Drawing: 1, Active: true}}
		a.set.Notes = map[string][]chartNote{"BTCUSDT": {{ID: 1, Text: "note", Price: price, CreatedAt: 1}}}
		return a
	}
	a, b := own(10), own(20)
	a.set.Watch = []string{"US:NVDA"}
	b.set.Watch = defaultSettings().Watch
	a.chooseSyncDir(dir)
	b.chooseSyncDir(dir)
	a.pullSync()
	for name, m := range map[string]*application{"a": a, "b": b} {
		if got := linePrices(m, "BTCUSDT"); !slices.Equal(got, []float64{10, 20}) {
			t.Errorf("%s has the lines at %v", name, got)
		}
		if len(m.set.Alerts) != 2 || len(m.set.Notes["BTCUSDT"]) != 2 || !slices.Equal(m.set.Watch, []string{"US:NVDA"}) {
			t.Errorf("%s: %d alerts, %d notes, watching %v", name, len(m.set.Alerts), len(m.set.Notes["BTCUSDT"]), m.set.Watch)
		}
		for _, al := range m.set.Alerts {
			i := slices.IndexFunc(m.set.Drawings["BTCUSDT"], func(d drawing) bool { return d.ID == al.Drawing })
			if i < 0 || m.set.Drawings["BTCUSDT"][i].Pts[0].P != al.Price {
				t.Errorf("%s: the alert at %v lost its line", name, al.Price)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(b.file), "OpenBar-backup.json")); err != nil {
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
