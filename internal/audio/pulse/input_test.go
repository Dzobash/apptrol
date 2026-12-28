package pulse

import (
	"bytes"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/mixer"
)

func TestINPUT09_ServerChangeReportsOnlyChangedDefaults(t *testing.T) {
	tr := &tracker{defaultSink: "test-output", defaultSource: "mic-a"}
	read := func(source string) func() (string, string, error) {
		return func() (string, string, error) { return "test-output", source, nil }
	}
	for _, name := range []string{"mic-b", ""} {
		evs, err := serverChange(tr, read(name))
		if err != nil || len(evs) != 1 || evs[0] != (mixer.DefaultInputChanged{Name: name}) {
			t.Fatalf("source change: %v %v", evs, err)
		}
		if evs, err := serverChange(tr, read(name)); err != nil || len(evs) != 0 {
			t.Fatal("duplicate default reported")
		}
	}
	failed := errors.New("test read failure")
	if _, err := serverChange(tr, func() (string, string, error) { return "other", "other", failed }); !errors.Is(err, failed) || tr.defaultSource != "" || tr.defaultSink != "test-output" {
		t.Fatal("failed read changed tracked defaults")
	}
}

// inputRig makes source notifications and writes deterministic (INPUT-09,
// QA-11, ADR 0038); no real audio server is used.
type inputRig struct {
	b       *Backend
	tr      *tracker
	d       SourceInfo
	volumes []float64
	mutes   []bool
}

func newInputRig() *inputRig {
	r := &inputRig{b: New(quietLog(), ""), tr: &tracker{devices: map[uint32]mixer.Device{}, devMute: map[uint32]bool{}},
		d: SourceInfo{Device: mixer.Device{Name: "test-mic", Description: "Test microphone"}, Index: 1, Channels: 1, Volume: 1}}
	r.b.cur = &conn{}
	r.b.devGuard, r.b.devChans, r.b.devMuteWant = map[string]*guard{}, map[string]int{}, map[string]muteWant{}
	r.b.sourceWrite = func(_ string, _ int, v float64) error { r.volumes = append(r.volumes, v); return nil }
	r.b.sourceMuteWrite = func(_ string, v bool) error { r.mutes = append(r.mutes, v); return nil }
	return r
}

// report runs under wire just like handle (INPUT-09, ADR 0038).
func (r *inputRig) report(t *testing.T) []mixer.Event {
	t.Helper()
	r.b.wire.Lock()
	defer r.b.wire.Unlock()
	evs, err := r.b.sourceEvent(r.b.cur, r.tr, 1, false, func(uint32) (SourceInfo, bool, error) { return r.d, true, nil })
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// notify is report for tests that check a notification's error (INPUT-03,
// ADR 0049).
func (r *inputRig) notify() ([]mixer.Event, error) {
	r.b.wire.Lock()
	defer r.b.wire.Unlock()
	return r.b.sourceEvent(r.b.cur, r.tr, 1, false, func(uint32) (SourceInfo, bool, error) { return r.d, true, nil })
}

// longWindow keeps the new-input guard's window open for the rest of the
// test, so a slow run cannot end it early (INPUT-09, ADR 0038).
func (r *inputRig) longWindow() { r.b.devGuard[r.d.Name].until = time.Now().Add(time.Hour) }

func TestINPUT09_GuardDefendsRestoresAndReleases(t *testing.T) {
	r := newInputRig()
	ev := r.report(t)[0].(mixer.DeviceAdded)
	apply := func(a mixer.Action) {
		t.Helper()
		if err := r.b.Apply(a); err != nil {
			t.Fatal(err)
		}
	}
	apply(mixer.SetDeviceVolume{Device: r.d.Name, Volume: 0.4})
	apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true})
	keep := mixer.KeepDevice{Device: r.d.Name, Generation: ev.Device.Generation}
	apply(keep)
	if !slices.Equal(r.volumes, []float64{0.4}) || !slices.Equal(r.mutes, []bool{true}) {
		t.Fatalf("initial writes: volumes %v, mutes %v; want one of each", r.volumes, r.mutes)
	}
	r.d.Volume, r.d.Muted = 0.4, true
	r.report(t)
	r.d.Volume, r.d.Muted = 0.7, false
	if evs := r.report(t); len(evs) != 0 {
		t.Fatalf("restore reported as outside: %v", evs)
	}
	if !slices.Equal(r.volumes, []float64{0.4, 0.4}) || !slices.Equal(r.mutes, []bool{true, true}) {
		t.Fatalf("writes after distinct restore: volumes %v, mutes %v; want one more of each", r.volumes, r.mutes)
	}
	apply(keep)
	if len(r.volumes) != 2 || len(r.mutes) != 2 {
		t.Fatalf("KeepDevice repeated the corrections: volumes %v, mutes %v", r.volumes, r.mutes)
	}
	r.d.Muted = true
	apply(mixer.ForgetDeviceVolume{Device: r.d.Name})
	v := len(r.volumes)
	r.report(t)
	if len(r.volumes) != v {
		t.Fatal("old owner's volume still defended")
	}
	apply(mixer.ReleaseDevice{Device: r.d.Name, Generation: ev.Device.Generation})
	v, m := len(r.volumes), len(r.mutes)
	r.d.Muted = false
	if evs := r.report(t); len(evs) != 0 {
		t.Fatal("released restore leaked to future owner")
	}
	if len(r.volumes) != v || len(r.mutes) != m {
		t.Fatal("released guard wrote")
	}
	r.b.devGuard[r.d.Name].until = time.Now().Add(-time.Second)
	r.d.Muted = true
	if evs := r.report(t); len(evs) != 1 {
		t.Fatal("outside change suppressed after window")
	}
}

