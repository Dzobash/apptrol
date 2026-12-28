package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/audio/pulse"
	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/launcher"
	"github.com/Dzobash/apptrol/internal/mixer"
)

func TestOSD12_TextOfEachOutcome(t *testing.T) {
	mute := func(kind mixer.FeedbackKind, typ mixer.TargetKind, muted, confirmed bool) mixer.Feedback {
		return mixer.Feedback{Kind: kind, Name: "X", Type: typ.String(), Muted: muted, Confirmed: confirmed}
	}
	for _, tc := range []struct {
		name           string
		f              mixer.Feedback
		event          desktop.OSDEvent
		named, generic string
	}{
		{"volume", mixer.Feedback{Kind: mixer.FeedbackVolume, Name: "X", Percent: 150}, desktop.OSDVolume, "X: 150 %", "Volume: 150 %"},
		{"unmuted 0 % (OSD-14)", mixer.Feedback{Kind: mixer.FeedbackVolume, Name: "X"}, desktop.OSDVolume, "X: 0 %", "Volume: 0 %"},
		{"muted", mute(mixer.FeedbackMute, mixer.App, true, true), desktop.OSDMute, "X: muted", "Muted"},
		{"mute not confirmed", mute(mixer.FeedbackMute, mixer.Input, true, false), desktop.OSDMute, "X: muting…", "Muting…"},
		{"unmuted", mute(mixer.FeedbackMute, mixer.Output, false, true), desktop.OSDMute, "X: unmuted", "Unmuted"},
		{"held live", mute(mixer.FeedbackHeld, mixer.Input, false, false), desktop.OSDMute, "X: live", "Live"},
		{"held muted, confirmed", mute(mixer.FeedbackHeld, mixer.Input, true, true), desktop.OSDMute, "X: muted (hold)", "Muted (hold)"},
		{"held muted, not confirmed", mute(mixer.FeedbackHeld, mixer.Input, true, false), desktop.OSDMute, "X: muting…", "Muting…"},
		{"talk-over", mixer.Feedback{Kind: mixer.FeedbackTalkOver, Name: "X", On: true}, desktop.OSDMute, "Talk-over on", "Talk-over on"},
		{"solo", mixer.Feedback{Kind: mixer.FeedbackSolo, Name: "X", On: true}, desktop.OSDSolo, "Solo: X", "Solo on"},
		{"solo off", mixer.Feedback{Kind: mixer.FeedbackSolo, Name: "X"}, desktop.OSDSolo, "Solo off", "Solo off"},
		{"playing", mixer.Feedback{Kind: mixer.FeedbackPlayer, Name: "X", On: true}, desktop.OSDTransport, "X: playing", "Player: playing"},
		{"paused, no target", mixer.Feedback{Kind: mixer.FeedbackPlayer}, desktop.OSDTransport, "Player: paused", "Player: paused"},
		{"next", mixer.Feedback{Kind: mixer.FeedbackCommand, Name: "X", Command: mixer.CommandNext}, desktop.OSDTransport, "X: next", "Player: next"},
		{"launcher blocked", mixer.Feedback{Kind: mixer.FeedbackLauncherBlocked, Name: "X"}, desktop.OSDLauncher, "Launcher blocked", "Launcher blocked"},
		{"media blocked", mixer.Feedback{Kind: mixer.FeedbackMediaBlocked, Name: "X"}, desktop.OSDTransport, "Media button blocked", "Media button blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := feedbackMessage(tc.f)
			if got.Event != tc.event || got.Named != tc.named || got.Generic != tc.generic || got.Percent != tc.f.Percent {
				t.Errorf("message = %+v, want %s %q, generic %q", got, tc.event, tc.named, tc.generic)
			}
			// OSD-15: exactly a text that calls a microphone muted can be withdrawn.
			claims := tc.f.Type == mixer.Input.String() && strings.Contains(got.Named, "muted")
			if got.Muted != claims {
				t.Errorf("%q: Muted = %v, want %v", got.Named, got.Muted, claims)
			}
		})
	}
}

func TestOSD07_TextOfEachLauncherOutcome(t *testing.T) {
	desktopName := launcher.ShownName{Text: "X", Source: launcher.NameFromDesktopFile}
	program := launcher.ShownName{Text: "X", Source: launcher.NameFromProgram}
	wrapper := launcher.ShownName{Text: launcher.CommandStarted, Source: launcher.NameFromGeneric}
	for _, tc := range []struct {
		o              launcher.Outcome
		named, generic string
	}{
		{launcher.Outcome{Result: launcher.Started, Name: desktopName}, "Starting X", "Launcher started"},
		{launcher.Outcome{Result: launcher.Started, Name: program, Command: true}, "Started: X", "Launcher started"},
		{launcher.Outcome{Result: launcher.Started, Name: wrapper, Command: true}, "Command started", "Launcher started"},
		{launcher.Outcome{Result: launcher.Started}, "Launcher started", "Launcher started"},
		{launcher.Outcome{Result: launcher.AlreadyRunning, Name: desktopName}, "X: already running; skipped", "Launcher skipped"},
		{launcher.Outcome{Result: launcher.AlreadyRunning, Name: wrapper, Command: true}, "Launcher skipped", "Launcher skipped"},
		{launcher.Outcome{Result: launcher.Inconclusive, Name: desktopName}, "Could not tell whether X runs; not started", "Launcher not started"},
		{launcher.Outcome{Result: launcher.Failed, Name: desktopName}, "X: not started", "Launcher not started"},
		{launcher.Outcome{Result: launcher.Failed, Name: wrapper, Command: true}, "Launcher not started", "Launcher not started"},
	} {
		got := launchMessage(desktop.OSDAbout{}, tc.o)
		if got.Event != desktop.OSDLauncher || got.Named != tc.named || got.Generic != tc.generic {
			t.Errorf("%+v: message = %+v, want %q, generic %q", tc.o, got, tc.named, tc.generic)
		}
	}
}

