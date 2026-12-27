package tui

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gosuda.org/dalbang/internal/port"
)

const escapeFlushDelay = 40 * time.Millisecond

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

type slashHandler func(*App, context.Context, string) bool

var keyActions = map[KeyKind]func(*App, context.Context){
	KeyCtrlB:    (*App).toggleQuietMode,
	KeyCtrlF:    func(a *App, _ context.Context) { a.state.ShowFocusDock = !a.state.ShowFocusDock },
	KeyCtrlT:    (*App).cycleTheme,
	KeyCtrlU:    func(a *App, _ context.Context) { a.state.Draft = nil },
	KeyCtrlX:    (*App).stopCurrentTask,
	KeyAltUp:    func(a *App, ctx context.Context) { a.selectBot(ctx, a.state.Selected-1) },
	KeyAltDown:  func(a *App, ctx context.Context) { a.selectBot(ctx, a.state.Selected+1) },
	KeyPageUp:   func(a *App, _ context.Context) { a.state.ScrollFromEnd += 5 },
	KeyPageDown: func(a *App, _ context.Context) { a.state.ScrollFromEnd = max(0, a.state.ScrollFromEnd-5) },
	KeyAltAllow: func(a *App, ctx context.Context) { a.decideOpenCard(ctx, port.VerdictAllowOnce) },
	KeyAltDeny:  func(a *App, ctx context.Context) { a.decideOpenCard(ctx, port.VerdictDeny) },
	KeyAltNext:  func(a *App, _ context.Context) { a.state.CompleteCurrentStep() },
	KeyBackspace: func(a *App, _ context.Context) {
		if len(a.state.Draft) > 0 {
			a.state.Draft = a.state.Draft[:len(a.state.Draft)-1]
		}
	},
}

var slashCommands = map[string]slashHandler{
	"/quit":       func(*App, context.Context, string) bool { return true },
	"/exit":       func(*App, context.Context, string) bool { return true },
	"/signout":    func(a *App, ctx context.Context, _ string) bool { _ = a.client.SignOut(ctx); return true },
	"/help":       func(a *App, _ context.Context, _ string) bool { a.showHelp(); return false },
	"/quiet":      func(a *App, _ context.Context, _ string) bool { a.state.QuietMode = !a.state.QuietMode; return false },
	"/calm":       func(a *App, _ context.Context, _ string) bool { a.state.QuietMode = !a.state.QuietMode; return false },
	"/theme":      func(a *App, _ context.Context, arg string) bool { a.switchTheme(arg); return false },
	"/step":       func(a *App, _ context.Context, arg string) bool { a.addStep(arg); return false },
	"/done":       func(a *App, _ context.Context, _ string) bool { a.state.CompleteCurrentStep(); return false },
	"/next":       func(a *App, _ context.Context, _ string) bool { a.state.CompleteCurrentStep(); return false },
	"/clearsteps": func(a *App, _ context.Context, _ string) bool { a.clearSteps(); return false },
	"/focus":      func(a *App, _ context.Context, arg string) bool { a.state.StartFocus(time.Now(), arg); return false },
	"/park":       func(a *App, _ context.Context, arg string) bool { a.parkThought(arg); return false },
	"/capture":    func(a *App, _ context.Context, arg string) bool { a.parkThought(arg); return false },
	"/parked":     func(a *App, _ context.Context, _ string) bool { a.showParked(); return false },
	"/allow": func(a *App, ctx context.Context, _ string) bool {
		a.decideOpenCard(ctx, port.VerdictAllowOnce)
		return false
	},
	"/deny": func(a *App, ctx context.Context, _ string) bool {
		a.decideOpenCard(ctx, port.VerdictDeny)
		return false
	},
	"/stop": func(a *App, ctx context.Context, _ string) bool { a.stopCurrentTask(ctx); return false },
	"/bot":  func(a *App, ctx context.Context, arg string) bool { a.switchBotArg(ctx, arg); return false },
	"/new":  func(a *App, ctx context.Context, arg string) bool { a.createNewBot(ctx, arg); return false },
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

	watchWG sync.WaitGroup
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
		client: opts.Client,
		state: NewState(StateConfig{
			Theme:   opts.Theme,
			NoColor: opts.NoColor,
			Calm:    opts.Calm,
		}),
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
	defer func() {
		cancel()
		a.stopWatches()
	}()

	if err := a.Bootstrap(ctx); err != nil {
		return err
	}

	cleanupTerm, isRaw := a.enterTerminal()
	defer cleanupTerm()

	rawCh := make(chan []byte, 32)
	var inputWG sync.WaitGroup
	inputWG.Go(func() { a.readInput(ctx, rawCh) })

	a.draw(isRaw)

	return a.eventLoop(ctx, rawCh, isRaw)
}