func TestMUTE07_HeldInputMuteConsumesEchoAndLogsOnlyChanges(t *testing.T) {
	r := newInputRig()
	var logs bytes.Buffer
	r.b.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	const (
		heldLog = "input mute change not taken over: the new-input guard holds the mute"
		echoLog = "input mute echo ignored: matches Apptrol's write"
	)
	generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true}); err != nil {
		t.Fatal(err)
	}
	r.d.Volume = 0.8
	if evs := r.report(t); len(evs) != 0 || strings.Contains(logs.String(), heldLog) || strings.Contains(logs.String(), echoLog) {
		t.Fatalf("volume-only notification produced events %v or a mute log:\n%s", evs, &logs)
	}
	if want, ok := r.b.devMuteWant[r.d.Name]; !ok || !want.muted {
		t.Fatal("volume-only notification used up the expected mute echo")
	}
	r.d.Muted = true
	if evs := r.report(t); len(evs) != 0 || strings.Contains(logs.String(), heldLog) {
		t.Fatalf("own echo produced events %v or a held-mute log:\n%s", evs, &logs)
	}
	if strings.Count(logs.String(), echoLog) != 1 {
		t.Fatalf("want exactly one mute echo log:\n%s", &logs)
	}
	if _, ok := r.b.devMuteWant[r.d.Name]; ok {
		t.Fatal("own echo did not consume the expected mute")
	}
	if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: generation}); err != nil {
		t.Fatal(err)
	}
	r.d.Muted = false
	if evs := r.report(t); len(evs) != 0 || strings.Count(logs.String(), heldLog) != 1 {
		t.Fatalf("restore produced events %v or did not log exactly one held mute:\n%s", evs, &logs)
	}
	if strings.Count(logs.String(), echoLog) != 1 {
		t.Fatalf("restore logged a mute echo:\n%s", &logs)
	}
	if want, ok := r.b.devMuteWant[r.d.Name]; !ok || !want.muted {
		t.Fatal("restore used up the expected echo of the correction")
	}
}

// An open guard window suppresses a mute change without a control mute.
// Answered, unreleased guards use the window record; pending and released
// guards retain the held-mute record. Expectations stay unchanged on the
// window path (INPUT-09, LOG-15, ADR 0038).
func TestINPUT09_OpenGuardWithoutMuteLogsDroppedChange(t *testing.T) {
	const (
		windowLog = "input mute change not taken over: the new-input guard window is open"
		heldLog   = "input mute change not taken over: the new-input guard holds the mute"
	)
	for _, tt := range []struct {
		name        string
		answered    bool
		released    bool
		expectation *muteWant
		wantLog     string
	}{
		{name: "answered without mute", answered: true, wantLog: windowLog},
		{name: "ownership pending", wantLog: heldLog},
		{name: "released without mute", answered: true, released: true, wantLog: heldLog},
		{name: "expired expectation", answered: true, expectation: &muteWant{muted: true, until: time.Now().Add(-time.Second)}, wantLog: windowLog},
		{name: "opposite expectation", answered: true, expectation: &muteWant{muted: false, until: time.Now().Add(ownMute)}, wantLog: windowLog},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newInputRig()
			var logs bytes.Buffer
			r.b.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
			switch {
			case tt.released:
				if err := r.b.Apply(mixer.ReleaseDevice{Device: r.d.Name, Generation: generation}); err != nil {
					t.Fatal(err)
				}
			case tt.answered:
				if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: generation}); err != nil {
					t.Fatal(err)
				}
			}
			g := r.b.devGuard[r.d.Name]
			if g.muted != nil || g.answered != tt.answered || g.released != tt.released {
				t.Fatalf("test guard does not hold the intended state: %+v", g)
			}
			if tt.expectation != nil {
				r.b.devMuteWant[r.d.Name] = *tt.expectation
			}
			logs.Reset()
			beforeWant, hadWant := r.b.devMuteWant[r.d.Name]
			beforeOwed := g.owedMute
			beforeVolumes, beforeMutes := slices.Clone(r.volumes), slices.Clone(r.mutes)

			r.d.Muted = true
			if evs := r.report(t); len(evs) != 0 {
				t.Fatalf("dropped mute change produced events: %v", evs)
			}
			if !slices.Equal(r.volumes, beforeVolumes) || !slices.Equal(r.mutes, beforeMutes) {
				t.Fatalf("dropped mute change wrote audio: volumes %v, mutes %v", r.volumes, r.mutes)
			}
			afterWant, hasWant := r.b.devMuteWant[r.d.Name]
			if hasWant != hadWant || (hadWant && afterWant != beforeWant) {
				t.Fatalf("dropped mute change altered devMuteWant: before %v, %v; after %v, %v", beforeWant, hadWant, afterWant, hasWant)
			}
			if g.owedMute != beforeOwed {
				t.Fatalf("dropped mute change altered owedMute: before %v, after %v", beforeOwed, g.owedMute)
			}
			if strings.Count(logs.String(), "input mute") != 1 || strings.Count(logs.String(), tt.wantLog) != 1 {
				t.Fatalf("want exactly one %q; logs:\n%s", tt.wantLog, &logs)
			}
			if !strings.Contains(logs.String(), "apptrol.device.name=test-mic") || !strings.Contains(logs.String(), "apptrol.muted=true") {
				t.Fatalf("mute-drop record lacks device name or mute:\n%s", &logs)
			}
		})
	}
}