// fakeDisplay records the calls in order.
type fakeDisplay struct {
	mu        sync.Mutex
	calls     []string
	about     []desktop.OSDAbout // of each message
	quit      func()             // called in Quit
	onEnabled func(bool)         // optional hook called synchronously in SetEnabled
	// The problems of the shared notification, at each call. Not among calls.
	problems [][]desktop.OSDProblem
}

func (f *fakeDisplay) add(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeDisplay) SetEnabled(on bool) {
	f.add("enabled %v", on)
	if f.onEnabled != nil {
		f.onEnabled(on)
	}
}
func (f *fakeDisplay) Show(m desktop.OSDFeedback) {
	f.mu.Lock()
	f.about = append(f.about, m.About)
	f.mu.Unlock()
	f.add("%s", m.Named)
}
func (f *fakeDisplay) WithdrawQueued()            { f.add("withdraw") }
func (f *fakeDisplay) WithdrawMute(target string) { f.add("live %s", target) }
func (f *fakeDisplay) AudioOutage(due bool)       { f.add("outage %v", due) }
func (f *fakeDisplay) LEDFault(due bool)          { f.add("led fault %v", due) }
func (f *fakeDisplay) MicOpenRejected()           { f.add("mic rejected") }
func (f *fakeDisplay) Problems(p []desktop.OSDProblem) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.problems = append(f.problems, p)
}
func (f *fakeDisplay) Quit() { f.add("quit"); f.quit() }

// take returns the calls since the last one.
func (f *fakeDisplay) take() []string {
	synctest.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	got := f.calls
	f.calls = nil
	return got
}

// wantProblems checks the shared notification's problems at each call since the last check.
func (f *fakeDisplay) wantProblems(t *testing.T, what string, want ...[]desktop.OSDProblem) {
	t.Helper()
	synctest.Wait()
	f.mu.Lock()
	defer f.mu.Unlock()
	if got := f.problems; len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("%s: problems = %+v, want %+v", what, got, want)
	}
	f.problems = nil
}

// want leaves the withdrawals out: they go before most changes, and change nothing when
// the queue is empty.
func (f *fakeDisplay) want(t *testing.T, what string, want ...string) {
	t.Helper()
	got := slices.DeleteFunc(f.take(), func(c string) bool { return c == "withdraw" })
	if len(got)+len(want) > 0 && !reflect.DeepEqual(got, want) {
		t.Errorf("%s: display calls = %q, want %q", what, got, want)
	}
}

// aliveDesktop is a session bus that knows whether it still runs.
type aliveDesktop struct {
	fakeDesktop
	ctx context.Context
	err error // what Apply returns
}

func (d *aliveDesktop) Apply(mixer.Action) error { return d.err }

func (d *aliveDesktop) Run(ctx context.Context, out chan<- mixer.Event) error {
	d.ctx = ctx
	return d.fakeDesktop.Run(ctx, out)
}

// displayTest runs the service with a display on a fake clock.
func displayTest(t *testing.T, cfg string, prepare func(*env), test func(*env, *fakeDisplay)) {
	synctest.Test(t, func(t *testing.T) {
		e := newEnv(t, cfg)
		bus := &aliveDesktop{fakeDesktop: fakeDesktop{in: make(chan mixer.Event, 4)}}
		d := &fakeDisplay{quit: func() {
			if bus.ctx.Err() != nil {
				t.Error("Quit came after the end of the session bus (OSD-28)")
			}
		}}
		e.display, e.bus = d, bus
		if prepare != nil {
			prepare(e)
		}
		e.run()
		defer e.stop()
		synctest.Wait()
		<-time.After(20 * time.Millisecond) // the LEDs' second send after the start
		test(e, d)
	})
}

func TestOSD28_QuitComesOnceAndBeforeTheBusEnds(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1}) // stopping ends solo
		d.want(e.t, "start", "enabled true", "Solo: Spotify")
		e.stop()
		d.want(e.t, "stop", "quit")
	})
}

// hangingLog is a log that waits on every record once stuck is set, until free is
// closed: a pipe that nobody reads.
type hangingLog struct {
	slog.Handler
	stuck, hit *atomic.Bool
	free       <-chan struct{}
}

func (h hangingLog) Handle(ctx context.Context, r slog.Record) error {
	if h.stuck.Load() {
		h.hit.Store(true)
		<-h.free
	}
	return h.Handler.Handle(ctx, r)
}

func (h hangingLog) WithAttrs(as []slog.Attr) slog.Handler {
	h.Handler = h.Handler.WithAttrs(as)
	return h
}

func TestOSD28_AHangingLogDelaysNoClose(t *testing.T) {
	for _, tc := range []struct {
		name string
		act  func(*env)
		want string
	}{
		{"stopping", func(e *env) { e.cancel() }, "quit"},
		{"the outage is over", func(e *env) { e.send(e.audio.snapshot) }, "outage false"},
		{"switched off", func(e *env) {
			e.write(testConfig + "\n[osd]\nenabled = false\n")
			<-time.After(time.Second)
		}, "enabled false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var free chan struct{}
			var stuck, hit atomic.Bool
			prepare := func(e *env) {
				free = make(chan struct{}) // in the test's bubble
				e.wrapLog = func(h slog.Handler) slog.Handler { return hangingLog{h, &stuck, &hit, free} }
			}
			displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
				defer close(free)
				e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1}) // stopping ends solo
				e.send(mixer.AudioLost{})
				<-time.After(3 * time.Second)
				d.take()
				stuck.Store(true)
				tc.act(e)
				d.want(t, "while the log hangs", tc.want)
				if !hit.Load() {
					t.Error("nothing was logged: the log did not hang")
				}
			})
		})
	}
}

