package tui

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/clipperhouse/displaywidth"
)

type frameCtx struct {
	state *State
	pal   Palette
	now   time.Time
}

// SanitizeText strips ANSI escape sequences and terminal C0/C1 control
// characters from untrusted text while keeping line breaks and converting tabs
// into two spaces.
func SanitizeText(s string) string {
	var b strings.Builder
	b.Grow(len(s))

	for i := 0; i < len(s); {
		i = stepSanitizeText(&b, s, i)
	}

	return b.String()
}

func stepSanitizeText(b *strings.Builder, s string, i int) int {
	if s[i] == 0x1b {
		return skipANSIEscape(s, i)
	}

	r, n := utf8.DecodeRuneInString(s[i:])
	next := i + n
	if r == utf8.RuneError && n == 1 {
		return next
	}

	return appendCleanRune(b, s, r, next)
}

func appendCleanRune(b *strings.Builder, s string, r rune, next int) int {
	switch r {
	case 0x9b:
		return skipCSIParams(s, next)
	case 0x9d:
		return skipOSC(s, next)
	case '\t':
		b.WriteString("  ")
	case '\n':
		b.WriteByte('\n')
	default:
		if !isControlRune(r) {
			b.WriteRune(r)
		}
	}

	return next
}

func skipANSIEscape(s string, start int) int {
	if start+1 >= len(s) {
		return len(s)
	}

	switch s[start+1] {
	case '[':
		return skipCSIParams(s, start+2)
	case ']':
		return skipOSC(s, start+2)
	default:
		return start + 2
	}
}

func isControlRune(r rune) bool {
	return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f)
}

func skipCSIParams(s string, i int) int {
	for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
		i++
	}
	if i < len(s) {
		i++
	}

	return i
}

func skipOSC(s string, i int) int {
	for i < len(s) {
		if s[i] == 0x07 {
			return i + 1
		}
		if s[i] == 0x1b && i+1 < len(s) && s[i+1] == '\\' {
			return i + 2
		}
		i++
	}

	return len(s)
}

// Render draws the full TUI frame for width x height at timestamp now, with
// zero 1-second ticking timers.
func Render(s *State, now time.Time) string {
	width := max(0, s.Width)
	height := max(0, s.Height)
	fc := frameCtx{state: s, pal: s.Palette(), now: now}

	var rows []string
	rows = append(rows, renderTopBar(fc, width))

	if banner := renderApprovalBanner(fc, width); len(banner) > 0 {
		rows = append(rows, banner...)
	}

	footerRows := renderFooter(fc, width)
	bodyHeight := height - len(rows) - len(footerRows)
	if bodyHeight > 0 {
		rows = append(rows, renderMainColumns(fc, width, bodyHeight)...)
		rows = append(rows, footerRows...)
	} else if height > 0 {
		if room := height - len(rows); room > 0 {
			count := min(room, len(footerRows))
			rows = append(rows, footerRows[len(footerRows)-count:]...)
		}
	}

	if len(rows) > height {
		rows = rows[:height]
	}
	for len(rows) < height {
		rows = append(rows, padLine(fc.pal, "", width))
	}

	return strings.Join(rows, "\r\n")
}

func renderTopBar(fc frameCtx, width int) string {
	s := fc.state
	botName := "No bot selected"
	status := "Idle"
	if cur := s.CurrentBot(); cur != nil {
		botName = SanitizeText(cur.Bot.Name)
		status = cur.StatusWord()
	}

	modeTag := string(s.Theme)
	if s.QuietMode {
		modeTag += " · quiet"
	}

	focusTag := formatTopBarFocus(s.Focus, fc.now)
	left := fmt.Sprintf(" dalbang  ·  %s [%s]%s", botName, status, focusTag)
	right := fmt.Sprintf("[%s] ", modeTag)

	rightW := displaywidth.String(right)
	raw := clipWidth(left, max(0, width-rightW-1))
	space := max(1, width-displaywidth.String(raw)-rightW)
	line := raw + strings.Repeat(" ", space) + right

	if fc.pal.NoColor {
		return clipOrPad(line, width)
	}

	return fc.pal.boldOn(fc.pal.Surface, fc.pal.Accent, clipOrPad(line, width))
}

func formatTopBarFocus(focus *FocusBlock, now time.Time) string {
	if focus == nil {
		return ""
	}

	label := SanitizeText(focus.Label)
	if now.Before(focus.EndsAt) {
		minsLeft := max(1, int(focus.EndsAt.Sub(now).Round(time.Minute)/time.Minute))

		return fmt.Sprintf("  |  Body-doubling: %s (~%dm left, until %s)", label, minsLeft, focus.EndsAt.Format("15:04"))
	}

	return fmt.Sprintf("  |  Body-doubling complete (%s) — stretch or /focus off", label)
}

