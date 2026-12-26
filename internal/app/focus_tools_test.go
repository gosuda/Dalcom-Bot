package app_test

import (
	"crypto/rand"
	"strings"
	"testing"
	"testing/synctest"

	"gosuda.org/dalbang/internal/fake/model"
	"gosuda.org/dalbang/internal/port"
)

func TestFocusTools_planMicroStepsAndParkThought(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newBots(t, nil, 0)
		secret := rand.Text()
		b.addItem(secureValue("API key", "https://example.com", secret))

		plan, park := scriptedFocusCalls(secret)
		b.model.Script(model.Calls(plan, park), model.Text("Let's start with Step 1."))
		b.post("Help me start the report without getting overwhelmed")
		synctest.Wait()

		assertFocusPlanOutput(t, b.transcript(), plan.ID, secret)

		entries, err := b.app.ListMemory(t.Context(), b.p, b.bot.ID)
		if err != nil {
			t.Fatalf("ListMemory: %v", err)
		}
		assertParkedThoughtMemory(t, entries, secret)
	})
}

func scriptedFocusCalls(secret string) (port.ToolCall, port.ToolCall) {
	plan := model.Call("call-plan", "plan_micro_steps", map[string]any{
		"goal": "Ship the report using " + secret,
		"steps": []map[string]any{
			{"action": "Open the draft file", "minutes": 3, "low_energy_fallback": "Just open the folder"},
			{"action": "Write two bullet points", "minutes": 5},
		},
	})
	park := model.Call("call-park", "park_thought", map[string]any{
		"thought": "Check water bill and key " + secret,
		"context": "Report block",
	})

	return plan, park
}

func assertFocusPlanOutput(t *testing.T, transcript []port.Message, callID port.ToolCallID, secret string) {
	t.Helper()

	res, ok := lastResult(transcript, callID)
	if !ok || res.Failed {
		t.Fatalf("plan_micro_steps result %+v, want success", res)
	}

	got := resultText(res)
	for _, want := range []string{
		"Focus plan: Ship the report using [secret]",
		"- [ ] Step 1 (~3m): Open the draft file (Low-energy option: Just open the folder)",
		"- [ ] Step 2 (~5m): Write two bullet points",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan_micro_steps output %q lacks %q", got, want)
		}
	}

	if strings.Contains(got, secret) {
		t.Error("plan_micro_steps left an unmasked secret in output")
	}
}

func assertParkedThoughtMemory(t *testing.T, entries []port.MemoryEntry, secret string) {
	t.Helper()

	wantText := "[Parked thought · Report block] Check water bill and key [secret]"
	if len(entries) != 1 || entries[0].Kind != port.MemoryWorkLog || !strings.Contains(entries[0].Text, wantText) {
		t.Errorf("park_thought stored %+v, want one masked work_log entry", entries)
	}

	if len(entries) > 0 && strings.Contains(entries[0].Text, secret) {
		t.Error("park_thought left an unmasked secret in memory")
	}
}