func TestOSD05_EnabledAtStartAndOnAValidReload(t *testing.T) {
	const off = testConfig + "\n[osd]\nenabled = false\n"
	displayTest(t, off, nil, func(e *env, d *fakeDisplay) {
		d.want(e.t, "start", "enabled false")
		e.write(testConfig + "\n[osd]\nenabled = 3\n")
		<-time.After(time.Second)
		d.want(e.t, "a rejected reload")
		e.write(testConfig)
		<-time.After(time.Second)
		d.want(e.t, "a valid reload", "enabled true")
		e.write(off)
		<-time.After(time.Second)
		d.want(e.t, "switched off", "enabled false")
	})
}

func TestOSD17_ABlockedPressIsShown(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		d.take()
		e.session.in <- mixer.ScreenChanged{State: mixer.ScreenInactive}
		synctest.Wait()
		e.send(mixer.TransportPressed{Button: mixer.Stop})
		d.want(e.t, "a blocked press", "Media button blocked")
	})
}

func TestOSD12_WhatTheAudioServerRefusesIsNotShownAsDone(t *testing.T) {
	var fails error
	prepare := func(e *env) {
		e.audio.err = func(a mixer.Action) error {
			if a, ok := a.(mixer.SetStreamVolume); ok && a.StreamID == firefox.ID {
				return pulse.ErrNotConnected
			}
			return fails
		}
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		press := func(b mixer.ButtonKind, col int) {
			e.send(mixer.ButtonPressed{Button: b, Column: col})
			synctest.Wait()
		}
		d.take()
		e.send(slider(1, 127))
		d.want(e.t, "taken", "Spotify: 100 %")
		e.send(slider(2, 127))
		d.want(e.t, "refused")
		press(mixer.ButtonM, 1)
		d.want(e.t, "one refusal does not stick to the next change", "Spotify: muted")
		press(mixer.ButtonM, 1)
		press(mixer.ButtonM, 8)
		d.want(e.t, "a microphone's mute is never called done (OSD-15)", "Spotify: unmuted", "Microphone: muting…")
		fails = errors.New("refused")
		press(mixer.ButtonM, 1)
		d.want(e.t, "a refused mute", "Spotify: muting…")
	})
}

// An app that ends just as its volume is set is no refusal: its other streams and its
// next one get the level.
func TestOSD12_AnEndedStreamIsNoRefusal(t *testing.T) {
	prepare := func(e *env) { e.audio.err = func(mixer.Action) error { return proto.ErrNoSuchEntity } }
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(slider(1, 127))
		d.want(e.t, "a stream that is gone", "Spotify: 100 %")
		e.send(slider(8, 127))
		d.want(e.t, "a microphone that is gone")
	})
}

func TestOSD12_ACommandThatWasNotSentIsNotShown(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		bus := e.bus.(*aliveDesktop)
		bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: "org.mpris.MediaPlayer2.spotify",
			Identity: "Spotify", Status: mixer.StatusPlaying}}}
		d.take()
		e.send(mixer.TransportPressed{Button: mixer.Stop})
		d.want(e.t, "sent", "Spotify: stop")
		bus.err = desktop.ErrNotConnected
		e.send(mixer.TransportPressed{Button: mixer.Stop})
		d.want(e.t, "not sent")
	})
}

// The adapter drops a command for a player of an earlier connection. That is no error
// in the log, and nothing was sent.
func TestOSD12_ADroppedCommandIsNotShown(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		bus := e.bus.(*aliveDesktop)
		status := func(s string) {
			bus.in <- mixer.PlayerStatusChanged{BusName: "org.mpris.MediaPlayer2.spotify", Status: s}
		}
		bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: "org.mpris.MediaPlayer2.spotify",
			Identity: "Spotify", Status: mixer.StatusPlaying}}}
		synctest.Wait()
		d.take()
		bus.err = desktop.ErrCommandDropped
		e.send(mixer.TransportPressed{Button: mixer.Stop})
		d.want(e.t, "stop dropped")
		e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 1})
		synctest.Wait()
		status(mixer.StatusPaused)
		d.want(e.t, "a pause that Apptrol did not send")
		if log := e.out.String(); strings.Contains(log, "media player command not sent") || strings.Contains(log, "level=ERROR") {
			t.Errorf("the drop is logged again:\n%s", log)
		}
	})
}

// The answer counts for two seconds. The timer of an older press ends no newer wait.
func TestOSD12_ALateAnswerIsNotShown(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		bus := e.bus.(*aliveDesktop)
		status := func(s string) {
			bus.in <- mixer.PlayerStatusChanged{BusName: "org.mpris.MediaPlayer2.spotify", Status: s}
			synctest.Wait()
		}
		press := func() {
			e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 1})
			synctest.Wait()
		}
		bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: "org.mpris.MediaPlayer2.spotify",
			Identity: "Spotify", Status: mixer.StatusPlaying}}}
		synctest.Wait()
		d.take()
		press()
		<-time.After(1500 * time.Millisecond)
		status(mixer.StatusPaused)
		d.want(e.t, "in time", "Spotify: paused")
		press()
		<-time.After(time.Second) // the first press is 2.5 s old, this one 1 s
		status(mixer.StatusPlaying)
		d.want(e.t, "a newer press", "Spotify: playing")
		press()
		<-time.After(2001 * time.Millisecond)
		status(mixer.StatusPaused)
		d.want(e.t, "too late")
	})
}

// Solo has muted the app, so M writes nothing: only the failed write says that the app
// can still be heard.
func TestOSD12_AFailedMuteIsRemembered(t *testing.T) {
	var fails error
	prepare := func(e *env) {
		e.audio.err = func(a mixer.Action) error {
			if _, ok := a.(mixer.SetStreamMute); ok {
				return fails
			}
			return nil
		}
	}
	for _, err := range []error{errors.New("refused"), pulse.ErrNotConnected, proto.ErrNoSuchEntity} {
		t.Run(err.Error(), func(t *testing.T) {
			displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
				fails = err
				e.send(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 2})
				synctest.Wait()
				fails = nil
				d.take()
				e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
				d.want(e.t, "M under solo", "Spotify: muting…")
			})
		})
	}
}

