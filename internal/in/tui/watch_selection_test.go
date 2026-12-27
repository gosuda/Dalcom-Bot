package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"

	"gosuda.org/dalbang/internal/port"
)

type watchRecord struct {
	botID port.BotID
	after int64
}

type watchFixture struct {
	srv         *httptest.Server
	records     chan watchRecord
	disconnects chan port.BotID
}

func newWatchFixture(t *testing.T) *watchFixture {
	t.Helper()

	fx := &watchFixture{
		records:     make(chan watchRecord, 256),
		disconnects: make(chan port.BotID, 256),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/bots/{id}/events", fx.handleEvents)
	fx.srv = httptest.NewServer(mux)
	t.Cleanup(fx.srv.Close)

	return fx
}

func (fx *watchFixture) handleEvents(w http.ResponseWriter, r *http.Request) {
	botID := port.BotID(r.PathValue("id"))
	after := int64(0)
	if r.URL.Query().Has("after") {
		parsed, err := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		if err != nil {
			after = -1
		} else {
			after = parsed
		}
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()

	_, raw, err := conn.Read(context.Background())
	if err != nil {
		return
	}
	var auth struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(raw, &auth); err != nil || auth.Type != "auth" {
		return
	}

	fx.records <- watchRecord{botID: botID, after: after}
	defer func() {
		select {
		case fx.disconnects <- botID:
		default:
		}
	}()

	for {
		if _, _, err := conn.Read(context.Background()); err != nil {
			return
		}
	}
}

func watchTestBots(count int) []BotItem {
	bots := make([]BotItem, count)
	for i := range bots {
		bots[i] = BotItem{
			ID:     port.BotID(fmt.Sprintf("bot-%d", i+1)),
			Name:   fmt.Sprintf("Bot %d", i+1),
			Model:  port.ModelRef{Provider: "xai", ID: "grok-5"},
			Status: port.BotActive,
		}
	}

	return bots
}

func newWatchApp(t *testing.T, fx *watchFixture, botCount int) (*App, context.Context) {
	t.Helper()

	client, err := NewClient(fx.srv.URL, fx.srv.Client())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	app := NewApp(Options{Client: client, Theme: ThemeNight, NoColor: true})
	t.Cleanup(app.stopWatches)
	app.state.SetBots(watchTestBots(botCount))

	return app, ctx
}

func watchedBotIDs(t *testing.T, app *App) map[port.BotID]bool {
	t.Helper()

	app.watchMu.Lock()
	defer app.watchMu.Unlock()

	watched := make(map[port.BotID]bool, len(app.watched))
	for id := range app.watched {
		watched[id] = true
	}

	return watched
}

func assertWatchPool(t *testing.T, app *App, wantSelected port.BotID, wantAbsent port.BotID) {
	t.Helper()

	watched := watchedBotIDs(t, app)
	if !watched[wantSelected] {
		t.Fatalf("selected bot %s is not watched; watched=%v", wantSelected, watched)
	}
	if len(watched) > maxWatchedBots {
		t.Fatalf("watched %d bots, want at most %d", len(watched), maxWatchedBots)
	}
	if watched[wantAbsent] {
		t.Fatalf("evicted bot %s is still watched; watched=%v", wantAbsent, watched)
	}
}

func waitForWatchRecord(t *testing.T, fx *watchFixture, want watchRecord) {
	t.Helper()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()

	for range 512 {
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for watch started for %+v", want)
		case got := <-fx.records:
			if got == want {
				return
			}
		}
	}

	t.Fatalf("no watch started for %+v", want)
}

func waitForDisconnect(t *testing.T, fx *watchFixture, botID port.BotID) {
	t.Helper()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()

	for range 512 {
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for disconnect of bot %s", botID)
		case got := <-fx.disconnects:
			if got == botID {
				return
			}
		}
	}

	t.Fatalf("no disconnect for bot %s", botID)
}

