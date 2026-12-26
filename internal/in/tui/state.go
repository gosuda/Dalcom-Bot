package tui

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"gosuda.org/dalbang/internal/port"
)

// MicroStep represents one bite-sized executive-function step.
type MicroStep struct {
	Text string
	Done bool
}

// FocusBlock tracks a gentle, zero-tick body-doubling focus window.
type FocusBlock struct {
	Label   string
	Minutes int
	EndsAt  time.Time
}

// ChatEntry is one line or card rendered in a bot's transcript.
type ChatEntry struct {
	Role string
	Text string
	At   time.Time
}

// PendingApproval holds an open approval card waiting for a person's consent.
type PendingApproval struct {
	Card port.ApprovalCard
}

// BotView holds the live state of one bot in the TUI.
type BotView struct {
	Bot        BotItem
	LastSeq    int64
	Task       port.TaskID
	TaskState  port.TaskState
	Stopped    bool
	Problem    port.TaskProblem
	Unread     int
	Entries    []ChatEntry
	Approvals  []PendingApproval
	DecidedIDs map[port.ApprovalID]port.Verdict
}

// StatusWord returns a plain-language status word so color is never the sole
// indicator.
func (b *BotView) StatusWord() string {
	if len(b.Approvals) > 0 {
		return "Needs decision"
	}

	switch b.TaskState {
	case port.TaskIdle, port.TaskThinking, port.TaskWorking:
		return "Working"
	case port.TaskWaiting:
		return "Waiting"
	case port.TaskBlocked:
		return "Blocked"
	case port.TaskFailed:
		if b.Problem != "" {
			return "Failed · " + string(b.Problem)
		}

		return "Failed"
	case port.TaskDone:
		if b.Stopped {
			return "Stopped"
		}

		return "Ready"
	default:
		if b.Bot.Status == port.BotArchived {
			return "Archived"
		}

		return "Ready"
	}
}

// State holds the complete deterministic state of the TUI.
type State struct {
	Theme          ThemeName
	NoColor        bool
	QuietMode      bool
	ShowFocusDock  bool
	Width          int
	Height         int
	ScrollFromEnd  int
	AccountEmail   string
	Notice         string
	Draft          []rune
	Bots           []*BotView
	Selected       int
	Steps          []MicroStep
	Focus          *FocusBlock
	ParkedThoughts []string
}

// NewState returns a calm default State.
func NewState(theme ThemeName, noColor, calm bool) *State {
	return &State{
		Theme:         theme,
		NoColor:       noColor,
		QuietMode:     calm,
		ShowFocusDock: true,
		Width:         100,
		Height:        30,
	}
}

// Palette returns the active Palette.
func (s *State) Palette() Palette {
	return PaletteFor(s.Theme, s.NoColor)
}

// CurrentBot returns the selected BotView, or nil when no bots exist.
func (s *State) CurrentBot() *BotView {
	if len(s.Bots) == 0 || s.Selected < 0 || s.Selected >= len(s.Bots) {
		return nil
	}

	return s.Bots[s.Selected]
}

// SetBots replaces or merges the list of bots while keeping existing transcripts.
func (s *State) SetBots(items []BotItem) {
	byID := make(map[port.BotID]*BotView, len(s.Bots))
	for _, existing := range s.Bots {
		byID[existing.Bot.ID] = existing
	}

	var prevID port.BotID
	if cur := s.CurrentBot(); cur != nil {
		prevID = cur.Bot.ID
	}

	next := make([]*BotView, 0, len(items))
	selected := 0

	for i, item := range items {
		view, ok := byID[item.ID]
		if !ok {
			view = &BotView{DecidedIDs: map[port.ApprovalID]port.Verdict{}}
		}
		view.Bot = item
		next = append(next, view)

		if item.ID == prevID {
			selected = i
		}
	}

	s.Bots = next
	if len(next) == 0 {
		s.Selected = 0
	} else {
		s.Selected = selected
		s.Bots[s.Selected].Unread = 0
	}
}

