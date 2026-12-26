package pulse

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/mixer"
)

func props(kv ...string) proto.PropList {
	p := proto.PropList{}
	for i := 0; i < len(kv); i += 2 {
		p[kv[i]] = proto.PropListString(kv[i+1])
	}
	return p
}

func TestStreamFromReply(t *testing.T) {
	r := &proto.GetSinkInputInfoReply{
		SinkInputIndex: 57,
		MediaName:      "fallback",
		SinkIndex:      3,
		ChannelVolumes: proto.ChannelVolumes{proto.VolumeNorm / 2, proto.VolumeNorm / 2},
		Muted:          true,
		Properties:     props("application.name", "Firefox", "application.process.binary", "firefox", "media.name", "Tab"),
	}
	got := streamFromReply(r)
	want := StreamInfo{Stream: mixer.Stream{ID: 57, AppName: "Firefox", Binary: "firefox"},
		Media: "Tab", Volume: 0.5, Muted: true, Channels: 2, Sink: 3}
	if got != want {
		t.Errorf("got %+v, want %+v", got, want)
	}

	// Spotify reports only a name; the media name falls back to the field.
	r = &proto.GetSinkInputInfoReply{SinkInputIndex: 1, MediaName: "Spotify", Properties: props("application.name", "Spotify")}
	got = streamFromReply(r)
	if got.Binary != "" || got.Media != "Spotify" || got.Volume != 0 || got.Channels != 0 {
		t.Errorf("got %+v", got)
	}
}

func TestMEDIA10_StreamCorkedFromReply(t *testing.T) {
	for _, corked := range []bool{true, false} {
		r := &proto.GetSinkInputInfoReply{SinkInputIndex: 7, Corked: corked, Properties: props("application.name", "Firefox")}
		if got := streamFromReply(r); got.Corked != corked {
			t.Errorf("Corked = %v, want %v", got.Corked, corked)
		}
	}
}

func TestMEDIA10_StreamChanges(t *testing.T) {
	playing := mixer.Stream{ID: 7, AppName: "Firefox"}
	paused := mixer.Stream{ID: 7, AppName: "Firefox", Corked: true}
	outside := func(uint32, bool) bool { return true }
	ours := func(uint32, bool) bool { return false } // Apptrol muted it itself
	tests := []struct {
		name     string
		old      mixer.Stream
		wasMuted bool
		now      StreamInfo
		outside  func(uint32, bool) bool
		want     []mixer.Event
	}{
		{"nothing changed", playing, false, StreamInfo{Stream: playing}, outside, nil},
		{"paused", playing, false, StreamInfo{Stream: paused}, outside,
			[]mixer.Event{mixer.StreamCorkChanged{ID: 7, Corked: true}}},
		{"resumed", paused, false, StreamInfo{Stream: playing}, outside,
			[]mixer.Event{mixer.StreamCorkChanged{ID: 7, Corked: false}}},
		{"muted outside", playing, false, StreamInfo{Stream: playing, Muted: true}, outside,
			[]mixer.Event{mixer.StreamMuteChanged{ID: 7, Muted: true}}},
		{"muted by Apptrol", playing, false, StreamInfo{Stream: playing, Muted: true}, ours, nil},
		// One notification, two changes: neither may be lost.
		{"muted outside and paused", playing, false, StreamInfo{Stream: paused, Muted: true}, outside,
			[]mixer.Event{mixer.StreamMuteChanged{ID: 7, Muted: true}, mixer.StreamCorkChanged{ID: 7, Corked: true}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := streamChanges(tt.old, tt.wasMuted, tt.now, tt.outside)
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// (INPUT-04, PRIO-02)
//
// The mixer is told a stream's level when it changed, so talk-over does not
// raise a stream that was turned down elsewhere; an unchanged read says nothing.
func TestINPUT04_StreamLevelReportedWhenItChanged(t *testing.T) {
	tab := StreamInfo{Stream: mixer.Stream{ID: 7, AppName: "Firefox"}, Volume: 0.1}
	if got := streamLevel(tab, 0.1, true); got != nil {
		t.Errorf("unchanged level reported: %v", got)
	}
	want := []mixer.Event{mixer.StreamVolumeChanged{ID: 7, Volume: 0.1}}
	if got := streamLevel(tab, 0.8, true); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if got := streamLevel(tab, 0, false); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("first read: got %v, want %v", got, want)
	}
}

// (PRIO-03, PRIO-02, #291)
//
// A volume the new-stream guard set again is not reported as the stream's
// level: it is the level the server restored and Apptrol rejected, and the
// mixer would clamp talk-over to it.
func TestPRIO03_DefendedVolumeRestoreIsNotReportedAsTheLevel(t *testing.T) {
	playing := mixer.Stream{ID: 7, AppName: "Firefox"}
	outside := func(uint32, bool) bool { return true }
	outsideVol := func(uint32, float64) bool { return true }
	restored := StreamInfo{Stream: playing, Volume: 0.3}
	if got := streamUpdate(playing, false, 1, true, true, restored, outside, outsideVol); len(got) != 0 {
		t.Errorf("rejected level reported: %v", got)
	}
	want := []mixer.Event{mixer.StreamVolumeChanged{ID: 7, Volume: 0.3}}
	if got := streamUpdate(playing, false, 1, true, false, restored, outside, outsideVol); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("got %v, want %v", got, want)
	}
	// The other changes of the same notification still count.
	paused := StreamInfo{Stream: mixer.Stream{ID: 7, AppName: "Firefox", Corked: true}, Volume: 0.3, Muted: true}
	mixed := []mixer.Event{mixer.StreamMuteChanged{ID: 7, Muted: true}, mixer.StreamCorkChanged{ID: 7, Corked: true}}
	if got := streamUpdate(playing, false, 1, true, true, paused, outside, outsideVol); fmt.Sprint(got) != fmt.Sprint(mixed) {
		t.Errorf("got %v, want %v", got, mixed)
	}
}

// (INPUT-04, PRIO-02, PRIO-03, #291)
//
// Echoes of Apptrol's own stream volume writes — including two writes in
// flight, out-of-order arrivals, rounded values and guard rewrites — are not
// reported as outside volume changes. Unmatched, expired or failed writes still
// report changes.
func TestINPUT04_OwnStreamVolumeEchoesAreFiltered(t *testing.T) {
	playing := mixer.Stream{ID: 7, AppName: "Firefox"}
	outsideMute := func(uint32, bool) bool { return true }
	newBackend := func() *Backend {
		b := New(quietLog(), "")
		b.cur = &conn{}
		b.channels = map[uint32]int{7: 2}
		b.guards = map[uint32]*guard{}
		b.streamWrite = func(uint32, int, float64) error { return nil }
		return b
	}
	notify := func(b *Backend, wasVol, nowVol float64) []mixer.Event {
		return streamUpdate(playing, false, wasVol, true, false,
			StreamInfo{Stream: playing, Volume: nowVol, Channels: 2},
			outsideMute, b.outsideStreamVolume)
	}

	t.Run("order a: fader 10 to 25 then 10 echo", func(t *testing.T) {
		b := newBackend()
		if err := b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.10}); err != nil {
			t.Fatal(err)
		}
		if err := b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.25}); err != nil {
			t.Fatal(err)
		}
		if evs := notify(b, 0.25, 0.10); len(evs) != 0 {
			t.Fatalf("10 %% echo reported: %v", evs)
		}
		if evs := notify(b, 0.10, 0.25); len(evs) != 0 {
			t.Fatalf("25 %% echo reported: %v", evs)
		}
	})

	t.Run("order b: release 80 and press 25 with late echoes", func(t *testing.T) {
		b := newBackend()
		_ = b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.25})
		_ = b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.80})
		if evs := notify(b, 0.80, 0.25); len(evs) != 0 {
			t.Fatalf("late 25 %% echo reported: %v", evs)
		}
		_ = b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.25})
		if evs := notify(b, 0.25, 0.80); len(evs) != 0 {
			t.Fatalf("late 80 %% echo reported: %v", evs)
		}
		if evs := notify(b, 0.80, 0.25); len(evs) != 0 {
			t.Fatalf("second 25 %% echo reported: %v", evs)
		}
	})

	t.Run("out of order and rounded echo", func(t *testing.T) {
		b := newBackend()
		target := 102.0 / 127
		rounded := fromChannelVolumes(channelVolumes(2, target))
		_ = b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.25})
		_ = b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: target})
		if evs := notify(b, 0.25, rounded); len(evs) != 0 {
			t.Fatalf("rounded echo reported: %v", evs)
		}
		if evs := notify(b, rounded, 0.25); len(evs) != 0 {
			t.Fatalf("out-of-order echo reported: %v", evs)
		}
	})

	t.Run("outside change, expired entry, and failed write still report", func(t *testing.T) {
		b := newBackend()
		_ = b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.80})
		want := []mixer.Event{mixer.StreamVolumeChanged{ID: 7, Volume: 0.10}}
		if evs := notify(b, 0.80, 0.10); fmt.Sprint(evs) != fmt.Sprint(want) {
			t.Fatalf("outside change: got %v, want %v", evs, want)
		}
		b.volWant[7] = []volumeWant{{volume: 0.50, until: time.Now().Add(-time.Second)}}
		want = []mixer.Event{mixer.StreamVolumeChanged{ID: 7, Volume: 0.50}}
		if evs := notify(b, 0.10, 0.50); fmt.Sprint(evs) != fmt.Sprint(want) {
			t.Fatalf("expired echo: got %v, want %v", evs, want)
		}
		b.streamWrite = func(uint32, int, float64) error { return errors.New("refused") }
		if err := b.Apply(mixer.SetStreamVolume{StreamID: 7, Volume: 0.40}); err == nil {
			t.Fatal("expected write error")
		}
		want = []mixer.Event{mixer.StreamVolumeChanged{ID: 7, Volume: 0.40}}
		if evs := notify(b, 0.50, 0.40); fmt.Sprint(evs) != fmt.Sprint(want) {
			t.Fatalf("failed write hid read: got %v, want %v", evs, want)
		}
	})

	t.Run("defend rewrite echo is filtered", func(t *testing.T) {
		b := newBackend()
		g := newGuardNow()
		wantVol := 0.80
		g.volume = &wantVol
		b.guards[7] = g
		defended, err := b.defend(nil, StreamInfo{Stream: playing, Volume: 0.30, Channels: 2})
		if err != nil || !defended {
			t.Fatalf("defend = %v, %v; want true, nil", defended, err)
		}
		if evs := notify(b, 0.30, 0.80); len(evs) != 0 {
			t.Fatalf("defend rewrite echo reported: %v", evs)
		}
	})
}

