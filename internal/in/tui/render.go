package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Render draws the full TUI frame for width x height at timestamp now, with
// zero 1-second ticking timers.
func Render(s *State, now time.Time) string {
	width := max(52, s.Width)
	height := max(16, s.Height)
	pal := s.Palette()

	var rows []string
	rows = append(rows, renderTopBar(s, pal, width, now))

	if banner := renderApprovalBanner(s, pal, width, now); len(banner) > 0 {
		rows = append(rows, banner...)
	}

	footerRows := renderFooter(s, pal, width)
	bodyHeight := max(4, height-len(rows)-len(footerRows))
	rows = append(rows, renderMainColumns(s, pal, width, bodyHeight, now)...)
	rows = append(rows, footerRows...)

	if len(rows) > height {
		rows = rows[:height]
	}
	for len(rows) < height {
		rows = append(rows, padLine(pal, "", width))
	}

	return strings.Join(rows, "\r\n")
}

func renderTopBar(s *State, pal Palette, width int, now time.Time) string {
	botName := "No bot selected"
	status := "Idle"
	if cur := s.CurrentBot(); cur != nil {
		botName = cur.Bot.Name
		status = cur.StatusWord()
	}

	modeTag := string(s.Theme)
	if s.QuietMode {
		modeTag += " · quiet"
	}

	focusTag := ""
	if s.Focus != nil {
		if now.Before(s.Focus.EndsAt) {
			minsLeft := max(1, int(s.Focus.EndsAt.Sub(now).Round(time.Minute)/time.Minute))
			focusTag = fmt.Sprintf("  |  Body-doubling: %s (~%dm left, until %s)", s.Focus.Label, minsLeft, s.Focus.EndsAt.Format("15:04"))
		} else {
			focusTag = fmt.Sprintf("  |  Body-doubling complete (%s) — stretch or /focus off", s.Focus.Label)
		}
	}

	left := fmt.Sprintf(" dalbang  ·  %s [%s]%s", botName, status, focusTag)
	right := fmt.Sprintf("[%s] ", modeTag)

	space := max(1, width-runeLen(left)-runeLen(right))
	raw := clipWidth(left, max(10, width-runeLen(right)-1))
	space = max(1, width-runeLen(raw)-runeLen(right))
	line := raw + strings.Repeat(" ", space) + right

	if pal.NoColor {
		return clipOrPad(line, width)
	}

	return pal.Surface + pal.bold(pal.Accent, clipOrPad(line, width))
}

func renderApprovalBanner(s *State, pal Palette, width int, now time.Time) []string {
	cur := s.CurrentBot()
	if cur == nil || len(cur.Approvals) == 0 {
		return nil
	}

	card := cur.Approvals[0].Card
	window := "Take your time · stays open until decided"
	if !card.ExpiresAt.IsZero() {
		if now.Before(card.ExpiresAt) {
			mins := max(1, int(card.ExpiresAt.Sub(now).Round(time.Minute)/time.Minute))
			window = fmt.Sprintf("Open until %s (~%dm window · no countdown rush)", card.ExpiresAt.Format("15:04"), mins)
		} else {
			window = "Window elapsed · server will close if not decided"
		}
	}

	line1 := fmt.Sprintf(" Consent requested (%d open) · %s: %s -> %s", len(cur.Approvals), card.Tool, card.Action, card.Target)
	details := []string{window}
	if card.VaultItem != "" {
		details = append(details, "Vault: "+string(card.VaultItem))
	}
	if card.Review != nil {
		details = append(details, fmt.Sprintf("Auto Review: %s", card.Review.Verdict))
	}
	if card.Taint != "" {
		details = append(details, "Outside content read")
	}
	details = append(details, "Keys: Alt+A allow once · Alt+D deny (or /allow, /deny)")
	line2 := "   " + strings.Join(details, "  |  ")

	return []string{
		pal.paint(pal.Caution, clipOrPad(line1, width)),
		pal.paint(pal.Muted, clipOrPad(line2, width)),
	}
}

func renderMainColumns(s *State, pal Palette, width, height int, now time.Time) []string {
	showRail := !s.QuietMode && width >= 88
	showDock := s.ShowFocusDock && width >= 108

	railW := 0
	if showRail {
		railW = 24
	}
	dockW := 0
	if showDock {
		dockW = 32
	}

	chatW := width
	if railW > 0 {
		chatW -= railW + 1
	}
	if dockW > 0 {
		chatW -= dockW + 1
	}

	var railLines, dockLines []string
	if railW > 0 {
		railLines = renderBotRail(s, pal, railW, height)
	}
	if dockW > 0 {
		dockLines = renderFocusDock(s, pal, dockW, height, now)
	}
	chatLines := renderChatPane(s, pal, chatW, height)

	sep := pal.paint(pal.Border, "│")
	out := make([]string, 0, height)
	for row := range height {
		var line strings.Builder
		if railW > 0 {
			line.WriteString(railLines[row])
			line.WriteString(sep)
		}
		line.WriteString(chatLines[row])
		if dockW > 0 {
			line.WriteString(sep)
			line.WriteString(dockLines[row])
		}
		out = append(out, line.String())
	}

	return out
}

