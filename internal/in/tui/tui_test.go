package tui_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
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

func TestParseKeys_UTF8AndShortcuts(t *testing.T) {
	input := append([]byte("달콤"), 0x02, 0x14, 0x1b, 'a', 0x1b, '[', '5', '~', '\r')
	got := tui.ParseKeys(input)

	want := []tui.KeyKind{
		tui.KeyRune, tui.KeyRune, tui.KeyCtrlB, tui.KeyCtrlT, tui.KeyAltAllow, tui.KeyPageUp, tui.KeyEnter,
	}
	if len(got) != len(want) {
		t.Fatalf("ParseKeys len = %d (%+v), want %d", len(got), got, len(want))
	}

	for i, k := range want {
		if got[i].Kind != k {
			t.Errorf("key[%d] = %v, want %v", i, got[i].Kind, k)
		}
	}

	if got[0].Rune != '달' || got[1].Rune != '콤' {
		t.Errorf("UTF-8 runes = %q %q, want 달 콤", got[0].Rune, got[1].Rune)
	}
}

func TestState_MicroStepsFocusAndCalmApprovalRender(t *testing.T) {
	now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.UTC)
	st := tui.NewState(tui.ThemeSoftNight, true, false)
	st.Width, st.Height = 120, 28
	st.SetBots([]tui.BotItem{{ID: "bot-1", Name: "Scout", Model: port.ModelRef{Provider: "xai", ID: "grok-5"}, Status: port.BotActive}})

	msgPayload, _ := json.Marshal(port.MessagePosted{
		Task: "task-1",
		From: port.MessageAssistant,
		Text: "Focus plan: Inbox reset\n- [ ] Step 1 (~3m): Archive obvious newsletters\n- [ ] Step 2 (~5m): Reply to Ada",
	})
	st.ApplyEvent("bot-1", tui.EventEnvelope{Type: "event", Seq: 1, Kind: port.KindMessagePosted, Time: now, Payload: msgPayload})

	if len(st.Steps) != 2 {
		t.Fatalf("auto-extracted %d micro-steps, want 2", len(st.Steps))
	}

	cardPayload, _ := json.Marshal(port.ApprovalCard{
		ID:        "ap-1",
		Task:      "task-1",
		Tool:      "browser",
		Action:    "Open inbox",
		Target:    "mail.example.com",
		ExpiresAt: now.Add(5 * time.Minute),
	})
	st.ApplyEvent("bot-1", tui.EventEnvelope{Type: "event", Seq: 2, Kind: port.KindApprovalRequested, Time: now, Payload: cardPayload})

	st.StartFocus(now, "25 Deep inbox pass")
	frame := tui.Render(st, now)

	for _, want := range []string{
		"Scout [Needs decision]",
		"Body-doubling: Deep inbox pass",
		"Open until 14:05 (~5m window · no countdown rush)",
		"Current (1 of 2):",
		"Step 1 (~3m): Archive obvious newsletters",
		"0 done · 1 held for later",
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("rendered frame missing %q:\n%s", want, frame)
		}
	}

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

func TestAppAndClient_EndToEndOverHTTPAndWebSocket(t *testing.T) {
	var (
		mu        sync.Mutex
		posted    []string
		decisions []port.Verdict
	)

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Dalbang-Api") != "1" {
			http.Error(w, "bad api header", http.StatusBadRequest)

			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "tok-123", "refresh_token": "ref-123"})
	})
	mux.HandleFunc("GET /v1/me", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "acc-1", "email": "ada@example.com", "name": "Ada", "role": "admin"})
	})
	mux.HandleFunc("GET /v1/bots", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"bots": []map[string]any{
				{"id": "bot-1", "name": "Scout", "model": map[string]string{"provider": "xai", "id": "grok-5"}, "instructions": "", "status": "active"},
			},
		})
	})
	mux.HandleFunc("POST /v1/bots/bot-1/messages", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		posted = append(posted, body.Text)
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]string{"task_id": "task-9"})
	})
	mux.HandleFunc("POST /v1/approvals/ap-9/decision", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Verdict port.Verdict `json:"verdict"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		decisions = append(decisions, body.Verdict)
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /v1/bots/bot-1/events", func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()

		_, raw, err := conn.Read(r.Context())
		if err != nil || !strings.Contains(string(raw), "tok-123") {
			return
		}

		cardBytes, _ := json.Marshal(port.ApprovalCard{ID: "ap-9", Task: "task-9", Tool: "fetch", Action: "Fetch page", Target: "example.com"})
		frame, _ := json.Marshal(tui.EventEnvelope{Type: "event", Seq: 1, Kind: port.KindApprovalRequested, Payload: cardBytes})
		_ = conn.Write(r.Context(), websocket.MessageText, frame)
		<-r.Context().Done()
	})

	srv := httptest.NewServer(mux)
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

	for _, r := range "/park Buy oat milk" {
		app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyRune, Rune: r})
	}
	app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyEnter})
	if len(app.State().ParkedThoughts) != 1 || app.State().ParkedThoughts[0] != "Buy oat milk" {
		t.Fatalf("ParkedThoughts = %+v, want [Buy oat milk]", app.State().ParkedThoughts)
	}

	for _, r := range "Help me plan my afternoon" {
		app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyRune, Rune: r})
	}
	app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyEnter})

	cardBytes, _ := json.Marshal(port.ApprovalCard{ID: "ap-9", Task: "task-9", Tool: "fetch", Action: "Fetch page", Target: "example.com"})
	app.State().ApplyEvent("bot-1", tui.EventEnvelope{Type: "event", Seq: 1, Kind: port.KindApprovalRequested, Payload: cardBytes})
	app.HandleKey(t.Context(), tui.KeyEvent{Kind: tui.KeyAltAllow})

	mu.Lock()
	gotPosted := append([]string(nil), posted...)
	gotDecisions := append([]port.Verdict(nil), decisions...)
	mu.Unlock()

	if len(gotPosted) != 1 || gotPosted[0] != "Help me plan my afternoon" {
		t.Errorf("posted = %+v, want [Help me plan my afternoon]", gotPosted)
	}
	if len(gotDecisions) != 1 || gotDecisions[0] != port.VerdictAllowOnce {
		t.Errorf("decisions = %+v, want [allow_once]", gotDecisions)
	}
}