func renderApprovalBanner(fc frameCtx, width int) []string {
	cur := fc.state.CurrentBot()
	if cur == nil || len(cur.Approvals) == 0 {
		return nil
	}

	card := cur.Approvals[0].Card
	window := formatApprovalWindow(card.ExpiresAt, fc.now)
	line1 := fmt.Sprintf(
		" Consent requested (%d open) · %s: %s -> %s",
		len(cur.Approvals),
		SanitizeText(string(card.Tool)),
		SanitizeText(card.Action),
		SanitizeText(card.Target),
	)

	details := []string{window}
	if card.VaultItem != "" {
		details = append(details, "Vault: "+SanitizeText(string(card.VaultItem)))
	}
	if card.Review != nil {
		details = append(details, fmt.Sprintf("Auto Review: %s", SanitizeText(string(card.Review.Verdict))))
	}
	if card.Taint != "" {
		details = append(details, "Outside content read")
	}
	details = append(details, "Keys: Alt+A allow once · Alt+D deny (or /allow, /deny)")
	line2 := "   " + strings.Join(details, "  |  ")

	return []string{
		fc.pal.paint(fc.pal.Caution, clipOrPad(line1, width)),
		fc.pal.paint(fc.pal.Muted, clipOrPad(line2, width)),
	}
}

func formatApprovalWindow(expiresAt, now time.Time) string {
	if expiresAt.IsZero() {
		return "Take your time · stays open until decided"
	}
	if now.Before(expiresAt) {
		mins := max(1, int(expiresAt.Sub(now).Round(time.Minute)/time.Minute))

		return fmt.Sprintf("Open until %s (~%dm window · no countdown rush)", expiresAt.Format("15:04"), mins)
	}

	return "Window elapsed · server will close if not decided"
}

func renderMainColumns(fc frameCtx, width, height int) []string {
	railW, chatW, dockW := columnWidths(fc.state, width)

	var railLines, dockLines []string
	if railW > 0 {
		railLines = renderBotRail(fc, railW, height)
	}
	if dockW > 0 {
		dockLines = renderFocusDock(fc, dockW, height)
	}
	chatLines := renderChatPane(fc, chatW, height)

	return joinColumns(fc.pal, railLines, chatLines, dockLines)
}

func columnWidths(s *State, width int) (int, int, int) {
	railW := 0
	if !s.QuietMode && width >= 88 {
		railW = 24
	}

	dockW := 0
	if s.ShowFocusDock && width >= 108 {
		dockW = 32
	}

	chatW := width
	if railW > 0 {
		chatW -= railW + 1
	}
	if dockW > 0 {
		chatW -= dockW + 1
	}

	return railW, chatW, dockW
}

func joinColumns(pal Palette, railLines, chatLines, dockLines []string) []string {
	sep := pal.paint(pal.Border, "│")
	out := make([]string, 0, len(chatLines))

	for row, chatRow := range chatLines {
		var line strings.Builder
		if len(railLines) > row {
			line.WriteString(railLines[row])
			line.WriteString(sep)
		}
		line.WriteString(chatRow)
		if len(dockLines) > row {
			line.WriteString(sep)
			line.WriteString(dockLines[row])
		}
		out = append(out, line.String())
	}

	return out
}

func renderBotRail(fc frameCtx, width, height int) []string {
	s, pal := fc.state, fc.pal
	if height <= 0 {
		return nil
	}
	lines := make([]string, 0, height)
	lines = append(lines, pal.bold(pal.Text, clipOrPad(" Bots (Alt+Up/Down)", width)))

	if len(s.Bots) == 0 {
		lines = append(lines, pal.paint(pal.Muted, clipOrPad(" No bots yet (/new)", width)))
	}

	for i, b := range s.Bots {
		if len(lines) >= height-1 {
			break
		}
		lines = append(lines, formatBotRailItem(pal, b, i == s.Selected, width))
	}

	for len(lines) < height-1 {
		lines = append(lines, blankLine(pal, width))
	}

	lines = append(lines, pal.paint(pal.Muted, clipOrPad(" Ctrl+B quiet rail", width)))

	return lines[:height]
}