func TestINPUT09_FailedWritesPreserveAReportedRestore(t *testing.T) {
	r := newInputRig()
	r.report(t)
	volume := mixer.SetDeviceVolume{Device: r.d.Name, Volume: 0.4}
	mute := mixer.SetDeviceMute{Device: r.d.Name, Muted: true}
	for _, a := range []mixer.Action{volume, mute} {
		if err := r.b.Apply(a); err != nil {
			t.Fatal(err)
		}
	}
	r.d.Volume, r.d.Muted = 0.4, true
	r.report(t)
	r.d.Description, r.d.Volume, r.d.Muted = "Renamed test microphone", 0.7, false
	latest := r.report(t)[0].(mixer.DeviceAdded).Device.Generation

	failed := errors.New("test write failure")
	writeVolume, writeMute := r.b.sourceWrite, r.b.sourceMuteWrite
	r.b.sourceWrite = func(string, int, float64) error { return failed }
	r.b.sourceMuteWrite = func(string, bool) error { return failed }
	for _, a := range []mixer.Action{volume, mute} {
		if err := r.b.Apply(a); !errors.Is(err, failed) {
			t.Fatalf("Apply(%T) = %v, want write failure", a, err)
		}
	}
	g := r.b.devGuard[r.d.Name]
	if !g.owedMute || *g.readMuted || *g.read != 0.7 {
		t.Fatalf("failed writes replaced the restore read: volume %v, muted %v, mute owed %v", *g.read, *g.readMuted, g.owedMute)
	}
	r.b.sourceWrite, r.b.sourceMuteWrite = writeVolume, writeMute
	if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: latest}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.volumes, []float64{0.4, 0.4}) || !slices.Equal(r.mutes, []bool{true, true}) {
		t.Fatalf("writes after retry: volumes %v, mutes %v; want initial writes and corrections", r.volumes, r.mutes)
	}
}

func TestMUTE07_ARefusedInputMuteDoesNotHideAnOutsideChange(t *testing.T) {
	r := newInputRig()
	r.report(t)
	r.b.devGuard[r.d.Name].until = time.Time{}
	refused := errors.New("test server refused the mute")
	r.b.sourceMuteWrite = func(string, bool) error { return refused }
	// An outside mute matching the refused write is genuine (MUTE-07, ADR 0049).
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true}); !errors.Is(err, refused) {
		t.Fatalf("Apply = %v, want refusal", err)
	}
	if _, ok := r.b.devMuteWant[r.d.Name]; ok {
		t.Error("refused input mute left an expected echo")
	}
	r.d.Muted = true
	want := []mixer.Event{mixer.DeviceMuteChanged{Name: r.d.Name, Muted: true}}
	if got := r.report(t); !slices.Equal(got, want) {
		t.Errorf("outside mute after refusal: got %v, want %v", got, want)
	}
}

func TestINPUT09_GuardWaitsForNewestIdentityAndSettlesMuteDebt(t *testing.T) {
	r := newInputRig()
	first := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true}); err != nil {
		t.Fatal(err)
	}
	r.d.Description = "Renamed test microphone"
	latest := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	if latest == first {
		t.Fatal("identity generation reused")
	}
	if err := r.b.Apply(mixer.ReleaseDevice{Device: r.d.Name, Generation: first}); err != nil {
		t.Fatal(err)
	}
	if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: first}); err != nil {
		t.Fatal(err)
	}
	if r.b.devGuard[r.d.Name].answered {
		t.Fatal("stale answer accepted")
	}
	r.b.devGuard[r.d.Name].until = time.Now().Add(-time.Second)
	if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: latest}); err != nil {
		t.Fatal(err)
	}
	if !r.mutes[len(r.mutes)-1] || len(r.mutes) < 2 {
		t.Fatal("held restore not settled after window")
	}
}