// SelectBot switches focus to index, clearing its unread counter and scroll.
func (s *State) SelectBot(index int) {
	if len(s.Bots) == 0 {
		return
	}

	for index < 0 {
		index += len(s.Bots)
	}
	s.Selected = index % len(s.Bots)
	s.Bots[s.Selected].Unread = 0
	s.ScrollFromEnd = 0
}

// ApplyEvent updates botID's view from a live event frame.
func (s *State) ApplyEvent(botID port.BotID, env EventEnvelope) {
	var target *BotView
	for _, b := range s.Bots {
		if b.Bot.ID == botID {
			target = b

			break
		}
	}
	if target == nil || env.Seq <= target.LastSeq {
		return
	}

	target.LastSeq = env.Seq
	isCurrent := s.CurrentBot() == target

	switch env.Kind {
	case port.KindMessagePosted:
		s.applyMessage(target, env, isCurrent)
	case port.KindTaskStateChanged:
		s.applyTaskState(target, env.Payload)
	case port.KindApprovalRequested:
		s.applyApprovalRequested(target, env.Payload, isCurrent)
	case port.KindApprovalDecided:
		s.applyApprovalDecided(target, env.Payload)
	case port.KindReviewDenied:
		s.applyReviewDenied(target, env)
	default:
	}
}

func (s *State) applyMessage(target *BotView, env EventEnvelope, isCurrent bool) {
	var msg port.MessagePosted
	if json.Unmarshal(env.Payload, &msg) != nil {
		return
	}

	role := string(msg.From)
	target.Entries = append(target.Entries, ChatEntry{Role: role, Text: msg.Text, At: env.Time})

	if msg.From == port.MessageAssistant {
		if !isCurrent {
			target.Unread++
		}

		if extracted := ExtractMicroSteps(msg.Text); len(extracted) > 0 && len(s.Steps) == 0 {
			s.Steps = extracted
			s.Notice = fmt.Sprintf("Loaded %d micro-steps into Focus Dock. Use /done as you complete each one.", len(extracted))
		}
	}
}

func (s *State) applyTaskState(target *BotView, payload json.RawMessage) {
	var ch port.TaskStateChanged
	if json.Unmarshal(payload, &ch) != nil {
		return
	}

	target.Task = ch.Task
	target.TaskState = ch.To
	target.Stopped = ch.Stopped
	target.Problem = ch.Problem
}

func (s *State) applyApprovalRequested(target *BotView, payload json.RawMessage, isCurrent bool) {
	var card port.ApprovalCard
	if json.Unmarshal(payload, &card) != nil {
		return
	}

	if _, decided := target.DecidedIDs[card.ID]; decided {
		return
	}

	target.Approvals = append(target.Approvals, PendingApproval{Card: card})
	if !isCurrent {
		target.Unread++
	}
}

func (s *State) applyApprovalDecided(target *BotView, payload json.RawMessage) {
	var dec port.ApprovalDecided
	if json.Unmarshal(payload, &dec) != nil {
		return
	}

	if _, exists := target.DecidedIDs[dec.Approval]; exists {
		return
	}

	target.DecidedIDs[dec.Approval] = dec.Verdict

	kept := make([]PendingApproval, 0, len(target.Approvals))
	for _, pending := range target.Approvals {
		if pending.Card.ID == dec.Approval {
			target.Entries = append(target.Entries, ChatEntry{
				Role: "approval",
				Text: fmt.Sprintf("%s on %s -> %s", pending.Card.Action, pending.Card.Target, verdictLabel(dec.Verdict, dec.Source)),
			})

			continue
		}

		kept = append(kept, pending)
	}
	target.Approvals = kept
}