func formatBotRailItem(pal Palette, b *BotView, selected bool, width int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}

	badge := ""
	if len(b.Approvals) > 0 {
		badge = " [Ask]"
	} else if b.Unread > 0 {
		badge = fmt.Sprintf(" [%d]", b.Unread)
	}

	label := clipOrPad(prefix+SanitizeText(b.Bot.Name)+badge, width)
	if selected {
		return pal.bold(pal.Accent, label)
	}

	return pal.paint(pal.Text, label)
}

func renderChatPane(fc frameCtx, width, height int) []string {
	s, pal := fc.state, fc.pal
	if height <= 0 {
		return nil
	}
	cur := s.CurrentBot()
	var wrapped []string

	if !s.ShowFocusDock || s.Width < 108 {
		if idx, step, doneCount := s.ActiveStep(); idx >= 0 {
			bar := fmt.Sprintf(" Next micro-step (%d/%d, %d done): %s  [/done]", idx+1, len(s.Steps), doneCount, SanitizeText(step.Text))
			wrapped = append(wrapped, pal.paint(pal.CalmOk, clipOrPad(bar, width)))
		}
	}

	wrapped = append(wrapped, renderChatEntries(cur, pal, width)...)

	start := 0
	if len(wrapped) > height {
		maxScroll := len(wrapped) - height
		scroll := min(max(0, s.ScrollFromEnd), maxScroll)
		start = maxScroll - scroll
	}

	slice := wrapped[start:min(len(wrapped), start+height)]
	out := make([]string, 0, height)
	out = append(out, slice...)
	for len(out) < height {
		out = append(out, blankLine(pal, width))
	}

	return out
}