// (INPUT-04, INPUT-06, PRIO-02, #291)
//
// End-to-end through Backend.Apply, streamUpdate and Mixer.Handle for both
// late-echo orders reported in the review of 4b0caa3.
func TestINPUT04_LateOwnVolumeEchoesDoNotCorruptTalkOver(t *testing.T) {
	setup := func() (*Backend, *mixer.Mixer, mixer.Stream, func([]mixer.Action), func(float64, float64)) {
		b := New(quietLog(), "")
		b.cur = &conn{}
		s := mixer.Stream{ID: 10, AppName: "Spotify"}
		b.channels = map[uint32]int{s.ID: 2}
		b.guards = map[uint32]*guard{}
		b.streamWrite = func(uint32, int, float64) error { return nil }
		cfg := mixer.Setup{
			Targets: map[string]mixer.Target{
				"spotify": {ID: "spotify", Name: "Spotify", Kind: mixer.App, Match: []string{"spotify"}},
				"mic":     {ID: "mic", Name: "Mic", Kind: mixer.Input, Match: []string{"mic"}, TalkOverVolume: 25},
			},
			Assignments: map[mixer.Control]string{
				{Kind: mixer.Slider, Column: 1}: "spotify",
				{Kind: mixer.Slider, Column: 8}: "mic",
			},
			Buttons: map[mixer.LED]mixer.Button{
				{Button: mixer.ButtonS, Column: 8}: {Mode: mixer.ModeTalkOver},
			},
		}
		m := mixer.New(cfg, mixer.State{})
		apply := func(acts []mixer.Action) {
			for _, a := range acts {
				if v, ok := a.(mixer.SetStreamVolume); ok {
					if err := b.Apply(v); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		apply(m.Handle(mixer.AudioSnapshot{
			Streams:       []mixer.Stream{s},
			StreamVolumes: map[uint32]float64{s.ID: 0.80},
		}))
		echo := func(wasVol, nowVol float64) {
			evs := streamUpdate(s, false, wasVol, true, false,
				StreamInfo{Stream: s, Volume: nowVol, Channels: 2},
				b.outsideStreamMute, b.outsideStreamVolume)
			for _, ev := range evs {
				apply(m.Handle(ev))
			}
		}
		return b, m, s, apply, echo
	}
	lastVol := func(acts []mixer.Action) (float64, bool) {
		var vol float64
		var found bool
		for _, a := range acts {
			if v, ok := a.(mixer.SetStreamVolume); ok {
				vol, found = v.Volume, true
			}
		}
		return vol, found
	}

	// The service applies volume actions in order. Even a failed or skipped
	// action counts when deciding which writes came after a read (SVC-04,
	// INPUT-04, ADR 0015, ADR 0020).
	t.Run("timeout then release then new press overtakes a read", func(t *testing.T) {
		b, m, s, apply, _ := setup()
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 64}))
		press := mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}
		release := mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}
		fail := func(ev mixer.Event, want error) {
			t.Helper()
			for _, a := range m.Handle(ev) {
				if v, ok := a.(mixer.SetStreamVolume); ok {
					if err := b.Apply(v); !errors.Is(err, want) {
						t.Fatalf("Apply = %v, want %v", err, want)
					}
					return
				}
			}
			t.Fatalf("missing volume action for %T", ev)
		}
		b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
		fail(press, context.DeadlineExceeded)
		fail(release, ErrNotConnected)
		read := func(level float64) mixer.AudioSnapshot {
			streams := []StreamInfo{{Stream: s, Channels: 2, Volume: level}}
			snap := Snapshot(streams, nil, nil, "", "")
			snap.StreamVolumes = streamVolumes(streams)
			snap.Resync = b.resyncVolumes(streams, nil, true)
			b.cur.resyncPending.Store(false)
			return snap
		}
		b.streamWrite = func(uint32, int, float64) error { return nil }
		restore := m.Handle(read(0.25))
		if got, ok := lastVol(restore); !ok || got != 64.0/127 {
			t.Fatalf("missed release = %v, set=%v", got, ok)
		}
		apply(restore)
		stale := read(64.0 / 127)
		apply(m.Handle(press))
		if got, ok := lastVol(m.Handle(stale)); ok {
			t.Fatalf("stale snapshot issued volume %v", got)
		}
		if got, ok := lastVol(m.Handle(release)); !ok || got != 64.0/127 {
			t.Fatalf("final release = %v, set=%v", got, ok)
		}
	})

	t.Run("order a: fader 10 to 80 during talk-over then late 10 echo", func(t *testing.T) {
		_, m, _, apply, echo := setup()
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 102}))
		apply(m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))
		move10 := m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 13}) // ~10.2 %
		apply(move10)
		v10, ok := lastVol(move10)
		if !ok {
			t.Fatal("expected 10 % write")
		}
		move80 := m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 102})
		apply(move80)
		echo(0.25, v10) // late echo of the 10 % write
		release := m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8})
		got, ok := lastVol(release)
		if !ok || math.Abs(got-102.0/127) > 1e-9 {
			t.Fatalf("release volume = %v (set=%v), want %.4f (not %.4f)", got, ok, 102.0/127, v10)
		}
	})

	t.Run("order b: release and press again before restore echo", func(t *testing.T) {
		_, m, _, apply, echo := setup()
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 1}, Value: 102}))
		apply(m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))
		apply(m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
		echo(102.0/127, 0.25) // late echo of first duck
		press2 := m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8})
		apply(press2)
		got, ok := lastVol(press2)
		if !ok || math.Abs(got-0.25) > 1e-9 {
			t.Fatalf("second press volume = %v (set=%v), want 0.25", got, ok)
		}
		echo(0.25, 102.0/127) // late echo of restore must not stick while mic is live
		release2 := m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8})
		got, ok = lastVol(release2)
		if !ok || math.Abs(got-102.0/127) > 1e-9 {
			t.Fatalf("second release volume = %v (set=%v), want %.4f", got, ok, 102.0/127)
		}
	})
}

