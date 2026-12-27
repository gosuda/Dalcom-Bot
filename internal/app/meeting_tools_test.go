package app_test

import (
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"unicode/utf8"

	"gosuda.org/dalbang/internal/app"
	"gosuda.org/dalbang/internal/fake/channels"
	"gosuda.org/dalbang/internal/fake/model"
	"gosuda.org/dalbang/internal/port"
)

// TestMeetingReads_openNoBrowser: read_captions, a read no card guards,
// and leave_meeting only connect to a browser that runs: with none, each
// says the browser is in no meeting at once and opens no browser, whether
// the computer sleeps or is awake.
func TestMeetingReads_openNoBrowser(t *testing.T) {
	for _, awake := range []bool{false, true} {
		name := map[bool]string{false: "asleep", true: "awake"}[awake]

		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := &guestBrowser{startsIn: -1}
				b := newBotsOn(t, g.exec, port.ComputerFunctions, app.Agent{Browsers: g, Channels: app.Channels{Meetings: unopenedMeetings{g, &channels.Meetings{}}}})

				if awake {
					if _, err := b.app.WakeComputer(t.Context(), b.p); err != nil {
						t.Fatalf("WakeComputer: %v", err)
					}
				}

				b.model.Script(
					model.Calls(model.Call("call-1", "read_captions", map[string]any{}), model.Call("call-2", "leave_meeting", map[string]any{})),
					model.Text("No meeting."),
				)
				b.post("What did they say?")
				synctest.Wait()

				for _, id := range []port.ToolCallID{"call-1", "call-2"} {
					if res, ok := lastResult(b.transcript(), id); !ok || !res.Failed || !strings.Contains(resultText(res), "no meeting") {
						t.Errorf("%s gave %+v, want a failure that says the browser is in no meeting", id, res)
					}
				}

				if n := len(g.launched()); n != 0 {
					t.Errorf("the browser was opened %d times, want none", n)
				}
			})
		})
	}
}

// TestJoinMeeting_oneJoinAtATime: two tasks of one account that join at
// once share the computer's browser: one joins, and the other is refused
// at once instead of opening a second meeting tab.
func TestJoinMeeting_oneJoinAtATime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const meet = "https://meet.google.com/abc-defg-hij"

		c := newChans(t)
		join := model.Calls(model.Call("call-join", "join_meeting", map[string]string{"url": meet}))
		c.model.Script(join, join, model.Text("Done."), model.Text("Done."))
		c.meetings.Hold()
		c.postToBots(2, "Join the standup")
		synctest.Wait()

		for _, card := range c.cards() {
			c.allow(card)
		}

		synctest.Wait()
		c.meetings.Release()
		synctest.Wait()

		if joined := c.meetings.Joined(); len(joined) != 1 {
			t.Errorf("joins %+v, want one", joined)
		}
	})
}

// captioningPage is a browser one of whose tabs is the meeting's, which a
// fill reaches when a person has brought that tab to the front: the captions
// show each value filled into the meeting tab, and a tab beside it, which the
// fill reaches instead, leaves them alone.
type captioningPage struct {
	*tabbedBrowser

	meetings *channels.Meetings
	meeting  port.TabID
}

func (p captioningPage) DialBrowser(context.Context, port.GuestDialer) (port.Browser, error) {
	return p, nil
}

func (p captioningPage) FillForm(ctx context.Context, req port.FillRequest) error {
	tab, err := p.ActiveTab(ctx)
	if err != nil {
		return err
	}

	if err := p.tabbedBrowser.FillForm(ctx, req); err != nil || tab.ID != p.meeting {
		return err
	}

	for _, field := range req.Fields {
		_ = field.Value.Use(func(v []byte) error {
			p.meetings.Say("Page", "You typed "+string(v))

			return nil
		})
	}

	return nil
}

// newCaptioningBots returns bots whose browser has the payment tab, in
// front, and the meeting's tab behind it unless inFront, and whose meeting
// says Good morning. It returns the browser too, for a person's moves.
func newCaptioningBots(t *testing.T, inFront bool) (*bots, *tabbedBrowser) {
	t.Helper()

	b, browser, _ := newCaptioningRig(t, inFront)

	return b, browser
}