func (a *App) enterTerminal() (func(), bool) {
	restore, isRaw := enableRawMode(a.inFD)
	a.state.Width, a.state.Height = termSize(a.outFD)

	if !isRaw {
		return restore, false
	}

	_, _ = io.WriteString(a.out, "\x1b[?1049h\x1b[?25l")

	return func() {
		_, _ = io.WriteString(a.out, "\x1b[?25h\x1b[?1049l\x1b[0m")
		restore()
	}, true
}

type loopChannels struct {
	rawCh      <-chan []byte
	resizeCh   <-chan os.Signal
	minuteTick *time.Ticker
	escTimer   *time.Timer
	decoder    KeyDecoder
	isRaw      bool
}

func (a *App) eventLoop(ctx context.Context, rawCh <-chan []byte, isRaw bool) error {
	resizeCh := make(chan os.Signal, 1)
	stopResize := notifyResize(resizeCh)
	defer stopResize()

	minuteTick := time.NewTicker(time.Minute)
	defer minuteTick.Stop()

	escTimer := time.NewTimer(time.Hour)
	escTimer.Stop()
	defer escTimer.Stop()

	lc := &loopChannels{
		rawCh:      rawCh,
		resizeCh:   resizeCh,
		minuteTick: minuteTick,
		escTimer:   escTimer,
		isRaw:      isRaw,
	}

	for !a.stepLoop(ctx, lc) {
	}

	return nil
}

func (a *App) stepLoop(ctx context.Context, lc *loopChannels) bool {
	select {
	case <-ctx.Done():
		return true
	case <-lc.resizeCh:
		a.state.Width, a.state.Height = termSize(a.outFD)
		a.draw(lc.isRaw)

		return false
	case <-lc.minuteTick.C:
		a.redrawIfTimedSurface(lc.isRaw)

		return false
	case bev := <-a.events:
		a.state.ApplyEvent(bev.botID, bev.env)
		a.draw(lc.isRaw)

		return false
	case <-lc.escTimer.C:
		return a.applyKeys(ctx, lc.decoder.FlushEscape(), lc.isRaw)
	case chunk, ok := <-lc.rawCh:
		return a.onInputChunk(ctx, lc, chunk, ok)
	}
}

func (a *App) onInputChunk(ctx context.Context, st *loopChannels, chunk []byte, ok bool) bool {
	if !ok {
		_ = a.applyKeys(ctx, st.decoder.FlushEscape(), st.isRaw)

		return true
	}

	if a.applyKeys(ctx, st.decoder.Feed(chunk), st.isRaw) {
		return true
	}

	if st.decoder.HasPending() {
		st.escTimer.Reset(escapeFlushDelay)
	} else {
		st.escTimer.Stop()
	}

	return false
}

func (a *App) applyKeys(ctx context.Context, events []KeyEvent, isRaw bool) bool {
	for _, kev := range events {
		if a.HandleKey(ctx, kev) {
			return true
		}
		a.draw(isRaw)
	}

	return false
}

func (a *App) redrawIfTimedSurface(isRaw bool) {
	cur := a.state.CurrentBot()
	if a.state.Focus != nil || (cur != nil && len(cur.Approvals) > 0) {
		a.draw(isRaw)
	}
}

func (a *App) readInput(ctx context.Context, out chan<- []byte) {
	defer close(out)

	buf := make([]byte, 256)
	for {
		n, err := a.in.Read(buf)
		if n > 0 && !sendRawChunk(ctx, out, buf[:n]) {
			return
		}
		if err != nil {
			return
		}
	}
}