func renderChatEntries(cur *BotView, pal Palette, width int) []string {
	if cur == nil {
		return []string{
			blankLine(pal, width),
			pal.paint(pal.Muted, clipOrPad("  No bot open yet. Use /new <name> to create one, or /help for commands.", width)),
		}
	}

	if len(cur.Entries) == 0 {
		return []string{
			blankLine(pal, width),
			pal.paint(pal.Muted, clipOrPad("  Quiet workspace ready. Ask "+SanitizeText(cur.Bot.Name)+" to break down a task, or type /step.", width)),
		}
	}

	var out []string
	for _, entry := range cur.Entries {
		out = append(out, formatChatEntry(entry, pal, width)...)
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

	inner := max(width-4, 1)
	header := pal.bold(color, clipOrPad("  "+tag, width))
	bodyLines := wrapText(SanitizeText(entry.Text), inner)

	out := make([]string, 0, 2+len(bodyLines))
	out = append(out, header)
	for _, line := range bodyLines {
		out = append(out, pal.paint(pal.Text, clipOrPad("   "+line, width)))
	}
	out = append(out, blankLine(pal, width))

	return out
}

func renderFocusDock(fc frameCtx, width, height int) []string {
	if height <= 0 {
		return nil
	}
	pal := fc.pal
	divider := pal.paint(pal.Border, strings.Repeat("─", width))
	lines := make([]string, 0, height)
	lines = append(lines, pal.bold(pal.Text, clipOrPad(" Focus & Executive Support", width)))
	lines = append(lines, renderStepDockSection(fc, width)...)
	lines = append(lines, divider)
	lines = append(lines, renderFocusBlockSection(fc, width)...)
	lines = append(lines, divider)
	lines = append(lines, renderParkedSection(fc, width)...)

	for len(lines) < height-1 {
		lines = append(lines, blankLine(pal, width))
	}
	if len(lines) > height-1 {
		lines = lines[:height-1]
	}
	lines = append(lines, pal.paint(pal.Muted, clipOrPad(" Ctrl+F hide dock · Ctrl+T theme", width)))

	return lines
}

func renderStepDockSection(fc frameCtx, width int) []string {
	s, pal := fc.state, fc.pal
	idx, active, doneCount := s.ActiveStep()

	switch {
	case len(s.Steps) == 0:
		return []string{
			pal.paint(pal.Muted, clipOrPad(" One step at a time:", width)),
			pal.paint(pal.Muted, clipOrPad("  /step <tiny first action>", width)),
		}
	case idx < 0:
		return []string{
			pal.paint(pal.CalmOk, clipOrPad(fmt.Sprintf(" All %d steps complete", len(s.Steps)), width)),
			pal.paint(pal.Muted, clipOrPad("  /clearsteps when ready", width)),
		}
	default:
		later := len(s.Steps) - doneCount - 1
		lines := []string{pal.paint(pal.CalmOk, clipOrPad(fmt.Sprintf(" Current (%d of %d):", idx+1, len(s.Steps)), width))}
		for _, w := range wrapText(SanitizeText(active.Text), max(10, width-4)) {
			lines = append(lines, pal.bold(pal.Text, clipOrPad("  -> "+w, width)))
		}
		summary := fmt.Sprintf(" %d done · %d held for later", doneCount, later)

		return append(lines,
			pal.paint(pal.Muted, clipOrPad(summary, width)),
			pal.paint(pal.Muted, clipOrPad(" Alt+N or /done to advance", width)),
		)
	}
}

func renderFocusBlockSection(fc frameCtx, width int) []string {
	s, pal := fc.state, fc.pal
	lines := []string{pal.bold(pal.Text, clipOrPad(" Body-Doubling (/focus 25)", width))}

	if s.Focus == nil {
		return append(lines, pal.paint(pal.Muted, clipOrPad("  Idle · start gentle co-focus", width)))
	}

	if fc.now.Before(s.Focus.EndsAt) {
		mins := max(1, int(s.Focus.EndsAt.Sub(fc.now).Round(time.Minute)/time.Minute))

		return append(lines,
			pal.paint(pal.CalmOk, clipOrPad("  "+SanitizeText(s.Focus.Label), width)),
			pal.paint(pal.Muted, clipOrPad(fmt.Sprintf("  Until %s (~%dm)", s.Focus.EndsAt.Format("15:04"), mins), width)),
		)
	}

	return append(lines, pal.paint(pal.Caution, clipOrPad("  Block done · time to rest", width)))
}

func renderParkedSection(fc frameCtx, width int) []string {
	s, pal := fc.state, fc.pal
	lines := []string{pal.bold(pal.Text, clipOrPad(fmt.Sprintf(" Parked Thoughts (%d)", len(s.ParkedThoughts)), width))}

	if len(s.ParkedThoughts) == 0 {
		return append(lines, pal.paint(pal.Muted, clipOrPad("  /park <side thought>", width)))
	}

	start := max(0, len(s.ParkedThoughts)-3)
	for _, item := range s.ParkedThoughts[start:] {
		lines = append(lines, pal.paint(pal.Text, clipOrPad("  · "+SanitizeText(item), width)))
	}

	return lines
}

func renderFooter(fc frameCtx, width int) []string {
	s, pal := fc.state, fc.pal
	sep := pal.paint(pal.Border, strings.Repeat("─", width))
	notice := SanitizeText(s.Notice)
	if notice == "" {
		notice = "Enter send · /step · /done · /focus 25 · /park · Ctrl+B quiet · Ctrl+T theme · /help · Ctrl+C quit"
	}

	draftText := SanitizeText(string(s.Draft))
	maxDraft := max(0, width-4)
	if cells := displaywidth.String(draftText); cells > maxDraft {
		if maxDraft == 0 {
			draftText = ""
		} else {
			draftText = "…" + tailByDisplayWidth(draftText, cells, maxDraft-1)
		}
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

func blankLine(pal Palette, width int) string {
	if width <= 0 {
		return ""
	}

	return pal.background(strings.Repeat(" ", width))
}

func wrapText(text string, width int) []string {
	if width <= 0 {
		return []string{""}
	}

	var out []string
	for para := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		out = append(out, wrapParagraph(para, width)...)
	}

	return out
}

func wrapParagraph(para string, width int) []string {
	if strings.TrimSpace(para) == "" {
		return []string{""}
	}

	var out []string
	for len(para) > 0 {
		cut := wordBreakCut(para, width)
		if cut == len(para) {
			return append(out, para)
		}
		out = append(out, strings.TrimRight(para[:cut], " "))
		para = strings.TrimLeft(para[cut:], " ")
	}
	return out
}

func wordBreakCut(text string, width int) int {
	var end, cells, space int
	clusters := displaywidth.StringGraphemes(text)
	for clusters.Next() {
		cells += clusters.Width()
		cluster := clusters.Value()
		if cells > width {
			if space != 0 {
				return space
			}
			if end == 0 {
				return len(cluster)
			}
			return end
		}
		end += len(cluster)
		if cluster == " " && cells > width/2 {
			space = end
		}
	}

	return end
}

func tailByDisplayWidth(s string, cells, width int) string {
	if width <= 0 {
		return ""
	}
	clusters := displaywidth.StringGraphemes(s)
	for cells > width && clusters.Next() {
		cells -= clusters.Width()
		s = s[len(clusters.Value()):]
	}
	return s
}

func clipWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	return displaywidth.TruncateString(s, width, "…")
}

func clipOrPad(s string, width int) string {
	clipped := clipWidth(s, width)
	pad := width - displaywidth.String(clipped)
	if pad <= 0 {
		return clipped
	}

	return clipped + strings.Repeat(" ", pad)
}
