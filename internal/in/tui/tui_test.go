package tui_test

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"gosuda.org/dalbang/internal/in/tui"
	"gosuda.org/dalbang/internal/port"
)

func TestParseThemeAndPalettes(t *testing.T) {
	for _, raw := range []string{"night", "soft-night", "day", "soft-day", "high-contrast"} {
		got, ok := tui.ParseTheme(raw)
		if !ok || string(got) != raw {
			t.Fatalf("ParseTheme(%q) = %q, %v", raw, got, ok)
		}

		colored := tui.PaletteFor(got, false)
		if colored.NoColor || colored.Accent == "" {
			t.Errorf("PaletteFor(%s, false) missing ANSI codes", got)
		}

		plain := tui.PaletteFor(got, true)
		if !plain.NoColor || plain.Accent != "" {
			t.Errorf("PaletteFor(%s, true) should disable ANSI codes", got)
		}
	}

	if next := tui.NextTheme(tui.ThemeNight); next != tui.ThemeSoftNight {
		t.Errorf("NextTheme(night) = %s, want soft-night", next)
	}
}

func TestKeyDecoder_SplitUTF8(t *testing.T) {
	var dec tui.KeyDecoder
	korean := []byte("달콤")

	if got := dec.Feed(korean[:2]); len(got) != 0 || !dec.HasPending() {
		t.Fatalf("partial UTF-8 emitted early: %+v", got)
	}
	got := dec.Feed(korean[2:])
	if len(got) != 2 || got[0].Rune != '달' || got[1].Rune != '콤' {
		t.Fatalf("reassembled UTF-8 = %+v, want 달 콤", got)
	}
}

func TestKeyDecoder_SplitCSIAndEscapeFlush(t *testing.T) {
	var dec tui.KeyDecoder
	csi := []byte("\x1b[1;3A")

	if got := dec.Feed(csi[:3]); len(got) != 0 || !dec.HasPending() {
		t.Fatalf("partial CSI emitted early: %+v", got)
	}
	if got := dec.Feed(csi[3:]); len(got) != 1 || got[0].Kind != tui.KeyAltUp {
		t.Fatalf("reassembled CSI = %+v, want KeyAltUp", got)
	}

	_ = dec.Feed([]byte{0x1b})
	if flushed := dec.FlushEscape(); len(flushed) != 1 || flushed[0].Kind != tui.KeyEscape {
		t.Fatalf("FlushEscape = %+v, want KeyEscape", flushed)
	}
}

func TestSanitizeText_StripsANSIAndControls(t *testing.T) {
	malicious := "Hello \x1b[2J\u009b31m\x1b]52;c;ZWNobw==\x07world\t\x00\x9b!"
	got := tui.SanitizeText(malicious)
	if got != "Hello world  !" {
		t.Fatalf("SanitizeText(%q) = %q, want %q", malicious, got, "Hello world  !")
	}
}

func TestNewClient_RequiresHTTPSForRemoteOrigins(t *testing.T) {
	if _, err := tui.NewClient("http://dalbang.example.com", nil); err == nil {
		t.Fatal("expected http:// remote origin to be rejected")
	}
	for _, allowed := range []string{"http://127.0.0.1:8080", "http://localhost:8080", "http://[::1]:8080", "https://dalbang.example.com"} {
		if _, err := tui.NewClient(allowed, nil); err != nil {
			t.Errorf("NewClient(%q) unexpected error: %v", allowed, err)
		}
	}
}

func TestReadPassword_NonTerminalReader(t *testing.T) {
	pw, err := tui.ReadPassword(-1, bufio.NewReader(strings.NewReader("hunter2\r\n")))
	if err != nil || pw != "hunter2" {
		t.Fatalf("ReadPassword = %q, %v; want hunter2", pw, err)
	}
}

