package pulse

import (
	"slices"
	"testing"
	"time"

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
			if b.outsideStreamVolume(id, 0.4) || b.outsideStreamMute(id, !tt.unmute) {
				t.Error("echo of the guard correction or cleanup reported as outside")
			}
			if !b.outsideStreamVolume(id, 0.9) || !b.outsideStreamMute(id, tt.unmute) {
				t.Error("outside change held by the released guard")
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
				return
			}

			apply(mixer.SetStreamMute{StreamID: id, Muted: false})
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