func renderBotRail(s *State, pal Palette, width, height int) []string {
	lines := make([]string, 0, height)
	lines = append(lines, pal.bold(pal.Text, clipOrPad(" Bots (Alt+Up/Down)", width)))

	if len(s.Bots) == 0 {
		lines = append(lines, pal.paint(pal.Muted, clipOrPad(" No bots yet (/new)", width)))
	}

	for i, b := range s.Bots {
		if len(lines) >= height-1 {
			break
		}
		prefix := "  "
		if i == s.Selected {
			prefix = "> "
		}
		badge := ""
		if len(b.Approvals) > 0 {
			badge = " [Ask]"
		} else if b.Unread > 0 {
			badge = fmt.Sprintf(" [%d]", b.Unread)
		}
		label := clipOrPad(prefix+b.Bot.Name+badge, width)
		if i == s.Selected {
			lines = append(lines, pal.bold(pal.Accent, label))
		} else {
			lines = append(lines, pal.paint(pal.Text, label))
		}
	}

	for len(lines) < height-1 {
		lines = append(lines, strings.Repeat(" ", width))
	}

	hint := " Ctrl+B quiet rail"
	lines = append(lines, pal.paint(pal.Muted, clipOrPad(hint, width)))

	return lines[:height]
}

func renderChatPane(s *State, pal Palette, width, height int) []string {
	cur := s.CurrentBot()
	var wrapped []string

	if !s.ShowFocusDock || s.Width < 108 {
		if idx, step, doneCount := s.ActiveStep(); idx >= 0 {
			bar := fmt.Sprintf(" Next micro-step (%d/%d, %d done): %s  [/done]", idx+1, len(s.Steps), doneCount, step.Text)
			wrapped = append(wrapped, pal.paint(pal.CalmOk, clipOrPad(bar, width)))
		}
	}

	if cur == nil {
		wrapped = append(wrapped,
			strings.Repeat(" ", width),
			pal.paint(pal.Muted, clipOrPad("  No bot open yet. Use /new <name> to create one, or /help for commands.", width)),
		)
	} else if len(cur.Entries) == 0 {
		wrapped = append(wrapped,
			strings.Repeat(" ", width),
			pal.paint(pal.Muted, clipOrPad("  Quiet workspace ready. Ask "+cur.Bot.Name+" to break down a task, or type /step.", width)),
		)
	} else {
		for _, entry := range cur.Entries {
			wrapped = append(wrapped, formatChatEntry(entry, pal, width)...)
		}
	}

	visible := height
	start := 0
	if len(wrapped) > visible {
		maxScroll := len(wrapped) - visible
		scroll := min(max(0, s.ScrollFromEnd), maxScroll)
		start = maxScroll - scroll
	}

	slice := wrapped[start:min(len(wrapped), start+visible)]
	out := make([]string, 0, height)
	out = append(out, slice...)
	for len(out) < height {
		out = append(out, strings.Repeat(" ", width))
	}

	return out
}

func formatChatEntry(entry ChatEntry, pal Palette, width int) []string {
	tag, color := "Bot", pal.CalmOk
	switch entry.Role {
	case "user":
		tag, color = "You", pal.Accent
	case "approval":
		tag, color = "Decision", pal.Caution
	case "review":
		tag, color = "Safety", pal.Danger
	}

	inner := max(12, width-4)
	header := pal.bold(color, clipOrPad("  "+tag, width))
	bodyLines := wrapText(entry.Text, inner)

	out := make([]string, 0, 2+len(bodyLines))
	out = append(out, header)
	for _, line := range bodyLines {
		out = append(out, pal.paint(pal.Text, clipOrPad("   "+line, width)))
	}
	out = append(out, strings.Repeat(" ", width))

	return out
}