func (s *State) applyReviewDenied(target *BotView, env EventEnvelope) {
	var rev port.ReviewDenied
	if json.Unmarshal(env.Payload, &rev) != nil {
		return
	}

	target.Entries = append(target.Entries, ChatEntry{
		Role: "review",
		Text: fmt.Sprintf("Auto Review stopped %s (%s): %s", rev.Tool, rev.Target, rev.Reason),
		At:   env.Time,
	})
}

func verdictLabel(v port.Verdict, src port.DecisionSource) string {
	switch src {
	case port.DecidedOnExpiry:
		return "Expired (did not run)"
	case port.DecidedByStop:
		return "Stopped"
	case port.DecidedOnAbandon:
		return "Cancelled"
	case port.DecidedByPerson:
		switch v {
		case port.VerdictAllowOnce:
			return "Allowed once"
		case port.VerdictAlwaysAllow:
			return "Always allowed"
		case port.VerdictDeny:
			return "Denied"
		}
	}

	return string(v)
}

// ExtractMicroSteps pulls Markdown checklist lines (- [ ] or - [x]) out of text.
func ExtractMicroSteps(text string) []MicroStep {
	var out []MicroStep

	for line := range strings.SplitSeq(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "- [ ] "):
			step := strings.TrimSpace(strings.TrimPrefix(trimmed, "- [ ] "))
			if step != "" {
				out = append(out, MicroStep{Text: step, Done: false})
			}
		case strings.HasPrefix(trimmed, "- [x] "), strings.HasPrefix(trimmed, "- [X] "):
			step := strings.TrimSpace(trimmed[6:])
			if step != "" {
				out = append(out, MicroStep{Text: step, Done: true})
			}
		}
	}

	return out
}

// ActiveStep returns the index of the first incomplete micro-step, or -1 when
// all steps are complete or none exist.
func (s *State) ActiveStep() (int, MicroStep, int) {
	doneCount := 0
	activeIdx := -1
	var active MicroStep

	for i, step := range s.Steps {
		if step.Done {
			doneCount++

			continue
		}
		if activeIdx == -1 {
			activeIdx = i
			active = step
		}
	}

	return activeIdx, active, doneCount
}

// CompleteCurrentStep marks the active micro-step done with calm feedback.
func (s *State) CompleteCurrentStep() bool {
	idx, step, doneCount := s.ActiveStep()
	if idx < 0 {
		s.Notice = "No active micro-step right now. Add one with /step <small action>."

		return false
	}

	s.Steps[idx].Done = true
	remaining := len(s.Steps) - (doneCount + 1)
	if remaining == 0 {
		s.Notice = fmt.Sprintf("Completed: %s. All %d steps finished. Take a breath.", step.Text, len(s.Steps))
	} else {
		s.Notice = fmt.Sprintf("Completed: %s. %d step(s) left whenever you are ready.", step.Text, remaining)
	}

	return true
}

// StartFocus starts or clears a calm body-doubling block without ticking seconds.
func (s *State) StartFocus(now time.Time, arg string) {
	trimmed := strings.TrimSpace(arg)
	if strings.EqualFold(trimmed, "off") || strings.EqualFold(trimmed, "stop") {
		s.Focus = nil
		s.Notice = "Body-doubling block ended. Good steady effort."

		return
	}

	minutes := 25
	label := "Steady focus"

	if trimmed != "" {
		parts := strings.Fields(trimmed)
		if n, err := strconv.Atoi(parts[0]); err == nil && n >= 1 && n <= 180 {
			minutes = n
			if len(parts) > 1 {
				label = strings.Join(parts[1:], " ")
			}
		} else {
			label = trimmed
		}
	}

	ends := now.Add(time.Duration(minutes) * time.Minute)
	s.Focus = &FocusBlock{Label: label, Minutes: minutes, EndsAt: ends}
	s.Notice = fmt.Sprintf("Body-doubling active: %s (%dm, until %s).", label, minutes, ends.Format("15:04"))
}