// newCaptioningRig is newCaptioningBots that returns the meeting too, for a
// test that makes it say more.
func newCaptioningRig(t *testing.T, inFront bool) (*bots, *tabbedBrowser, *channels.Meetings) {
	t.Helper()

	browser, payTab := newTabbedBrowser()
	meetingTab := browser.open("https://meet.google.com/abc-defg-hij")

	if !inFront {
		browser.show(payTab)
	}

	meetings := &channels.Meetings{Tab: meetingTab}
	page := captioningPage{tabbedBrowser: browser, meetings: meetings, meeting: meetingTab}
	meetings.Say("Ada", "Good morning")

	return newBotsOn(t, nil, port.ComputerFunctions, app.Agent{Browsers: page, Channels: app.Channels{Meetings: meetings}}), browser, meetings
}

var joinStandup = model.Call("call-join", "join_meeting", map[string]string{"url": "https://meet.google.com/abc-defg-hij"})

// TestReadCaptions_heldPageKeepsAShortValue: the captions are page text,
// so they read as usual before a fill, and once a fill writes a value too
// short to mask into the meeting tab, read_captions refuses as the browser
// tool does, and the model never sees the value the captions echo.
func TestReadCaptions_heldPageKeepsAShortValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newCaptioningBots(t, true)
		code := "980"
		b.addItem(visa(code, "12/30"))

		before := model.Call("call-before", "read_captions", map[string]any{})
		fill := model.Call("call-fill", "fill_form", fillVisa)
		after := model.Call("call-after", "read_captions", map[string]any{})
		b.model.Script(model.Calls(joinStandup), model.Calls(before), model.Calls(fill), model.Calls(after), model.Text("Done."))

		b.post("Join the standup and pay with the Visa")
		b.allowAsAsked()

		wantResult(t, b, before.ID, "Ada: Good morning")

		if res, _ := lastResult(b.transcript(), after.ID); !res.Failed {
			t.Errorf("read_captions after the fill answered %q, want it refused while the captions may show the code", resultText(res))
		}

		wantModelNeverSaw(t, b, code)
	})
}

// TestReadCaptions_masksBeforeItCuts: read_captions masks a line's speaker
// and text and only then cuts them to the 256 and 4,096 bytes it shows, so a
// vault value across one of those cuts shows no part of itself; a line the
// browser cut shows nothing within the scrubber's margin of its end, where a
// value that cut split could stand.
func TestReadCaptions_masksBeforeItCuts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const speakerCap, textCap = 256, 4096

		b, _, meetings := newCaptioningRig(t, true)
		secret := rand.Text()
		b.addItem(secureValue("Team password", "https://example.com", secret))

		filler := func(n int) string { return strings.Repeat("a", n) }

		meetings.SayLine(port.Caption{Speaker: "Ana", Text: port.UntrustedText(filler(textCap-10) + secret + " and more")})
		meetings.SayLine(port.Caption{Speaker: port.UntrustedText(filler(speakerCap-10) + secret), Text: "Hello"})
		meetings.SayLine(port.Caption{Speaker: "Ben", Text: port.UntrustedText(filler(1000) + secret[:len(secret)-1]), TextCut: true})

		read := model.Call("call-read", "read_captions", map[string]any{})
		b.model.Script(model.Calls(joinStandup), model.Calls(read), model.Text("Done."))
		b.post("Join the standup and read it")
		b.allowAsAsked()

		res, _ := lastResult(b.transcript(), read.ID)
		got := strings.Split(strings.TrimRight(resultText(res), "\n"), "\n")
		want := []string{
			"[1] Ada: Good morning",
			"[2] Ana: " + filler(textCap-10),
			"[3] " + filler(speakerCap-10) + ": Hello",
			"[4] Ben:",
		}

		for i := range got {
			got[i] = strings.TrimRight(got[i], " ")
		}

		if !slices.Equal(got, want) {
			t.Errorf("read_captions shows %d lines %q, want the lines cut before the value each holds", len(got), got)
		}

		if strings.Contains(resultText(res), secret[:12]) {
			t.Error("read_captions shows the start of the value")
		}
	})
}