// (INPUT-04, #291)
func TestINPUT04_StreamVolumesInSnapshot(t *testing.T) {
	if got := streamVolumes(nil); got != nil {
		t.Fatalf("empty snapshot volumes = %v, want nil", got)
	}
	got := streamVolumes([]StreamInfo{
		{Stream: mixer.Stream{ID: 1}, Volume: 0.0, Channels: 2},
		{Stream: mixer.Stream{ID: 2}, Volume: 0.15, Channels: 2},
		{Stream: mixer.Stream{ID: 3}, Volume: 0.50, Channels: 0},
	})
	if v, ok := got[1]; !ok || v != 0 {
		t.Fatalf("zero-volume stream = %v (%v), want 0 (true)", v, ok)
	}
	if v, ok := got[2]; !ok || v != 0.15 {
		t.Fatalf("quiet stream = %v (%v), want 0.15 (true)", v, ok)
	}
	if _, ok := got[3]; ok {
		t.Fatal("channel-less stream should stay unknown")
	}
}

func TestMEDIA10_CorkingIsNotANewStream(t *testing.T) {
	if !mixer.SameStream(mixer.Stream{ID: 7, AppName: "Firefox"}, mixer.Stream{ID: 7, AppName: "Firefox", Corked: true}) {
		t.Error("a paused stream counts as a different stream; it would be matched and set again")
	}
	if mixer.SameStream(mixer.Stream{ID: 7, AppName: "Firefox"}, mixer.Stream{ID: 7, AppName: "Vivaldi"}) {
		t.Error("a stream with a new application.name counts as the same stream")
	}
}

func TestSourceFromReply(t *testing.T) {
	mic := &proto.GetSourceInfoReply{
		SourceIndex: 4, SourceName: "alsa_input.goxlr", MonitorSourceIndex: proto.Undefined,
		ChannelVolumes: proto.ChannelVolumes{proto.VolumeNorm},
		Properties:     props("device.description", "GoXLR Mini Mic"),
	}
	got, ok := sourceFromReply(mic)
	want := SourceInfo{Device: mixer.Device{Name: "alsa_input.goxlr", Description: "GoXLR Mini Mic"}, Index: 4, Volume: 1, Channels: 1}
	if !ok || got != want {
		t.Errorf("got %+v %v, want %+v", got, ok, want)
	}

	noDesc := &proto.GetSourceInfoReply{SourceName: "raw", MonitorSourceIndex: proto.Undefined}
	if got, _ := sourceFromReply(noDesc); got.Description != "raw" {
		t.Errorf("description falls back to the name, got %q", got.Description)
	}

	// Monitors of outputs are not capture devices (CFG-05).
	monitor := &proto.GetSourceInfoReply{SourceName: "alsa_output.goxlr.monitor", MonitorSourceIndex: 2,
		Properties: props("device.description", "Monitor of GoXLR")}
	if _, ok := sourceFromReply(monitor); ok {
		t.Error("monitor accepted")
	}
	classMonitor := &proto.GetSourceInfoReply{SourceName: "m", MonitorSourceIndex: proto.Undefined,
		Properties: props("device.class", "monitor")}
	if _, ok := sourceFromReply(classMonitor); ok {
		t.Error("device.class=monitor accepted")
	}
}

func TestCTRL02_ChannelVolumes(t *testing.T) {
	cv := channelVolumes(2, 0.5)
	if len(cv) != 2 || cv[0] != proto.VolumeNorm/2 || cv[1] != cv[0] {
		t.Errorf("channelVolumes(2, 0.5) = %v", cv)
	}
	if v := fromChannelVolumes(cv); math.Abs(v-0.5) > 1e-9 {
		t.Errorf("round trip = %v", v)
	}
	// CTRL-03: never above 150 %, never below 0.
	if cv := channelVolumes(1, 1.7); cv[0] != proto.NormVolume(1.5) {
		t.Errorf("1.7 -> %v, want 150 %%", cv[0])
	}
	if v := fromChannelVolumes(channelVolumes(2, 1.5)); math.Abs(v-1.5) > 1e-9 {
		t.Errorf("150 %% round trip = %v", v)
	}
	if cv := channelVolumes(1, -1); cv[0] != proto.VolumeMuted {
		t.Errorf("-1 -> %v, want 0", cv[0])
	}
	if cv := channelVolumes(0, 1); len(cv) != 1 {
		t.Errorf("0 channels -> %d volumes, want 1", len(cv))
	}
	if v := fromChannelVolumes(nil); v != 0 {
		t.Errorf("no channels -> %v", v)
	}
	// A slider at the top gives exactly 100 %.
	if cv := channelVolumes(2, mixer.Volume(mixer.MaxValue)); cv[0] != proto.VolumeNorm {
		t.Errorf("slider at 127 -> %v", cv[0])
	}
}

func TestProp(t *testing.T) {
	p := props("a", "x", "empty", "")
	if prop(p, "a", "d") != "x" || prop(p, "empty", "d") != "d" || prop(p, "missing", "d") != "d" {
		t.Error("prop")
	}
}

func TestErrorKinds(t *testing.T) {
	if !IsGone(proto.ErrNoSuchEntity) || IsGone(proto.ErrAccessDenied) || IsGone(io.EOF) {
		t.Error("IsGone")
	}
	if !isServerError(proto.ErrAccessDenied) || isServerError(io.EOF) || isServerError(context.DeadlineExceeded) {
		t.Error("isServerError")
	}
}

func TestSnapshot(t *testing.T) {
	ev := Snapshot(
		[]StreamInfo{{Stream: mixer.Stream{ID: 1, AppName: "a"}}},
		[]SourceInfo{{Device: mixer.Device{Name: "n", Description: "d"}}},
		[]SinkInfo{{Device: mixer.Device{Name: "out", Description: "Out"}}}, "out", "n")
	if len(ev.Streams) != 1 || ev.Streams[0].ID != 1 || len(ev.Devices) != 1 || ev.Devices[0].Name != "n" ||
		len(ev.Outputs) != 1 || ev.Outputs[0].Name != "out" || ev.DefaultOutput != "out" || ev.DefaultInput != "n" {
		t.Errorf("Snapshot = %+v", ev)
	}
}

