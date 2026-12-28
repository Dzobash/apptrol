package mixer

import (
	"log/slog"
	"slices"
	"sort"
	"strings"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// ---- output devices (OUT-*, ADR 0027) ---------------------------------------
//
// An output target names one output device by match, or follows the audio
// server's default output (device = "default", OUT-03, ADR 0038). Its slider
// or knob sets that device's volume (OUT-01), and M toggles its saved mute
// (OUT-06), lit as on an app column (OUT-10). Talk-over and solo never affect
// outputs, and S does nothing on an output column (OUT-07, OUT-11, ADR 0036).
//
//	slider7 at 64 ──► "Speakers" (match "speaker") ──► SetOutputVolume 50 %
//	                  every stream on it plays at its own volume × 50 %
//
//	slider6 = default:  speakers ──┤ headphones chosen in the desktop ├── headphones
//	                    (released, volume kept)    (own volume until slider6 moves;
//	                                                slider6's mute at once)

// chooseReason says why outputs are chosen again, for what is logged when a
// target is left without a device: a warning at a connect or reload, info when
// a device goes (OUT-13, ADR 0027 point 12).
type chooseReason int

const (
	chooseConnect chooseReason = iota // a (re)connect to the audio server
	chooseReload                      // a new configuration
	chooseChange                      // a device appeared, changed or went away
)

// OutputDevice returns the name of the output device chosen for an output
// target, or "" if none matches (OUT-12, ADR 0027, for `apptrol list`).
func (m *Mixer) OutputDevice(targetID string) string { return m.outputFor[targetID] }

// isOutputColumn reports whether the column's slider holds an output
// (OUT-06, ADR 0027).
func (m *Mixer) isOutputColumn(col int) bool {
	id, ok := m.setup.Assignments[Control{Slider, col}]
	return ok && m.setup.Targets[id].Kind == Output
}

// outputTargets lists the output targets on a control, in control order;
// targets on no control are never chosen a device (OUT-01, CTRL-06, ADR 0027).
func (m *Mixer) outputTargets() []string {
	var ids []string
	for _, c := range m.assignedControls() {
		if id := m.setup.Assignments[c]; m.setup.Targets[id].Kind == Output {
			ids = append(ids, id)
		}
	}
	return ids
}

// outputsSnapshot replaces the device inventory on a reconnect or resync.
// The previous bindings guide selection while they still match (OUT-02,
// ADR 0027). The adapter resets its ownership state, so the mixer reapplies
// the controls' known state and answers the new generations (OUT-05, SVC-04,
// CTRL-06, ADR 0035).
//
// What the controls held before is remembered: a device still there that no
// control holds now is released, unmuted, as after a change. A snapshot can
// bring a new default without DefaultOutputChanged (a resync, a reconnect),
// and the previous one must not keep the control's mute (OUT-03, ADR 0038).
func (m *Mixer) outputsSnapshot(a *actions, outputs []Device, defaultOutput string) {
	m.defaultOutput = defaultOutput
	m.outputs = map[string]Device{}
	for _, d := range outputs {
		m.outputs[d.Name] = d
	}
	m.outputMuteSent, m.outputMuteFailed = map[string]bool{}, map[string]bool{}
	from := len(*a)
	m.chooseOutputs(a, chooseConnect)
	for _, n := range sortedDeviceNames(m.outputs) {
		m.answerOutput(a, m.outputs[n], from)
		m.logIdleOutput(a, m.outputs[n])
	}
}

// outputAdded keeps an output device that appeared or was renamed; it may
// match an output target now, or no longer (OUT-02, OUT-05, ADR 0027). One a
// control holds is kept with that read's generation, even if it also gets a
// volume; a volume write alone cannot acknowledge ownership (CTRL-06).
func (m *Mixer) outputAdded(a *actions, d Device) {
	m.outputs[d.Name] = d
	from := len(*a)
	m.chooseOutputs(a, chooseChange)
	m.answerOutput(a, d, from)
	m.logIdleOutput(a, d)
	m.syncLEDs(a, false) // ownership may have moved, and M's LED with it (OUT-10, ADR 0035)
}

// answerOutput echoes each reported generation without interpreting it. Even
// an unassigned output gets an answer; a release already emitted while choosing
// is not duplicated (CTRL-06, OUT-05, ADR 0015, ADR 0027).
func (m *Mixer) answerOutput(a *actions, d Device, from int) {
	if contains(m.outputFor, d.Name) {
		a.add(KeepOutput{Device: d.Name, Generation: d.Generation})
		return
	}
	if !slices.ContainsFunc((*a)[from:], func(x Action) bool {
		r, ok := x.(ReleaseOutput)
		return ok && r.Device == d.Name
	}) {
		a.add(ReleaseOutput{Device: d.Name, Generation: d.Generation})
	}
}

// outputRemoved forgets an output device that is gone; its target takes the
// next device that matches, or does nothing until one appears (OUT-02,
// ADR 0027).
func (m *Mixer) outputRemoved(a *actions, name string) {
	delete(m.outputs, name)
	delete(m.outputMuteSent, name)
	delete(m.outputMuteFailed, name)
	m.chooseOutputs(a, chooseChange)
	m.syncLEDs(a, false) // as in outputAdded (OUT-10, ADR 0035)
}

// defaultOutputChanged follows a new default output at once: the control
// moves to it, and the previous default is released, keeping its volume
// (OUT-03, ADR 0027 point 3, ADR 0038). The same name again changes nothing.
func (m *Mixer) defaultOutputChanged(a *actions, name string) {
	if name == m.defaultOutput {
		return
	}
	a.notice(slog.LevelInfo, "default output changed",
		logattr.KeyDeviceName, name, logattr.KeyDevicePreviousName, m.defaultOutput)
	m.defaultOutput = name
	m.chooseOutputs(a, chooseChange)
	m.syncLEDs(a, false) // ownership may have moved with the default (OUT-10, ADR 0038)
}

// logIdleOutput logs an output device that no control acts on, at debug: the
// log then shows that Apptrol sees the device, and its exact name for a
// match list, even before any output is configured (OUT-13, LOG-15,
// ADR 0027). A device an output target holds is logged as matched instead.
func (m *Mixer) logIdleOutput(a *actions, d Device) {
	if contains(m.outputFor, d.Name) {
		return
	}
	a.notice(slog.LevelDebug, "output device not on a control",
		logattr.KeyDeviceName, d.Name, logattr.KeyDeviceDescription, d.Description)
}

// chooseOutputs picks one device per output target: the current one while it
// still matches, otherwise the first match by name, case-insensitive on name
// or description (OUT-02, the same rule as for inputs, CFG-05). A newly
// chosen device or one kept on a snapshot gets its control's known position
// and mute. An unknown position leaves the volume alone (OUT-05, PRIO-04). A device
// that no target holds any more is released (ReleaseOutput, OUT-01, CTRL-06):
// its mute is released too. The first control owns a device when matches
// overlap; later controls cannot write it (OUT-04, ADR 0035).
//
// An output with device = "default" takes the server's default output while
// it is there (OUT-03). It never gets the control's position here, only from
// a move, as the saved position may belong to another device (ADR 0027
// point 3, ADR 0038). When it and a fixed output choose the same device, the
// same first-control rule decides; that overlap is allowed, so it is logged
// at info and not as a conflict (ADR 0038).
func (m *Mixer) chooseOutputs(a *actions, why chooseReason) {
	names := sortedDeviceNames(m.outputs)
	chosen := map[string]string{}
	owners := map[string]string{}
	blocked := map[string]string{}
	for _, id := range m.outputTargets() {
		follows := m.setup.Targets[id].FollowsDefault
		cur, had := m.outputFor[id]
		var pick string
		var matches []string
		if follows {
			if _, there := m.outputs[m.defaultOutput]; there {
				pick = m.defaultOutput
			}
		} else {
			pick, matches = m.pickDevice(id, names, m.outputs, cur)
		}
		switch {
		case pick == "" && follows:
			if had || m.blockedOutputs[id] != "" || why == chooseConnect || why == chooseReload {
				a.notice(slog.LevelInfo, "no default output; the control does nothing until there is one", m.aboutTarget(id)...)
			}
			continue
		case pick == "" && (why == chooseConnect || why == chooseReload):
			a.notice(slog.LevelWarn, "no output device matches", m.aboutTarget(id,
				logattr.KeyMatch, strings.Join(m.setup.Targets[id].Match, ", "))...)
			continue
		case pick == "":
			if had {
				a.notice(slog.LevelInfo, "output device gone; the control does nothing until a device matches",
					m.aboutTarget(id, logattr.KeyDeviceName, cur)...)
			}
			continue
		}
		if owner, exists := owners[pick]; exists {
			blocked[id] = pick
			if m.blockedOutputs[id] != pick || m.outputFor[owner] != pick || why == chooseReload {
				level, msg := slog.LevelWarn, "output match ignored: an earlier control owns the device"
				if follows || m.setup.Targets[owner].FollowsDefault {
					level, msg = slog.LevelInfo, "default output is the same device as another output; the earlier control owns it"
				}
				a.notice(level, msg, m.aboutTarget(id, logattr.KeyDeviceName, pick,
					logattr.KeyDeviceControls, m.controlOf[owner].String()+", "+m.controlOf[id].String())...)
			}
			continue
		}
		owners[pick] = id
		chosen[id] = pick
		// Another owner held the device before: a fixed target (perhaps this
		// one before a reload) or another default control. The adapter's guard
		// may still defend the volume it set, and this control sets none until
		// moved (ADR 0038 point 6). A snapshot already resets the guard.
		if held, byDefault := m.defaultHeld[pick]; why != chooseConnect && follows && contains(m.outputFor, pick) && (!byDefault || held != m.controlOf[id]) {
			a.add(ForgetOutputVolume{Device: pick})
		}
		if pick != cur {
			selectedBy := "match"
			if follows {
				selectedBy = "default"
			}
			a.notice(slog.LevelInfo, "output matched", m.aboutTarget(id, logattr.KeyDeviceName, pick,
				logattr.KeyDeviceDescription, m.outputs[pick].Description, logattr.KeyDeviceSelectedBy, selectedBy)...)
			if len(matches) > 1 {
				a.notice(slog.LevelWarn, "several output devices match; using the first (make the match more specific: apptrol list shows each device's unique name)",
					m.aboutTarget(id, logattr.KeyDeviceName, pick, logattr.KeyDeviceMatches, strings.Join(matches, ", "))...)
			}
			if follows {
				a.notice(slog.LevelInfo, "default output keeps its volume until the control is moved",
					m.aboutTarget(id, logattr.KeyDeviceName, pick)...)
			}
		}
		if pick == cur && why != chooseConnect {
			continue
		}
		if !follows {
			m.applyOutputVolume(a, id, pick)
		}
		m.applyOutputMute(a, pick, m.effectiveMute(id))
	}
	m.releaseOutputs(a, m.outputFor, chosen)
	m.outputFor = chosen
	m.blockedOutputs = blocked
	m.defaultHeld = map[string]Control{}
	for id, dev := range chosen {
		if m.setup.Targets[id].FollowsDefault {
			m.defaultHeld[dev] = m.controlOf[id]
		}
	}
}

// releaseOutputs releases each device that a target held before (held) and
// none holds in chosen, by name order; one another control still holds is
// kept, and one that is gone has nothing left to release (OUT-01, CTRL-06,
// ADR 0027). Each release is logged at info, once, so the log explains why a
// volume set elsewhere now stays (OUT-13, ADR 0027 note of 2026-10-20).
func (m *Mixer) releaseOutputs(a *actions, held, chosen map[string]string) {
	var released []string
	for _, dev := range held {
		if _, there := m.outputs[dev]; there && !contains(chosen, dev) && !slices.Contains(released, dev) {
			released = append(released, dev)
		}
	}
	sort.Strings(released)
	for _, dev := range released {
		m.applyOutputMute(a, dev, false)
		delete(m.outputMuteSent, dev)
		a.add(ReleaseOutput{Device: dev, Generation: m.outputs[dev].Generation})
		a.notice(slog.LevelInfo, "output released; no control holds the device",
			logattr.KeyDeviceName, dev)
	}
}

// applyOutputVolume sets an output device to its control's position, up to the
// target's max_volume (OUT-01, CTRL-02, CTRL-03). An unknown position leaves
// the device's volume alone (PRIO-04, ADR 0027).
func (m *Mixer) applyOutputVolume(a *actions, id, dev string) {
	if v, ok := m.positions[m.controlOf[id]]; ok {
		a.add(SetOutputVolume{Device: dev, Volume: m.volume(id, v)})
	}
}

// applyOutputMute avoids redundant writes to the owned device (OUT-06,
// PRIO-02, ADR 0027). Output and input names have separate mute caches.
func (m *Mixer) applyOutputMute(a *actions, dev string, want bool) {
	if sent, ok := m.outputMuteSent[dev]; ok && sent == want {
		return
	}
	m.invalidatePendingDeviceMute(Output, dev)
	m.outputMuteSent[dev] = want
	delete(m.outputMuteFailed, dev)
	a.add(SetOutputMute{Device: dev, Muted: want})
}

// outputMuteChanged takes over an outside mute for the owning control only,
// including knobs (OUT-05, MUTE-07, ADR 0035).
func (m *Mixer) outputMuteChanged(a *actions, e OutputMuteChanged) {
	for _, id := range m.outputTargets() {
		if m.outputFor[id] != e.Name {
			continue
		}
		delete(m.outputMuteFailed, e.Name)
		if sent, ok := m.outputMuteSent[e.Name]; ok && sent == e.Muted {
			return
		}
		m.outputMuteSent[e.Name] = e.Muted
		m.followMute(a, id, e.Muted, logattr.KeyDeviceName, e.Name)
		return
	}
}

// reapplyOutputs sets the volume again of every output that kept its device
// across a reload but moved to another control or got another max_volume, as
// for inputs (OUT-01, CFG-06, ADR 0027). before holds the devices chosen before.
// The default output is left alone: only a move sets its volume (OUT-03,
// ADR 0038).
func (m *Mixer) reapplyOutputs(a *actions, before map[string]string, oldControlOf map[string]Control, maxChanged func(string) bool) {
	for _, id := range m.outputTargets() {
		if m.setup.Targets[id].FollowsDefault {
			continue
		}
		dev, ok := m.outputFor[id]
		if ok && before[id] == dev && (oldControlOf[id] != m.controlOf[id] || maxChanged(id)) {
			m.applyOutputVolume(a, id, dev)
		}
	}
}

// ---- devices: shared by inputs and outputs -----------------------------------

// pickDevice returns the devices among names (sorted) that match target id,
// and the one to use: cur while it still matches, otherwise the first by name;
// "" if none matches (CFG-05 for inputs, OUT-02 and ADR 0027 for outputs).
func (m *Mixer) pickDevice(id string, names []string, devices map[string]Device, cur string) (pick string, matches []string) {
	for _, n := range names {
		if m.deviceMatches(id, devices[n]) {
			matches = append(matches, n)
		}
	}
	if len(matches) == 0 {
		return "", nil
	}
	pick = matches[0]
	for _, n := range matches {
		if n == cur {
			pick = cur
		}
	}
	return pick, matches
}

// sortedDeviceNames returns the devices' names in order, so the first match is
// the first by name (CFG-05, OUT-02, ADR 0027).
func sortedDeviceNames(devices map[string]Device) []string {
	names := make([]string, 0, len(devices))
	for n := range devices {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}