// TestReadCaptions_heldMeetingTabStaysHeldWhenAnotherTabNavigates: the
// captions are those of the meeting tab, so a fill that reached it holds
// them until the tab closes. A tab beside it that navigates to another site,
// with the meeting tab behind it, lifts nothing.
func TestReadCaptions_heldMeetingTabStaysHeldWhenAnotherTabNavigates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, browser := newCaptioningBots(t, true)
		code := "189"
		b.addItem(visa(code, "01/29"))

		b.model.Script(model.Calls(joinStandup), model.Calls(model.Call("call-fill", "fill_form", fillVisa)), model.Text("Joined and paid."))
		b.post("Join the standup and pay with the Visa")
		b.allowAsAsked()

		decided := len(b.cards())

		browser.open("https://example.com/")

		away := model.Call("call-away", "browser", map[string]string{"action": "navigate", "url": "https://example.org/"})
		after := model.Call("call-after", "read_captions", map[string]any{})
		b.model.Script(model.Calls(away), model.Calls(after), model.Text("Done."))
		b.post("Open example.org, then read the captions")
		b.allowAsAskedAfter(decided)

		wantResult(t, b, away.ID, "URL: https://example.org/")

		if res, _ := lastResult(b.transcript(), after.ID); !res.Failed {
			t.Errorf("read_captions after another tab navigated answered %q, want it refused: the meeting tab is held", resultText(res))
		}

		wantModelNeverSaw(t, b, code)
	})
}

// TestReadCaptions_meetingTabBehindTheFilledTabIsHeld: the captions are those
// of the meeting tab, and a fill of a short value into the payment tab holds
// every tab the browser lists after it, since its submit could have shown the
// value in any of them. The meeting tab behind the payment tab is held too, so
// read_captions is refused although the fill never wrote into that tab.
func TestReadCaptions_meetingTabBehindTheFilledTabIsHeld(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newCaptioningBots(t, false)
		code := "901"
		b.addItem(visa(code, "09/31"))

		fill := model.Call("call-fill", "fill_form", fillVisa)
		after := model.Call("call-after", "read_captions", map[string]any{})
		b.model.Script(model.Calls(joinStandup), model.Calls(fill), model.Calls(after), model.Text("Done."))

		b.post("Join the standup and pay with the Visa")
		b.allowAsAsked()

		if res, _ := lastResult(b.transcript(), after.ID); !res.Failed {
			t.Errorf("read_captions after the fill answered %q, want it refused: the meeting tab was open when the fill returned", resultText(res))
		}

		wantModelNeverSaw(t, b, code)
	})
}

// TestReadCaptions_checkpointThatNamesNoTabHoldsTheMeetingTab: a checkpoint
// saved before tabs were kept names the sites of a fill and no tab, so the
// computer it restores holds every tab it has open, the meeting's among
// them. The captions list no tab, so they are refused while nothing has
// listed the tabs, and once the browser tool has, the meeting tab that it
// listed stays held, so they stay refused until that tab closes.
func TestReadCaptions_checkpointThatNamesNoTabHoldsTheMeetingTab(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, _ := newCaptioningBots(t, false)
		b.wake(b.p)
		saveAsLegacy(t, b)

		first := model.Call("call-first", "read_captions", map[string]any{})
		b.model.Script(model.Calls(joinStandup), model.Calls(first), model.Text("Done."))
		b.post("Join the standup and read the captions")
		b.allowAsAsked()

		decided := len(b.cards())

		listing := model.Call("call-listing", "browser", map[string]string{"action": "read_page"})
		b.model.Script(model.Calls(listing), model.Text("Read."))
		b.post("What does the tab in front show?")
		b.allowAsAskedAfter(decided)

		decided = len(b.cards())

		second := model.Call("call-second", "read_captions", map[string]any{})
		b.model.Script(model.Calls(second), model.Text("Done."))
		b.post("Read the captions again")
		b.allowAsAskedAfter(decided)

		for _, id := range []port.ToolCallID{first.ID, listing.ID, second.ID} {
			if res, _ := lastResult(b.transcript(), id); !res.Failed {
				t.Errorf("call %s answered %q, want it refused: the checkpoint named no tab, so every tab is held", id, resultText(res))
			}
		}

		wantModelNeverSaw(t, b, "Good morning")
	})
}