func TestINPUT09_RestoreReadBeforeDefaultTakeoverDoesNotChangeSavedMute(t *testing.T) {
	r := newInputRig()
	c := mixer.Control{Kind: mixer.Slider, Column: 8}
	m := mixer.New(mixer.Setup{Targets: map[string]mixer.Target{"mic": {ID: "mic", Kind: mixer.Input, FollowsDefault: true}}, Assignments: map[mixer.Control]string{c: "mic"}}, mixer.State{})
	drive := func(e mixer.Event) {
		t.Helper()
		for _, a := range m.Handle(e) {
			if err := r.b.Apply(a); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, e := range r.report(t) {
		drive(e)
	}
	r.d.Muted = true
	queued := r.report(t)
	drive(mixer.DefaultInputChanged{Name: r.d.Name})
	for _, e := range queued {
		drive(e)
	}
	if m.Snapshot().Muted[c] {
		t.Fatal("late restore became saved mute")
	}
	if r.mutes[len(r.mutes)-1] {
		t.Fatal("default control's unmuted state lost")
	}
}

func TestINPUT09_InputOutsideMuteWithDescriptionChangeComesBeforeRematch(t *testing.T) {
	r := newInputRig()
	r.report(t)
	r.b.devGuard[r.d.Name].until = time.Now().Add(-time.Second)
	r.d.Description, r.d.Muted = "Different test description", true
	evs := r.report(t)
	if len(evs) != 2 || evs[0] != (mixer.DeviceMuteChanged{Name: r.d.Name, Muted: true}) {
		t.Fatalf("outside mute not reported before rematch: %v", evs)
	}
}

func TestINPUT09_PendingDebtSurvivesAnUnchangedReadAfterWindow(t *testing.T) {
	r := newInputRig()
	r.report(t)
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true}); err != nil {
		t.Fatal(err)
	}
	r.d.Description = "Renamed test input"
	latest := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	r.b.devGuard[r.d.Name].until = time.Now().Add(-time.Second)
	r.report(t)
	if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: latest}); err != nil {
		t.Fatal(err)
	}
	if len(r.mutes) < 2 || !r.mutes[len(r.mutes)-1] {
		t.Fatal("unchanged read lost pending mute debt")
	}
}

func TestMUTE07_ARefusedInputMuteKeepsAnEarlierEcho(t *testing.T) {
	r := newInputRig()
	r.report(t)
	r.b.devGuard[r.d.Name].until = time.Time{}
	r.d.Muted = true
	r.report(t)
	refuse := false
	refused := errors.New("test server refused the mute")
	r.b.sourceMuteWrite = func(_ string, muted bool) error {
		if refuse {
			return refused
		}
		r.d.Muted = muted
		return nil
	}
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: false}); err != nil {
		t.Fatalf("accepted unmute: %v", err)
	}
	refuse = true
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true}); !errors.Is(err, refused) {
		t.Fatalf("Apply = %v, want refusal", err)
	}
	// The unmute's notification is Apptrol's own echo, not an outside change
	// that would cancel the mute's retry (MUTE-07, ADR 0049).
	if got := r.report(t); len(got) != 0 {
		t.Errorf("own unmute echo after a refused mute: got %v, want no events", got)
	}
}