func TestOUT12_SinkFromReply(t *testing.T) {
	r := &proto.GetSinkInfoReply{
		SinkIndex:      4,
		SinkName:       "alsa_output.test.analog-stereo",
		ChannelVolumes: proto.ChannelVolumes{proto.VolumeNorm / 4, proto.VolumeNorm / 4},
		Mute:           true,
		Properties:     props("device.description", "Test Speakers"),
	}
	want := SinkInfo{Device: mixer.Device{Name: "alsa_output.test.analog-stereo", Description: "Test Speakers"},
		Index: 4, Volume: 0.25, Muted: true, Channels: 2}
	want.Volumes = r.ChannelVolumes
	if got := sinkFromReply(r); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
	// Without a description, the name stands in for it.
	if got := sinkFromReply(&proto.GetSinkInfoReply{SinkName: "null"}); got.Description != "null" {
		t.Errorf("description = %q", got.Description)
	}
}

// An output device's life as the server reports it, one notification after
// another: appearing, renaming and going away each become one event; a change
// of only its volume, and a repeated notification, become none. Mute changes
// are separate events (OUT-05). The
// tracker holds the device as last reported, so a rename is not reported
// twice (OUT-12, ADR 0027).
func TestOUT12_OutputChanges(t *testing.T) {
	speakers := mixer.Device{Name: "alsa_output.test.analog-stereo", Description: "Test Speakers"}
	renamed := mixer.Device{Name: speakers.Name, Description: "Renamed Speakers"}
	sink := func(d mixer.Device, volume float64, muted bool) SinkInfo {
		return SinkInfo{Device: d, Index: 3, Volume: volume, Muted: muted, Channels: 2}
	}
	steps := []struct {
		name    string
		removed bool
		now     SinkInfo // what the server reports when asked
		want    []mixer.Event
		tracked *mixer.Device // the tracker's entry afterwards; nil = none
	}{
		{"appeared", false, sink(speakers, 0.8, false), []mixer.Event{mixer.OutputAdded{Device: speakers}}, &speakers},
		{"turned down and muted", false, sink(speakers, 0.3, true), []mixer.Event{mixer.OutputMuteChanged{Name: speakers.Name, Muted: true}}, &speakers},
		{"turned up past 100 % and unmuted", false, sink(speakers, 1.2, false), []mixer.Event{mixer.OutputMuteChanged{Name: speakers.Name}}, &speakers},
		{"renamed and muted", false, sink(renamed, 1.2, true), []mixer.Event{mixer.OutputMuteChanged{Name: speakers.Name, Muted: true}, mixer.OutputAdded{Device: renamed}}, &renamed},
		{"renamed, the same notification again", false, sink(renamed, 1.2, true), nil, &renamed},
		{"renamed, then unmuted", false, sink(renamed, 1.2, false), []mixer.Event{mixer.OutputMuteChanged{Name: speakers.Name}}, &renamed},
		{"removed", true, SinkInfo{}, []mixer.Event{mixer.OutputRemoved{Name: speakers.Name}}, nil},
		{"removed again", true, SinkInfo{}, nil, nil},
	}
	tr := &tracker{outputs: map[uint32]mixer.Device{}}
	for _, st := range steps {
		got, err := outputChange(tr, 3, st.removed, func(uint32) (SinkInfo, error) { return st.now, nil })
		if err != nil {
			t.Fatalf("%s: err = %v", st.name, err)
		}
		if fmt.Sprint(got) != fmt.Sprint(st.want) {
			t.Errorf("%s: events = %v, want %v", st.name, got, st.want)
		}
		d, ok := tr.outputs[3]
		switch {
		case st.tracked == nil && ok:
			t.Errorf("%s: still tracked as %+v", st.name, d)
		case st.tracked != nil && (!ok || d != *st.tracked):
			t.Errorf("%s: tracked %+v (%v), want %+v", st.name, d, ok, *st.tracked)
		}
	}
}

// A notification about an output that cannot be read: gone in the meantime
// counts as removed; another error ends the session and changes nothing
// (OUT-12, ADR 0027).
func TestOUT12_OutputChangeReadErrors(t *testing.T) {
	speakers := mixer.Device{Name: "alsa_output.test.analog-stereo", Description: "Test Speakers"}
	fails := func(err error) func(uint32) (SinkInfo, error) {
		return func(uint32) (SinkInfo, error) { return SinkInfo{}, err }
	}
	tests := []struct {
		name    string
		known   bool // the tracker knows speakers at index 3
		read    func(uint32) (SinkInfo, error)
		want    []mixer.Event
		wantErr bool
		kept    bool
	}{
		{"gone before it was read", true, fails(proto.ErrNoSuchEntity),
			[]mixer.Event{mixer.OutputRemoved{Name: speakers.Name}}, false, false},
		{"unknown and gone", false, fails(proto.ErrNoSuchEntity), nil, false, false},
		{"read failed", true, fails(proto.ErrAccessDenied), nil, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := &tracker{outputs: map[uint32]mixer.Device{}}
			if tt.known {
				tr.outputs[3] = speakers
			}
			got, err := outputChange(tr, 3, false, tt.read)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v", err)
			}
			if fmt.Sprint(got) != fmt.Sprint(tt.want) {
				t.Errorf("events = %v, want %v", got, tt.want)
			}
			if d, kept := tr.outputs[3]; kept != tt.kept || (kept && d != speakers) {
				t.Errorf("tracked %+v (%v), want kept = %v", d, kept, tt.kept)
			}
		})
	}
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSVC04_ApplyWithoutConnection(t *testing.T) {
	b := New(quietLog(), "")
	for _, a := range []mixer.Action{
		mixer.SetStreamVolume{StreamID: 1, Volume: 1}, mixer.SetStreamMute{StreamID: 1},
		mixer.ReleaseStream{StreamID: 1, Unmute: true},
		mixer.SetDeviceVolume{Device: "x"}, mixer.SetDeviceMute{Device: "x"},
		mixer.SetOutputVolume{Device: "x", Volume: 0.5},
	} {
		if err := b.Apply(a); !errors.Is(err, ErrNotConnected) {
			t.Errorf("Apply(%+v) = %v, want ErrNotConnected", a, err)
		}
	}
	// ReleaseStream without Unmute only disarms local guard state (CTRL-06, #292).
	if err := b.Apply(mixer.ReleaseStream{StreamID: 1}); err != nil {
		t.Errorf("Apply(ReleaseStream{Unmute:false}) = %v, want nil", err)
	}
	// Actions that are not about audio are ignored.
	if err := b.Apply(mixer.SetLED{}); err != nil {
		t.Errorf("Apply(SetLED) = %v", err)
	}
}

// The volume Apptrol sets on a new output is what its guard defends against
// WirePlumber's remembered volume; an output that is not new has no guard
// (OUT-05, PRIO-03, ADR 0027).
func TestOUT05_GuardKeepsTheVolumeSetOnANewOutput(t *testing.T) {
	b := New(quietLog(), "")
	b.outChans, b.outGuard = map[string]int{}, map[string]*guard{}
	b.outGuard["new"] = newGuardNow()
	_ = b.Apply(mixer.SetOutputVolume{Device: "new", Volume: 0.3})
	_ = b.Apply(mixer.SetOutputVolume{Device: "old", Volume: 0.6})
	g := b.outGuard["new"]
	if g.volume == nil || *g.volume != 0.3 || g.muted != nil {
		t.Fatalf("guard = %+v, want volume 0.3 and no mute", g)
	}
	if v, _, _ := g.check(1, false); v == nil || *v != 0.3 {
		t.Errorf("the server restored 100 %%; guard returned %v", v)
	}
	if _, guarded := b.outGuard["old"]; guarded {
		t.Error("an output that is not new got a guard")
	}
}

