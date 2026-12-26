package pulse

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// (CTRL-06, PRIO-03, PRIO-04, MUTE-07, ADR 0005, ADR 0006, #292)
//
// Release disarms both corrections within the original window, while a
// late echo of a write stays recognizable. A new control with an unknown
// position can defend its own mute without inheriting the old volume.
func TestCTRL06_ReleaseStreamGuard(t *testing.T) {
	const id = 7
	for _, tt := range []struct {
		name     string
		unmute   bool
		newOwner bool
	}{
		{name: "release after a guard correction"},
		{name: "release Apptrol's mute", unmute: true},
		{name: "new owner with unknown position", newOwner: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := New(quietLog(), "")
			b.cur = &conn{} // writes use the test hooks
			b.channels = map[uint32]int{id: 2}
			until := time.Now().Add(time.Hour)
			b.guards = map[uint32]*guard{id: {until: until}}
			b.muteWant = map[uint32]muteWant{}
			var volumes []float64
			var mutes []bool
			b.streamWrite = func(_ uint32, _ int, v float64) error {
				volumes = append(volumes, v)
				return nil
			}
			b.streamMuteWrite = func(_ uint32, muted bool) error {
				mutes = append(mutes, muted)
				return nil
			}
			apply := func(a mixer.Action) {
				t.Helper()
				if err := b.Apply(a); err != nil {
					t.Fatal(err)
				}
			}
			defend := func(vol float64, muted bool, wantDefense bool) {
				t.Helper()
				b.wire.Lock()
				got, err := b.defend(b.cur, StreamInfo{
					Stream: mixer.Stream{ID: id}, Volume: vol, Muted: muted, Channels: 2,
				})
				b.wire.Unlock()
				if err != nil || got != wantDefense {
					t.Fatalf("defended volume = %v, err = %v, want %v", got, err, wantDefense)
				}
			}

			apply(mixer.SetStreamVolume{StreamID: id, Volume: 0.4})
			apply(mixer.SetStreamMute{StreamID: id, Muted: true})
			b.outsideStreamVolume(id, 0.4) // the first write's echo has arrived
			b.muteWant[id] = muteWant{}    // the first mute's echo window has passed
			defend(0.9, false, true)
			if !slices.Equal(volumes, []float64{0.4, 0.4}) || !slices.Equal(mutes, []bool{true, true}) {
				t.Fatalf("guard did not defend the assigned stream: %v, %v", volumes, mutes)
			}

			volumes, mutes = nil, nil
			apply(mixer.ReleaseStream{StreamID: id, Unmute: tt.unmute})
			// Check retention across release independently of the one-second echo windows.
			for i := range b.volWant[id] {
				b.volWant[id][i].until = until
			}
			if w, ok := b.muteWant[id]; ok {
				w.until = until
				b.muteWant[id] = w
			}
			if b.outsideStreamVolume(id, 0.4) || outsideMute(b.muteWant, id, !tt.unmute) {
				t.Error("echo of the guard correction or cleanup reported as outside")
			}
			if !b.outsideStreamVolume(id, 0.9) || b.outsideStreamMute(id, tt.unmute) {
				t.Error("released guard must hold only mute changes")
			}
			defend(0.9, tt.unmute, false)
			var wantMutes []bool
			if tt.unmute {
				wantMutes = []bool{false}
			}
			if len(volumes) != 0 || !slices.Equal(mutes, wantMutes) {
				t.Fatalf("writes after release = %v, %v; want only %v", volumes, mutes, wantMutes)
			}
			if !tt.newOwner {
				b.guards[id].until = time.Time{}
				if !b.outsideStreamMute(id, tt.unmute) {
					t.Error("mute still held after the original window")
				}
				return
			}

			apply(mixer.SetStreamMute{StreamID: id, Muted: false})
			if b.outsideStreamMute(id, true) {
				t.Fatal("new owner's guard did not hold late server mute restore")
			}
			defend(0.9, true, false)
			if len(volumes) != 0 || !slices.Equal(mutes, []bool{false, false}) {
				t.Fatalf("new owner must defend only its mute: %v, %v", volumes, mutes)
			}
			apply(mixer.SetStreamVolume{StreamID: id, Volume: 0.5})
			apply(mixer.SetStreamVolume{StreamID: id, Volume: 0.7})
			defend(0.9, false, true)
			if !slices.Equal(volumes, []float64{0.5, 0.7, 0.7}) || !b.guards[id].until.Equal(until) {
				t.Fatalf("latest position must win within the original window: %v", volumes)
			}
		})
	}
}

