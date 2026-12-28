package mixer

import (
	"log/slog"
	"maps"
	"slices"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// MicOpens reports the M LEDs of slider columns whose microphone ev would open
// (make live), in ascending column order (LED-14, ADR 0054 section 4).
//
// It does not modify mixer state and does not check whether the controller is
// connected or released; the service owns that gate (ADR 0015). It returns nil
// for muting, already-live microphones, blocked input columns, app/output/
// unassigned columns, knobs, and non-release cough endings (disconnect, release,
// device switch, stop).
//
// Covered deliberate opens:
//   - ButtonPressed on M in mode mute when muted only by M (not coughing)
//   - ButtonPressed on M in mode hold_to_talk when M is not already held
//   - ButtonReleased on S in mode cough while held[S] is set and M is not muted
//   - ConfigChanged that would make a muted microphone, or a previously unowned
//     capture device whose server mute state is unknown, live on a slider
//     column after the reload (including a reload that also changes
//     at_login_screen to "release", because applyChange runs before
//     decideController; a cough ended only by the release is not reported)
//
// MicOpensAndReloadMutes answers the same opens together with the closing
// capture-device mutes of a reload, from one simulation.
func (m *Mixer) MicOpens(ev Event) []LED {
	switch e := ev.(type) {
	case ButtonPressed:
		if e.Column < 1 || e.Column > NumColumns || e.Button != ButtonM || !m.isInputColumn(e.Column) {
			return nil
		}
		c := Control{Slider, e.Column}
		id := m.setup.Assignments[c]
		if m.blockedInputs[id] != "" {
			return nil
		}
		mb := LED{Button: ButtonM, Column: e.Column}
		switch m.mode(mb) {
		case ModeMute:
			// During a cough, pressing M clears m.muted while effectiveMute
			// stays true, so the mic does not open yet (ADR 0054 section 4).
			if m.muted[c] && !m.heldMute(e.Column) {
				return []LED{mb}
			}
		case ModeHoldToTalk:
			if !m.held[mb] && !m.muted[c] && !m.coughHeld(e.Column) {
				return []LED{mb}
			}
		}
		return nil
	case ButtonReleased:
		if e.Column < 1 || e.Column > NumColumns || e.Button != ButtonS || !m.isInputColumn(e.Column) {
			return nil
		}
		c := Control{Slider, e.Column}
		id := m.setup.Assignments[c]
		sb := LED{Button: ButtonS, Column: e.Column}
		if m.blockedInputs[id] != "" || !m.held[sb] || m.mode(sb) != ModeCough || m.muted[c] ||
			(m.holdToTalk(e.Column) && !m.held[LED{Button: ButtonM, Column: e.Column}]) {
			return nil
		}
		return []LED{{Button: ButtonM, Column: e.Column}}
	case ConfigChanged:
		opens, _ := m.simulateReload(e.Setup)
		return opens
	default:
		return nil
	}
}

// MicOpensAndReloadMutes reports, for one event, the deliberate microphone
// opens it would make — exactly MicOpens — together with the closing
// capture-device mutes a configuration reload would issue as new
// SetDeviceMute{Muted: true} actions, in the order the reload issues them
// (LED-14, ADR 0054 section 4). Muted is always true on the returned actions.
// Both answers come from one simulation of the reload. For any event but
// ConfigChanged the mutes are nil.
//
// Like MicOpens it does not modify mixer state and does not check whether the
// controller is connected or released; the service owns that gate (ADR 0015).
// The mutes are the reload's own writes for devices still bound to an input
// after it: chooseDevices' mute for a newly chosen device and the applyMutes
// pass that configChanged's final applyChange runs for every bound input, so
// a device that keeps its binding while the reload turns it muted is reported
// too. A mute whose last sent state is already true is not reported — the
// reload would not write it again — and neither are unmutes, nor the mute of
// a device the reload releases (its write is Muted: false), nor a mute only
// decideController's controller release would write (SVC-09): that runs after
// the reload's applyChange and first writes the unmute of the held microphone
// the release ends, so pre-applying it would race the reload's own writes —
// the same boundary MicOpens has for a cough only the release ends. Mutes the
// rejected-open path (HandleRejectedMicOpens) latches for columns whose
// direct M-on write failed are also not reported; the caller reconciles its
// early writes with the reload's own.
func (m *Mixer) MicOpensAndReloadMutes(ev Event) (opens []LED, mutes []SetDeviceMute) {
	if reload, ok := ev.(ConfigChanged); ok {
		return m.simulateReload(reload.Setup)
	}
	return m.MicOpens(ev), nil
}

// HandleRejectedMicOpens applies ev when the direct M-on write failed for the
// LEDs in rejected (LED-14, ADR 0054 section 4). Entries in rejected that
// MicOpens(ev) does not report are ignored. When nothing matches, it behaves
// exactly like Handle(ev).
//
// For rejected opens:
//   - ButtonPressed (mute unmute or hold_to_talk M press): keeps the mic muted
//     without setting held[M], starting talk-over, or emitting audio/LED writes;
//     still records locked-screen press warnings (LAUNCH-15).
//   - ButtonReleased (cough S release, model A1): ends held[S] and latches
//     m.muted[c] = true as a saved user mute (STATE-01, STATE-03), ending M
//     talk-over (INPUT-04) without briefly unmuting the device or lighting M.
//     In a direct-Setup cough+hold_to_talk combination (rejected by config
//     validation), it releases held[M] instead of latching an unreachable mute.
//   - ConfigChanged: applies the reload while latching m.muted[c] = true for
//     each rejected column before stream/device/talk-over updates run, so
//     rejected columns stay muted, never start talk-over, and are saved.
func (m *Mixer) HandleRejectedMicOpens(ev Event, rejected []LED) []Action {
	if len(rejected) == 0 {
		return m.Handle(ev)
	}
	opens := m.MicOpens(ev)
	if len(opens) == 0 {
		return m.Handle(ev)
	}
	var rejectCols map[int]bool
	for _, led := range rejected {
		if slices.Contains(opens, led) {
			if rejectCols == nil {
				rejectCols = map[int]bool{}
			}
			rejectCols[led.Column] = true
		}
	}
	if len(rejectCols) == 0 {
		return m.Handle(ev)
	}
	var a actions
	last := m.told
	switch e := ev.(type) {
	case ButtonPressed:
		m.lockedPress(&a, LED{Button: e.Button, Column: e.Column})
	case ButtonReleased:
		sb := LED{Button: e.Button, Column: e.Column}
		c := Control{Slider, e.Column}
		before := m.talkOver()
		delete(m.held, sb)
		a.notice(slog.LevelInfo, "cough off", m.about(c, logattr.KeyButton, sb.String())...)
		if m.holdToTalk(e.Column) {
			// Direct Setup can combine cough with hold_to_talk (rejected by
			// config validation). Release M instead of latching m.muted so a
			// fresh M press can still open the microphone (LED-14, ADR 0054).
			delete(m.held, LED{Button: ButtonM, Column: e.Column})
			a.notice(slog.LevelInfo, "hold-to-talk muted", m.about(c, logattr.KeyButton, sb.String())...)
			m.applyChangeButton(&a, before, c, sb.String())
			m.heldFeedback(&a, sb)
		} else {
			m.muted[c] = true
			a.notice(slog.LevelInfo, "muted", m.about(c, logattr.KeyButton, sb.String())...)
			m.applyChangeButton(&a, before, c, sb.String())
			m.heldFeedback(&a, sb)
			a.add(StateChanged{})
		}
	case ConfigChanged:
		m.configChanged(&a, e.Setup, rejectCols)
	}
	m.recheck(last)
	return a
}

// simulateReload runs the input side of configChanged on a scratch copy and
// reports the microphone columns the reload would make live and the closing
// capture-device mutes it would issue as new SetDeviceMute{Muted: true}
// actions, without mutating m (LED-14, ADR 0054 section 4).
func (m *Mixer) simulateReload(s Setup) (opens []LED, closingMutes []SetDeviceMute) {
	// configChanged runs applyChange before decideController, so a reload that
	// both changes at_login_screen from "keep" to "release" and changes a mode
	// (e.g. hold_to_talk -> mute) still unmutes the device before releasing the
	// controller. A cough that only the release itself ends stays held here and
	// is not reported; the release's own writes are likewise no closing mutes
	// (MicOpensAndReloadMutes).
	sim := m.cloneForReload()
	var a actions
	old := m.setup.Assignments
	oldModes := m.heldModes()
	sim.setReloadSetup(&a, s)
	sim.applyReloadHeldAndMutes(&a, old, oldModes)
	if sim.waiting != nil {
		sim.restore(*sim.waiting)
		sim.waiting = nil
	}
	sim.chooseDevices(&a, chooseReload)
	// The reload's own mute pass for capture devices: chooseDevices writes the
	// mute of a newly chosen device, and the applyChange at the end of
	// configChanged writes that of every bound input through applyMutes.
	// chooseDevices alone misses a device that keeps its binding while the
	// reload turns it muted, such as a live microphone whose column switches
	// to hold_to_talk, so run the same pass here and keep the closing writes
	// it issues, in the reload's order. Unmutes, mutes whose last sent state
	// is already true, and the writes for released or never-bound devices are
	// not among them by applyDeviceMute's own rules.
	sim.applyMutes(&a)
	for _, act := range a {
		if mute, ok := act.(SetDeviceMute); ok && mute.Muted {
			closingMutes = append(closingMutes, mute)
		}
	}

	// Record whether each device held before the reload was muted so renaming
	// a target ID or handing the device to another input still counts as
	// opening a muted microphone — and a live prior owner is never gated.
	oldDevMuted := map[string]bool{}
	for id, dev := range m.deviceFor {
		if dev != "" {
			oldDevMuted[dev] = m.effectiveMute(id)
		}
	}

	var openCols []LED
	for col := 1; col <= NumColumns; col++ {
		if !sim.isInputColumn(col) {
			continue
		}
		c := Control{Slider, col}
		newID := sim.setup.Assignments[c]
		if sim.blockedInputs[newID] != "" || sim.effectiveMute(newID) {
			continue
		}
		if m.wasMutedMic(newID, sim.deviceFor[newID], sim, oldDevMuted) {
			openCols = append(openCols, LED{Button: ButtonM, Column: col})
		}
	}
	return openCols, closingMutes
}

func (m *Mixer) coughHeld(col int) bool {
	sb := LED{Button: ButtonS, Column: col}
	return m.held[sb] && m.mode(sb) == ModeCough
}

func (m *Mixer) wasMutedMic(newID, newDev string, sim *Mixer, oldDevMuted map[string]bool) bool {
	if newDev != "" {
		if wasMuted, hadOwner := oldDevMuted[newDev]; hadOwner {
			return wasMuted
		}
		// Fail-closed policy (LED-14, ADR 0054): mixer.Device carries no
		// initial server mute state, so a previously unowned capture device
		// could be muted while chooseDevices queues SetDeviceMute(false).
		// Gate it so a newly assigned microphone never goes live with a dark
		// M LED; on a healthy controller the direct M-on write succeeds.
		return true
	}
	if _, existed := m.controlOf[newID]; existed {
		return m.setup.Targets[newID].Kind == Input && m.effectiveMute(newID)
	}
	return m.wasUnavailableMutedMic(sim.setup.Targets[newID], sim.fragments[newID])
}

// wasUnavailableMutedMic matches a newly named target with no attached device
// back to a previously muted, unavailable input target selecting the same input
// (same FollowsDefault or the same normalized fragments in any selector
// order), on the same or another slider column.
func (m *Mixer) wasUnavailableMutedMic(newTarget Target, newFrags []string) bool {
	for oldID, oldTarget := range m.setup.Targets {
		if oldTarget.Kind != Input || m.deviceFor[oldID] != "" {
			continue
		}
		if _, assigned := m.controlOf[oldID]; !assigned || !m.effectiveMute(oldID) {
			continue
		}
		if oldTarget.FollowsDefault != newTarget.FollowsDefault {
			continue
		}
		if newTarget.FollowsDefault || sameMatchFragments(m.fragments[oldID], newFrags) {
			return true
		}
	}
	return false
}

// sameMatchFragments reports whether two normalized fragment lists select the
// same devices: the selector order does not matter and a repeated fragment
// adds nothing, because deviceMatches ORs the fragments (CFG-05).
func sameMatchFragments(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	return containsEveryFragment(a, b) && containsEveryFragment(b, a)
}

func containsEveryFragment(in, want []string) bool {
	for _, f := range want {
		if !slices.Contains(in, f) {
			return false
		}
	}
	return true
}

func (m *Mixer) heldModes() map[LED]Mode {
	oldModes := map[LED]Mode{}
	for b := range m.held {
		oldModes[b] = m.mode(b)
	}
	return oldModes
}

func (m *Mixer) applyReloadHeldAndMutes(a *actions, old map[Control]string, oldModes map[LED]Mode) {
	// A held state ends when its button's mode or its column's input changes (INPUT-07).
	m.endHeld(a, "config_changed", func(b LED) bool {
		c := Control{Slider, b.Column}
		return old[c] != m.setup.Assignments[c] || oldModes[b] != m.mode(b)
	})
	m.dropHoldToTalkMutes()
	for c := range m.muted {
		if old[c] != m.setup.Assignments[c] {
			delete(m.muted, c)
		}
	}
}

// cloneForReload copies the mixer for simulateReload. What is shared and not
// cloned — setup (the whole struct, until setSetup replaces it), the inner
// slices of fragments and playerFragments (maps.Clone is shallow, until
// setSetup replaces those maps), and devices — is read-only for the simulation:
// changing it in place would change the live mixer. The value fields (stopping,
// defaultInput, front, released, keptAtLogin) are copied.
func (m *Mixer) cloneForReload() *Mixer {
	sim := &Mixer{
		setup:             m.setup,
		controlOf:         maps.Clone(m.controlOf),
		fragments:         maps.Clone(m.fragments),
		playerFragments:   maps.Clone(m.playerFragments),
		positions:         maps.Clone(m.positions),
		muted:             maps.Clone(m.muted),
		held:              maps.Clone(m.held),
		stopping:          m.stopping,
		devices:           m.devices, // read-only in chooseDevices
		deviceFor:         maps.Clone(m.deviceFor),
		defaultInput:      m.defaultInput,
		blockedInputs:     maps.Clone(m.blockedInputs),
		defaultInputHeld:  maps.Clone(m.defaultInputHeld),
		deviceMutePending: maps.Clone(m.deviceMutePending),
		inputMuteFailures: maps.Clone(m.inputMuteFailures),
		deviceMuteSent:    maps.Clone(m.deviceMuteSent),
		deviceMuteFailed:  maps.Clone(m.deviceMuteFailed),
		front:             m.front,
		released:          m.released,
		keptAtLogin:       m.keptAtLogin,
	}
	if m.waiting != nil {
		w := State{
			Positions: maps.Clone(m.waiting.Positions),
			Muted:     maps.Clone(m.waiting.Muted),
			Solo:      m.waiting.Solo,
		}
		sim.waiting = &w
	}
	return sim
}
