package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"gosuda.org/dalbang/internal/port"
)

// Options configures an interactive TUI session.
type Options struct {
	Client  *Client
	Theme   ThemeName
	NoColor bool
	Calm    bool
	In      io.Reader
	Out     io.Writer
	InFD    int
	OutFD   int
}

type botEvent struct {
	botID port.BotID
	env   EventEnvelope
}

// App coordinates terminal input, live WebSocket bot streams, and rendering.
type App struct {
	client *Client
	state  *State
	in     io.Reader
	out    io.Writer
	inFD   int
	outFD  int

	events chan botEvent

	watchMu sync.Mutex
	// +checklocks:watchMu
	watched map[port.BotID]context.CancelFunc
}

// NewApp constructs a TUI App from opts.
func NewApp(opts Options) *App {
	in := opts.In
	if in == nil {
		in = os.Stdin
	}
	out := opts.Out
	if out == nil {
		out = os.Stdout
	}

	return &App{
		client:  opts.Client,
		state:   NewState(opts.Theme, opts.NoColor, opts.Calm),
		in:      in,
		out:     out,
		inFD:    opts.InFD,
		outFD:   opts.OutFD,
		events:  make(chan botEvent, 128),
		watched: map[port.BotID]context.CancelFunc{},
	}
}

// State exposes the TUI state for tests and callers.
func (a *App) State() *State { return a.state }

// Bootstrap loads the signed-in account and bots and begins watching their streams.
func (a *App) Bootstrap(ctx context.Context) error {
	if me, err := a.client.Me(ctx); err == nil {
		a.state.AccountEmail = me.Email
	}

	bots, err := a.client.ListBots(ctx)
	if err != nil {
		return err
	}

	a.state.SetBots(bots)
	a.syncWatches(ctx)

	return nil
}

// Run enters raw terminal mode and drives the TUI until ctx ends or the person quits.
func (a *App) Run(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer a.stopWatches()

	if err := a.Bootstrap(ctx); err != nil {
		return err
	}

	restore, isRaw := enableRawMode(a.inFD)
	defer restore()

	w, h := termSize(a.outFD)
	a.state.Width, a.state.Height = w, h

	if isRaw {
		_, _ = io.WriteString(a.out, "\x1b[?1049h\x1b[?25l")
		defer func() { _, _ = io.WriteString(a.out, "\x1b[?25h\x1b[?1049l\x1b[0m") }()
	}

	resizeCh := make(chan os.Signal, 1)
	stopResize := notifyResize(resizeCh)
	defer stopResize()

	keysCh := make(chan KeyEvent, 64)
	go a.readInput(ctx, keysCh)

	minuteTick := time.NewTicker(time.Minute)
	defer minuteTick.Stop()

	a.draw(isRaw)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-resizeCh:
			a.state.Width, a.state.Height = termSize(a.outFD)
			a.draw(isRaw)
		case <-minuteTick.C:
			if a.state.Focus != nil || (a.state.CurrentBot() != nil && len(a.state.CurrentBot().Approvals) > 0) {
				a.draw(isRaw)
			}
		case bev := <-a.events:
			a.state.ApplyEvent(bev.botID, bev.env)
			a.draw(isRaw)
		case kev, ok := <-keysCh:
			if !ok || a.HandleKey(ctx, kev) {
				return nil
			}
			a.draw(isRaw)
		}
	}
}

