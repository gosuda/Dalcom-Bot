package tui_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"gosuda.org/dalbang/internal/in/tui"
)

func frameState(width, height int, noColor bool) *tui.State {
	st := tui.NewState(tui.StateConfig{Theme: tui.ThemeDay, NoColor: noColor})
	st.Width, st.Height = width, height
	st.SetBots([]tui.BotItem{{ID: "bot-1", Name: "달콤봇"}})
	if cur := st.CurrentBot(); cur != nil {
		cur.Entries = []tui.ChatEntry{
			{Role: "assistant", Text: "달콤한 집중 " + "cafe" + string(rune(0x0301)) + " 이야기입니다. 이것은 긴 문장입니다."},
			{Role: "user", Text: "before\x1b]52;c;AAAA\x07after 달콤"},
		}
	}
	st.Draft = []rune("달콤 " + "cafe" + string(rune(0x0301)) + " 할 일 정리")
	st.Notice = "알림 달콤 café"

	return st
}

func frameStatePlain(width, height int) *tui.State {
	return frameState(width, height, true)
}

func frameStateColored(width, height int) *tui.State {
	return frameState(width, height, false)
}

func renderPlain(width, height int) string {
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)

	return tui.Render(frameStatePlain(width, height), now)
}

func renderColored(width, height int) string {
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)

	return tui.Render(frameStateColored(width, height), now)
}

func stripANSI(s string) string {
	var b strings.Builder

	for i := 0; i < len(s); {
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '[' {
			j := i + 2
			for j < len(s) && !(s[j] >= '@' && s[j] <= '~') {
				j++
			}
			if j < len(s) {
				j++
			}
			i = j

			continue
		}
		b.WriteByte(s[i])
		i++
	}

	return b.String()
}

func oracleDisplayWidth(s string) int {
	width := 0

	for _, r := range s {
		switch {
		case r == rune(0x0301):
			continue
		case r >= '가' && r <= '힣':
			width += 2
		default:
			width++
		}
	}

	return width
}

func assertFrameFits(t *testing.T, frame string, width, height int) {
	t.Helper()

	if height <= 0 {
		if frame != "" {
			t.Errorf("frame for height %d = %q, want empty", height, frame)
		}

		return
	}

	wantWidth := max(0, width)
	rows := strings.Split(frame, "\r\n")
	if len(rows) != height {
		t.Fatalf("row count = %d, want %d:\n%s", len(rows), height, stripANSI(frame))
	}

	for i, row := range rows {
		stripped := stripANSI(row)
		if got := oracleDisplayWidth(stripped); got != wantWidth {
			t.Errorf("row %d display width = %d, want %d: %q", i, got, wantWidth, stripped)
		}
	}
}

func TestRender_EveryRowFitsWidthWithWideAndCombiningText(t *testing.T) {
	frame := renderPlain(40, 10)

	assertFrameFits(t, frame, 40, 10)

	if !strings.Contains(frame, "달콤봇") {
		t.Errorf("frame missing wide bot name:\n%s", frame)
	}
}

func TestRender_KeepsDoubleCellClustersIntact(t *testing.T) {
	now := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	for _, width := range []int{9, 16, 21, 40, 53, 91} {
		draw := func(cluster string) string {
			st := frameStatePlain(width, 18)
			value := strings.Repeat("a"+cluster, 38)
			st.SetBots([]tui.BotItem{{ID: "bot-2", Name: value}})
			st.CurrentBot().Entries = []tui.ChatEntry{{Role: "assistant", Text: value}}
			st.Draft = []rune(value)
			return tui.Render(st, now)
		}
		want := draw("가")
		assertFrameFits(t, want, width, 18)
		for _, cluster := range []string{"\u2764\ufe0f", "\U0001f44b\U0001f3fd", "\U0001f469\u200d\U0001f4bb"} {
			got := strings.ReplaceAll(draw(cluster), cluster, "가")
			if got != want {
				t.Errorf("width %d split or mismeasured %U: got %q, want %q", width, []rune(cluster), got, want)
			}
		}
	}
}

func TestRender_EveryRowFitsActualTinyDimensions(t *testing.T) {
	sizes := [][2]int{
		{40, 10},
		{52, 16},
		{27, 4},
		{20, 5},
		{12, 4},
		{10, 3},
		{4, 2},
		{3, 3},
		{1, 1},
		{0, 5},
		{5, 0},
		{0, 0},
		{-5, -3},
	}

	for _, size := range sizes {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			assertFrameFits(t, renderPlain(size[0], size[1]), size[0], size[1])
		})
	}
}

func TestRender_ColorPaintedAndBlankCellsCarryPaletteBackground(t *testing.T) {
	pal := tui.PaletteFor(tui.ThemeDay, false)
	frame := renderColored(40, 10)

	if !strings.Contains(frame, pal.Bg) {
		t.Fatalf("color frame missing palette background %q", pal.Bg)
	}

	if got, want := strings.Count(frame, "\x1b[0m"+pal.Bg), strings.Count(frame, "\x1b[0m"); got != want {
		t.Errorf("resets followed by palette background = %d, want %d (every reset)", got, want)
	}

	rows := strings.Split(frame, "\r\n")
	blankWithBackground := false

	for i, row := range rows {
		if !strings.Contains(row, pal.Bg) {
			t.Errorf("row %d missing palette background: %q", i, stripANSI(row))
		}

		if strings.TrimSpace(stripANSI(row)) == "" && strings.Contains(row, pal.Bg) {
			blankWithBackground = true
		}
	}

	if !blankWithBackground {
		t.Error("no blank row carried the palette background")
	}
}

func TestRender_NoColorOutputHasNoEscapesOrControls(t *testing.T) {
	frame := renderPlain(48, 12)

	assertFrameFits(t, frame, 48, 12)

	if strings.ContainsRune(frame, '\x1b') {
		t.Errorf("no-color frame contained an escape:\n%q", frame)
	}

	if strings.Contains(frame, "\x07") || strings.ContainsRune(frame, '\u009b') {
		t.Errorf("no-color frame kept untrusted controls:\n%q", frame)
	}

	if !strings.Contains(frame, "beforeafter") {
		t.Errorf("frame missing sanitized message text:\n%s", frame)
	}
}
