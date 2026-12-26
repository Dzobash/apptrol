package pulse

import (
	"fmt"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jfreymuth/pulse/proto"

	"github.com/Dzobash/apptrol/internal/mixer"
)

type flatStartAction int

const (
	startWait flatStartAction = iota
	startReseed
	startDone
	startExhausted
)

// flatStartState decides when TestIntegration_OUT14_OutputBalance has
// established its equal starting balance at level, or must re-seed 100 %
// because the server changed the balance during initial setup (OUT-14 to
// OUT-16, ADR 0039, #373). It never accepts a non-equal balance or a level
// the guard failed to defend.
type flatStartState struct {
	channels         int
	level            float64
	maxReseeds       int
	reseeds          int
	awaitingEqual    bool
	reseedFlatWrites int
}

func allEqualRatios(ratios []float64, channels int) bool {
	if len(ratios) != channels {
		return false
	}
	for _, ratio := range ratios {
		if ratio != 1 {
			return false
		}
	}
	return true
}

func allVolumesNear(volumes []float64, want float64, channels int) bool {
	if len(volumes) != channels {
		return false
	}
	for _, v := range volumes {
		if !near(v, want) {
			return false
		}
	}
	return true
}

func volumesMatchRatios(volumes, ratios []float64, level float64, channels int) bool {
	if len(volumes) != channels || len(ratios) != channels {
		return false
	}
	var loudest float64
	for i, v := range volumes {
		ratio := ratios[i]
		if ratio < 0 || ratio > 1 || !near(v, level*ratio) {
			return false
		}
		loudest = max(loudest, v)
	}
	return near(loudest, level)
}

func volumesNorm(volumes proto.ChannelVolumes) []float64 {
	norm := make([]float64, len(volumes))
	for i, v := range volumes {
		norm[i] = v.Norm()
	}
	return norm
}

func isFlatOutputWrite(cv proto.ChannelVolumes, level float64, channels int) bool {
	return allVolumesNear(volumesNorm(cv), level, channels)
}

// step advances the starting-balance wait. flatWrites counts successful flat
// writes at level so a second late setup right after a re-seed cannot trap
// awaitingEqual between polls.
func (s *flatStartState) step(volumes, ratios []float64, flatWrites int) flatStartAction {
	if allVolumesNear(volumes, s.level, s.channels) && allEqualRatios(ratios, s.channels) {
		return startDone
	}
	if s.awaitingEqual {
		if allEqualRatios(ratios, s.channels) || flatWrites > s.reseedFlatWrites {
			s.awaitingEqual = false
		} else {
			return startWait
		}
	}
	if len(ratios) == s.channels && !allEqualRatios(ratios, s.channels) &&
		volumesMatchRatios(volumes, ratios, s.level, s.channels) {
		if s.reseeds >= s.maxReseeds {
			return startExhausted
		}
		s.reseeds++
		s.awaitingEqual = true
		s.reseedFlatWrites = flatWrites
		return startReseed
	}
	return startWait
}