// A mute that reached only streams that had just ended is not done: nothing is there.
func TestOSD12_AMuteOfOnlyEndedStreamsIsNotDone(t *testing.T) {
	prepare := func(e *env) {
		e.audio.err = func(a mixer.Action) error {
			if _, ok := a.(mixer.SetStreamMute); ok {
				return proto.ErrNoSuchEntity
			}
			return nil
		}
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		d.want(e.t, "muted", "Spotify: muting…")
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		d.want(e.t, "unmuted")
	})
}

// Only what an outcome is about can change it: a held button that also caps an app
// (talk-over) shows the microphone although the app's volume was not taken.
func TestOSD12_AnotherTargetsFailureChangesNothing(t *testing.T) {
	cfg := strings.Replace(testConfig, "[layouts.default]", "[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\", talk_over = true }\n\n[layouts.default]", 1)
	prepare := func(e *env) {
		e.audio.err = func(a mixer.Action) error {
			if _, ok := a.(mixer.SetStreamVolume); ok {
				return errors.New("refused")
			}
			return nil
		}
	}
	displayTest(t, cfg, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		d.want(e.t, "held", "Microphone: live")
	})
}

// One stream was read as muted, the other ends while it is muted: the app is muted.
func TestOSD12_AnEndedStreamNextToAMutedOne(t *testing.T) {
	const ended = 12
	prepare := func(e *env) {
		e.audio.snapshot.Streams = []mixer.Stream{spotify, {ID: ended, AppName: "Spotify"}}
		e.audio.err = func(a mixer.Action) error {
			if a, ok := a.(mixer.SetStreamMute); ok && a.StreamID == ended {
				return proto.ErrNoSuchEntity
			}
			return nil
		}
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.StreamMuteChanged{ID: spotify.ID, Muted: true})
		d.want(e.t, "muted outside", "Spotify: muted")
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		d.want(e.t, "unmuted", "Spotify: unmuted")
	})
}

// A message that waits in the queue goes before the writes that make it untrue: they can
// take seconds.
func TestOSD27_AnUntrueMessageLeavesTheQueueBeforeTheWrites(t *testing.T) {
	var atWrite []string
	var d *fakeDisplay
	prepare := func(e *env) {
		d = e.display.(*fakeDisplay)
		e.audio.err = func(a mixer.Action) error {
			if a, ok := a.(mixer.SetStreamMute); ok && !a.Muted {
				d.mu.Lock()
				defer d.mu.Unlock()
				atWrite = append([]string(nil), d.calls...)
			}
			return nil
		}
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		d.want(e.t, "muted", "Spotify: muted")
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		d.want(e.t, "unmuted", "Spotify: unmuted")
		if !reflect.DeepEqual(atWrite, []string{"withdraw"}) {
			e.t.Errorf("display calls at the write = %q, want the withdrawal", atWrite)
		}
	})
}

// Every record about a launcher names its control, and what is on it (LOG-14, OSD-30).
func TestLOG14_ALauncherMessageNamesItsControl(t *testing.T) {
	const cfg = testConfig + "\n[layouts.default.buttons]\nr1 = { app = \"discord\" }\nr5 = { app = \"discord\" }\n"
	displayTest(t, cfg, nil, func(e *env, d *fakeDisplay) {
		press := func(col int, want desktop.OSDAbout) {
			e.t.Helper()
			d.about = nil
			e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: col})
			synctest.Wait()
			if len(d.about) == 0 {
				e.launcher.report(launcher.Outcome{Result: launcher.Started})
			}
			if len(d.about) != 1 || d.about[0] != want {
				e.t.Errorf("R%d: %+v, want %+v", col, d.about, want)
			}
		}
		assigned := desktop.OSDAbout{Layout: "default", Control: "slider1", AppID: "spotify", AppName: "Spotify", AppType: "app", Button: "R1"}
		free := desktop.OSDAbout{Layout: "default", Control: "slider5", Button: "R5"}
		press(1, assigned)
		press(5, free)
		e.session.in <- mixer.ScreenChanged{State: mixer.ScreenInactive}
		synctest.Wait()
		press(1, assigned)
		press(5, free)
	})
}

// A name that cannot be shown is reported once per button, without the name.
func TestOSD06_ANameThatCannotBeShownIsWarnedAbout(t *testing.T) {
	const cfg = testConfig + "\n[layouts.default.buttons]\n" +
		"record = { app = \"discord\", name = \"bad\\nname\" }\nr1 = { command = [\"konsole\"], name = \"Terminal\" }\n"
	displayTest(t, cfg, nil, func(e *env, _ *fakeDisplay) {
		var got []string
		for line := range strings.Lines(e.out.String()) {
			if strings.Contains(line, "cannot be shown on screen") {
				got = append(got, line)
			}
		}
		if len(got) != 1 || !strings.Contains(got[0], "level=WARN") || !strings.Contains(got[0], "apptrol.button=●") ||
			!strings.Contains(got[0], "apptrol.component=config") {
			t.Fatalf("warnings = %q, want one for Record", got)
		}
		if strings.Contains(e.out.String(), "bad") {
			t.Errorf("the name is in the log:\n%s", e.out.String())
		}
	})
}

func TestOSD15_ALiveMicrophoneIsWithdrawn(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		d.take()
		e.send(mixer.DeviceMuteChanged{Name: goxlr.Name, Muted: false})
		d.want(e.t, "unmuted outside", "live mic", "Microphone: unmuted")
	})
}

func TestOSD07_TheLaunchersOutcomeIsShown(t *testing.T) {
	const cfg = testConfig + "\n[layouts.default.buttons]\nrecord = { app = \"discord\", name = \"Chat\" }\n"
	displayTest(t, cfg, nil, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.TransportPressed{Button: mixer.Record})
		d.want(e.t, "the press alone")
		if e.launcher.count() != 1 || e.launcher.got[0].Launch.Name == nil || *e.launcher.got[0].Launch.Name != "Chat" {
			t.Fatalf("launched %+v, want the name Chat (OSD-06)", e.launcher.got)
		}
		e.launcher.report(launcher.Outcome{Result: launcher.Failed,
			Name: launcher.ShownName{Text: "Chat", Source: launcher.NameFromConfig}})
		d.want(e.t, "the outcome", "Chat: not started")
	})
}