func TestINPUT03_RefusedGuardRestoreOnNotificationIsReported(t *testing.T) {
	r := newInputRig()
	generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	r.longWindow()
	for _, a := range []mixer.Action{
		mixer.SetDeviceMute{Device: r.d.Name, Muted: true},
		mixer.KeepDevice{Device: r.d.Name, Generation: generation},
	} {
		if err := r.b.Apply(a); err != nil {
			t.Fatal(err)
		}
	}
	r.d.Muted = true
	r.report(t)
	// A failure of the connection itself ends the session (SVC-04). It comes
	// first: after a refusal the guard leaves the mute to the mixer.
	lost := errors.New("test connection failure")
	r.b.sourceMuteWrite = func(string, bool) error { return lost }
	r.d.Muted = false
	if _, err := r.notify(); !errors.Is(err, lost) {
		t.Fatalf("connection failure during restore: got %v, want it returned", err)
	}
	// The server unmutes the new microphone and refuses the guard's restore:
	// the connection stays, and the mixer hears the mute is unconfirmed so
	// M stays lit and the retry runs (INPUT-03, INPUT-09, ADR 0049).
	r.b.sourceMuteWrite = func(string, bool) error { return proto.ErrAccessDenied }
	r.d.Muted = true
	r.report(t)
	r.d.Muted = false
	evs, err := r.notify()
	if err != nil {
		t.Fatalf("refused restore dropped the connection: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("events after a refused restore: %v; want one DeviceMuteUnconfirmed", evs)
	}
	if u, ok := evs[0].(mixer.DeviceMuteUnconfirmed); !ok || u.Device != r.d.Name || !errors.Is(u.Err, proto.ErrAccessDenied) {
		t.Fatalf("event after a refused restore: %#v; want DeviceMuteUnconfirmed for %q", evs[0], r.d.Name)
	}
}

// guarded returns a rig whose new input Apptrol set to 40 % and muted, and
// whose server refuses further volume writes (INPUT-03, ADR 0049).
func guarded(t *testing.T) *inputRig {
	t.Helper()
	r := newInputRig()
	generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	r.longWindow()
	for _, a := range []mixer.Action{
		mixer.SetDeviceVolume{Device: r.d.Name, Volume: 0.4},
		mixer.SetDeviceMute{Device: r.d.Name, Muted: true},
		mixer.KeepDevice{Device: r.d.Name, Generation: generation},
	} {
		if err := r.b.Apply(a); err != nil {
			t.Fatal(err)
		}
	}
	r.d.Volume, r.d.Muted = 0.4, true
	r.report(t)
	r.volumes, r.mutes = nil, nil
	r.b.sourceWrite = func(string, int, float64) error { return proto.ErrAccessDenied }
	return r
}

// A refused volume restore must not keep the guard from restoring the mute:
// a new microphone the server unmuted could otherwise stay live with M dark
// (INPUT-03, INPUT-09, ADR 0049).
func TestINPUT03_RefusedVolumeRestoreStillRestoresMute(t *testing.T) {
	t.Run("notification, mute accepted", func(t *testing.T) {
		r := guarded(t)
		r.d.Volume, r.d.Muted = 0.7, false
		// The mute is restored; the volume's refusal is logged and the
		// session stays (INPUT-03, ADR 0049).
		if evs, err := r.notify(); err != nil || len(evs) != 0 {
			t.Fatalf("refused volume restore: events %v, err %v; want neither", evs, err)
		}
		if !slices.Equal(r.mutes, []bool{true}) {
			t.Fatalf("mute restores after a refused volume restore: %v; want [true]", r.mutes)
		}
	})

	t.Run("notification, mute refused too", func(t *testing.T) {
		r := guarded(t)
		var attempts int
		r.b.sourceMuteWrite = func(string, bool) error { attempts++; return proto.ErrAccessDenied }
		r.d.Volume, r.d.Muted = 0.7, false
		evs, err := r.notify()
		if err != nil {
			t.Fatalf("refused restores dropped the connection: %v", err)
		}
		if attempts != 1 {
			t.Fatalf("mute restore attempts: %d; want 1", attempts)
		}
		if len(evs) != 1 {
			t.Fatalf("events after refused restores: %v; want one DeviceMuteUnconfirmed", evs)
		}
		if u, ok := evs[0].(mixer.DeviceMuteUnconfirmed); !ok || u.Device != r.d.Name || !errors.Is(u.Err, proto.ErrAccessDenied) {
			t.Fatalf("event after refused restores: %#v; want DeviceMuteUnconfirmed for %q", evs[0], r.d.Name)
		}
	})

	// A connection failure in either restore ends the session even when the
	// other was refused: the reconnect snapshot applies the mute again, and
	// the mixer hears first that it is unconfirmed (SVC-04, LED-04,
	// ADR 0049).
	lost := errors.New("test connection failure")
	t.Run("notification, volume connection lost", func(t *testing.T) {
		r := guarded(t)
		r.b.sourceWrite = func(string, int, float64) error { return lost }
		r.d.Volume, r.d.Muted = 0.7, false
		evs, err := r.notify()
		if !errors.Is(err, lost) {
			t.Fatalf("lost volume restore: err %v; want the connection failure", err)
		}
		wantMuteAwaitsReconnect(t, evs, r.d.Name)
	})

	t.Run("notification, volume refused, mute connection lost", func(t *testing.T) {
		r := guarded(t)
		r.b.sourceMuteWrite = func(string, bool) error { return lost }
		r.d.Volume, r.d.Muted = 0.7, false
		evs, err := r.notify()
		if !errors.Is(err, lost) {
			t.Fatalf("lost mute restore beside a refused volume: err %v; want the connection failure", err)
		}
		wantMuteAwaitsReconnect(t, evs, r.d.Name)
	})

	t.Run("KeepDevice", func(t *testing.T) {
		r := guarded(t)
		r.d.Description, r.d.Volume, r.d.Muted = "Renamed test microphone", 0.7, false
		latest := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
		// The mute was accepted, so the service only logs the volume's
		// refusal and reports no unconfirmed mute.
		var volumeOnly VolumeRestoreError
		if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: latest}); !errors.Is(err, proto.ErrAccessDenied) || !errors.As(err, &volumeOnly) {
			t.Fatalf("KeepDevice with a refused volume restore: got %#v, want the refusal as a VolumeRestoreError", err)
		}
		if !slices.Equal(r.mutes, []bool{true}) {
			t.Fatalf("mute restores after a refused volume restore: %v; want [true]", r.mutes)
		}
	})
}