// A slider moved while the new-output guard is writing the volume it had set
// before wins: its write waits for the guard's, instead of being overwritten
// by it, and the guard defends the new value from then on (OUT-01, OUT-05,
// ADR 0027).
func TestOUT01_LatestSliderPositionWinsOverAGuardWrite(t *testing.T) {
	b := New(quietLog(), "")
	b.cur = &conn{} // never used: writes go through outputWrite
	testSeedBalance(b, "spk")
	b.outChans, b.outGuard = map[string]int{"spk": 2}, map[string]*guard{"spk": newGuardNow()}
	v := 1.0
	b.outGuard["spk"].volume = &v // the slider was at 100 % when the output appeared

	var mu sync.Mutex
	var writes []float64 // in the order they finished
	guardWriting, sliderWaits := make(chan struct{}), make(chan struct{})
	b.beforeWire = func() { close(sliderWaits) }
	b.outputWrite = func(_ string, cv proto.ChannelVolumes) error {
		v := float64(percent(outputLevel(cv))) / 100
		if v == 1.0 {
			// The guard's write lasts until the slider's Apply is at wire:
			// if Apply did not wait there, its write would finish first.
			close(guardWriting)
			<-sliderWaits
		}
		mu.Lock()
		writes = append(writes, v)
		mu.Unlock()
		return nil
	}

	// The server restored 50 %; the guard sets 100 % again, holding wire as
	// session does around handle.
	guardDone := make(chan error, 1)
	go func() {
		b.wire.Lock()
		defer b.wire.Unlock()
		guardDone <- testDefendOutput(b, SinkInfo{Device: mixer.Device{Name: "spk"}, Volume: 0.5, Channels: 2})
	}()
	<-guardWriting
	if err := b.Apply(mixer.SetOutputVolume{Device: "spk", Volume: 0.1}); err != nil {
		t.Fatal(err)
	}
	if err := <-guardDone; err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 2 || writes[len(writes)-1] != 0.1 {
		t.Fatalf("writes in order = %v, want the slider's 0.1 last", writes)
	}
	if g := b.outGuard["spk"]; g.volume == nil || *g.volume != 0.1 {
		t.Errorf("guard defends %v, want 0.1", g.volume)
	}
}

// An output a reload left without a control is released: within the guard's
// window, a volume changed elsewhere then stays, instead of being set back to
// what Apptrol set; a control taking it back is defended again (OUT-01,
// CTRL-06, ADR 0027). Releasing waits for a guard write in progress.
func TestCTRL06_ReleasedOutputIsNoLongerDefended(t *testing.T) {
	b := New(quietLog(), "")
	b.cur = &conn{} // never used: writes go through outputWrite
	testSeedBalance(b, "spk")
	b.outChans, b.outGuard = map[string]int{"spk": 2}, map[string]*guard{"spk": newGuardNow()}
	var writes []float64
	b.outputWrite = func(_ string, cv proto.ChannelVolumes) error {
		v := float64(percent(outputLevel(cv))) / 100
		writes = append(writes, v)
		return nil
	}
	if err := b.Apply(mixer.SetOutputVolume{Device: "spk", Volume: 1}); err != nil {
		t.Fatal(err)
	}

	// The reload releases it while an event is being handled: it waits.
	b.wire.Lock()
	waits := make(chan struct{})
	b.beforeWire = func() { close(waits) }
	released := make(chan error, 1)
	go func() { released <- b.Apply(mixer.ReleaseOutput{Device: "spk"}) }()
	<-waits
	b.mu.Lock()
	early := b.outGuard["spk"].volume == nil
	b.mu.Unlock()
	if early {
		t.Error("released while an event held wire")
	}
	b.wire.Unlock()
	if err := <-released; err != nil {
		t.Fatal(err)
	}
	b.beforeWire = nil

	writes = nil
	lowered := SinkInfo{Device: mixer.Device{Name: "spk"}, Volume: 0.2, Channels: 2} // set elsewhere
	if err := testDefendOutput(b, lowered); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 0 {
		t.Errorf("a released output was set back: %v", writes)
	}

	// A control takes it back within the window: defended again.
	if err := b.Apply(mixer.SetOutputVolume{Device: "spk", Volume: 0.6}); err != nil {
		t.Fatal(err)
	}
	writes = nil
	if err := testDefendOutput(b, lowered); err != nil {
		t.Fatal(err)
	}
	if len(writes) != 1 || writes[0] != 0.6 {
		t.Errorf("writes = %v, want 0.6 set again", writes)
	}
	// Releasing needs no connection, and an output with no guard is fine.
	b.cur = nil
	if err := b.Apply(mixer.ReleaseOutput{Device: "other"}); err != nil {
		t.Errorf("Apply(ReleaseOutput) without a connection = %v", err)
	}
}

// A read that sees an output's description change together with a volume the
// server restored is not defended at once: the mixer decides first. When a
// control still holds the output (KeepOutput), the volume read is set back
// without waiting for another change; when the change released it
// (ReleaseOutput), the read volume stays (OUT-05, CTRL-06, ADR 0027).
//
//	Apply 30 % ─► read: "Speakers Pro", 100 % ─► nothing yet ─► KeepOutput    ─► 30 % again
//	                                                         └► ReleaseOutput ─► 100 % stays
func TestOUT05_RenamedOutputIsDefendedOnceTheMixerKeepsIt(t *testing.T) {
	for _, keep := range []bool{true, false} {
		b := New(quietLog(), "")
		b.cur = &conn{} // never used: writes go through outputWrite
		b.outChans, b.outGuard = map[string]int{}, map[string]*guard{}
		var writes []float64
		b.outputWrite = func(_ string, cv proto.ChannelVolumes) error {
			v := float64(percent(outputLevel(cv))) / 100
			writes = append(writes, v)
			return nil
		}

		spk := SinkInfo{Device: mixer.Device{Name: "spk", Description: "Speakers"}, Volume: 1, Channels: 2}
		if err := testSinkRead(b, &spk, false); err != nil { // it appears
			t.Fatal(err)
		}
		if err := b.Apply(mixer.SetOutputVolume{Device: "spk", Volume: 0.3}); err != nil {
			t.Fatal(err)
		}
		writes = nil

		restored := spk
		restored.Description, restored.Volume = "Speakers Pro", 1
		if err := testSinkRead(b, &restored, false); err != nil {
			t.Fatal(err)
		}
		if len(writes) != 0 {
			t.Fatalf("keep=%v: defended before the mixer decided: %v", keep, writes)
		}

		var a mixer.Action = mixer.ReleaseOutput{Device: "spk", Generation: restored.Generation}
		if keep {
			a = mixer.KeepOutput{Device: "spk", Generation: restored.Generation}
		}
		if err := b.Apply(a); err != nil {
			t.Fatal(err)
		}
		switch {
		case keep && (len(writes) != 1 || writes[0] != 0.3):
			t.Errorf("kept: writes = %v, want 0.3 set again", writes)
		case !keep && len(writes) != 0:
			t.Errorf("released: writes = %v, want none", writes)
		}
	}

	// Kept without a connection, or with nothing to defend: nothing to do,
	// and no volume is logged that was never read.
	var logs bytes.Buffer
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), "")
	if err := b.Apply(mixer.KeepOutput{Device: "spk"}); err != nil {
		t.Errorf("Apply(KeepOutput) without a connection = %v", err)
	}
	if strings.Contains(logs.String(), "apptrol.volume_percent") {
		t.Errorf("keep without a read logged a volume: %s", logs.String())
	}
}