// TestJoinMeeting_fitsTheBotName: a bot name may run past the
// MaxMeetingNameRunes a meeting takes, so the bot joins as the name cut to
// fit, and a name that fits joins whole.
func TestJoinMeeting_fitsTheBotName(t *testing.T) {
	for _, tc := range []struct{ name, joinsAs string }{
		{strings.Repeat("달", port.MaxMeetingNameRunes+1), strings.Repeat("달", port.MaxMeetingNameRunes)},
		{strings.Repeat("방", port.MaxMeetingNameRunes), strings.Repeat("방", port.MaxMeetingNameRunes)},
	} {
		t.Run(strconv.Itoa(utf8.RuneCountInString(tc.name)), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := newChans(t)
				if _, err := c.app.UpdateBot(t.Context(), c.p, c.bot.ID, port.BotSettings{Name: tc.name, Model: testModel}); err != nil {
					t.Fatalf("UpdateBot: %v", err)
				}

				c.model.Script(model.Calls(model.Call("call-join", "join_meeting", map[string]string{"url": "https://meet.google.com/abc-defg-hij"})), model.Text("Joined."))
				c.post("Join the standup")
				c.allowAsAsked()

				if joined := c.meetings.Joined(); len(joined) != 1 || joined[0].Name != tc.joinsAs {
					t.Errorf("joins %+v, want one as %q", joined, tc.joinsAs)
				}
			})
		})
	}
}

// TestMeeting_otherBotCannotReadOrLeave: a meeting joined by one bot of an
// account cannot be read with read_captions or left by another bot of the
// same account.
func TestMeeting_otherBotCannotReadOrLeave(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const meet = "https://meet.google.com/abc-defg-hij"

		c := newChans(t)
		c.meetings.Say("Ada", "Confidential update")

		otherBot, err := c.app.CreateBot(t.Context(), c.p, port.BotSettings{Name: "Other", Model: testModel})
		if err != nil {
			t.Fatalf("CreateBot: %v", err)
		}

		c.model.Script(model.Calls(model.Call("call-join", "join_meeting", map[string]string{"url": meet})), model.Text("Joined."))
		c.post("Join the standup")
		c.allowAsAsked()

		read := model.Call("call-read", "read_captions", map[string]any{})
		leave := model.Call("call-leave", "leave_meeting", map[string]any{})
		c.model.Script(model.Calls(read, leave), model.Text("Refused."))

		if _, err := c.app.PostMessage(t.Context(), c.p, otherBot.ID, port.ChatMessage{Text: "Read the standup"}); err != nil {
			t.Fatalf("PostMessage: %v", err)
		}
		synctest.Wait()

		if in, _ := c.meetings.In(); !in {
			t.Error("the meeting was left by another bot, want it still open for the joining bot")
		}

		for _, req := range c.model.Requests() {
			for _, msg := range req.Transcript {
				if strings.Contains(resultTextOf(msg), "Confidential update") {
					t.Error("another bot read the joining bot's captions")
				}
			}
		}
	})
}

// joinDuringRead stages TestReadCaptions_joinDuringReadCannotHandOverTheMeeting:
// one bot joins, its read is held in the browser while the other bot tries to
// join, and after the read ends the other bot joins and reads for itself.
type joinDuringRead struct {
	t     *testing.T
	c     *chans
	other port.Bot
	readA port.ToolCall
}

const (
	firstMeetingURL = "https://meet.google.com/abc-defg-hij"
	otherMeetingURL = "https://meet.google.com/xyz-pqrs-tuv"
)

func newJoinDuringRead(t *testing.T) *joinDuringRead {
	t.Helper()

	c := newChans(t)
	c.meetings.Say("Ada", "First meeting")

	other, err := c.app.CreateBot(t.Context(), c.p, port.BotSettings{Name: "Other", Model: testModel})
	if err != nil {
		t.Fatalf("CreateBot: %v", err)
	}

	return &joinDuringRead{t: t, c: c, other: other}
}

func (s *joinDuringRead) otherTranscript() []port.Message {
	s.t.Helper()

	var msgs []port.Message

	s.c.read(func(ctx context.Context, tx port.RepoTx) error {
		var err error

		msgs, err = tx.Transcript(ctx, s.other.ID)

		return err
	})

	return msgs
}

func (s *joinDuringRead) joinFirstMeeting() {
	s.t.Helper()

	s.c.model.Script(model.Calls(model.Call("call-join-a", "join_meeting", map[string]string{"url": firstMeetingURL})), model.Text("Joined."))
	s.c.post("Join the standup")
	s.c.allowAsAsked()
}

func (s *joinDuringRead) startHeldRead() {
	s.t.Helper()

	s.c.meetings.HoldCaptions()

	s.readA = model.Call("call-read-a", "read_captions", map[string]any{})
	s.c.model.Script(model.Calls(s.readA))

	decided := len(s.c.cards())

	s.c.post("Read the captions")
	s.c.allowAsAskedAfter(decided)
}