// (CTRL-06, PRIO-01, PRIO-03, PRIO-04, MUTE-07, CFG-06, SVC-04, #292, #339)
//
// Deterministic adapter + mixer interaction tests across slow requests,
// pending resyncs, and queued resync snapshots.
func TestCTRL06_ReleaseStreamDuringStallAndResync(t *testing.T) {
	const id uint32 = 7
	firefox := mixer.Stream{ID: id, AppName: "Firefox", Binary: "firefox"}
	spotify := mixer.Stream{ID: 1, AppName: "Spotify", Binary: "spotify"}

	baseSetup := func() mixer.Setup {
		return mixer.Setup{
			Targets: map[string]mixer.Target{
				"spotify": {Kind: mixer.App, Match: []string{"spotify"}},
				"browser": {Kind: mixer.App, Match: []string{"firefox"}},
			},
			Assignments: map[mixer.Control]string{
				{Kind: mixer.Slider, Column: 1}: "spotify",
				{Kind: mixer.Slider, Column: 2}: "browser",
			},
		}
	}

	newHarness := func(t *testing.T) (*Backend, *mixer.Mixer, *time.Time, *[]float64, *[]bool) {
		t.Helper()
		now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
		b := New(quietLog(), "")
		b.now = func() time.Time { return now }
		b.cur = &conn{resyncReq: make(chan struct{}, 1)}
		b.channels = map[uint32]int{id: 2, spotify.ID: 2}
		b.guards = map[uint32]*guard{id: newGuardAt(now)}
		b.muteWant = map[uint32]muteWant{}
		var volumes []float64
		var mutes []bool
		b.streamWrite = func(sid uint32, _ int, v float64) error {
			if sid == id {
				volumes = append(volumes, v)
			}
			return nil
		}
		b.streamMuteWrite = func(sid uint32, muted bool) error {
			if sid == id {
				mutes = append(mutes, muted)
			}
			return nil
		}
		m := mixer.New(baseSetup(), mixer.State{})
		return b, m, &now, &volumes, &mutes
	}

	applyAll := func(t *testing.T, b *Backend, acts []mixer.Action) []error {
		t.Helper()
		var errs []error
		for _, a := range acts {
			switch a.(type) {
			case mixer.SetStreamVolume, mixer.SetStreamMute, mixer.ReleaseStream:
				errs = append(errs, b.Apply(a))
			}
		}
		return errs
	}

	resyncSnap := func(b *Backend, streams []StreamInfo, prev map[uint32]mixer.Stream) mixer.AudioSnapshot {
		b.wire.Lock()
		b.mu.Lock()
		r := b.resyncVolumes(streams, prev, true)
		b.cur.resyncPending.Store(false)
		b.mu.Unlock()
		b.wire.Unlock()
		snap := Snapshot(streams, nil, nil, "", "")
		snap.StreamVolumes = streamVolumes(streams)
		snap.Resync = r
		return snap
	}

	t.Run("reload unassigns after missed guard write and missed control move", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			advance time.Duration
		}{
			{"within guard window", time.Second},
			{"guard expired after stall start", 4 * time.Second},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, m, now, volumes, mutes := newHarness(t)
				applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 102}))
				applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}))
				applyAll(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonM, Column: 2}))

				// Guard write times out, recording a missed guard write and starting a stall.
				b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
				b.wire.Lock()
				_, err := b.defend(b.cur, StreamInfo{Stream: firefox, Volume: 0.3, Muted: true, Channels: 2})
				b.noteStall(*now)
				b.cur.resyncPending.Store(true)
				b.wire.Unlock()
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Fatalf("defend err = %v, want DeadlineExceeded", err)
				}

				// Control move during the stall records a missed control move too.
				errs := applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 120}))
				if len(errs) == 0 || !errors.Is(errs[0], ErrNotConnected) {
					t.Fatalf("stalled move errs = %v, want ErrNotConnected", errs)
				}

				// Reload removes slider 2 during the stall.
				reloaded := baseSetup()
				delete(reloaded.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
				acts := m.Handle(mixer.ConfigChanged{Setup: reloaded})
				if !slices.Contains(acts, mixer.Action(mixer.ReleaseStream{StreamID: id, Unmute: true})) {
					t.Fatalf("missing ReleaseStream{Unmute:true}: %v", acts)
				}
				errs = applyAll(t, b, acts)
				if len(errs) != 1 || !errors.Is(errs[0], ErrNotConnected) {
					t.Fatalf("stalled ReleaseStream{Unmute:true} errs = %v, want ErrNotConnected", errs)
				}

				// Resync completes after tc.advance.
				*now = now.Add(tc.advance)
				*volumes, *mutes = nil, nil
				b.streamWrite = func(sid uint32, _ int, v float64) error {
					if sid == id {
						*volumes = append(*volumes, v)
					}
					return nil
				}
				snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 0.3, Muted: true, Channels: 2}},
					map[uint32]mixer.Stream{id: firefox})
				if rs := snap.Resync.Streams[id]; rs.Guarded || rs.Missed || rs.MissedSince != 0 {
					t.Fatalf("released stream still had guard or missed claims: %+v", rs)
				}
				if resyncActs := m.Handle(snap); len(applyAll(t, b, resyncActs)) != 0 {
					t.Fatalf("resync emitted audio actions for released stream: %v", resyncActs)
				}

				// Outside volume and mute changes afterwards cause no corrective writes.
				b.wire.Lock()
				defendedVol, err := b.defend(b.cur, StreamInfo{Stream: firefox, Volume: 0.9, Muted: false, Channels: 2})
				b.wire.Unlock()
				if err != nil || defendedVol || len(*volumes) != 0 || len(*mutes) != 0 {
					t.Fatalf("defend after release+resync: defended=%v err=%v vols=%v mutes=%v", defendedVol, err, *volumes, *mutes)
				}
				if !b.outsideStreamVolume(id, 0.9) || b.outsideStreamMute(id, false) != (tc.advance >= newGuard) {
					t.Fatal("release+resync must hold only mute changes until the original deadline")
				}
			})
		}
	})

	t.Run("queued resync overtaken by reload to unknown position", func(t *testing.T) {
		b, m, _, volumes, mutes := newHarness(t)
		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 102}))
		applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}))

		// A control move times out, arming both guard and missed-control-move recovery.
		b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
		errs := applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 120}))
		if len(errs) == 0 || !errors.Is(errs[0], context.DeadlineExceeded) {
			t.Fatalf("move errs = %v, want DeadlineExceeded", errs)
		}

		// Resync reads the stream BEFORE the reload runs and queues snap.
		snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 0.4, Muted: false, Channels: 2}},
			map[uint32]mixer.Stream{id: firefox})
		if rs := snap.Resync.Streams[id]; !rs.Guarded || !rs.Missed || rs.MissedSince == 0 {
			t.Fatalf("expected queued snap to carry old guard+missed facts: %+v", rs)
		}

		// Before snap is processed, reload moves browser to slider 4 (unknown position).
		*volumes, *mutes = nil, nil
		b.streamWrite = func(sid uint32, _ int, v float64) error {
			if sid == id {
				*volumes = append(*volumes, v)
			}
			return nil
		}
		moved := baseSetup()
		delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
		moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
		applyAll(t, b, m.Handle(mixer.ConfigChanged{Setup: moved}))

		// Deliver the queued snapshot: nothing from slider 2 may be restored.
		resyncActs := m.Handle(snap)
		applyAll(t, b, resyncActs)
		if len(*volumes) != 0 {
			t.Fatalf("queued resync restored old owner's volume after release: %v", *volumes)
		}

		// Outside volume change within original guard window causes no corrective write.
		b.wire.Lock()
		defendedVol, err := b.defend(b.cur, StreamInfo{Stream: firefox, Volume: 0.9, Muted: false, Channels: 2})
		b.wire.Unlock()
		if err != nil || defendedVol || len(*volumes) != 0 {
			t.Fatalf("old volume guard came back: defended=%v err=%v vols=%v", defendedVol, err, *volumes)
		}
		_ = mutes
	})

	t.Run("reassignment to unknown position during stall restores nothing", func(t *testing.T) {
		b, m, _, volumes, mutes := newHarness(t)
		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 102}))
		applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}))

		// Timed-out control move starts a stall.
		b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 120}))

		// Reload moves browser to slider 4 (unknown position) during the stall.
		moved := baseSetup()
		delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
		moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
		errs := applyAll(t, b, m.Handle(mixer.ConfigChanged{Setup: moved}))
		// ReleaseStream{Unmute:false} succeeds; SetStreamMute fails fast with ErrNotConnected.
		if len(errs) != 2 || errs[0] != nil || !errors.Is(errs[1], ErrNotConnected) {
			t.Fatalf("reload during stall errs = %v, want [nil ErrNotConnected]", errs)
		}

		*volumes, *mutes = nil, nil
		b.streamWrite = func(sid uint32, _ int, v float64) error {
			if sid == id {
				*volumes = append(*volumes, v)
			}
			return nil
		}
		snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 0.4, Muted: false, Channels: 2}},
			map[uint32]mixer.Stream{id: firefox})
		applyAll(t, b, m.Handle(snap))
		if len(*volumes) != 0 || !slices.Equal(*mutes, []bool{false}) {
			t.Fatalf("resync after unknown-position transfer: vols=%v mutes=%v", *volumes, *mutes)
		}

		// New owner defends only its mute, not the old volume.
		*mutes = nil
		b.wire.Lock()
		defendedVol, err := b.defend(b.cur, StreamInfo{Stream: firefox, Volume: 0.9, Muted: true, Channels: 2})
		b.wire.Unlock()
		if err != nil || defendedVol || len(*volumes) != 0 || !slices.Equal(*mutes, []bool{false}) {
			t.Fatalf("new owner defense: defended=%v err=%v vols=%v mutes=%v", defendedVol, err, *volumes, *mutes)
		}
	})

	t.Run("release unmute timeout schedules resync and fails fast while pending", func(t *testing.T) {
		b, _, _, _, _ := newHarness(t)
		v := 0.8
		muted := true
		b.guards[id].volume = &v
		b.guards[id].muted = &muted
		b.missed = map[uint32]missedVolume{id: {seq: 1, before: 0.4, hasBefore: true, first: 0.8, sent: true}}
		b.muteWant[id] = muteWant{muted: true, until: time.Now().Add(ownMute)}

		calls := 0
		b.streamMuteWrite = func(uint32, bool) error {
			calls++
			return context.DeadlineExceeded
		}
		err := b.Apply(mixer.ReleaseStream{StreamID: id, Unmute: true})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Apply(ReleaseStream{Unmute:true}) = %v, want DeadlineExceeded", err)
		}
		if !b.cur.resyncPending.Load() || b.stallAt.IsZero() {
			t.Fatalf("timeout did not schedule resync: pending=%v stallAt=%v", b.cur.resyncPending.Load(), b.stallAt)
		}
		select {
		case <-b.cur.resyncReq:
		default:
			t.Fatal("timeout did not signal resyncReq")
		}
		if _, ok := b.muteWant[id]; ok {
			t.Fatal("timed-out ReleaseStream left muteWant entry")
		}
		if w, ok := b.missed[id]; !ok || w.seq != 0 || !w.released {
			t.Fatalf("ReleaseStream missed state = %+v (ok=%v), want seq=0 released=true", w, ok)
		}
		if g := b.guards[id]; g.volume != nil || g.muted != nil || !g.released {
			t.Fatalf("ReleaseStream did not disarm guard: %+v", g)
		}
		snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 0.4, Muted: true, Channels: 2}},
			map[uint32]mixer.Stream{id: firefox})
		if rs := snap.Resync.Streams[id]; rs.Guarded || rs.Missed || rs.MissedSince != 0 {
			t.Fatalf("released missed entry leaked guard or missed claim into resync: %+v", rs)
		}
		b.cur.resyncPending.Store(true)

		// While resyncPending is true, ReleaseStream{Unmute:true} fails fast and
		// ReleaseStream{Unmute:false} succeeds without touching the wire.
		if err := b.Apply(mixer.ReleaseStream{StreamID: id, Unmute: true}); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("stalled ReleaseStream{Unmute:true} = %v, want ErrNotConnected", err)
		}
		if err := b.Apply(mixer.ReleaseStream{StreamID: id, Unmute: false}); err != nil {
			t.Fatalf("stalled ReleaseStream{Unmute:false} = %v, want nil", err)
		}
		if calls != 1 {
			t.Fatalf("streamMuteWrite called %d times, want 1", calls)
		}
	})

	t.Run("property change during stall releases guard and unmutes on resync", func(t *testing.T) {
		const expiredID uint32 = 8
		b, m, now, volumes, mutes := newHarness(t)
		origUntil := b.guards[id].until
		expiredStream := mixer.Stream{ID: expiredID, AppName: "Firefox", Binary: "firefox"}
		b.channels[expiredID] = 2
		b.guards[expiredID] = &guard{until: now.Add(-time.Second)}

		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 102}))
		applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}))
		applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: expiredStream, Volume: 0.4, VolumeKnown: true}))
		applyAll(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 1})) // solo spotify -> mutes firefox streams

		// Stall starts; both streams rename to an unmatched app during the stall.
		*now = now.Add(time.Second)
		b.wire.Lock()
		b.noteStall(*now)
		b.cur.resyncPending.Store(true)
		b.wire.Unlock()

		*volumes, *mutes = nil, nil
		renamed7 := mixer.Stream{ID: id, AppName: "Unmatched app"}
		renamed8 := mixer.Stream{ID: expiredID, AppName: "Unmatched app"}
		snap := resyncSnap(b, []StreamInfo{
			{Stream: renamed7, Volume: 0.4, Muted: true, Channels: 2},
			{Stream: renamed8, Volume: 0.4, Muted: true, Channels: 2},
		}, map[uint32]mixer.Stream{id: firefox, expiredID: expiredStream})

		// Active guard keeps original deadline disarmed; expired stream gets no fresh guard.
		if g := b.guards[id]; g == nil || !g.until.Equal(origUntil) || g.volume != nil || g.muted != nil || !g.released {
			t.Fatalf("renamed active stream guard = %+v, want disarmed with until=%v", g, origUntil)
		}
		if b.guards[expiredID] != nil {
			t.Fatalf("renamed expired stream got a fresh guard: %+v", b.guards[expiredID])
		}

		acts := m.Handle(snap)
		if !slices.Contains(acts, mixer.Action(mixer.ReleaseStream{StreamID: id, Unmute: true})) {
			t.Fatalf("missing ReleaseStream{Unmute:true} on resync rename: %v", acts)
		}
		applyAll(t, b, acts)
		if len(*volumes) != 0 || !slices.Equal(*mutes, []bool{false}) {
			t.Fatalf("resync rename writes: vols=%v mutes=%v", *volumes, *mutes)
		}

		// Outside changes afterwards cause no corrective writes and are not held.
		*mutes = nil
		b.wire.Lock()
		defendedVol, err := b.defend(b.cur, StreamInfo{Stream: renamed7, Volume: 0.9, Muted: true, Channels: 2})
		b.wire.Unlock()
		if err != nil || defendedVol || len(*volumes) != 0 || len(*mutes) != 0 {
			t.Fatalf("defend after resync rename: defended=%v err=%v vols=%v mutes=%v", defendedVol, err, *volumes, *mutes)
		}
		if !b.outsideStreamVolume(id, 0.9) || b.outsideStreamMute(id, true) {
			t.Fatal("resync rename must hold only mute changes")
		}
	})

	t.Run("stream that stays assigned keeps guard and latest slider move wins", func(t *testing.T) {
		b, m, now, volumes, _ := newHarness(t)
		origUntil := b.guards[id].until
		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 51}))
		applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 0.9, VolumeKnown: true}))

		// At +1 s, a move times out, then a second move fails fast while resyncPending.
		*now = now.Add(time.Second)
		b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 70}))
		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 108}))

		// At +1.5 s, resync reads an outside/restored level 0.2.
		*now = now.Add(500 * time.Millisecond)
		*volumes = nil
		b.streamWrite = func(sid uint32, _ int, v float64) error {
			if sid == id {
				*volumes = append(*volumes, v)
			}
			return nil
		}
		snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 0.2, Muted: false, Channels: 2}},
			map[uint32]mixer.Stream{id: firefox})
		applyAll(t, b, m.Handle(snap))

		want := 108.0 / 127
		if len(*volumes) != 1 || math.Abs((*volumes)[0]-want) > 1e-6 {
			t.Fatalf("resync volume = %v, want [%v]", *volumes, want)
		}
		if g := b.guards[id]; g == nil || !g.until.Equal(origUntil) {
			t.Fatalf("guard window changed across resync: %+v, want until=%v", g, origUntil)
		}

		// Still within original window (+2 s): defend restores the latest slider position.
		*now = now.Add(500 * time.Millisecond)
		*volumes = nil
		b.wire.Lock()
		defendedVol, err := b.defend(b.cur, StreamInfo{Stream: firefox, Volume: 0.2, Muted: false, Channels: 2})
		b.wire.Unlock()
		if err != nil || !defendedVol || len(*volumes) != 1 || math.Abs((*volumes)[0]-want) > 1e-6 {
			t.Fatalf("defend after resync: defended=%v err=%v vols=%v, want [%v]", defendedVol, err, *volumes, want)
		}
	})

	t.Run("reassignment to known position during stall after timed-out write landed", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			guarded     bool
			serverLevel float64
			wantWrite   bool
		}{
			{"past guard, old timed-out write landed", false, 120.0 / 127, true},
			{"past guard, outside change during stall", false, 0.60, false},
			{"inside guard, server restored during stall", true, 0.90, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, m, _, volumes, _ := newHarness(t)
				if !tc.guarded {
					b.guards = map[uint32]*guard{}
				}
				// Give slider 4 a known low position before the reload.
				applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 25}))
				applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 51}))
				applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}))

				// Slider 2 moves loud and times out (may land on the server).
				b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
				errs := applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 120}))
				if len(errs) == 0 || !errors.Is(errs[0], context.DeadlineExceeded) {
					t.Fatalf("old move errs = %v, want DeadlineExceeded", errs)
				}

				// Reload moves browser to slider 4 (known position 25/127) during the stall.
				moved := baseSetup()
				delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
				moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
				applyAll(t, b, m.Handle(mixer.ConfigChanged{Setup: moved}))

				*volumes = nil
				b.streamWrite = func(sid uint32, _ int, v float64) error {
					if sid == id {
						*volumes = append(*volumes, v)
					}
					return nil
				}
				snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: tc.serverLevel, Muted: false, Channels: 2}},
					map[uint32]mixer.Stream{id: firefox})
				if snap.Resync.ReleaseThrough != 1 {
					t.Fatalf("ReleaseThrough = %d, want 1", snap.Resync.ReleaseThrough)
				}
				applyAll(t, b, m.Handle(snap))

				want := 25.0 / 127
				if tc.wantWrite {
					if len(*volumes) != 1 || math.Abs((*volumes)[0]-want) > 1e-6 {
						t.Fatalf("resync volumes = %v, want [%v]", *volumes, want)
					}
				} else if len(*volumes) != 0 {
					t.Fatalf("outside change overwritten on resync: %v", *volumes)
				}
			})
		}
	})

	t.Run("reassignment to known position during held talk-over", func(t *testing.T) {
		mic := mixer.Device{Name: "mic-dev", Description: "Mic"}
		s8 := mixer.LED{Button: mixer.ButtonS, Column: 8}
		talkSetup := func() mixer.Setup {
			s := baseSetup()
			s.Targets["mic"] = mixer.Target{ID: "mic", Kind: mixer.Input, Match: []string{"mic-dev"}, TalkOverVolume: mixer.DefaultTalkOverVolume}
			s.Assignments[mixer.Control{Kind: mixer.Slider, Column: 8}] = "mic"
			s.Buttons = map[mixer.LED]mixer.Button{s8: {Mode: mixer.ModeTalkOver}}
			return s
		}
		for _, tc := range []struct {
			name        string
			guarded     bool
			queued      bool
			serverLevel float64
			wantRestore float64
		}{
			{"pending resync, timed-out duck stayed at old level", false, false, 1.0, 64.0 / 127},
			{"queued resync, timed-out duck stayed at old level", false, true, 1.0, 64.0 / 127},
			{"pending resync, outside change during stall", false, false, 0.70, 0.70},
			{"pending resync, server restore defended by re-armed guard", true, false, 0.70, 64.0 / 127},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, _, _, volumes, _ := newHarness(t)
				if !tc.guarded {
					b.guards = map[uint32]*guard{}
				}
				m := mixer.New(talkSetup(), mixer.State{})
				applyAll(t, b, m.Handle(mixer.DeviceAdded{Device: mic}))
				applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 64}))
				applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: mixer.MaxValue}))
				applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 1.0, VolumeKnown: true}))

				// Talk-over duck to 25 % times out and never lands on the server.
				b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
				errs := applyAll(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))
				if len(errs) == 0 || !errors.Is(errs[0], context.DeadlineExceeded) {
					t.Fatalf("talk-over duck errs = %v, want DeadlineExceeded", errs)
				}

				buildSnap := func() mixer.AudioSnapshot {
					snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: tc.serverLevel, Muted: false, Channels: 2}},
						map[uint32]mixer.Stream{id: firefox})
					snap.Devices = []mixer.Device{mic}
					return snap
				}

				var snap mixer.AudioSnapshot
				if tc.queued {
					snap = buildSnap()
					// Resync cleared resyncPending; the reload's re-arm write
					// lands immediately and overtakes the queued snapshot.
					*volumes = nil
					b.streamWrite = func(sid uint32, _ int, v float64) error {
						if sid == id {
							*volumes = append(*volumes, v)
						}
						return nil
					}
				}

				// Reload moves browser to slider 4 (known 50 %) while talk-over stays held.
				moved := talkSetup()
				delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
				moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
				applyAll(t, b, m.Handle(mixer.ConfigChanged{Setup: moved}))

				if !tc.queued {
					snap = buildSnap()
					*volumes = nil
					b.streamWrite = func(sid uint32, _ int, v float64) error {
						if sid == id {
							*volumes = append(*volumes, v)
						}
						return nil
					}
				}
				applyAll(t, b, m.Handle(snap))
				if len(*volumes) != 1 || math.Abs((*volumes)[0]-0.25) > 1e-6 {
					t.Fatalf("resync duck volumes = %v, want [0.25]", *volumes)
				}

				*volumes = nil
				applyAll(t, b, m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
				if len(*volumes) != 1 || math.Abs((*volumes)[0]-tc.wantRestore) > 1e-6 {
					t.Fatalf("talk-over release volumes = %v, want [%v]", *volumes, tc.wantRestore)
				}
			})
		}

		t.Run("queued resync, outside change beats released guard on quiet stream", func(t *testing.T) {
			b, _, _, volumes, _ := newHarness(t)
			m := mixer.New(talkSetup(), mixer.State{})
			applyAll(t, b, m.Handle(mixer.DeviceAdded{Device: mic}))
			applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 64}))
			applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: mixer.MaxValue}))
			applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 1.0, VolumeKnown: true}))
			// User lowers the stream below talk-over, so talk-over does not duck it.
			applyAll(t, b, m.Handle(mixer.StreamVolumeChanged{ID: id, Volume: 0.15}))
			applyAll(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))

			// Queued resync read an outside raise (0.70) while slider 2's guard was still armed.
			snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 0.70, Muted: false, Channels: 2}},
				map[uint32]mixer.Stream{id: firefox})
			snap.Devices = []mixer.Device{mic}

			// Reload moves the quiet stream to slider 4 (no SetStreamVolume, so
			// s.volumeSeq <= Through while s.releaseSeq > ReleaseThrough).
			*volumes = nil
			moved := talkSetup()
			delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
			moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
			applyAll(t, b, m.Handle(mixer.ConfigChanged{Setup: moved}))
			if len(*volumes) != 0 {
				t.Fatalf("quiet stream reload wrote volumes: %v", *volumes)
			}

			applyAll(t, b, m.Handle(snap))
			if len(*volumes) != 1 || math.Abs((*volumes)[0]-0.25) > 1e-6 {
				t.Fatalf("resync duck volumes = %v, want [0.25]", *volumes)
			}
			*volumes = nil
			applyAll(t, b, m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
			if len(*volumes) != 1 || math.Abs((*volumes)[0]-0.70) > 1e-6 {
				t.Fatalf("talk-over release volumes = %v, want [0.70]", *volumes)
			}
		})
	})

	t.Run("reassignment during stall then new control moves beats outside change", func(t *testing.T) {
		b, m, _, volumes, _ := newHarness(t)
		b.guards = map[uint32]*guard{}
		applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 51}))
		applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 0.4, VolumeKnown: true}))

		// Old owner's move times out, recording b.missed[id] and starting a stall.
		b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
		errs := applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 120}))
		if len(errs) == 0 || !errors.Is(errs[0], context.DeadlineExceeded) {
			t.Fatalf("old move errs = %v, want DeadlineExceeded", errs)
		}

		// Reload moves browser to slider 4 (unknown position) during the stall,
		// marking the old missed entry released.
		moved := baseSetup()
		delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
		moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
		applyAll(t, b, m.Handle(mixer.ConfigChanged{Setup: moved}))

		// New owner moves slider 4 during the same stall; missVolume must
		// un-hide the entry so the new move beats an outside change (PRIO-01).
		errs = applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 76}))
		if len(errs) != 1 || !errors.Is(errs[0], ErrNotConnected) {
			t.Fatalf("new owner stalled move errs = %v, want [ErrNotConnected]", errs)
		}

		// Resync reads an outside level (0.20) matching neither before nor first.
		*volumes = nil
		b.streamWrite = func(sid uint32, _ int, v float64) error {
			if sid == id {
				*volumes = append(*volumes, v)
			}
			return nil
		}
		snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 0.20, Muted: false, Channels: 2}},
			map[uint32]mixer.Stream{id: firefox})
		applyAll(t, b, m.Handle(snap))

		want := 76.0 / 127
		if len(*volumes) != 1 || math.Abs((*volumes)[0]-want) > 1e-6 {
			t.Fatalf("new owner move lost to outside change: volumes = %v, want [%v]", *volumes, want)
		}
	})

	t.Run("missed 10% move then talk-over then reload to known control", func(t *testing.T) {
		mic := mixer.Device{Name: "mic-dev", Description: "Mic"}
		s8 := mixer.LED{Button: mixer.ButtonS, Column: 8}
		talkSetup := func() mixer.Setup {
			s := baseSetup()
			s.Targets["mic"] = mixer.Target{ID: "mic", Kind: mixer.Input, Match: []string{"mic-dev"}, TalkOverVolume: mixer.DefaultTalkOverVolume}
			s.Assignments[mixer.Control{Kind: mixer.Slider, Column: 8}] = "mic"
			s.Buttons = map[mixer.LED]mixer.Button{s8: {Mode: mixer.ModeTalkOver}}
			return s
		}
		for _, tc := range []struct {
			name   string
			queued bool
		}{
			{"pending resync", false},
			{"queued resync", true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, _, _, volumes, _ := newHarness(t)
				b.guards = map[uint32]*guard{}
				m := mixer.New(talkSetup(), mixer.State{})
				applyAll(t, b, m.Handle(mixer.DeviceAdded{Device: mic}))
				applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 64}))
				applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 64}))
				applyAll(t, b, m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 64.0 / 127, VolumeKnown: true}))

				// Slider 2 moves to 10 % and times out; server stays at 50 %.
				b.streamWrite = func(uint32, int, float64) error { return context.DeadlineExceeded }
				errs := applyAll(t, b, m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: 13}))
				if len(errs) == 0 || !errors.Is(errs[0], context.DeadlineExceeded) {
					t.Fatalf("10%% move errs = %v, want DeadlineExceeded", errs)
				}

				// Talk-over starts (25 %): mixer thinks stream is at 10 %, so no duck is emitted.
				applyAll(t, b, m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))

				buildSnap := func() mixer.AudioSnapshot {
					snap := resyncSnap(b, []StreamInfo{{Stream: firefox, Volume: 64.0 / 127, Muted: false, Channels: 2}},
						map[uint32]mixer.Stream{id: firefox})
					snap.Devices = []mixer.Device{mic}
					return snap
				}

				var snap mixer.AudioSnapshot
				if tc.queued {
					snap = buildSnap()
				}

				// Reload moves browser to slider 4 (known 50 %) during talk-over.
				moved := talkSetup()
				delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
				moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
				applyAll(t, b, m.Handle(mixer.ConfigChanged{Setup: moved}))

				if !tc.queued {
					snap = buildSnap()
				}

				*volumes = nil
				b.streamWrite = func(sid uint32, _ int, v float64) error {
					if sid == id {
						*volumes = append(*volumes, v)
					}
					return nil
				}
				// Resync sees server still at 50 %: must duck to 25 % (never replay
				// slider 2's old 10 % move) and restore 50 % when talk-over ends.
				applyAll(t, b, m.Handle(snap))
				if len(*volumes) != 1 || math.Abs((*volumes)[0]-0.25) > 1e-6 {
					t.Fatalf("resync volumes = %v, want [0.25] (must not replay old 10%% move)", *volumes)
				}
				*volumes = nil
				applyAll(t, b, m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
				want := 64.0 / 127
				if len(*volumes) != 1 || math.Abs((*volumes)[0]-want) > 1e-6 {
					t.Fatalf("talk-over release volumes = %v, want [%v]", *volumes, want)
				}
			})
		}
	})
}