func typeWatchLine(t *testing.T, app *App, ctx context.Context, text string) {
	t.Helper()

	for _, r := range text {
		app.HandleKey(ctx, KeyEvent{Kind: KeyRune, Rune: r})
	}
	if app.HandleKey(ctx, KeyEvent{Kind: KeyEnter}) {
		t.Fatalf("submitting %q asked to quit", text)
	}
}

func TestSyncWatches_SelectedBotBeyondCapAcquiredFirst(t *testing.T) {
	fx := newWatchFixture(t)
	app, ctx := newWatchApp(t, fx, maxWatchedBots+1)

	app.state.SelectBot(maxWatchedBots)
	app.syncWatches(ctx)

	assertWatchPool(t, app, "bot-33", "bot-32")
	waitForWatchRecord(t, fx, watchRecord{botID: "bot-33", after: 0})

	if watched := watchedBotIDs(t, app); !watched["bot-1"] {
		t.Fatalf("background bot-1 should keep a watch slot; watched=%v", watched)
	}
}

func TestKeyboardSelectionPastCap_EvictsUnselectedAndResumesFromLastSeq(t *testing.T) {
	fx := newWatchFixture(t)
	app, ctx := newWatchApp(t, fx, maxWatchedBots+1)
	app.syncWatches(ctx)

	assertWatchPool(t, app, "bot-1", "bot-33")
	waitForWatchRecord(t, fx, watchRecord{botID: "bot-32", after: 0})

	payload, _ := json.Marshal(port.MessagePosted{Task: "task-1", From: port.MessageAssistant, Text: "applied"})
	app.state.ApplyEvent("bot-32", EventEnvelope{Type: "event", Seq: 11, Kind: port.KindMessagePosted, Payload: payload})

	for range maxWatchedBots {
		if app.HandleKey(ctx, KeyEvent{Kind: KeyAltDown}) {
			t.Fatal("AltDown asked to quit")
		}
	}

	if app.state.Selected != maxWatchedBots {
		t.Fatalf("Selected = %d, want %d", app.state.Selected, maxWatchedBots)
	}
	assertWatchPool(t, app, "bot-33", "bot-32")
	waitForDisconnect(t, fx, "bot-32")
	waitForWatchRecord(t, fx, watchRecord{botID: "bot-33", after: 0})

	if app.HandleKey(ctx, KeyEvent{Kind: KeyAltUp}) {
		t.Fatal("AltUp asked to quit")
	}

	assertWatchPool(t, app, "bot-32", "bot-33")
	waitForDisconnect(t, fx, "bot-33")
	waitForWatchRecord(t, fx, watchRecord{botID: "bot-32", after: 11})
}

func TestSlashBotSelectionPastCap_AcquiresSelectedWatch(t *testing.T) {
	fx := newWatchFixture(t)
	app, ctx := newWatchApp(t, fx, maxWatchedBots+1)
	app.syncWatches(ctx)
	waitForWatchRecord(t, fx, watchRecord{botID: "bot-32", after: 0})

	typeWatchLine(t, app, ctx, "/bot 33")

	if app.state.Selected != maxWatchedBots {
		t.Fatalf("Selected = %d, want %d", app.state.Selected, maxWatchedBots)
	}
	assertWatchPool(t, app, "bot-33", "bot-32")
	waitForDisconnect(t, fx, "bot-32")
	waitForWatchRecord(t, fx, watchRecord{botID: "bot-33", after: 0})

	typeWatchLine(t, app, ctx, "/bot Bot 32")

	if app.state.Selected != maxWatchedBots-1 {
		t.Fatalf("Selected = %d, want %d", app.state.Selected, maxWatchedBots-1)
	}
	assertWatchPool(t, app, "bot-32", "bot-33")
	waitForDisconnect(t, fx, "bot-33")
	waitForWatchRecord(t, fx, watchRecord{botID: "bot-32", after: 0})
}