// The mixer's first volume for a new output, then its KeepOutput, writes the
// volume once: the accepted write is the guard's last read, so KeepOutput does
// not set it again or log a restore. A failed write keeps the old read, and a
// later restore by the server is still defended (OUT-05, CTRL-06, QA-11,
// ADR 0027).
//
//	read 100 % ─► Set 30 % (written) ─► KeepOutput ─► nothing ─► read 100 % ─► 30 % again
func TestOUT05_KeepAfterTheFirstVolumeWritesItOnce(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("failed write=%v", fail), func(t *testing.T) {
			var logs bytes.Buffer
			b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), "")
			b.cur = &conn{} // never used: writes go through outputWrite
			b.outChans, b.outGuard = map[string]int{}, map[string]*guard{}
			var writes []float64
			b.outputWrite = func(_ string, cv proto.ChannelVolumes) error {
				v := float64(percent(outputLevel(cv))) / 100
				writes = append(writes, v)
				if fail {
					return errors.New("write refused")
				}
				return nil
			}
			d := SinkInfo{Device: mixer.Device{Name: "spk", Description: "Speakers"}, Volume: 1, Channels: 2}
			b.wire.Lock()
			err := testSinkRead(b, &d, false) // it appears
			b.wire.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if err := b.Apply(mixer.SetOutputVolume{Device: "spk", Volume: 0.3}); (err != nil) != fail {
				t.Fatalf("Apply(SetOutputVolume) = %v", err)
			}
			if err := b.Apply(mixer.KeepOutput{Device: "spk", Generation: d.Generation}); (err != nil) != fail {
				t.Fatalf("Apply(KeepOutput) = %v", err)
			}
			restored := strings.Contains(logs.String(), "setting it again")
			if fail {
				// Nothing reached the server: KeepOutput tries again from the old read.
				if len(writes) != 2 || !restored {
					t.Fatalf("after a failed write: writes = %v, restore logged = %v; want a second try", writes, restored)
				}
				return
			}
			if len(writes) != 1 || restored {
				t.Fatalf("writes = %v, restore logged = %v; want 0.3 once and no restore", writes, restored)
			}

			d.Volume = 1 // the server restores its remembered volume afterwards
			b.wire.Lock()
			err = testSinkRead(b, &d, true)
			b.wire.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if len(writes) != 2 || writes[1] != 0.3 {
				t.Errorf("later restore not defended: writes = %v", writes)
			}
		})
	}
}

// A second notification must not defend an output while the mixer has yet to
// release its renamed identity (CTRL-06, QA-11, ADR 0027). Direct calls force
// the buffered-event order without sleeps or a running audio server.
//
// rename -> restored volume notification -> no write -> late ReleaseOutput
func TestCTRL06_RenamedOutputWaitsForReleaseAcrossNotifications(t *testing.T) {
	var logs bytes.Buffer
	b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), "")
	b.cur = &conn{}
	b.outChans, b.outGuard = map[string]int{}, map[string]*guard{}
	var writes []float64
	b.outputWrite = func(_ string, cv proto.ChannelVolumes) error {
		v := float64(percent(outputLevel(cv))) / 100
		writes = append(writes, v)
		return nil
	}
	d := SinkInfo{Device: mixer.Device{Name: "spk", Description: "Speakers"}, Volume: 1, Channels: 2}
	read := func(same bool) {
		t.Helper()
		b.wire.Lock()
		err := testSinkRead(b, &d, same)
		b.wire.Unlock()
		if err != nil {
			t.Fatal(err)
		}
	}
	read(false)
	if err := b.Apply(mixer.KeepOutput{Device: d.Name, Generation: d.Generation}); err != nil {
		t.Fatal(err)
	}
	if err := b.Apply(mixer.SetOutputVolume{Device: d.Name, Volume: 0.3}); err != nil {
		t.Fatal(err)
	}
	writes = nil
	d.Description, d.Volume = "Unmatched", 0.3
	read(false)
	d.Volume = 1
	read(true)
	if len(writes) != 0 {
		t.Errorf("guard wrote before the pending release: %v", writes)
	}
	if !strings.Contains(logs.String(), "apptrol.audio.guard.state=ownership_pending") {
		t.Error("the skipped guard write did not log its pending ownership reason")
	}
	if err := b.Apply(mixer.ReleaseOutput{Device: d.Name, Generation: d.Generation}); err != nil {
		t.Fatal(err)
	}
	read(true)
	if len(writes) != 0 {
		t.Errorf("released output was defended: %v", writes)
	}
}

// Buffered answers for an older identity cannot resume or cancel defense of
// the newest one; removing and recreating a device also changes its token
// (CTRL-06, OUT-05, QA-11, ADR 0027).
func TestCTRL06_OutputOwnershipRejectsOlderGenerations(t *testing.T) {
	for _, removed := range []bool{false, true} {
		t.Run(fmt.Sprintf("removed=%v", removed), func(t *testing.T) {
			var logs bytes.Buffer
			b := New(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})), "")
			b.cur = &conn{}
			b.outChans, b.outGuard = map[string]int{}, map[string]*guard{}
			var writes []float64
			b.outputWrite = func(_ string, cv proto.ChannelVolumes) error {
				v := float64(percent(outputLevel(cv))) / 100
				writes = append(writes, v)
				return nil
			}
			tracker := tracker{outputs: map[uint32]mixer.Device{}}
			d := SinkInfo{Device: mixer.Device{Name: "spk", Description: "Speakers"}, Volume: 1, Channels: 2}
			read := func() mixer.Device {
				t.Helper()
				b.wire.Lock()
				defer b.wire.Unlock()
				old, known := tracker.outputs[d.Index]
				evs, err := outputChange(&tracker, d.Index, false, func(uint32) (SinkInfo, error) {
					err := testSinkRead(b, &d, known && sameOutputIdentity(old, d.Device))
					return d, err
				})
				if err != nil || len(evs) != 1 {
					t.Fatalf("reported read = %v, %v", evs, err)
				}
				return evs[0].(mixer.OutputAdded).Device
			}
			apply := func(a mixer.Action) {
				t.Helper()
				if err := b.Apply(a); err != nil {
					t.Fatal(err)
				}
			}
			first := read()
			if removed {
				delete(tracker.outputs, d.Index)
				delete(b.outChans, d.Name)
				delete(b.outGuard, d.Name)
			}
			d.Description = "Speakers Pro"
			latest := read()
			if latest.Generation <= first.Generation {
				t.Fatal("new reported identity reused an older generation")
			}
			apply(mixer.SetOutputVolume{Device: d.Name, Volume: 0.3})
			writes = nil
			apply(mixer.KeepOutput{Device: d.Name, Generation: first.Generation})
			apply(mixer.ReleaseOutput{Device: d.Name, Generation: first.Generation})
			b.wire.Lock()
			err := testSinkRead(b, &d, true)
			b.wire.Unlock()
			if err != nil || len(writes) != 0 {
				t.Fatalf("old answers or volume write acknowledged the pending read: %v, %v", writes, err)
			}
			// Each ignored answer says which identity it lost to.
			for _, action := range []string{"KeepOutput", "ReleaseOutput"} {
				want := fmt.Sprintf("output ownership answer ignored; a newer identity was reported\" "+
					"apptrol.component=audio apptrol.device.name=spk apptrol.action=%s "+
					"apptrol.audio.ownership.answer_generation=%d apptrol.audio.ownership.generation=%d",
					action, first.Generation, latest.Generation)
				if !strings.Contains(logs.String(), want) {
					t.Errorf("no debug record for the stale %s; want %q in:\n%s", action, want, logs.String())
				}
			}
			apply(mixer.KeepOutput{Device: d.Name, Generation: latest.Generation})
			if len(writes) != 1 || writes[0] != 0.3 {
				t.Fatalf("latest keep did not defend: %v", writes)
			}
			apply(mixer.ReleaseOutput{Device: d.Name, Generation: first.Generation})
			if b.outGuard[d.Name].volume == nil {
				t.Fatal("stale release cleared the newest ownership")
			}
		})
	}
}