func TestState_MicroStepsFocusAndCalmApprovalRender(t *testing.T) {
	now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	st := tui.NewState(tui.StateConfig{Theme: tui.ThemeSoftNight, NoColor: true})
	st.Width, st.Height = 120, 28
	st.SetBots([]tui.BotItem{{ID: "bot-1", Name: "Scout\x1b[31m", Model: port.ModelRef{Provider: "xai", ID: "grok-5"}, Status: port.BotActive}})

	applySampleFocusEvents(st, now)
	st.StartFocus(now, "25 Deep inbox pass")
	frame := tui.Render(st, now)

	assertFrameContainsAll(t, frame, []string{
		"Scout [Needs decision]",
		"Body-doubling: Deep inbox pass",
		"Open until 14:05 (~5m window · no countdown rush)",
		"Current (1 of 2):",
		"Step 1 (~3m): Archive obvious newsletters",
		"0 done · 1 held for later",
	})

	if strings.Contains(frame, "\x1b[") {
		t.Error("NO_COLOR frame contained ANSI escape codes")
	}

	if !st.CompleteCurrentStep() {
		t.Fatal("CompleteCurrentStep returned false")
	}

	idx, active, doneCount := st.ActiveStep()
	if idx != 1 || doneCount != 1 || !strings.Contains(active.Text, "Step 2") {
		t.Errorf("after CompleteCurrentStep: idx=%d done=%d active=%q", idx, doneCount, active.Text)
	}
}

func applySampleFocusEvents(st *tui.State, now time.Time) {
	msgPayload, _ := json.Marshal(port.MessagePosted{
		Task: "task-1",
		From: port.MessageAssistant,
		Text: "Focus plan: Inbox reset\n- [ ] Step 1 (~3m): Archive obvious newsletters\n- [ ] Step 2 (~5m): Reply to Ada",
	})
	st.ApplyEvent("bot-1", tui.EventEnvelope{Type: "event", Seq: 1, Kind: port.KindMessagePosted, Time: now, Payload: msgPayload})

	cardPayload, _ := json.Marshal(port.ApprovalCard{
		ID:        "ap-1",
		Task:      "task-1",
		Tool:      "browser",
		Action:    "Open inbox",
		Target:    "mail.example.com",
		ExpiresAt: now.Add(5 * time.Minute),
	})
	st.ApplyEvent("bot-1", tui.EventEnvelope{Type: "event", Seq: 2, Kind: port.KindApprovalRequested, Time: now, Payload: cardPayload})
}

func assertFrameContainsAll(t *testing.T, frame string, wants []string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(frame, want) {
			t.Errorf("rendered frame missing %q:\n%s", want, frame)
		}
	}
}

type fakeTUIServer struct {
	mu sync.Mutex
	// +checklocks:mu
	posted []string
	// +checklocks:mu
	decisions []port.Verdict
	failPost  atomic.Bool
	refreshed atomic.Int32
}

func newFakeTUIServer() (*httptest.Server, *fakeTUIServer) {
	fs := &fakeTUIServer{}
	mux := http.NewServeMux()
	fs.registerAuthRoutes(mux)
	fs.registerBotRoutes(mux)

	return httptest.NewServer(mux), fs
}

func (fs *fakeTUIServer) registerAuthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Dalbang-Api") != "1" {
			http.Error(w, "bad api header", http.StatusBadRequest)

			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok-expired", "refresh_token": "ref-1"})
	})
	mux.HandleFunc("POST /v1/sessions/refresh", func(w http.ResponseWriter, _ *http.Request) {
		fs.refreshed.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok-fresh", "refresh_token": "ref-2"})
	})
	mux.HandleFunc("GET /v1/me", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok-fresh" {
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "expired", "message": "token expired"})

			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "acc-1", "email": "ada@example.com", "name": "Ada", "role": "admin"})
	})
}

func (fs *fakeTUIServer) registerBotRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/bots", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bots": []map[string]any{
				{"id": "bot-1", "name": "Scout", "model": map[string]string{"provider": "xai", "id": "grok-5"}, "instructions": "", "status": "active"},
			},
		})
	})
	mux.HandleFunc("POST /v1/bots/bot-1/messages", fs.handlePostMessage)
	mux.HandleFunc("POST /v1/approvals/ap-9/decision", fs.handleDecision)
	mux.HandleFunc("GET /v1/bots/bot-1/events", fs.handleEventsSocket)
}