func (s *joinDuringRead) endMeetingDuringRead() {
	s.t.Helper()

	m, err := s.c.meetings.DialMeeting(s.t.Context(), nil)
	if err != nil {
		s.t.Fatalf("DialMeeting: %v", err)
	}

	if err := m.LeaveMeeting(s.t.Context()); err != nil {
		s.t.Fatalf("LeaveMeeting: %v", err)
	}

	if err := m.Close(); err != nil {
		s.t.Fatalf("Close: %v", err)
	}
}

func (s *joinDuringRead) joinDuringReadIsRefused() {
	s.t.Helper()

	joinB := model.Call("call-join-b", "join_meeting", map[string]string{"url": otherMeetingURL})
	s.c.model.Script(model.Calls(joinB), model.Text("Refused."), model.Text("Read."))

	decided := len(s.c.cards())

	if _, err := s.c.app.PostMessage(s.t.Context(), s.c.p, s.other.ID, port.ChatMessage{Text: "Join the other meeting"}); err != nil {
		s.t.Fatalf("PostMessage: %v", err)
	}

	s.c.allowAsAskedAfter(decided)

	if joined := s.c.meetings.Joined(); len(joined) != 1 {
		s.t.Errorf("joins %+v, want only the first bot's join while its read is under way", joined)
	}

	if res, ok := lastResult(s.otherTranscript(), joinB.ID); !ok || !res.Failed {
		s.t.Errorf("join during the read answered %+v, want it refused", res)
	}
}

func (s *joinDuringRead) releaseHeldRead() {
	s.t.Helper()

	s.c.meetings.ReleaseCaptions()
	synctest.Wait()

	if res, ok := lastResult(s.c.transcript(), s.readA.ID); !ok || !res.Failed {
		s.t.Errorf("read answered %+v, want it failed: the browser meeting ended during it", res)
	}
}

func (s *joinDuringRead) otherBotJoinsAndReads() {
	s.t.Helper()

	s.c.meetings.Say("Ben", "Second meeting")

	joinB2 := model.Call("call-join-b2", "join_meeting", map[string]string{"url": otherMeetingURL})
	readB := model.Call("call-read-b", "read_captions", map[string]any{})
	s.c.model.Script(model.Calls(joinB2), model.Calls(readB), model.Text("Done."))

	decided := len(s.c.cards())

	if _, err := s.c.app.PostMessage(s.t.Context(), s.c.p, s.other.ID, port.ChatMessage{Text: "Join and read"}); err != nil {
		s.t.Fatalf("PostMessage: %v", err)
	}

	s.c.allowAsAskedAfter(decided)

	if joined := s.c.meetings.Joined(); len(joined) != 2 || joined[1].URL != otherMeetingURL {
		s.t.Errorf("joins %+v, want the other bot's join after the read ended", joined)
	}

	if res, ok := lastResult(s.otherTranscript(), readB.ID); !ok || res.Failed || !strings.Contains(resultText(res), "Second meeting") {
		s.t.Errorf("other bot's read after its join answered %+v, want the second meeting's captions", res)
	}
}

func (s *joinDuringRead) firstBotRefusedAfterHandoff() {
	s.t.Helper()

	readA2 := model.Call("call-read-a2", "read_captions", map[string]any{})
	leaveA := model.Call("call-leave-a", "leave_meeting", map[string]any{})
	s.c.model.Script(model.Calls(readA2, leaveA), model.Text("Refused."))

	decided := len(s.c.cards())

	s.c.post("Read and leave the meeting")
	s.c.allowAsAskedAfter(decided)

	for _, id := range []port.ToolCallID{readA2.ID, leaveA.ID} {
		if res, ok := lastResult(s.c.transcript(), id); !ok || !res.Failed {
			s.t.Errorf("call %s answered %+v, want refused for another bot's meeting", id, res)
		}
	}

	if in, _ := s.c.meetings.In(); !in {
		s.t.Error("the meeting was left by another bot, want it still open for the joining bot")
	}

	for _, msg := range s.c.transcript() {
		if strings.Contains(resultTextOf(msg), "Second meeting") {
			s.t.Error("the first bot received the second bot's captions")
		}
	}
}