// Once the guard's restore of a new input's mute was refused and reported as
// unconfirmed, retrying it is the mixer's job, on its backoff: further
// notifications within the window must not send the mute again. A mixer
// retry the server accepts lets the guard defend later server changes again
// (INPUT-03, INPUT-09, ADR 0049).
func TestINPUT03_RefusedGuardMuteIsLeftToTheMixerBackoff(t *testing.T) {
	r := newInputRig()
	generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	r.longWindow()
	for _, a := range []mixer.Action{
		mixer.SetDeviceMute{Device: r.d.Name, Muted: true},
		mixer.KeepDevice{Device: r.d.Name, Generation: generation},
	} {
		if err := r.b.Apply(a); err != nil {
			t.Fatal(err)
		}
	}
	r.d.Muted = true
	r.report(t)
	r.mutes = nil

	var refused int
	r.b.sourceMuteWrite = func(string, bool) error { refused++; return proto.ErrAccessDenied }
	r.d.Muted = false
	if evs, err := r.notify(); err != nil || len(evs) != 1 {
		t.Fatalf("refused restore: events %v, err %v; want one DeviceMuteUnconfirmed", evs, err)
	}
	// Only the volume changes; the reading stays unmuted.
	r.d.Volume = 0.6
	evs, err := r.notify()
	if err != nil || len(evs) != 0 || refused != 1 {
		t.Fatalf("notification after a refused restore: events %v, err %v, mute writes %d; want no events and 1 write", evs, err, refused)
	}

	// The mixer's retry is the next mute write. Accepted, its echo is
	// expected, and the guard sets a later server unmute right again.
	r.b.sourceMuteWrite = func(_ string, v bool) error { r.mutes = append(r.mutes, v); return nil }
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true}); err != nil {
		t.Fatal(err)
	}
	r.d.Muted = true
	r.report(t)
	r.d.Muted = false
	r.report(t)
	if refused != 1 || !slices.Equal(r.mutes, []bool{true, true}) {
		t.Fatalf("after the mixer's retry: refused writes %d, accepted mutes %v; want 1 and [true true]", refused, r.mutes)
	}
}

// A guard write that broke the connection leaves the rest to the reconnect
// snapshot: no mute is sent on the dead connection, and KeepDevice's error
// reads as ErrNotConnected, so the service waits for the reconnect instead
// of retrying on the backoff (SVC-04, INPUT-03, ADR 0049).
func TestSVC04_GuardLeavesALostConnectionToTheReconnect(t *testing.T) {
	lost := errors.New("test connection failure")
	// renamed reports a new identity whose reading the server set to 70 %,
	// and unmuted unless stillMuted, so KeepDevice restores both or only the
	// volume.
	renamed := func(t *testing.T, r *inputRig, stillMuted bool) uint64 {
		t.Helper()
		r.d.Description, r.d.Volume, r.d.Muted = "Renamed test microphone", 0.7, stillMuted
		return r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	}
	for _, tt := range []struct {
		name             string
		volumeLost, keep bool
		// stillMuted leaves no mute due: the lost restore is of the volume
		// only and reads as VolumeRestoreError, so the service lights
		// nothing (LED-04, ADR 0049).
		stillMuted     bool
		wantMuteWrites int
	}{
		{name: "notification, volume lost", volumeLost: true},
		{name: "KeepDevice, volume lost", volumeLost: true, keep: true},
		{name: "KeepDevice, volume lost, no mute due", volumeLost: true, keep: true, stillMuted: true},
		{name: "KeepDevice, mute lost", keep: true, wantMuteWrites: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := guarded(t)
			var muteWrites int
			r.b.sourceWrite = func(string, int, float64) error { return nil }
			if tt.volumeLost {
				r.b.sourceWrite = func(string, int, float64) error { return lost }
			}
			r.b.sourceMuteWrite = func(string, bool) error {
				muteWrites++
				if tt.volumeLost {
					return nil
				}
				return lost
			}
			var err error
			if tt.keep {
				generation := renamed(t, r, tt.stillMuted)
				err = r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: generation})
			} else {
				r.d.Volume, r.d.Muted = 0.7, false
				_, err = r.notify()
			}
			if !errors.Is(err, lost) || !errors.Is(err, ErrNotConnected) {
				t.Errorf("lost restore: got %v, want the connection failure as ErrNotConnected", err)
			}
			var volumeOnly VolumeRestoreError
			if got := errors.As(err, &volumeOnly); got != tt.stillMuted {
				t.Errorf("lost restore read as VolumeRestoreError: %v, want %v (only a volume-only restore lights nothing)", got, tt.stillMuted)
			}
			if muteWrites != tt.wantMuteWrites {
				t.Errorf("mute writes on the lost connection: %d, want %d", muteWrites, tt.wantMuteWrites)
			}
		})
	}
}