// Reassigning a newly ducked stream to a control with a known position while
// talk-over is held must re-arm the new-stream volume guard at Apptrol's
// ducked level for both a config reload and a stream property change, while
// never treating a user-set quiet volume as Apptrol's own duck (PRIO-03,
// INPUT-04, CTRL-06, #292).
func TestPRIO03_ReassignDuringTalkOverRearmsGuard(t *testing.T) {
	const id uint32 = 7
	firefox := mixer.Stream{ID: id, AppName: "Firefox", Binary: "firefox"}
	mic := mixer.Device{Name: "mic-dev", Description: "Mic"}
	s8 := mixer.LED{Button: mixer.ButtonS, Column: 8}

	baseSetup := func() mixer.Setup {
		return mixer.Setup{
			Targets: map[string]mixer.Target{
				"browser": {Kind: mixer.App, Match: []string{"firefox"}},
				"discord": {Kind: mixer.App, Match: []string{"discord"}},
				"mic":     {Kind: mixer.Input, Match: []string{"mic-dev"}, TalkOverVolume: mixer.DefaultTalkOverVolume},
			},
			Assignments: map[mixer.Control]string{
				{Kind: mixer.Slider, Column: 2}: "browser",
				{Kind: mixer.Slider, Column: 3}: "discord",
				{Kind: mixer.Slider, Column: 8}: "mic",
			},
			Buttons: map[mixer.LED]mixer.Button{s8: {Mode: mixer.ModeTalkOver}},
		}
	}

	newHarness := func(t *testing.T) (*Backend, *mixer.Mixer, *[]float64, func([]mixer.Action)) {
		t.Helper()
		now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
		b := New(quietLog(), "")
		b.now = func() time.Time { return now }
		b.cur = &conn{resyncReq: make(chan struct{}, 1)}
		b.channels = map[uint32]int{id: 2}
		b.guards = map[uint32]*guard{id: newGuardAt(now)}
		b.muteWant = map[uint32]muteWant{}
		var volumes []float64
		b.streamWrite = func(sid uint32, _ int, v float64) error {
			if sid == id {
				volumes = append(volumes, v)
			}
			return nil
		}
		b.streamMuteWrite = func(uint32, bool) error { return nil }
		m := mixer.New(baseSetup(), mixer.State{})
		apply := func(acts []mixer.Action) {
			t.Helper()
			for _, a := range acts {
				switch a.(type) {
				case mixer.SetStreamVolume, mixer.SetStreamMute, mixer.ReleaseStream:
					if err := b.Apply(a); err != nil {
						t.Fatalf("Apply(%+v) = %v", a, err)
					}
				}
			}
		}
		return b, m, &volumes, apply
	}

	t.Run("reload holds server mute between new volume and mute writes", func(t *testing.T) {
		b, m, _, apply := newHarness(t)
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 64}))
		apply(m.Handle(mixer.StreamAdded{Stream: firefox}))
		moved := baseSetup()
		delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
		moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
		// A restore read here would reach the mixer after slider 4 has
		// taken ownership and change its saved mute (MUTE-07, PRIO-03).
		checked := false
		b.beforeWire = func() {
			if g := b.guards[id]; g.released && g.volume != nil {
				checked = true
				if b.outsideStreamMute(id, true) {
					t.Error("server restore reported as an outside mute during transfer")
				}
			}
		}
		apply(m.Handle(mixer.ConfigChanged{Setup: moved}))
		if g := b.guards[id]; !checked || g.muted == nil || *g.muted {
			t.Fatal("expected a volume write followed by the new owner's unmute")
		}
	})

	t.Run("config reload re-arms guard at ducked level", func(t *testing.T) {
		b, m, volumes, apply := newHarness(t)
		apply(m.Handle(mixer.DeviceAdded{Device: mic}))
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: mixer.MaxValue}))
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 64}))
		apply(m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))
		apply(m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 1.0, VolumeKnown: true}))

		*volumes = nil
		moved := baseSetup()
		delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
		moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
		apply(m.Handle(mixer.ConfigChanged{Setup: moved}))
		if len(*volumes) != 1 || math.Abs((*volumes)[0]-0.25) > 1e-6 {
			t.Fatalf("reload re-arm writes = %v, want [0.25]", *volumes)
		}

		// Late server restore to 100 % must be defended back to 25 %.
		*volumes = nil
		b.wire.Lock()
		defended, err := b.defend(b.cur, StreamInfo{Stream: firefox, Volume: 1.0, Muted: false, Channels: 2})
		b.wire.Unlock()
		if err != nil || !defended || len(*volumes) != 1 || math.Abs((*volumes)[0]-0.25) > 1e-6 {
			t.Fatalf("late restore after reload: defended=%v err=%v vols=%v, want [0.25]", defended, err, *volumes)
		}

		// Releasing talk-over restores slider 4's 50 %, not 100 %.
		*volumes = nil
		apply(m.Handle(mixer.ButtonReleased{Button: mixer.ButtonS, Column: 8}))
		want := 64.0 / 127
		if len(*volumes) != 1 || math.Abs((*volumes)[0]-want) > 1e-6 {
			t.Fatalf("release volumes = %v, want [%v]", *volumes, want)
		}
	})

	t.Run("property change re-arms guard at ducked level", func(t *testing.T) {
		b, m, volumes, apply := newHarness(t)
		apply(m.Handle(mixer.DeviceAdded{Device: mic}))
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: mixer.MaxValue}))
		apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 3}, Value: 64}))
		apply(m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))
		apply(m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 1.0, VolumeKnown: true}))

		*volumes = nil
		renamed := mixer.Stream{ID: id, AppName: "Discord", Binary: "discord"}
		apply(m.Handle(mixer.StreamAdded{Stream: renamed, Volume: 0.25, VolumeKnown: true}))
		if len(*volumes) != 1 || math.Abs((*volumes)[0]-0.25) > 1e-6 {
			t.Fatalf("property-change re-arm writes = %v, want [0.25]", *volumes)
		}

		// Late server restore to 100 % must be defended back to 25 %.
		*volumes = nil
		b.wire.Lock()
		defended, err := b.defend(b.cur, StreamInfo{Stream: renamed, Volume: 1.0, Muted: false, Channels: 2})
		b.wire.Unlock()
		if err != nil || !defended || len(*volumes) != 1 || math.Abs((*volumes)[0]-0.25) > 1e-6 {
			t.Fatalf("late restore after property change: defended=%v err=%v vols=%v, want [0.25]", defended, err, *volumes)
		}
	})

	t.Run("user-set quiet volume is never treated as Apptrol duck", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			reassign func(*mixer.Mixer) []mixer.Action
		}{
			{"config reload", func(m *mixer.Mixer) []mixer.Action {
				moved := baseSetup()
				delete(moved.Assignments, mixer.Control{Kind: mixer.Slider, Column: 2})
				moved.Assignments[mixer.Control{Kind: mixer.Slider, Column: 4}] = "browser"
				return m.Handle(mixer.ConfigChanged{Setup: moved})
			}},
			{"property change after outside lower", func(m *mixer.Mixer) []mixer.Action {
				renamed := mixer.Stream{ID: id, AppName: "Discord", Binary: "discord"}
				return m.Handle(mixer.StreamAdded{Stream: renamed, Volume: 0.15, VolumeKnown: true})
			}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b, m, volumes, apply := newHarness(t)
				apply(m.Handle(mixer.DeviceAdded{Device: mic}))
				apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 2}, Value: mixer.MaxValue}))
				apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 3}, Value: 64}))
				apply(m.Handle(mixer.ControlMoved{Control: mixer.Control{Kind: mixer.Slider, Column: 4}, Value: 64}))
				apply(m.Handle(mixer.StreamAdded{Stream: firefox, Volume: 1.0, VolumeKnown: true}))
				apply(m.Handle(mixer.StreamVolumeChanged{ID: id, Volume: 0.15}))
				apply(m.Handle(mixer.ButtonPressed{Button: mixer.ButtonS, Column: 8}))

				*volumes = nil
				apply(tc.reassign(m))
				if len(*volumes) != 0 {
					t.Fatalf("user-set quiet volume triggered writes: %v", *volumes)
				}
				b.wire.Lock()
				defended, err := b.defend(b.cur, StreamInfo{Stream: firefox, Volume: 1.0, Muted: false, Channels: 2})
				b.wire.Unlock()
				if err != nil || defended || len(*volumes) != 0 {
					t.Fatalf("user-set quiet volume armed guard: defended=%v err=%v vols=%v", defended, err, *volumes)
				}
			})
		}
	})
}