// TestOUT16_OutputBalanceStartRecoversFromLateSetup replays the CI event order
// of #373 through balanceRig: the server applies 100/100/0/0/0/0 after
// move(0.5), and the adapter rightly keeps that balance while defending 0.5
// (OUT-14 to OUT-16, QA-11, ADR 0039). The old wait accepted only flat 0.5.
func TestOUT16_OutputBalanceStartRecoversFromLateSetup(t *testing.T) {
	newSixChannelRig := func(t *testing.T) *balanceRig {
		t.Helper()
		r := newBalanceRig(t)
		r.d.Positions = proto.ChannelMap{
			proto.ChannelLeft, proto.ChannelRight,
			proto.ChannelRearLeft, proto.ChannelRearRight,
			proto.ChannelCenter, proto.ChannelLFE,
		}
		r.read(1, 1, 1, 1, 1, 1)
		r.apply(mixer.KeepOutput{Device: r.d.Name, Generation: r.d.Generation})
		return r
	}
	ratiosOf := func(r *balanceRig) []float64 {
		r.b.mu.Lock()
		defer r.b.mu.Unlock()
		return slices.Clone(r.b.outBalance[r.d.Name].ratios)
	}
	lastWrite := func(r *balanceRig) []float64 {
		return volumesNorm(r.writes[len(r.writes)-1])
	}
	countFlatWrites := func(r *balanceRig, level float64, channels int) int {
		n := 0
		for _, cv := range r.writes {
			if isFlatOutputWrite(cv, level, channels) {
				n++
			}
		}
		return n
	}

	t.Run("replays_ci_late_setup_and_reseeds", func(t *testing.T) {
		r := newSixChannelRig(t)
		r.move(0.5)
		r.wantWrite(0.5, 0.5, 0.5, 0.5, 0.5, 0.5)
		// Server reports 100/100/0/0/0/0 during initial setup.
		r.read(1, 1, 0, 0, 0, 0)
		// Adapter defends 0.5 and keeps the server's balance; echo follows.
		r.wantWrite(0.5, 0.5, 0, 0, 0, 0)
		r.read(0.5, 0.5, 0, 0, 0, 0)

		// The old check (flat 0.5 only) fails on this exact server state.
		if allVolumesNear(lastWrite(r), 0.5, 6) {
			t.Fatal("expected defended late-setup vector not to satisfy the old flat check")
		}
		// Before the guard restores 0.5, the state machine must wait.
		s := flatStartState{channels: 6, level: 0.5, maxReseeds: 3}
		if got := s.step([]float64{1, 1, 0, 0, 0, 0}, ratiosOf(r), countFlatWrites(r, 0.5, 6)); got != startWait {
			t.Fatalf("undefended level: got %v, want startWait", got)
		}
		// Once the adapter defended 0.5 with the server's balance, re-seed.
		flatBefore := countFlatWrites(r, 0.5, 6)
		if got := s.step(lastWrite(r), ratiosOf(r), flatBefore); got != startReseed {
			t.Fatalf("defended late setup: got %v, want startReseed", got)
		}
		// While the re-seed has not been observed yet, do not burn another one.
		if got := s.step(lastWrite(r), ratiosOf(r), flatBefore); got != startWait {
			t.Fatalf("pending re-seed: got %v, want startWait", got)
		}
		// Even if a second late setup overwrites the re-seed before the next
		// poll, the flat write recorded by the adapter clears awaitingEqual.
		r.read(1, 1, 1, 1, 1, 1)
		r.wantWrite(0.5, 0.5, 0.5, 0.5, 0.5, 0.5)
		r.read(1, 1, 0, 0, 0, 0)
		r.wantWrite(0.5, 0.5, 0, 0, 0, 0)
		r.read(0.5, 0.5, 0, 0, 0, 0)
		if got := s.step(lastWrite(r), ratiosOf(r), countFlatWrites(r, 0.5, 6)); got != startReseed {
			t.Fatalf("second late setup after transient flat write: got %v, want startReseed", got)
		}
		// Final re-seed restores equal ratios and flat 0.5.
		r.read(1, 1, 1, 1, 1, 1)
		r.wantWrite(0.5, 0.5, 0.5, 0.5, 0.5, 0.5)
		r.read(0.5, 0.5, 0.5, 0.5, 0.5, 0.5)
		if got := s.step(lastWrite(r), ratiosOf(r), countFlatWrites(r, 0.5, 6)); got != startDone {
			t.Fatalf("after re-seed: got %v, want startDone", got)
		}
	})

	t.Run("stereo_late_setup_reseeds", func(t *testing.T) {
		r := newBalanceRig(t)
		r.move(0.5)
		r.read(1, 0)
		r.wantWrite(0.5, 0)
		r.read(0.5, 0)
		s := flatStartState{channels: 2, level: 0.5, maxReseeds: 3}
		if got := s.step(lastWrite(r), ratiosOf(r), countFlatWrites(r, 0.5, 2)); got != startReseed {
			t.Fatalf("got %v, want startReseed", got)
		}
		r.read(1, 1)
		r.wantWrite(0.5, 0.5)
		r.read(0.5, 0.5)
		if got := s.step(lastWrite(r), ratiosOf(r), countFlatWrites(r, 0.5, 2)); got != startDone {
			t.Fatalf("got %v, want startDone", got)
		}
	})

	t.Run("refuses_real_failures_and_bounds_reseeds", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			state   flatStartState
			volumes []float64
			ratios  []float64
			writes  int
			want    flatStartAction
		}{
			{
				name:    "equal_ratios_with_unequal_volumes_never_reseeds",
				state:   flatStartState{channels: 6, level: 0.5, maxReseeds: 3},
				volumes: []float64{0.5, 0.5, 0, 0, 0, 0},
				ratios:  []float64{1, 1, 1, 1, 1, 1},
				want:    startWait,
			},
			{
				name:    "undefended_level_never_reseeds",
				state:   flatStartState{channels: 6, level: 0.5, maxReseeds: 3},
				volumes: []float64{1, 1, 0, 0, 0, 0},
				ratios:  []float64{1, 1, 0, 0, 0, 0},
				want:    startWait,
			},
			{
				name:    "wrong_channel_scaling_never_reseeds",
				state:   flatStartState{channels: 6, level: 0.5, maxReseeds: 3},
				volumes: []float64{0.5, 0.25, 0, 0, 0, 0},
				ratios:  []float64{1, 1, 0, 0, 0, 0},
				want:    startWait,
			},
			{
				name:    "empty_ratios_never_passes",
				state:   flatStartState{channels: 6, level: 0.5, maxReseeds: 3},
				volumes: []float64{0.5, 0.5, 0.5, 0.5, 0.5, 0.5},
				want:    startWait,
			},
			{
				name:    "wrong_channel_count_never_passes",
				state:   flatStartState{channels: 6, level: 0.5, maxReseeds: 3},
				volumes: []float64{0.5, 0.5},
				ratios:  []float64{1, 1},
				want:    startWait,
			},
			{
				name:    "exhausted_after_max_reseeds",
				state:   flatStartState{channels: 6, level: 0.5, maxReseeds: 3, reseeds: 3},
				volumes: []float64{0.5, 0.5, 0, 0, 0, 0},
				ratios:  []float64{1, 1, 0, 0, 0, 0},
				want:    startExhausted,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := tc.state
				if got := s.step(tc.volumes, tc.ratios, tc.writes); got != tc.want {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			})
		}
	})
}