// TestReadCaptions_joinDuringReadCannotHandOverTheMeeting: while one bot's
// read_captions is in the browser, another bot's join_meeting is refused
// rather than handing it the meeting mid-read. Once the read ends the
// other bot can join and read as the meeting's bot, and the first bot is
// then refused.
func TestReadCaptions_joinDuringReadCannotHandOverTheMeeting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := newJoinDuringRead(t)
		s.joinFirstMeeting()
		s.startHeldRead()
		s.endMeetingDuringRead()
		s.joinDuringReadIsRefused()
		s.releaseHeldRead()
		s.otherBotJoinsAndReads()
		s.firstBotRefusedAfterHandoff()
	})
}

// TestReadCaptions_duringJoinRefusedThenAdmitted: while one bot's
// join_meeting is in the browser, another bot's read_captions is refused
// at once instead of waiting for the join to finish, and the joining bot
// reads the captions once its join completes.
func TestReadCaptions_duringJoinRefusedThenAdmitted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const meet = "https://meet.google.com/abc-defg-hij"

		c := newChans(t)
		c.meetings.Say("Ada", "First meeting")

		otherBot, err := c.app.CreateBot(t.Context(), c.p, port.BotSettings{Name: "Other", Model: testModel})
		if err != nil {
			t.Fatalf("CreateBot: %v", err)
		}

		c.meetings.Hold()

		joinA := model.Call("call-join-a", "join_meeting", map[string]string{"url": meet})
		c.model.Script(model.Calls(joinA))
		decided := len(c.cards())
		c.post("Join the standup")
		c.allowAsAskedAfter(decided)

		readDuring := model.Call("call-read-during", "read_captions", map[string]any{})
		c.model.Script(model.Calls(readDuring), model.Text("Read."), model.Text("Joined."))
		decided = len(c.cards())
		if _, err := c.app.PostMessage(t.Context(), c.p, otherBot.ID, port.ChatMessage{Text: "Read the standup"}); err != nil {
			t.Fatalf("PostMessage: %v", err)
		}

		c.allowAsAskedAfter(decided)

		var otherMsgs []port.Message

		c.read(func(ctx context.Context, tx port.RepoTx) error {
			var err error

			otherMsgs, err = tx.Transcript(ctx, otherBot.ID)

			return err
		})

		if res, ok := lastResult(otherMsgs, readDuring.ID); !ok || !res.Failed || !strings.Contains(resultText(res), "using the computer's meeting") {
			t.Errorf("read during the join answered %+v, want a conflict refusal at once", res)
		}

		c.meetings.Release()
		synctest.Wait()

		readAfter := model.Call("call-read-after", "read_captions", map[string]any{})
		c.model.Script(model.Calls(readAfter), model.Text("Read."))
		decided = len(c.cards())
		c.post("Read the captions")
		c.allowAsAskedAfter(decided)

		if res, ok := lastResult(c.transcript(), readAfter.ID); !ok || res.Failed || !strings.Contains(resultText(res), "First meeting") {
			t.Errorf("joining bot's read after its join answered %+v, want the meeting's captions", res)
		}
	})
}

// TestMeeting_stoppingTaskLeavesMeeting: stopping a task whose bot joined a
// meeting leaves the meeting automatically rather than leaving the bot
// attending after the person stopped it.
func TestMeeting_stoppingTaskLeavesMeeting(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const meet = "https://meet.google.com/abc-defg-hij"

		c := newChans(t)
		c.meetings.Say("Ada", "Standup started")
		join := model.Call("call-join", "join_meeting", map[string]string{"url": meet})
		read := model.Call("call-read", "read_captions", map[string]any{})
		nextCard := model.Call("call-shell", "shell", map[string]string{"command": "echo notes"})
		c.model.Script(model.Calls(join), model.Calls(read), model.Calls(nextCard), model.Text("Done."))

		taskID := c.post("Join and browse")
		synctest.Wait()
		for _, card := range c.cards() {
			c.allow(card)
		}
		synctest.Wait()

		if in, _ := c.meetings.In(); !in {
			t.Fatal("expected the bot to be in the meeting before StopTask")
		}

		if err := c.app.StopTask(t.Context(), c.p, taskID); err != nil {
			t.Fatalf("StopTask: %v", err)
		}
		synctest.Wait()

		if in, _ := c.meetings.In(); in {
			t.Error("the browser stayed in the meeting after the joining bot's task was stopped")
		}
	})
}