func TestOSD22_TheOutageWarningIsDueAfterTwoSeconds(t *testing.T) {
	displayTest(t, testConfig, nil, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.AudioLost{})
		synctest.Wait()
		<-time.After(1999 * time.Millisecond)
		d.want(e.t, "before 2 s")
		<-time.After(time.Millisecond)
		d.want(e.t, "at 2 s", "outage true")
		e.send(mixer.AudioLost{})
		<-time.After(3 * time.Second)
		d.want(e.t, "still the same outage")
		e.send(e.audio.snapshot)
		d.want(e.t, "over (OSD-25)", "outage false")
		e.send(mixer.AudioLost{})
		<-time.After(time.Second)
		e.send(e.audio.snapshot)
		<-time.After(3 * time.Second)
		d.want(e.t, "a short outage")
	})
}

// timedDesktop models desktop.Bus's ApplyWithSendTime hook so service tests
// can exercise the timestamped answer window, pre-send reports, delayed
// submission, slow discovery delivery, and delayed synchronous refusals
// (OSD-12, #396).
type timedDesktop struct {
	*aliveDesktop
	beforeSend func(mixer.PlayerCommand)
	afterSend  func(mixer.PlayerCommand, time.Time)
}

func (d *timedDesktop) ApplyWithSendTime(a mixer.Action) (time.Time, error) {
	if cmd, ok := a.(mixer.PlayerCommand); ok {
		if d.beforeSend != nil {
			d.beforeSend(cmd)
		}
		sentAt := time.Now()
		if d.afterSend != nil {
			d.afterSend(cmd, sentAt)
		}
		if err := d.Apply(a); err != nil {
			return time.Time{}, err
		}
		return sentAt, nil
	}
	return time.Time{}, d.Apply(a)
}

// A status report received before Play or Pause's send call returns must not
// consume the wait — neither in the same batch, nor for a shared bus name on
// the same D-Bus connection, nor when blocked on a full event channel
// (OSD-12, #396).
func TestOSD12_PreQueuedPlayerReportDoesNotConsumeWait(t *testing.T) {
	t.Run("same batch repeated Playing before Pause", func(t *testing.T) {
		var bus *timedDesktop
		var gate chan struct{}
		var entered chan struct{}
		prepare := func(e *env) {
			gate = make(chan struct{}) // in the test's synctest bubble
			entered = make(chan struct{}, 1)
			bus = &timedDesktop{aliveDesktop: e.bus.(*aliveDesktop)}
			e.bus = bus
			e.audio.err = func(a mixer.Action) error {
				if v, ok := a.(mixer.SetStreamVolume); ok && v.StreamID == spotify.ID {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-gate
				}
				return nil
			}
		}
		displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			const name = "org.mpris.MediaPlayer2.spotify"
			bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: name,
				Connection: ":1.7", Identity: "Spotify", Status: mixer.StatusPlaying}}}
			synctest.Wait()
			d.take()

			// Hold the event loop inside Audio.Apply so Play and a repeated
			// Playing report received earlier are both queued before Pause sends.
			e.send(slider(1, 100))
			<-entered
			preTime := time.Now()
			e.send(mixer.TransportPressed{Button: mixer.Play})
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPlaying, ReceivedAt: preTime}
			<-time.After(time.Millisecond)
			synctest.Wait()
			release()
			synctest.Wait()
			d.want(e.t, "pre-queued Playing must not answer Pause", "Spotify: 79 %")

			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPaused, ReceivedAt: time.Now()}
			synctest.Wait()
			d.want(e.t, "first report after Pause answers", "Spotify: paused")
		})
	})

	t.Run("shared player names pre-queued Playing before Pause", func(t *testing.T) {
		var bus *timedDesktop
		var gate chan struct{}
		var entered chan struct{}
		prepare := func(e *env) {
			gate = make(chan struct{}) // in the test's synctest bubble
			entered = make(chan struct{}, 1)
			bus = &timedDesktop{aliveDesktop: e.bus.(*aliveDesktop)}
			e.bus = bus
			e.audio.err = func(a mixer.Action) error {
				if v, ok := a.(mixer.SetStreamVolume); ok && v.StreamID == spotify.ID {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-gate
				}
				return nil
			}
		}
		displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			const a, b = "org.mpris.MediaPlayer2.spotify", "org.mpris.MediaPlayer2.spotify.alias"
			bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{
				{BusName: a, Connection: ":1.9", Identity: "Spotify", Status: mixer.StatusPaused},
				{BusName: b, Connection: ":1.9", Identity: "Spotify", Status: mixer.StatusPaused},
			}}
			synctest.Wait()
			bus.in <- mixer.PlayerStatusChanged{BusName: a, Status: mixer.StatusPlaying, ReceivedAt: time.Now()}
			synctest.Wait()
			d.take()

			// Hold the loop so R1 (Pause) and the pre-queued peer Playing report
			// both arrive before Pause is dispatched.
			e.send(slider(1, 100))
			<-entered
			preTime := time.Now()
			e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 1})
			bus.in <- mixer.PlayerStatusChanged{BusName: b, Status: mixer.StatusPlaying, ReceivedAt: preTime}
			<-time.After(time.Millisecond)
			synctest.Wait()
			release()
			synctest.Wait()
			d.want(e.t, "pre-queued peer Playing must not answer Pause", "Spotify: 79 %")

			bus.in <- mixer.PlayerStatusChanged{BusName: b, Status: mixer.StatusPaused, ReceivedAt: time.Now()}
			synctest.Wait()
			d.want(e.t, "post-dispatch peer Paused answers", "Spotify: paused")
		})
	})

	t.Run("blocked sender on full event channel before Pause", func(t *testing.T) {
		var bus *timedDesktop
		var gate chan struct{}
		var entered chan struct{}
		prepare := func(e *env) {
			gate = make(chan struct{}) // in the test's synctest bubble
			entered = make(chan struct{}, 1)
			bus = &timedDesktop{aliveDesktop: e.bus.(*aliveDesktop)}
			e.bus = bus
			e.audio.err = func(a mixer.Action) error {
				if v, ok := a.(mixer.SetStreamVolume); ok && v.StreamID == spotify.ID {
					select {
					case entered <- struct{}{}:
					default:
					}
					<-gate
				}
				return nil
			}
		}
		displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			const name = "org.mpris.MediaPlayer2.spotify"
			bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: name,
				Connection: ":1.7", Identity: "Spotify", Status: mixer.StatusPlaying}}}
			synctest.Wait()
			d.take()

			// Block the event loop in Audio.Apply, fill all maxBatch (256)
			// slots of events (Play + 255 unassigned moves), then send a
			// repeated Playing report with its pre-send ReceivedAt so the
			// desktop adapter blocks directly on the full event channel.
			e.send(slider(1, 100))
			<-entered
			e.send(mixer.TransportPressed{Button: mixer.Play})
			for range maxBatch - 1 {
				e.send(slider(5, 64))
			}
			synctest.Wait()
			preTime := time.Now()
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPlaying, ReceivedAt: preTime}
			<-time.After(time.Millisecond)
			synctest.Wait()

			// Release the event loop: batch 1 sends Pause (sentAt > preTime),
			// freeing space so the blocked Playing report arrives in batch 2 —
			// where its earlier ReceivedAt must still be rejected.
			release()
			synctest.Wait()
			d.want(e.t, "blocked pre-dispatch Playing must not answer Pause", "Spotify: 79 %")

			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPaused, ReceivedAt: time.Now()}
			synctest.Wait()
			d.want(e.t, "post-dispatch Paused answers", "Spotify: paused")
		})
	})
}

