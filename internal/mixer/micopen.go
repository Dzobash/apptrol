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
//   - ConfigChanged that would make a muted microphone live on a slider column
//     after the reload (unless the reload itself releases the controller for
//     the login screen)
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
			if !m.held[mb] && !m.muted[c] {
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
		if m.blockedInputs[id] != "" || !m.held[sb] || m.mode(sb) != ModeCough || m.muted[c] {
			return nil
		}
		return []LED{{Button: ButtonM, Column: e.Column}}
	case ConfigChanged:
		return m.micOpensOnReload(e.Setup)
	default:
		return nil
	}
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
		m.muted[c] = true
		a.notice(slog.LevelInfo, "cough off", m.about(c, logattr.KeyButton, sb.String())...)
		a.notice(slog.LevelInfo, "muted", m.about(c, logattr.KeyButton, sb.String())...)
		m.applyChange(&a, before, c)
		m.heldFeedback(&a, sb)
		a.add(StateChanged{})
	case ConfigChanged:
		m.configChanged(&a, e.Setup, rejectCols)
	}
	m.recheck(last)
	return a
}

// micOpensOnReload simulates the input side of configChanged on a scratch copy
// so reload open detection stays aligned with the real reload rules without
// mutating m (LED-14, ADR 0054 section 4).
func (m *Mixer) micOpensOnReload(s Setup) []LED {
	// If this reload itself releases the controller (at_login_screen changing
	// from "keep" to "release" while the login screen is in front), the
	// controller is no longer owned after the reload.
	if !m.released && (m.front.Front == FrontOtherUser || (m.front.Front == FrontLoginScreen && s.ReleaseAtLoginScreen)) {
		return nil
	}
	sim := m.cloneForReload()
	var a actions
	old := m.setup.Assignments
	oldModes := m.heldModes()
	sim.setSetup(s)
	sim.applyReloadHeldAndMutes(&a, old, oldModes)
	if sim.waiting != nil {
		sim.restore(*sim.waiting)
		sim.waiting = nil
	}
	sim.chooseDevices(&a, chooseReload)

	// Record whether each device held before the reload was muted so renaming
	// a target ID or handing the device to another input still counts as
	// opening a muted microphone.
	oldDevMuted := map[string]bool{}
	for id, dev := range m.deviceFor {
		if dev != "" {
			oldDevMuted[dev] = m.effectiveMute(id)
		}
	}

	var opens []LED
	for col := 1; col <= NumColumns; col++ {
		if !sim.isInputColumn(col) {
			continue
		}
		c := Control{Slider, col}
		newID := sim.setup.Assignments[c]
		if sim.blockedInputs[newID] != "" || sim.effectiveMute(newID) {
			continue
		}
		if m.wasMutedMic(col, newID, sim.deviceFor[newID], oldDevMuted) {
			opens = append(opens, LED{Button: ButtonM, Column: col})
		}
	}
	return opens
}

func (m *Mixer) wasMutedMic(col int, newID, newDev string, oldDevMuted map[string]bool) bool {
	if newDev != "" && oldDevMuted[newDev] {
		return true
	}
	if _, existed := m.controlOf[newID]; existed {
		return m.setup.Targets[newID].Kind == Input && m.effectiveMute(newID)
	}
	if newDev == "" {
		c := Control{Slider, col}
		if oldID, ok := m.setup.Assignments[c]; ok && m.setup.Targets[oldID].Kind == Input && m.deviceFor[oldID] == "" && m.effectiveMute(oldID) {
			return true
		}
	}
	return false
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

func (m *Mixer) cloneForReload() *Mixer {
	sim := &Mixer{
		setup:            m.setup,
		controlOf:        maps.Clone(m.controlOf),
		fragments:        maps.Clone(m.fragments),
		playerFragments:  maps.Clone(m.playerFragments),
		positions:        maps.Clone(m.positions),
		muted:            maps.Clone(m.muted),
		held:             maps.Clone(m.held),
		stopping:         m.stopping,
		devices:          m.devices, // read-only in chooseDevices
		deviceFor:        maps.Clone(m.deviceFor),
		defaultInput:     m.defaultInput,
		blockedInputs:    maps.Clone(m.blockedInputs),
		defaultInputHeld: maps.Clone(m.defaultInputHeld),
		deviceMuteSent:   maps.Clone(m.deviceMuteSent),
		deviceMuteFailed: maps.Clone(m.deviceMuteFailed),
		front:            m.front,
		released:         m.released,
		keptAtLogin:      m.keptAtLogin,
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