// A refusal of the mixer's own SetDeviceMute is retried on the mixer's
// backoff: neither a KeepDevice in the same batch nor a later notification
// may send the mute again before. ReleaseDevice ends that wait (INPUT-03,
// INPUT-09, ADR 0049).
func TestINPUT03_RefusedMixerMuteIsLeftToTheMixerBackoff(t *testing.T) {
	r := newInputRig()
	generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	r.longWindow()
	var refused int
	r.b.sourceMuteWrite = func(string, bool) error { refused++; return proto.ErrAccessDenied }
	if err := r.b.Apply(mixer.SetDeviceMute{Device: r.d.Name, Muted: true}); !errors.Is(err, proto.ErrAccessDenied) {
		t.Fatalf("SetDeviceMute = %v, want the refusal", err)
	}
	if err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: generation}); err != nil || refused != 1 {
		t.Fatalf("KeepDevice after a refused mute: err %v, mute writes %d; want no error and 1 write", err, refused)
	}
	// Only the volume changes; the reading stays unmuted.
	r.d.Volume = 0.6
	if evs, err := r.notify(); err != nil || len(evs) != 0 || refused != 1 {
		t.Fatalf("notification after a refused mute: events %v, err %v, mute writes %d; want none and 1 write", evs, err, refused)
	}
	if err := r.b.Apply(mixer.ReleaseDevice{Device: r.d.Name, Generation: generation}); err != nil {
		t.Fatal(err)
	}
	if r.b.devGuard[r.d.Name].muteRefused {
		t.Error("ReleaseDevice kept the refusal: no control asks for a mute any more")
	}
}

// After the guard's mute restore was refused, a refused volume restore is
// logged and the session stays: a reconnect would send the mute again before
// the mixer's backoff (INPUT-03, ADR 0049).
func TestINPUT03_RefusedVolumeAfterARefusedGuardMuteKeepsTheSession(t *testing.T) {
	r := guarded(t)
	var logs bytes.Buffer
	r.b.log = slog.New(slog.NewTextHandler(&logs, nil))
	r.b.sourceWrite = func(_ string, _ int, v float64) error { r.volumes = append(r.volumes, v); return nil }
	var refused int
	r.b.sourceMuteWrite = func(string, bool) error { refused++; return proto.ErrAccessDenied }
	r.d.Muted = false
	if evs, err := r.notify(); err != nil || len(evs) != 1 {
		t.Fatalf("refused restore: events %v, err %v; want one DeviceMuteUnconfirmed", evs, err)
	}
	r.b.sourceWrite = func(string, int, float64) error { return proto.ErrAccessDenied }
	r.d.Volume = 0.7
	evs, err := r.notify()
	if err != nil || len(evs) != 0 || refused != 1 {
		t.Fatalf("refused volume restore after a refused mute: events %v, err %v, mute writes %d; want none, no error and 1 write", evs, err, refused)
	}
	if !strings.Contains(logs.String(), "audio server refused to restore the volume of a new input") {
		t.Errorf("refused volume restore not logged:\n%s", &logs)
	}
}

// wantMuteAwaitsReconnect checks that the mixer hears of an input mute left
// unconfirmed by a lost connection, waiting for the reconnect (LED-04,
// SVC-04, ADR 0049).
func wantMuteAwaitsReconnect(t *testing.T, evs []mixer.Event, device string) {
	t.Helper()
	if len(evs) != 1 {
		t.Fatalf("events %#v; want one DeviceMuteUnconfirmed", evs)
	}
	u, ok := evs[0].(mixer.DeviceMuteUnconfirmed)
	if !ok || u.Device != device || !u.AwaitAudio || !errors.Is(u.Err, ErrNotConnected) {
		t.Fatalf("event %#v; want DeviceMuteUnconfirmed for %q awaiting the reconnect", evs[0], device)
	}
}