func sendRawChunk(ctx context.Context, out chan<- []byte, data []byte) bool {
	copied := append([]byte(nil), data...)
	select {
	case out <- copied:
		return true
	case <-ctx.Done():
		return false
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
	case KeyEnter:
		return a.submitDraft(ctx)
	case KeyRune:
		a.state.Draft = append(a.state.Draft, ev.Rune)
	default:
		if act, ok := keyActions[ev.Kind]; ok {
			act(a, ctx)
		}
	}

	return false
}

func (a *App) toggleQuietMode(_ context.Context) {
	a.state.QuietMode = !a.state.QuietMode
	if a.state.QuietMode {
		a.state.Notice = "Quiet mode on: bot rail hidden for reduced visual clutter."
	} else {
		a.state.Notice = "Quiet mode off: bot rail shown."
	}
}

func (a *App) cycleTheme(_ context.Context) {
	a.state.Theme = NextTheme(a.state.Theme)
	a.state.Notice = "Switched calm palette to " + string(a.state.Theme) + "."
}

func (a *App) submitDraft(ctx context.Context) bool {
	text := strings.TrimSpace(string(a.state.Draft))
	if text == "" {
		a.state.Draft = nil

		return false
	}

	if strings.HasPrefix(text, "/") {
		a.state.Draft = nil

		return a.runSlashCommand(ctx, text)
	}

	cur := a.state.CurrentBot()
	if cur == nil {
		a.state.Notice = "No bot selected yet. Create one with /new <name>."

		return false
	}

	taskID, err := a.client.PostMessage(ctx, cur.Bot.ID, text)
	if err != nil {
		a.state.Notice = "Could not send message: " + SanitizeText(err.Error())

		return false
	}

	a.state.Draft = nil
	cur.Task = taskID
	a.state.ScrollFromEnd = 0
	a.state.Notice = "Message sent to " + SanitizeText(cur.Bot.Name) + "."

	return false
}

func (a *App) runSlashCommand(ctx context.Context, raw string) bool {
	cmd, arg, _ := strings.Cut(strings.TrimSpace(raw), " ")
	arg = strings.TrimSpace(arg)

	if handler, ok := slashCommands[strings.ToLower(cmd)]; ok {
		return handler(a, ctx, arg)
	}

	a.state.Notice = "Unknown command " + SanitizeText(cmd) + ". Type /help for options."

	return false
}

func (a *App) showHelp() {
	a.state.Notice = "Commands: /step <act>, /done, /clearsteps, /focus [min], /park <note>, /parked, /allow, /deny, /stop, /bot <n>, /new <name>, /theme [name], /quiet, /quit"
}

func (a *App) clearSteps() {
	a.state.Steps = nil
	a.state.Notice = "Cleared Focus Dock micro-steps."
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

	a.state.Steps = append(a.state.Steps, MicroStep{Text: SanitizeText(arg)})
	a.state.Notice = fmt.Sprintf("Added micro-step (%d total).", len(a.state.Steps))
}

func (a *App) parkThought(arg string) {
	if arg == "" {
		a.state.Notice = "Usage: /park <fleeting thought to hold safely>"

		return
	}

	a.state.ParkedThoughts = append(a.state.ParkedThoughts, SanitizeText(arg))
	a.state.Notice = fmt.Sprintf("Parked safely (%d saved). Keep going with your current step.", len(a.state.ParkedThoughts))
}

func (a *App) showParked() {
	if len(a.state.ParkedThoughts) == 0 {
		a.state.Notice = "No parked thoughts right now. Use /park <note> whenever a tangent pops up."

		return
	}

	a.state.Notice = "Parked: " + strings.Join(a.state.ParkedThoughts, " | ")
}