// The guard's read-back after a write sets a lost volume again, and only
// that: an output without a guard is not read, one that is gone or has a new
// description is left to its notification, pending ownership and a release
// set nothing, and after the window nothing is read (OUT-05, CTRL-06, QA-11,
// ADR 0027, #166, #177).
//
//	read-back: 100 %, guard wants 30 % ──► 30 % again    (every other case: no write)
func TestOUT05_ReadBackSetsOnlyALostWriteAgain(t *testing.T) {
	spk := mixer.Device{Name: "spk", Description: "Speakers"}
	for _, tc := range []struct {
		name     string
		guard    func(g *guard) // nil: no guard
		read     SinkInfo
		readErr  error
		wantRead bool
		want     []float64
	}{
		{name: "lost write", guard: func(*guard) {}, wantRead: true, want: []float64{0.3}},
		{name: "at wanted volume", guard: func(*guard) {}, wantRead: true,
			read: SinkInfo{Device: spk, Volume: 0.3, Channels: 2}},
		{name: "no guard", wantRead: false},
		{name: "gone", guard: func(*guard) {}, readErr: proto.ErrNoSuchEntity, wantRead: true},
		{name: "new description", guard: func(*guard) {}, wantRead: true,
			read: SinkInfo{Device: mixer.Device{Name: "spk", Description: "Speakers Pro"}, Volume: 1, Channels: 2}},
		{name: "ownership pending", guard: func(g *guard) { g.generation, g.answered = 2, false }, wantRead: true},
		{name: "released", guard: func(g *guard) { g.volume = nil }, wantRead: true},
		// After the window nothing is read: a read-back belongs to it (#177).
		{name: "expired", guard: func(g *guard) { g.until = time.Now().Add(-time.Second) }, wantRead: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := New(quietLog(), "")
			b.cur = &conn{} // never used: reads and writes go through the hooks
			testSeedBalance(b, "spk")
			b.outChans, b.outGuard = map[string]int{"spk": 2}, map[string]*guard{}
			if tc.guard != nil {
				g := newGuardNow()
				v := 0.3
				g.volume, g.generation, g.answered = &v, 1, true
				tc.guard(g)
				b.outGuard["spk"] = g
			}
			read := tc.read
			if read.Name == "" {
				read = SinkInfo{Device: spk, Volume: 1, Channels: 2} // the server lost 30 %
			}
			var reads int
			b.outputRead = func(string) (SinkInfo, error) { reads++; return testFlatSink(read), tc.readErr }
			var writes []float64
			b.outputWrite = func(_ string, cv proto.ChannelVolumes) error {
				v := float64(percent(outputLevel(cv))) / 100
				writes = append(writes, v)
				return nil
			}
			tr := &tracker{outputs: map[uint32]mixer.Device{0: spk}}

			b.wire.Lock()
			_, err := b.recheckOutput(b.cur, tr, "spk")
			b.wire.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if (reads > 0) != tc.wantRead {
				t.Errorf("reads = %d, want read %v", reads, tc.wantRead)
			}
			if fmt.Sprint(writes) != fmt.Sprint(tc.want) {
				t.Errorf("writes = %v, want %v", writes, tc.want)
			}
		})
	}
}

func TestSVC04_RunKeepsRetryingUntilCanceled(t *testing.T) {
	b := New(quietLog(), "unix:"+filepath.Join(t.TempDir(), "no-such-socket"))
	b.retryMin, b.retryMax = time.Millisecond, 4*time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := b.Run(ctx, make(chan mixer.Event)); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Run = %v, want the context's error", err)
	}
}

func TestListWithoutServer(t *testing.T) {
	if _, err := List(t.Context(), "unix:"+filepath.Join(t.TempDir(), "no-such-socket")); err == nil {
		t.Error("List without a server succeeded")
	}
}