// Switching a default output to a replacement device must withdraw a queued
// confirmed mute before Audio.Apply runs for the new device, so the old
// confirmation cannot be delivered while that write blocks or fails (OSD-12).
func TestOSD12_DefaultOutputSwitchWithdrawsConfirmedMuteBeforeApply(t *testing.T) {
	cfg := testConfig + "\n[outputs.main]\nname = \"Main\"\ndevice = \"default\"\n"
	cfg = strings.Replace(cfg, `slider8 = "mic"`, "slider8 = \"mic\"\nslider7 = \"main\"", 1)
	speakers := mixer.Device{Name: "alsa_output.test-speaker.analog-stereo", Description: "Test Speaker"}
	phones := mixer.Device{Name: "alsa_output.test-headset.analog-stereo", Description: "Test Headset"}

	var atWrite []string
	var d *fakeDisplay
	prepare := func(e *env) {
		d = e.display.(*fakeDisplay)
		e.audio.snapshot.Outputs = []mixer.Device{speakers, phones}
		e.audio.snapshot.DefaultOutput = speakers.Name
		e.audio.err = func(a mixer.Action) error {
			if m, ok := a.(mixer.SetOutputMute); ok && m.Device == phones.Name && m.Muted {
				d.mu.Lock()
				atWrite = append([]string(nil), d.calls...)
				d.mu.Unlock()
				return errors.New("refused")
			}
			return nil
		}
	}
	displayTest(t, cfg, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 7})
		d.want(e.t, "confirmed mute on speakers", "Main: muted")
		e.send(mixer.DefaultOutputChanged{Name: phones.Name})
		synctest.Wait()
		if !reflect.DeepEqual(atWrite, []string{"withdraw"}) {
			e.t.Errorf("display calls at replacement device mute = %q, want withdrawal first", atWrite)
		}
		d.want(e.t, "nothing shown on failed replacement mute")
	})
}

// A new audible stream joining a muted app must withdraw a queued mute
// confirmation before Audio.Apply runs for the new stream, so the old
// confirmation cannot be delivered while that write blocks or fails (OSD-12).
func TestOSD12_NewAppStreamWithdrawsMuteConfirmationBeforeApply(t *testing.T) {
	const addedID = 99
	var atWrite []string
	var d *fakeDisplay
	prepare := func(e *env) {
		d = e.display.(*fakeDisplay)
		e.audio.err = func(a mixer.Action) error {
			if m, ok := a.(mixer.SetStreamMute); ok && m.StreamID == addedID && m.Muted {
				d.mu.Lock()
				atWrite = append([]string(nil), d.calls...)
				d.mu.Unlock()
				return errors.New("refused")
			}
			return nil
		}
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 1})
		d.want(e.t, "confirmed mute on spotify", "Spotify: muted")
		e.send(mixer.StreamAdded{Stream: mixer.Stream{ID: addedID, AppName: "Spotify"}})
		synctest.Wait()
		if !reflect.DeepEqual(atWrite, []string{"withdraw"}) {
			e.t.Errorf("display calls at new stream mute = %q, want withdrawal first", atWrite)
		}
		d.want(e.t, "nothing shown on failed new stream mute")
	})
}

// A new stream joining an app must withdraw a queued volume percentage before
// Audio.Apply runs for the new stream, so the old percentage cannot be
// delivered while that write blocks or fails (OSD-12).
func TestOSD12_NewAppStreamWithdrawsVolumeBeforeApply(t *testing.T) {
	const addedID = 101
	var atWrite []string
	var d *fakeDisplay
	prepare := func(e *env) {
		d = e.display.(*fakeDisplay)
		e.audio.err = func(a mixer.Action) error {
			if v, ok := a.(mixer.SetStreamVolume); ok && v.StreamID == addedID {
				d.mu.Lock()
				atWrite = append([]string(nil), d.calls...)
				d.mu.Unlock()
				return errors.New("refused")
			}
			return nil
		}
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(slider(1, 127))
		d.want(e.t, "spotify volume", "Spotify: 100 %")
		e.send(mixer.StreamAdded{Stream: mixer.Stream{ID: addedID, AppName: "Spotify"}, Volume: 0.4, VolumeKnown: true})
		synctest.Wait()
		if !reflect.DeepEqual(atWrite, []string{"withdraw"}) {
			e.t.Errorf("display calls at new stream volume = %q, want withdrawal first", atWrite)
		}
		d.want(e.t, "nothing shown on failed new stream volume")
	})
}