func renderFocusDock(s *State, pal Palette, width, height int, now time.Time) []string {
	lines := make([]string, 0, height)
	lines = append(lines, pal.bold(pal.Text, clipOrPad(" Focus & Executive Support", width)))

	idx, active, doneCount := s.ActiveStep()
	switch {
	case len(s.Steps) == 0:
		lines = append(lines,
			pal.paint(pal.Muted, clipOrPad(" One step at a time:", width)),
			pal.paint(pal.Muted, clipOrPad("  /step <tiny first action>", width)),
		)
	case idx < 0:
		lines = append(lines,
			pal.paint(pal.CalmOk, clipOrPad(fmt.Sprintf(" All %d steps complete", len(s.Steps)), width)),
			pal.paint(pal.Muted, clipOrPad("  /clearsteps when ready", width)),
		)
	default:
		later := len(s.Steps) - doneCount - 1
		lines = append(lines, pal.paint(pal.CalmOk, clipOrPad(fmt.Sprintf(" Current (%d of %d):", idx+1, len(s.Steps)), width)))
		for _, w := range wrapText(active.Text, max(10, width-4)) {
			lines = append(lines, pal.bold(pal.Text, clipOrPad("  -> "+w, width)))
		}
		summary := fmt.Sprintf(" %d done · %d held for later", doneCount, later)
		lines = append(lines,
			pal.paint(pal.Muted, clipOrPad(summary, width)),
			pal.paint(pal.Muted, clipOrPad(" Alt+N or /done to advance", width)),
		)
	}

	lines = append(lines, pal.paint(pal.Border, strings.Repeat("─", width)))
	lines = append(lines, pal.bold(pal.Text, clipOrPad(" Body-Doubling (/focus 25)", width)))
	if s.Focus == nil {
		lines = append(lines, pal.paint(pal.Muted, clipOrPad("  Idle · start gentle co-focus", width)))
	} else if now.Before(s.Focus.EndsAt) {
		mins := max(1, int(s.Focus.EndsAt.Sub(now).Round(time.Minute)/time.Minute))
		lines = append(lines,
			pal.paint(pal.CalmOk, clipOrPad("  "+s.Focus.Label, width)),
			pal.paint(pal.Muted, clipOrPad(fmt.Sprintf("  Until %s (~%dm)", s.Focus.EndsAt.Format("15:04"), mins), width)),
		)
	} else {
		lines = append(lines, pal.paint(pal.Caution, clipOrPad("  Block done · time to rest", width)))
	}

	lines = append(lines, pal.paint(pal.Border, strings.Repeat("─", width)))
	lines = append(lines, pal.bold(pal.Text, clipOrPad(fmt.Sprintf(" Parked Thoughts (%d)", len(s.ParkedThoughts)), width)))
	if len(s.ParkedThoughts) == 0 {
		lines = append(lines, pal.paint(pal.Muted, clipOrPad("  /park <side thought>", width)))
	} else {
		start := max(0, len(s.ParkedThoughts)-3)
		for _, item := range s.ParkedThoughts[start:] {
			lines = append(lines, pal.paint(pal.Text, clipOrPad("  · "+item, width)))
		}
	}

	for len(lines) < height-1 {
		lines = append(lines, strings.Repeat(" ", width))
	}
	if len(lines) > height-1 {
		lines = lines[:height-1]
	}
	lines = append(lines, pal.paint(pal.Muted, clipOrPad(" Ctrl+F hide dock · Ctrl+T theme", width)))

	return lines
}

func renderFooter(s *State, pal Palette, width int) []string {
	sep := pal.paint(pal.Border, strings.Repeat("─", width))
	notice := s.Notice
	if notice == "" {
		notice = "Enter send · /step · /done · /focus 25 · /park · Ctrl+B quiet · Ctrl+T theme · /help · Ctrl+C quit"
	}

	draftText := string(s.Draft)
	maxDraft := max(8, width-6)
	if runeLen(draftText) > maxDraft {
		runes := []rune(draftText)
		draftText = "…" + string(runes[len(runes)-(maxDraft-1):])
	}
	prompt := " > " + draftText + "█"

	return []string{
		sep,
		pal.paint(pal.Muted, clipOrPad(" "+notice, width)),
		pal.paint(pal.Text, clipOrPad(prompt, width)),
	}
}

func padLine(pal Palette, text string, width int) string {
	return pal.paint(pal.Text, clipOrPad(text, width))
}

func wrapText(text string, width int) []string {
	if width <= 1 {
		return []string{text}
	}

	var out []string
	for para := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(para) == "" {
			out = append(out, "")

			continue
		}

		runes := []rune(para)
		for len(runes) > width {
			cut := width
			for back := width; back > width/2; back-- {
				if runes[back-1] == ' ' {
					cut = back

					break
				}
			}
			out = append(out, strings.TrimRight(string(runes[:cut]), " "))
			runes = []rune(strings.TrimLeft(string(runes[cut:]), " "))
		}
		if len(runes) > 0 {
			out = append(out, string(runes))
		}
	}

	if len(out) == 0 {
		return []string{""}
	}

	return out
}

func runeLen(s string) int {
	return utf8.RuneCountInString(s)
}

func clipWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}

	return string(runes[:width-1]) + "…"
}

func clipOrPad(s string, width int) string {
	clipped := clipWidth(s, width)
	pad := width - runeLen(clipped)
	if pad <= 0 {
		return clipped
	}

	return clipped + strings.Repeat(" ", pad)
}