// A mute change is Apptrol's own only if it has the value Apptrol set; the
// other value is an outside change even right after Apptrol's, so a
// hold-to-talk input unmuted then is muted again (MUTE-07, INPUT-03, #118).
func TestMUTE07_OutsideMuteWithinOwnWindowIsReported(t *testing.T) {
	tests := []struct {
		name  string
		set   *bool         // the mute Apptrol set; nil = none
		age   time.Duration // how long ago
		seen  []bool        // mute changes seen afterwards, in order
		want  []bool        // outside, for each
		guard bool          // the new-stream guard is active
	}{
		{"no own change", nil, 0, []bool{true}, []bool{true}, false},
		{"echo of own mute", ptr(true), 0, []bool{true}, []bool{false}, false},
		{"opposite right after own mute", ptr(true), 0, []bool{false}, []bool{true}, false},
		{"change after the echo", ptr(true), 0, []bool{true, false}, []bool{false, true}, false},
		{"own write never seen", ptr(true), 2 * ownMute, []bool{true}, []bool{true}, false},
		{"new-stream guard", nil, 0, []bool{false}, []bool{false}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := New(quietLog(), "")
			b.guards, b.devGuard = map[uint32]*guard{}, map[string]*guard{}
			b.muteWant, b.devMuteWant = map[uint32]muteWant{}, map[string]muteWant{}
			if tt.set != nil {
				b.cur = &conn{}
				b.streamMuteWrite = func(uint32, bool) error { return nil }
				if err := b.Apply(mixer.SetStreamMute{StreamID: 7, Muted: *tt.set}); err != nil {
					t.Fatal(err)
				}
				b.sourceMuteWrite = func(string, bool) error { return nil }
				if err := b.Apply(mixer.SetDeviceMute{Device: "mic", Muted: *tt.set}); err != nil {
					t.Fatal(err)
				}
				w := b.muteWant[7]
				w.until = w.until.Add(-tt.age)
				b.muteWant[7] = w
				d := b.devMuteWant["mic"]
				d.until = d.until.Add(-tt.age)
				b.devMuteWant["mic"] = d
			}
			if tt.guard {
				b.guards[7], b.devGuard["mic"] = newGuardNow(), newGuardNow()
			}
			for i, muted := range tt.seen {
				if got := b.outsideStreamMute(7, muted); got != tt.want[i] {
					t.Errorf("stream change %d to muted=%v: outside = %v, want %v", i, muted, got, tt.want[i])
				}
				if got := b.outsideDeviceMute("mic", muted); got != tt.want[i] {
					t.Errorf("device change %d to muted=%v: outside = %v, want %v", i, muted, got, tt.want[i])
				}
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

func TestPRIO03_GuardReappliesChangesToNewStreams(t *testing.T) {
	g := newGuardNow()
	if v, m, exp := g.check(1, false); v != nil || m != nil || exp {
		t.Error("guard without values asked to set something")
	}
	vol, muted := 0.5, true
	g.volume, g.muted = &vol, &muted
	if v, m, _ := g.check(0.5, true); v != nil || m != nil {
		t.Error("values unchanged, but guard asked to set them")
	}
	if v, m, _ := g.check(1, false); v == nil || *v != 0.5 || m == nil || !*m {
		t.Errorf("server reset the values; guard returned %v %v", v, m)
	}
	if v, _, _ := g.check(0.503, true); v != nil {
		t.Error("rounding difference treated as a change")
	}
	g.until = time.Now().Add(-time.Second)
	if v, m, exp := g.check(1, false); v != nil || m != nil || !exp {
		t.Error("expired guard still active")
	}
}

// (PRIO-03, #291)
//
// defend says whether it set the volume again, so handle can leave out the
// level it rejected and report a level it did not touch.
func TestPRIO03_DefendReportsAVolumeRewrite(t *testing.T) {
	b := New(quietLog(), "")
	b.cur = &conn{} // never used: writes go through streamWrite
	writes := 0
	b.streamWrite = func(uint32, int, float64) error { writes++; return nil }
	b.guards = map[uint32]*guard{7: newGuardNow()}
	b.guards[7].volume = ptr(1.0) // the slider was at 100 % when the stream appeared

	// The server restored 30 %; the guard sets 100 % again.
	restored := StreamInfo{Stream: mixer.Stream{ID: 7}, Volume: 0.3, Channels: 2}
	defended, err := b.defend(b.cur, restored)
	if err != nil || !defended || writes != 1 {
		t.Errorf("defended = %v with %d writes, err = %v; want true and one write", defended, writes, err)
	}
	// The write's own notification reads back what Apptrol set: no rewrite, so
	// its level is reported.
	settled := StreamInfo{Stream: mixer.Stream{ID: 7}, Volume: 1, Channels: 2}
	if defended, err := b.defend(b.cur, settled); err != nil || defended || writes != 1 {
		t.Errorf("defended = %v with %d writes, err = %v; want false and no further write", defended, writes, err)
	}
}

// A slider moved while the new-stream guard is writing the volume it had set
// before wins: its write waits for the guard's, instead of being overwritten
// by it, and the guard defends the new value from then on (CTRL-04, PRIO-03,
// #158).
func TestCTRL04_LatestSliderPositionWinsOverAGuardWrite(t *testing.T) {
	b := New(quietLog(), "")
	b.cur = &conn{} // never used: writes go through streamWrite
	b.channels, b.guards = map[uint32]int{7: 2}, map[uint32]*guard{7: newGuardNow()}
	b.guards[7].volume = ptr(1.0) // the slider was at 100 % when the stream appeared
	r := newGuardRace(b)
	b.streamWrite = func(_ uint32, _ int, v float64) error { return r.write(v) }

	// The server restored 50 %; the guard sets 100 % again.
	s := StreamInfo{Stream: mixer.Stream{ID: 7}, Volume: 0.5, Channels: 2}
	r.run(t, b, func() error {
		_, err := b.defend(b.cur, s)
		return err
	}, mixer.SetStreamVolume{StreamID: 7, Volume: 0.1})
	if g := b.guards[7]; g.volume == nil || *g.volume != 0.1 {
		t.Errorf("guard defends %v, want 0.1", g.volume)
	}
}

// The same for a new input: the slider's write waits for the new-input
// guard's (CTRL-05, PRIO-03, #158).
func TestCTRL05_LatestSliderPositionWinsOverAGuardWrite(t *testing.T) {
	b := New(quietLog(), "")
	b.cur = &conn{} // never used: writes go through sourceWrite
	b.devChans, b.devGuard = map[string]int{"mic": 1}, map[string]*guard{"mic": newGuardNow()}
	b.devGuard["mic"].volume = ptr(1.0)
	r := newGuardRace(b)
	b.sourceWrite = func(_ string, _ int, v float64) error {
		return r.write(v)
	}

	d := SourceInfo{Device: mixer.Device{Name: "mic"}, Volume: 0.5, Channels: 1}
	r.run(t, b, func() error { return b.defendDevice(b.cur, d) }, mixer.SetDeviceVolume{Device: "mic", Volume: 0.1})
	if g := b.devGuard["mic"]; g.volume == nil || *g.volume != 0.1 {
		t.Errorf("guard defends %v, want 0.1", g.volume)
	}
}

// guardRace forces the order of #158 without sleeping (QA-11): the guard's
// write of 100 % lasts until the slider's Apply waits at wire, or, without
// the fix, until the slider's own write has finished first.
type guardRace struct {
	mu           sync.Mutex
	writes       []float64 // in the order they finished
	guardWriting chan struct{}
	sliderWaits  chan struct{}
	once         sync.Once
}

func newGuardRace(b *Backend) *guardRace {
	r := &guardRace{guardWriting: make(chan struct{}), sliderWaits: make(chan struct{})}
	b.beforeWire = r.sliderAtWire
	return r
}

func (r *guardRace) sliderAtWire() { r.once.Do(func() { close(r.sliderWaits) }) }

// write stands in for the server: 1.0 is the guard's write, anything else
// the slider's.
func (r *guardRace) write(v float64) error {
	if v == 1.0 {
		close(r.guardWriting)
		<-r.sliderWaits
	}
	r.mu.Lock()
	r.writes = append(r.writes, v)
	r.mu.Unlock()
	if v != 1.0 {
		r.sliderAtWire() // without the fix, the slider got here first
	}
	return nil
}

// run calls defend holding wire, as session does around handle, applies
// slider while defend writes, and checks that the slider's 0.1 came last.
func (r *guardRace) run(t *testing.T, b *Backend, defend func() error, slider mixer.Action) {
	t.Helper()
	guardDone := make(chan error, 1)
	go func() {
		b.wire.Lock()
		defer b.wire.Unlock()
		guardDone <- defend()
	}()
	<-r.guardWriting
	if err := b.Apply(slider); err != nil {
		t.Fatal(err)
	}
	if err := <-guardDone; err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.writes) != 2 || r.writes[1] != 0.1 {
		t.Fatalf("writes in order = %v, want the slider's 0.1 last", r.writes)
	}
}

// A server change notice is reported only when the default output is another
// one; an unchanged pair reports nothing, and a failed read ends the session
// (OUT-03, ADR 0038).
func TestOUT03_ServerChangeReportsANewDefaultOutput(t *testing.T) {
	tr := &tracker{defaultSink: "speakers"}
	read := func(name string) func() (string, string, error) {
		return func() (string, string, error) { return name, "", nil }
	}
	if evs, err := serverChange(tr, read("speakers")); err != nil || len(evs) != 0 {
		t.Errorf("same default: %v, %v", evs, err)
	}
	evs, err := serverChange(tr, read("headphones"))
	if err != nil || len(evs) != 1 || evs[0] != (mixer.DefaultOutputChanged{Name: "headphones"}) || tr.defaultSink != "headphones" {
		t.Errorf("new default: %v, %v, tracked %q", evs, err, tr.defaultSink)
	}
	if evs, err := serverChange(tr, read("")); err != nil || len(evs) != 1 || evs[0] != (mixer.DefaultOutputChanged{}) {
		t.Errorf("no default: %v, %v", evs, err)
	}
	failed := errors.New("connection closed")
	if _, err := serverChange(tr, func() (string, string, error) { return "", "", failed }); !errors.Is(err, failed) || tr.defaultSink != "" {
		t.Errorf("failed read: %v, tracked %q", err, tr.defaultSink)
	}
}