// TestIntegration_OUT14_OutputBalance checks actual per-channel reads on
// active silent stereo and surround outputs (OUT-14 to OUT-16, ADR 0039).
func TestIntegration_OUT14_OutputBalance(t *testing.T) {
	needServer(t)
	for _, positions := range [][]string{
		{"front-left", "front-right"},
		{"front-left", "front-right", "rear-left", "rear-right", "front-center", "lfe"},
	} {
		t.Run(fmt.Sprintf("%d_channels", len(positions)), func(t *testing.T) {
			b, name := newOutput(t, "apptrol_test_balance", positions...)
			// Track accepted flat writes at 0.5 so a second late setup right
			// after a re-seed cannot hide the adapter's observation between
			// polls. Safe because g.volume is nil until move(0.5) runs.
			var writeMu sync.Mutex
			flatWrites := 0
			write := serverOutputWrite(b)
			b.outputWrite = func(out string, cv proto.ChannelVolumes) error {
				err := write(out, cv)
				if err == nil && out == name && isFlatOutputWrite(cv, 0.5, len(positions)) {
					writeMu.Lock()
					flatWrites++
					writeMu.Unlock()
				}
				return err
			}
			getFlatWrites := func() int {
				writeMu.Lock()
				defer writeMu.Unlock()
				return flatWrites
			}
			// A server may initialize surround channels at zero. Establish the
			// synthetic starting vector, and wait until the adapter observed a
			// ratio vector of the right width before moving the control (OUT-15,
			// ADR 0039). If the server overwrites equal ratios with its own late
			// setup, the loop below re-seeds once the guard defended 0.5 (#373).
			initial := []string{"set-sink-volume", name}
			for range positions {
				initial = append(initial, "100%")
			}
			seed := func() {
				t.Helper()
				if output, err := exec.Command("pactl", initial...).CombinedOutput(); err != nil {
					t.Fatalf("seed channels: %v %s", err, output)
				}
			}
			seed()
			for deadline := time.Now().Add(time.Second); ; time.Sleep(time.Millisecond) {
				b.mu.Lock()
				s := b.outBalance[name]
				ready := s != nil && len(s.ratios) == len(positions)
				b.mu.Unlock()
				if ready {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("adapter did not observe initial channel ratios")
				}
			}
			move := func(level float64) {
				t.Helper()
				if err := b.Apply(mixer.SetOutputVolume{Device: name, Volume: level}); err != nil {
					t.Fatal(err)
				}
			}
			want := []float64{0.5, 0.375, 0.25, 0.25, 0.125, 0}[:len(positions)]
			read := func(levels []float64) {
				t.Helper()
				waitSink(t, name, func(s SinkInfo) bool {
					if len(s.Volumes) != len(levels) {
						return false
					}
					for i, v := range levels {
						if !near(s.Volumes[i].Norm(), v) {
							return false
						}
					}
					return true
				})
			}
			move(0.5)
			start := flatStartState{channels: len(positions), level: 0.5, maxReseeds: 3}
			var lastVolumes, lastRatios []float64
			deadline := time.Now().Add(5 * time.Second)
			for started := false; !started; {
				l, err := List(t.Context(), "")
				if err != nil {
					t.Fatal(err)
				}
				var volumes []float64
				for _, s := range l.Sinks {
					if s.Name == name {
						volumes = volumesNorm(s.Volumes)
						break
					}
				}
				b.mu.Lock()
				var ratios []float64
				if s := b.outBalance[name]; s != nil {
					ratios = slices.Clone(s.ratios)
				}
				b.mu.Unlock()
				lastVolumes, lastRatios = volumes, ratios
				switch start.step(volumes, ratios, getFlatWrites()) {
				case startDone:
					started = true
				case startReseed:
					// Snapshot before pactl so a write caused by this re-seed
					// always advances past reseedFlatWrites.
					start.reseedFlatWrites = getFlatWrites()
					seed()
				case startExhausted:
					t.Fatalf("starting balance overwritten %d times; last volumes=%v ratios=%v", start.reseeds, lastVolumes, lastRatios)
				}
				if started {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("did not establish flat 0.5 starting balance (reseeds=%d, awaitingEqual=%v); last volumes=%v ratios=%v",
						start.reseeds, start.awaitingEqual, lastVolumes, lastRatios)
				}
				time.Sleep(20 * time.Millisecond)
			}
			b.mu.Lock()
			g := b.outGuard[name]
			var remaining time.Duration
			if g != nil {
				remaining = time.Until(g.until)
			}
			b.mu.Unlock()
			if g == nil || remaining < time.Second {
				t.Fatal("server too slow to exercise new-output guard")
			}
			args := append([]string{"set-sink-volume", name}, []string{"80%", "60%", "40%", "40%", "20%", "0%"}[:len(positions)]...)
			if output, err := exec.Command("pactl", args...).CombinedOutput(); err != nil {
				t.Fatalf("set synthetic balance: %v %s", err, output)
			}
			read(want) // guard corrects level and accepts the restored balance
			move(0)
			read(make([]float64, len(positions)))
			move(0.5)
			read(want)
			// Repeated real echoes must keep the same nonzero proportions.
			for range 3 {
				move(0.1)
				quiet := make([]float64, len(want))
				for i := range quiet {
					quiet[i] = want[i] / 5
				}
				read(quiet)
				move(0.5)
				read(want)
			}
		})
	}
}