func (a *App) switchBotArg(ctx context.Context, arg string) {
	if n, err := strconv.Atoi(arg); err == nil && n >= 1 && n <= len(a.state.Bots) {
		a.selectBot(ctx, n-1)

		return
	}

	for i, b := range a.state.Bots {
		if strings.EqualFold(b.Bot.Name, arg) {
			a.selectBot(ctx, i)

			return
		}
	}

	a.state.Notice = "No bot matched " + SanitizeText(arg) + "."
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
		a.state.Notice = "Cannot create bot: " + SanitizeText(err.Error())

		return
	}

	if bots, err := a.client.ListBots(ctx); err == nil {
		a.state.SetBots(bots)
		a.switchBotArg(ctx, created.Name)
		a.syncWatches(ctx)
	}
	a.state.Notice = "Created bot " + SanitizeText(created.Name) + "."
}

func (a *App) decideOpenCard(ctx context.Context, verdict port.Verdict) {
	cur := a.state.CurrentBot()
	if cur == nil || len(cur.Approvals) == 0 {
		a.state.Notice = "No approval card is waiting right now."

		return
	}

	card := cur.Approvals[0].Card
	if err := a.client.DecideApproval(ctx, card.ID, verdict); err != nil {
		a.state.Notice = "Decision failed: " + SanitizeText(err.Error())

		return
	}

	a.state.Notice = "Sent decision (" + string(verdict) + ") for " + SanitizeText(string(card.Tool)) + "."
}

func (a *App) stopCurrentTask(ctx context.Context) {
	cur := a.state.CurrentBot()
	if cur == nil || cur.Task == "" {
		a.state.Notice = "No active task to stop."

		return
	}

	if err := a.client.StopTask(ctx, cur.Task); err != nil {
		a.state.Notice = "Could not stop task: " + SanitizeText(err.Error())

		return
	}

	a.state.Notice = "Requested stop for task on " + SanitizeText(cur.Bot.Name) + "."
}

const maxWatchedBots = 32

func (a *App) selectBot(ctx context.Context, index int) {
	a.state.SelectBot(index)
	a.ensureSelectedWatch(ctx)
}

func (a *App) ensureSelectedWatch(ctx context.Context) {
	cur := a.state.CurrentBot()
	if cur == nil {
		return
	}

	a.acquireWatch(ctx, cur.Bot.ID, cur.LastSeq, true)
}

func (a *App) acquireWatch(ctx context.Context, id port.BotID, lastSeq int64, force bool) {
	a.watchMu.Lock()
	defer a.watchMu.Unlock()

	if _, exists := a.watched[id]; exists {
		return
	}

	if len(a.watched) >= maxWatchedBots {
		if !force {
			return
		}

		victim, ok := a.evictionVictimLocked(id)
		if !ok {
			return
		}

		cancel := a.watched[victim]
		cancel()
		delete(a.watched, victim)
	}

	wctx, cancel := context.WithCancel(ctx)
	a.watched[id] = cancel
	a.watchWG.Go(func() { a.watchLoop(wctx, id, lastSeq) })
}

// +checklocks:a.watchMu
func (a *App) evictionVictimLocked(selected port.BotID) (port.BotID, bool) {
	watched := a.watched

	for _, b := range slices.Backward(a.state.Bots) {
		id := b.Bot.ID
		if id == selected {
			continue
		}

		if _, exists := watched[id]; exists {
			return id, true
		}
	}

	var victim port.BotID
	for id := range watched {
		if id == selected {
			continue
		}

		if victim == "" || id < victim {
			victim = id
		}
	}

	return victim, victim != ""
}

func (a *App) syncWatches(ctx context.Context) {
	a.ensureSelectedWatch(ctx)

	for _, b := range a.state.Bots {
		a.acquireWatch(ctx, b.Bot.ID, b.LastSeq, false)
	}
}

func (a *App) stopWatches() {
	a.watchMu.Lock()
	for id, cancel := range a.watched {
		cancel()
		delete(a.watched, id)
	}
	a.watchMu.Unlock()
	a.watchWG.Wait()
}

func (a *App) watchLoop(ctx context.Context, botID port.BotID, initialAfter int64) {
	after := initialAfter
	retryTimer := time.NewTimer(2 * time.Second)
	retryTimer.Stop()
	defer retryTimer.Stop()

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

		retryTimer.Reset(2 * time.Second)
		select {
		case <-ctx.Done():
			return
		case <-retryTimer.C:
		}
	}
}