func (fs *fakeTUIServer) handlePostMessage(w http.ResponseWriter, r *http.Request) {
	if fs.failPost.Load() {
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "unavailable", "message": "temporary outage"})

		return
	}

	var body struct {
		Text string `json:"text"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	fs.mu.Lock()
	fs.posted = append(fs.posted, body.Text)
	fs.mu.Unlock()
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]string{"task_id": "task-9"})
}

func (fs *fakeTUIServer) handleDecision(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Verdict port.Verdict `json:"verdict"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	fs.mu.Lock()
	fs.decisions = append(fs.decisions, body.Verdict)
	fs.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (fs *fakeTUIServer) handleEventsSocket(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()

	_, raw, err := conn.Read(r.Context())
	if err != nil || !strings.Contains(string(raw), "tok-fresh") {
		return
	}

	// Send a >32 KiB UTF-8 frame to verify the 2 MiB WebSocket read limit.
	largeText := strings.Repeat("가", 16000)
	msgBytes, _ := json.Marshal(port.MessagePosted{Task: "task-9", From: port.MessageAssistant, Text: largeText})
	frame, _ := json.Marshal(tui.EventEnvelope{Type: "event", Seq: 1, Kind: port.KindMessagePosted, Payload: msgBytes})
	_ = conn.Write(r.Context(), websocket.MessageText, frame)
	<-r.Context().Done()
}

func TestAppAndClient_EndToEndRefreshLargeFrameAndDraftSafety(t *testing.T) {
	srv, fs := newFakeTUIServer()
	defer srv.Close()

	client, err := tui.NewClient(srv.URL, srv.Client())
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := client.SignIn(t.Context(), "ada@example.com", "correct-horse-battery-staple"); err != nil {
		t.Fatalf("SignIn: %v", err)
	}

	app := tui.NewApp(tui.Options{Client: client, Theme: tui.ThemeNight, NoColor: true})
	if err := app.Bootstrap(t.Context()); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if fs.refreshed.Load() != 1 || app.State().AccountEmail != "ada@example.com" {
		t.Fatalf("expected automatic token refresh on /v1/me, refreshed=%d email=%q", fs.refreshed.Load(), app.State().AccountEmail)
	}

	exerciseDraftAndApproval(t, app, fs)
}

func exerciseDraftAndApproval(t *testing.T, app *tui.App, fs *fakeTUIServer) {
	t.Helper()

	typeLine(t, app, "/park Buy oat milk")
	if len(app.State().ParkedThoughts) != 1 || app.State().ParkedThoughts[0] != "Buy oat milk" {
		t.Fatalf("ParkedThoughts = %+v, want [Buy oat milk]", app.State().ParkedThoughts)
	}

	fs.failPost.Store(true)
	typeLine(t, app, "Help me plan my afternoon")
	if string(app.State().Draft) != "Help me plan my afternoon" {
		t.Fatalf("failed PostMessage cleared draft: got %q", string(app.State().Draft))
	}

	fs.failPost.Store(false)
	app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyEnter})
	if len(app.State().Draft) != 0 {
		t.Fatalf("successful PostMessage did not clear draft: %q", string(app.State().Draft))
	}

	cardBytes, _ := json.Marshal(port.ApprovalCard{ID: "ap-9", Task: "task-9", Tool: "fetch", Action: "Fetch page", Target: "example.com"})
	app.State().ApplyEvent("bot-1", tui.EventEnvelope{Type: "event", Seq: 2, Kind: port.KindApprovalRequested, Payload: cardBytes})
	app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyAltAllow})

	fs.mu.Lock()
	defer fs.mu.Unlock()
	if len(fs.posted) != 1 || fs.posted[0] != "Help me plan my afternoon" {
		t.Errorf("posted = %+v, want [Help me plan my afternoon]", fs.posted)
	}
	if len(fs.decisions) != 1 || fs.decisions[0] != port.VerdictAllowOnce {
		t.Errorf("decisions = %+v, want [allow_once]", fs.decisions)
	}
}

func typeLine(t *testing.T, app *tui.App, text string) {
	t.Helper()

	for _, r := range text {
		app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyRune, Rune: r})
	}
	app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyEnter})
}