// A guard restore lost with the connection ends the session, but a mute
// restore it left unconfirmed reaches the mixer first: otherwise M stayed
// dark while the server's unmute kept the microphone live through the
// outage, and the final mute skipped it. A lost volume restore with no mute
// due lights nothing (LED-04, SVC-07, SVC-04, ADR 0049).
func TestLED04_LostGuardRestoreOnNotificationReportsTheMute(t *testing.T) {
	lost := errors.New("test connection failure")
	for _, tt := range []struct {
		name                  string
		volumeLost, muteLost  bool
		unmuted, wantReported bool
	}{
		{name: "volume lost, mute due", volumeLost: true, unmuted: true, wantReported: true},
		{name: "mute lost", muteLost: true, unmuted: true, wantReported: true},
		{name: "volume lost, no mute due", volumeLost: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := guarded(t)
			r.b.sourceWrite = func(string, int, float64) error {
				if tt.volumeLost {
					return lost
				}
				return nil
			}
			r.b.sourceMuteWrite = func(_ string, m bool) error {
				if tt.muteLost {
					return lost
				}
				r.mutes = append(r.mutes, m)
				return nil
			}
			r.d.Volume, r.d.Muted = 0.7, !tt.unmuted
			evs, err := r.notify()
			if !errors.Is(err, lost) || !errors.Is(err, ErrNotConnected) {
				t.Fatalf("lost restore: err %v; want the connection failure as ErrNotConnected", err)
			}
			if len(r.mutes) != 0 {
				t.Errorf("mutes sent on the lost connection: %v; want none", r.mutes)
			}
			if !tt.wantReported {
				if len(evs) != 0 {
					t.Fatalf("lost volume restore with no mute due: events %#v; want none", evs)
				}
				return
			}
			wantMuteAwaitsReconnect(t, evs, r.d.Name)
		})
	}
}

// The session sends a failed notification's events before the error ends
// it, so a lost guard mute reaches the mixer (LED-04, SVC-07, ADR 0049).
func TestLED04_SessionSendsALostMuteBeforeItEnds(t *testing.T) {
	lost := guardLost{err: errors.New("test connection failure"), mute: true}
	unconfirmed := mixer.DeviceMuteUnconfirmed{Device: "test-mic", Err: lost, AwaitAudio: true}
	var sent []mixer.Event
	send := func(ev mixer.Event) error { sent = append(sent, ev); return nil }
	if err := deliver(send, []mixer.Event{unconfirmed}, lost); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("deliver = %v, want the notification's error", err)
	}
	if len(sent) != 1 || sent[0] != mixer.Event(unconfirmed) {
		t.Fatalf("sent before the session ended: %#v; want the DeviceMuteUnconfirmed", sent)
	}
}

// A KeepDevice while disconnected cannot send a due mute restore: it reads as
// ErrNotConnected, so the service keeps M lit until the reconnect and the
// final mute covers the input. With no mute due it succeeds, so M does not
// light for nothing (LED-04, SVC-07, SVC-04, ADR 0049).
func TestLED04_KeepDeviceWhileDisconnectedReportsADueMute(t *testing.T) {
	for _, tt := range []struct {
		name               string
		unmuted, windowEnd bool
		wantErr            bool
	}{
		{name: "unmuted within the window", unmuted: true, wantErr: true},
		{name: "unmute owed after the window", unmuted: true, windowEnd: true, wantErr: true},
		{name: "still muted", unmuted: false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := newInputRig()
			generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
			r.longWindow()
			for _, a := range []mixer.Action{
				mixer.SetDeviceMute{Device: r.d.Name, Muted: true},
				mixer.KeepDevice{Device: r.d.Name, Generation: generation},
			} {
				if err := r.b.Apply(a); err != nil {
					t.Fatal(err)
				}
			}
			r.d.Muted = true
			r.report(t)
			r.mutes = nil
			// A description change re-adds the input; the server unmuted it.
			r.d.Description, r.d.Muted = "Renamed test microphone", !tt.unmuted
			latest := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
			if tt.windowEnd {
				r.b.devGuard[r.d.Name].until = time.Now().Add(-time.Second)
			}
			r.b.setConn(nil)
			err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: latest})
			if tt.wantErr != errors.Is(err, ErrNotConnected) || (!tt.wantErr && err != nil) {
				t.Fatalf("KeepDevice while disconnected = %v; want ErrNotConnected: %v", err, tt.wantErr)
			}
			if len(r.mutes) != 0 {
				t.Errorf("mutes sent without a connection: %v", r.mutes)
			}
		})
	}
}

// A healthy socket awaiting resync also cannot restore a due mute (SVC-04, ADR 0049).
func TestLED04_KeepDeviceDuringResyncReportsDueMute(t *testing.T) {
	r := guarded(t)
	r.d.Description, r.d.Muted = "Renamed input", false
	generation := r.report(t)[0].(mixer.DeviceAdded).Device.Generation
	r.b.cur.resyncPending.Store(true)
	err := r.b.Apply(mixer.KeepDevice{Device: r.d.Name, Generation: generation})
	if !errors.Is(err, ErrNotConnected) || len(r.mutes) != 0 {
		t.Fatalf("pending resync: err %v, writes %v, want ErrNotConnected and no writes", err, r.mutes)
	}
}