// The timestamped answer window runs [sentAt, sentAt + 2 s): reports received
// before GoWithContext returns, untimestamped reports, or reports at/after the
// cutoff never answer (even before Elapsed), timely reports delayed behind slow
// discovery still answer after Elapsed, and a delayed synchronous refusal log
// never lengthens the cutoff (OSD-12, ADR 0052, #396).
func TestOSD12_DelayedSubmissionAndSlowDiscoveryOrdering(t *testing.T) {
	const name = "org.mpris.MediaPlayer2.spotify"

	t.Run("delayed submission before send return", func(t *testing.T) {
		var bus *timedDesktop
		var gate, entered chan struct{}
		prepare := func(e *env) {
			gate = make(chan struct{})
			entered = make(chan struct{}, 1)
			bus = &timedDesktop{
				aliveDesktop: e.bus.(*aliveDesktop),
				beforeSend: func(cmd mixer.PlayerCommand) {
					if cmd.Command == mixer.CommandPause {
						select {
						case entered <- struct{}{}:
						default:
						}
						<-gate
					}
				},
			}
			e.bus = bus
		}
		displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
			release := sync.OnceFunc(func() { close(gate) })
			defer release()
			bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: name,
				Connection: ":1.7", Identity: "Spotify", Status: mixer.StatusPlaying}}}
			synctest.Wait()
			d.take()

			e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 1})
			<-entered
			// A repeated Playing report received while GoWithContext has not
			// yet returned must not consume Pause's wait, and neither may an
			// untimestamped report.
			duringSend := time.Now()
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPlaying, ReceivedAt: duringSend}
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPaused}
			<-time.After(time.Millisecond)
			synctest.Wait()
			release()
			synctest.Wait()
			d.want(e.t, "pre-return and untimestamped reports must not consume Pause wait")

			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPaused, ReceivedAt: time.Now()}
			synctest.Wait()
			d.want(e.t, "post-return Paused answers", "Spotify: paused")
		})
	})

	t.Run("timely report behind slow discovery survives timeout and late cutoff rejects before Elapsed", func(t *testing.T) {
		var bus *timedDesktop
		prepare := func(e *env) {
			bus = &timedDesktop{aliveDesktop: e.bus.(*aliveDesktop)}
			e.bus = bus
		}
		displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
			bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: name,
				Connection: ":1.7", Identity: "Spotify", Status: mixer.StatusPlaying}}}
			synctest.Wait()
			d.take()

			e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 1})
			synctest.Wait()
			// Player replies Paused at 100 ms (within the 2 s window), but
			// delivery is delayed past 2 s by an unrelated slow player discovery.
			<-time.After(100 * time.Millisecond)
			timelyReceived := time.Now()
			<-time.After(2100 * time.Millisecond) // WaitAnswer timer fires first
			synctest.Wait()
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPaused, ReceivedAt: timelyReceived}
			synctest.Wait()
			d.want(e.t, "timely report received before deadline still answers after Elapsed", "Spotify: paused")

			// A report received at or after the cutoff never answers, even if
			// it arrives before Elapsed is processed.
			e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 1})
			synctest.Wait()
			sentAt := time.Now()
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPlaying, ReceivedAt: sentAt.Add(playerAnswerDelay)}
			synctest.Wait()
			d.want(e.t, "report at cutoff is ignored even before Elapsed")
		})
	})

	t.Run("delayed synchronous refusal does not lengthen cutoff", func(t *testing.T) {
		var bus *timedDesktop
		var recordedSentAt time.Time
		prepare := func(e *env) {
			bus = &timedDesktop{
				aliveDesktop: e.bus.(*aliveDesktop),
				afterSend: func(cmd mixer.PlayerCommand, sentAt time.Time) {
					if cmd.Command == mixer.CommandPause {
						recordedSentAt = sentAt
						// Simulate a 600 ms synchronous refusal log after
						// GoWithContext already returned at sentAt.
						<-time.After(600 * time.Millisecond)
					}
				},
			}
			e.bus = bus
		}
		displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
			bus.in <- mixer.PlayerSnapshot{Players: []mixer.Player{{BusName: name,
				Connection: ":1.7", Identity: "Spotify", Status: mixer.StatusPlaying}}}
			synctest.Wait()
			d.take()

			e.send(mixer.ButtonPressed{Button: mixer.ButtonR, Column: 1})
			synctest.Wait()
			// 1.4 s after ApplyWithSendTime returned is 2.0 s after sentAt
			// (at the exact cutoff): must NOT answer even though less than 2 s
			// passed since ApplyWithSendTime returned.
			<-time.After(1400 * time.Millisecond)
			synctest.Wait()
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPaused, ReceivedAt: recordedSentAt.Add(playerAnswerDelay)}
			synctest.Wait()
			d.want(e.t, "report at sentAt+2s is rejected despite 600 ms post-send delay")

			// A report received at sentAt+1.9s (within the original 2 s window)
			// still answers.
			bus.in <- mixer.PlayerStatusChanged{BusName: name, Status: mixer.StatusPaused, ReceivedAt: recordedSentAt.Add(1900 * time.Millisecond)}
			synctest.Wait()
			d.want(e.t, "report within original [sentAt, sentAt+2s) answers", "Spotify: paused")
		})
	})
}