func (a *App) readInput(ctx context.Context, out chan<- KeyEvent) {
	defer close(out)

	buf := make([]byte, 256)
	for {
		n, err := a.in.Read(buf)
		if n > 0 {
			for _, ev := range ParseKeys(buf[:n]) {
				select {
				case out <- ev:
				case <-ctx.Done():
					return
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (a *App) draw(isRaw bool) {
	frame := Render(a.state, time.Now())
	if isRaw {
		_, _ = io.WriteString(a.out, "\x1b[H"+frame)

		return
	}

	_, _ = io.WriteString(a.out, frame+"\n")
}

// HandleKey processes one KeyEvent and returns true when the person asked to quit.
func (a *App) HandleKey(ctx context.Context, ev KeyEvent) bool {
	switch ev.Kind {
	case KeyCtrlC, KeyCtrlD:
		return true
	case KeyCtrlB:
		a.state.QuietMode = !a.state.QuietMode
		if a.state.QuietMode {
			a.state.Notice = "Quiet mode on: bot rail hidden for reduced visual clutter."
		} else {
			a.state.Notice = "Quiet mode off: bot rail shown."
		}
	case KeyCtrlF:
		a.state.ShowFocusDock = !a.state.ShowFocusDock
	case KeyCtrlT:
		a.state.Theme = NextTheme(a.state.Theme)
		a.state.Notice = "Switched calm palette to " + string(a.state.Theme) + "."
	case KeyCtrlU:
		a.state.Draft = nil
	case KeyCtrlX:
		a.stopCurrentTask(ctx)
	case KeyAltUp:
		a.state.SelectBot(a.state.Selected - 1)
	case KeyAltDown:
		a.state.SelectBot(a.state.Selected + 1)
	case KeyPageUp:
		a.state.ScrollFromEnd += 5
	case KeyPageDown:
		a.state.ScrollFromEnd = max(0, a.state.ScrollFromEnd-5)
	case KeyAltAllow:
		a.decideOpenCard(ctx, port.VerdictAllowOnce)
	case KeyAltDeny:
		a.decideOpenCard(ctx, port.VerdictDeny)
	case KeyAltNext:
		a.state.CompleteCurrentStep()
	case KeyBackspace:
		if len(a.state.Draft) > 0 {
			a.state.Draft = a.state.Draft[:len(a.state.Draft)-1]
		}
	case KeyEnter:
		return a.submitDraft(ctx)
	case KeyRune:
		a.state.Draft = append(a.state.Draft, ev.Rune)
	case KeyEscape:
	}

	return false
}

func (a *App) submitDraft(ctx context.Context) bool {
	text := strings.TrimSpace(string(a.state.Draft))
	a.state.Draft = nil
	if text == "" {
		return false
	}

	if strings.HasPrefix(text, "/") {
		return a.runSlashCommand(ctx, text)
	}

	cur := a.state.CurrentBot()
	if cur == nil {
		a.state.Notice = "No bot selected yet. Create one with /new <name>."

		return false
	}

	taskID, err := a.client.PostMessage(ctx, cur.Bot.ID, text)
	if err != nil {
		a.state.Notice = "Could not send message: " + err.Error()

		return false
	}

	cur.Task = taskID
	a.state.ScrollFromEnd = 0
	a.state.Notice = "Message sent to " + cur.Bot.Name + "."

	return false
}

func (a *App) runSlashCommand(ctx context.Context, raw string) bool {
	cmd, arg, _ := strings.Cut(strings.TrimSpace(raw), " ")
	arg = strings.TrimSpace(arg)

	switch strings.ToLower(cmd) {
	case "/quit", "/exit":
		return true
	case "/signout":
		_ = a.client.SignOut(ctx)

		return true
	case "/help":
		a.state.Notice = "Commands: /step <act>, /done, /clearsteps, /focus [min], /park <note>, /parked, /allow, /deny, /stop, /bot <n>, /new <name>, /theme [name], /quiet, /quit"
	case "/quiet", "/calm":
		a.state.QuietMode = !a.state.QuietMode
	case "/theme":
		a.switchTheme(arg)
	case "/step":
		a.addStep(arg)
	case "/done", "/next":
		a.state.CompleteCurrentStep()
	case "/clearsteps":
		a.state.Steps = nil
		a.state.Notice = "Cleared Focus Dock micro-steps."
	case "/focus":
		a.state.StartFocus(time.Now(), arg)
	case "/park", "/capture":
		a.parkThought(arg)
	case "/parked":
		a.showParked()
	case "/allow":
		a.decideOpenCard(ctx, port.VerdictAllowOnce)
	case "/deny":
		a.decideOpenCard(ctx, port.VerdictDeny)
	case "/stop":
		a.stopCurrentTask(ctx)
	case "/bot":
		a.switchBotArg(arg)
	case "/new":
		a.createNewBot(ctx, arg)
	default:
		a.state.Notice = "Unknown command " + cmd + ". Type /help for options."
	}

	return false
}

func (a *App) switchTheme(arg string) {
	if arg == "" {
		a.state.Theme = NextTheme(a.state.Theme)
	} else if parsed, ok := ParseTheme(arg); ok {
		a.state.Theme = parsed
	} else {
		a.state.Notice = "Themes: night, soft-night, day, soft-day, high-contrast"

		return
	}
	a.state.Notice = "Palette set to " + string(a.state.Theme) + "."
}

func (a *App) addStep(arg string) {
	if arg == "" {
		a.state.Notice = "Usage: /step <one small concrete action>"

		return
	}

	a.state.Steps = append(a.state.Steps, MicroStep{Text: arg})
	a.state.Notice = fmt.Sprintf("Added micro-step (%d total).", len(a.state.Steps))
}

func (a *App) parkThought(arg string) {
	if arg == "" {
		a.state.Notice = "Usage: /park <fleeting thought to hold safely>"

		return
	}

	a.state.ParkedThoughts = append(a.state.ParkedThoughts, arg)
	a.state.Notice = fmt.Sprintf("Parked safely (%d saved). Keep going with your current step.", len(a.state.ParkedThoughts))
}

func (a *App) showParked() {
	if len(a.state.ParkedThoughts) == 0 {
		a.state.Notice = "No parked thoughts right now. Use /park <note> whenever a tangent pops up."

		return
	}

	a.state.Notice = "Parked: " + strings.Join(a.state.ParkedThoughts, " | ")
}

func (a *App) switchBotArg(arg string) {
	if n, err := strconv.Atoi(arg); err == nil && n >= 1 && n <= len(a.state.Bots) {
		a.state.SelectBot(n - 1)

		return
	}

	for i, b := range a.state.Bots {
		if strings.EqualFold(b.Bot.Name, arg) {
			a.state.SelectBot(i)

			return
		}
	}

	a.state.Notice = "No bot matched " + arg + "."
}

func (a *App) createNewBot(ctx context.Context, name string) {
	if name == "" {
		a.state.Notice = "Usage: /new <bot name>"

		return
	}

	models, err := a.client.ListModels(ctx)
	if err != nil || len(models) == 0 {
		a.state.Notice = "Cannot create bot: server offers no models."

		return
	}

	created, err := a.client.CreateBot(ctx, name, models[0], "Support the person calmly with clear, concrete micro-steps.")
	if err != nil {
		a.state.Notice = "Cannot create bot: " + err.Error()

		return
	}

	if bots, err := a.client.ListBots(ctx); err == nil {
		a.state.SetBots(bots)
		a.switchBotArg(created.Name)
		a.syncWatches(ctx)
	}
	a.state.Notice = "Created bot " + created.Name + "."
}

func (a *App) decideOpenCard(ctx context.Context, verdict port.Verdict) {
	cur := a.state.CurrentBot()
	if cur == nil || len(cur.Approvals) == 0 {
		a.state.Notice = "No approval card is waiting right now."

		return
	}

	card := cur.Approvals[0].Card
	if err := a.client.DecideApproval(ctx, card.ID, verdict); err != nil {
		a.state.Notice = "Decision failed: " + err.Error()

		return
	}

	a.state.Notice = "Sent decision (" + string(verdict) + ") for " + string(card.Tool) + "."
}

func (a *App) stopCurrentTask(ctx context.Context) {
	cur := a.state.CurrentBot()
	if cur == nil || cur.Task == "" {
		a.state.Notice = "No active task to stop."

		return
	}

	if err := a.client.StopTask(ctx, cur.Task); err != nil {
		a.state.Notice = "Could not stop task: " + err.Error()

		return
	}

	a.state.Notice = "Requested stop for task on " + cur.Bot.Name + "."
}

func (a *App) syncWatches(ctx context.Context) {
	a.watchMu.Lock()
	defer a.watchMu.Unlock()

	for _, b := range a.state.Bots {
		id := b.Bot.ID
		if _, exists := a.watched[id]; exists {
			continue
		}

		wctx, cancel := context.WithCancel(ctx)
		a.watched[id] = cancel
		go a.watchLoop(wctx, id, b.LastSeq)
	}
}

func (a *App) stopWatches() {
	a.watchMu.Lock()
	defer a.watchMu.Unlock()

	for id, cancel := range a.watched {
		cancel()
		delete(a.watched, id)
	}
}

func (a *App) watchLoop(ctx context.Context, botID port.BotID, initialAfter int64) {
	after := initialAfter

	for ctx.Err() == nil {
		_ = a.client.WatchBotEvents(ctx, botID, after, func(env EventEnvelope) {
			if env.Seq > after {
				after = env.Seq
			}
			select {
			case a.events <- botEvent{botID: botID, env: env}:
			case <-ctx.Done():
			}
		})

		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}