// A property change on a known stream keeps outstanding volume echo
// expectations so a late echo of an earlier write is not reported as an
// outside change (CTRL-06, PRIO-02, #292).
func TestCTRL06_PropertyChangeKeepsVolumeEcho(t *testing.T) {
	const id uint32 = 7
	ln, server := listenFakePulse(t, "tcp")
	clientDone := make(chan struct{})
	defer close(clientDone)
	peerDone := make(chan error, 1)
	go func() {
		peer, err := acceptFakePulse(ln)
		if err != nil {
			peerDone <- err
			return
		}
		defer func() { _ = peer.close() }()
		if err := peer.completeHandshake(); err != nil {
			peerDone <- err
			return
		}
		op, seq, _, err := peer.readRequest()
		if err != nil {
			peerDone <- err
			return
		}
		if op != proto.OpGetSinkInputInfo {
			peerDone <- errors.New("unexpected pulse op")
			return
		}
		err = peer.replySpotifySinkInput(seq, id, 0.4)
		peerDone <- err
		<-clientDone
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	k, err := dial(ctx, server)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer k.shutdown()

	b := New(quietLog(), server)
	b.channels = map[uint32]int{id: 2}
	b.guards = map[uint32]*guard{}
	b.recordVolumeWant(id, 0.4)
	b.volWant[id][0].until = time.Now().Add(time.Hour)
	tr := &tracker{
		streams: map[uint32]mixer.Stream{id: {ID: id, AppName: "Firefox", Binary: "firefox"}},
		muted:   map[uint32]bool{id: false},
		vol:     map[uint32]float64{id: 0.4},
	}

	b.wire.Lock()
	evs, err := b.handle(k, tr, proto.SubscribeEvent{
		Event: proto.EventSinkSinkInput | proto.EventChange,
		Index: id,
	})
	b.wire.Unlock()
	if err != nil {
		t.Fatalf("handle: %v", err)
	}
	if err := <-peerDone; err != nil {
		t.Fatalf("peer: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("events = %v, want 1 StreamAdded", evs)
	}
	if _, ok := evs[0].(mixer.StreamAdded); !ok {
		t.Fatalf("event = %T, want StreamAdded", evs[0])
	}
	if b.outsideStreamVolume(id, 0.4) {
		t.Fatal("property change dropped outstanding volume echo")
	}
}