// Sustained batches must stay bounded to maxBatch and return to the outer
// select between batches, so a pending configuration reload is never starved
// (CFG-06, NFR-04, #396).
//
// The bound is observed deterministically, without a select's random choice
// or a wall-clock sleep:
//
//   - While the event loop is blocked inside the Apply of a first move, the
//     test queues exactly maxBatch events through the desktop adapter, one
//     FIFO queue feeding the loop's own: inert moves of an unassigned slider,
//     with marker moves of slider 1 in slot 128 and in slot 256. One further
//     marker stays blocked in the adapter on the full queue. A receive from
//     a full buffered channel takes a blocked sender's value into the freed
//     slot (Go keeps a channel's FIFO order), so that marker is provably
//     available to the batch drain.
//   - Coalesce keeps only the last move of a control per batch, so the
//     volumes that reach Apply report the batch boundaries: a turn bounded
//     at maxBatch applies 102 (slot 256; slot 128's 101 coalesced away) and
//     leaves 103 to the next turn. A turn that ran past the bound would
//     coalesce 102 into 103; a turn that stopped before maxBatch would let
//     101 through.
//   - With the queue empty again, the outer select delivers a pending
//     configuration reload between the batches (CFG-06).
func TestCFG06_PlayBatchesYieldToOuterSelect(t *testing.T) {
	const probe, midway, last, beyond = 100, 101, 102, 103
	// Created in prepare, inside the synctest bubble: only channels of the
	// bubble keep a blocked goroutine durably blocked, which synctest.Wait
	// below needs.
	var gates map[float64]chan struct{}
	var entered chan float64
	prepare := func(e *env) {
		gates = map[float64]chan struct{}{
			mixer.Volume(probe):  make(chan struct{}),
			mixer.Volume(last):   make(chan struct{}),
			mixer.Volume(beyond): make(chan struct{}),
		}
		entered = make(chan float64, 8)
		e.audio.err = func(a mixer.Action) error {
			if v, ok := a.(mixer.SetStreamVolume); ok && v.StreamID == spotify.ID {
				select {
				case entered <- v.Volume:
				default:
				}
				if gate, ok := gates[v.Volume]; ok {
					<-gate
				}
			}
			return nil
		}
	}
	displayTest(t, testConfig, prepare, func(e *env, d *fakeDisplay) {
		// However the phases below end, let the loop continue, so a failed
		// check does not leave it blocked on a gate.
		defer func() {
			for _, gate := range gates {
				select {
				case <-gate:
				default:
					close(gate)
				}
			}
		}()
		bus := e.bus.(*aliveDesktop)
		d.take() // the start's calls, and the LED resync timer it waits for

		// Gate the loop inside the Apply of the first move.
		e.send(slider(1, probe))
		if got := <-entered; got != mixer.Volume(probe) {
			e.t.Fatalf("first applied volume %v, want %v", got, mixer.Volume(probe))
		}
		// The deterministic backlog: maxBatch events queued behind the gated
		// loop, and one more blocked in the adapter on the full queue.
		for range maxBatch/2 - 1 {
			bus.in <- slider(5, 64)
		}
		bus.in <- slider(1, midway)
		for range maxBatch/2 - 1 {
			bus.in <- slider(5, 64)
		}
		bus.in <- slider(1, last)
		bus.in <- slider(1, beyond)
		synctest.Wait()

		// The next turn must take the whole backlog and stop at the bound.
		close(gates[mixer.Volume(probe)])
		if got := <-entered; got != mixer.Volume(last) {
			e.t.Fatalf("first batch applied volume %v, want %v (the marker on the last slot within maxBatch): %v means the turn stopped before maxBatch, %v that it ran past the bound",
				got, mixer.Volume(last), mixer.Volume(midway), mixer.Volume(beyond))
		}
		// The event that stayed behind fills the next turn, so the queue is
		// empty again when the loop returns to the outer select.
		close(gates[mixer.Volume(last)])
		if got := <-entered; got != mixer.Volume(beyond) {
			e.t.Fatalf("second batch applied volume %v, want %v", got, mixer.Volume(beyond))
		}

		// A reload queued while nothing else waits is delivered by the next
		// outer select, between the sustained batches (CFG-06).
		e.write(testConfig + "\n[osd]\nenabled = false\n")
		<-time.After(time.Second)
		synctest.Wait()
		close(gates[mixer.Volume(beyond)])
		d.want(e.t, "bounded batches, then the reload",
			"Spotify: 79 %", "Spotify: 80 %", "Spotify: 81 %", "enabled false")
	})
}

// During hold-to-talk, an outside mute must withdraw queued "live" feedback
// before the corrective unmute write runs, so it cannot be delivered while the
// write blocks or if the write fails (OSD-12).
func TestOSD12_HoldToTalkOutsideMuteWithdrawsLiveBeforeCorrection(t *testing.T) {
	const cfg = testConfig + "\n[layouts.default.buttons]\nm8 = { mode = \"hold_to_talk\" }\n"
	var atWrite []string
	var d *fakeDisplay
	var failCorrection bool
	prepare := func(e *env) {
		d = e.display.(*fakeDisplay)
		e.audio.err = func(a mixer.Action) error {
			if m, ok := a.(mixer.SetDeviceMute); ok && m.Device == goxlr.Name && !m.Muted && failCorrection {
				d.mu.Lock()
				atWrite = append([]string(nil), d.calls...)
				d.mu.Unlock()
				return errors.New("refused")
			}
			return nil
		}
	}
	displayTest(t, cfg, prepare, func(e *env, d *fakeDisplay) {
		d.take()
		e.send(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 8})
		d.want(e.t, "hold-to-talk live", "Microphone: live")
		failCorrection = true
		e.send(mixer.DeviceMuteChanged{Name: goxlr.Name, Muted: true})
		synctest.Wait()
		if !reflect.DeepEqual(atWrite, []string{"withdraw"}) {
			e.t.Errorf("display calls at corrective unmute = %q, want withdrawal first", atWrite)
		}
		d.want(e.t, "nothing shown on failed correction")
	})
}
