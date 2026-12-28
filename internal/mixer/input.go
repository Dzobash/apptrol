package mixer

import (
	"log/slog"
	"slices"
	"strings"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// defaultInputChanged follows the server without carrying a live held press
// onto a different microphone (INPUT-09, INPUT-07, ADR 0038).
func (m *Mixer) defaultInputChanged(a *actions, name string) {
	if name == m.defaultInput {
		return
	}
	a.notice(slog.LevelInfo, "default input changed", logattr.KeyDeviceName, name,
		logattr.KeyDevicePreviousName, m.defaultInput)
	m.defaultInput = name
	m.chooseDevices(a, chooseChange)
}

// chooseDevices uses the first control for each microphone, as outputs do.
// Default inputs keep their volume until moved; mute follows the control.
// Held states end before writing the new microphone (INPUT-09, ADR 0038).
func (m *Mixer) chooseDevices(a *actions, why chooseReason) {
	before := m.talkOver()
	names := sortedDeviceNames(m.devices)
	chosen, owners, blocked := map[string]string{}, map[string]string{}, map[string]string{}
	for _, id := range m.inputTargets() {
		target := m.setup.Targets[id]
		cur := m.deviceFor[id]
		pick, matches := m.pickDevice(id, names, m.devices, cur)
		if target.FollowsDefault {
			pick, matches = "", nil
			if _, ok := m.devices[m.defaultInput]; ok {
				pick = m.defaultInput
			}
		}
		if pick == "" {
			if target.FollowsDefault && (cur != "" || m.blockedInputs[id] != "" || why != chooseChange) {
				a.notice(slog.LevelInfo, "no default input; the control does nothing until there is one", m.aboutTarget(id)...)
			}
			continue
		}
		if owner, exists := owners[pick]; exists {
			blocked[id] = pick
			if m.blockedInputs[id] != pick || m.deviceFor[owner] != pick || why == chooseReload {
				a.notice(slog.LevelInfo, "input is the same device as another input; the earlier control owns it",
					m.aboutTarget(id, logattr.KeyDeviceName, pick, logattr.KeyDeviceControls,
						m.controlOf[owner].String()+", "+m.controlOf[id].String())...)
			}
			continue
		}
		owners[pick], chosen[id] = id, pick
		if control, wasDefault := m.defaultInputHeld[pick]; target.FollowsDefault && contains(m.deviceFor, pick) && (!wasDefault || control != m.controlOf[id]) {
			a.add(ForgetDeviceVolume{Device: pick})
		}
		if pick != cur {
			selectedBy := "match"
			if target.FollowsDefault {
				selectedBy = "default"
			}
			a.notice(slog.LevelInfo, "input matched", m.aboutTarget(id, logattr.KeyDeviceName, pick,
				logattr.KeyDeviceDescription, m.devices[pick].Description, logattr.KeyDeviceSelectedBy, selectedBy)...)
			if len(matches) > 1 {
				a.notice(slog.LevelWarn, "several input devices match; using the first (make the match more specific: `apptrol list` shows each device's unique name)",
					m.aboutTarget(id, logattr.KeyDeviceName, pick, logattr.KeyDeviceMatches, strings.Join(matches, ", "))...)
			}
		}
	}
	m.endHeld(a, "input_changed", func(b LED) bool {
		id := m.setup.Assignments[Control{Slider, b.Column}]
		return m.deviceFor[id] != chosen[id]
	})
	// Apply the new owner's mute before releasing the old device so a held M
	// cannot briefly open the new microphone (INPUT-03, INPUT-09, ADR 0038).
	for _, id := range m.inputTargets() {
		dev, ok := chosen[id]
		if !ok || dev == m.deviceFor[id] {
			continue
		}
		m.dropDeviceMuteFailure(a, dev) // a new owner makes its own request
		if m.setup.Targets[id].FollowsDefault {
			a.notice(slog.LevelInfo, "default input keeps its volume until the control is moved",
				m.aboutTarget(id, logattr.KeyDeviceName, dev)...)
		} else {
			m.applyInputVolume(a, id, dev)
		}
		m.applyDeviceMute(a, dev, m.effectiveMute(id))
	}
	for _, dev := range names {
		if contains(m.deviceFor, dev) && !contains(chosen, dev) {
			m.dropDeviceMuteFailure(a, dev)
			m.applyDeviceMute(a, dev, false)
			m.forgetDeviceMute(a, dev)
			a.add(ReleaseDevice{Device: dev, Generation: m.devices[dev].Generation})
			a.notice(slog.LevelInfo, "input released; no control holds the device", logattr.KeyDeviceName, dev)
		}
	}
	m.deviceFor, m.blockedInputs = chosen, blocked
	m.defaultInputHeld = map[string]Control{}
	for id, dev := range chosen {
		if m.setup.Targets[id].FollowsDefault {
			m.defaultInputHeld[dev] = m.controlOf[id]
		}
	}
	// Reload compares talk-over before and after the whole configuration
	// change; only that caller should apply the transition (INPUT-04,
	// INPUT-09, CFG-06, ADR 0020, ADR 0038).
	if why != chooseReload {
		m.applyChange(a, before, Control{})
	}
}

// inputMuteModes are the two buttons that can change an input's mute on reload.
func (m *Mixer) inputMuteModes(col int) [2]Mode {
	return [2]Mode{m.mode(LED{Button: ButtonM, Column: col}), m.mode(LED{Button: ButtonS, Column: col})}
}

type inputMuteFailure struct {
	muted      bool
	awaitAudio bool
}

func (m *Mixer) applyDeviceMute(a *actions, dev string, want bool) {
	if sent, ok := m.deviceMuteSent[dev]; ok && sent == want {
		return
	}
	if failed, ok := m.inputMuteFailures[dev]; ok && failed.muted == want {
		return // unrelated mixer events must not bypass backoff (ADR 0049)
	}
	m.sendDeviceMute(a, dev, want)
}

func (m *Mixer) sendDeviceMute(a *actions, dev string, want bool) {
	m.invalidatePendingDeviceMute(Input, dev)
	delete(m.deviceMuteFailed, dev)
	m.deviceMuteSent[dev] = want
	m.deviceMutePending[dev] = want
	a.add(SetDeviceMute{Device: dev, Muted: want})
}

func (m *Mixer) deviceMuteResult(a *actions, e DeviceMuteResult) {
	if pending, ok := m.deviceMutePending[e.Device]; !ok || pending != e.Muted {
		return // a newer wish or ownership change superseded this write
	}
	delete(m.deviceMutePending, e.Device)
	if e.Err == nil {
		m.confirmDeviceMute(a, e.Device, e.Muted)
	} else {
		delete(m.deviceMuteSent, e.Device)
		if _, failed := m.inputMuteFailures[e.Device]; !failed {
			a.notice(slog.LevelWarn, "microphone mute unconfirmed",
				logattr.KeyDeviceName, e.Device, logattr.KeyMuted, e.Muted,
				logattr.Error(logattr.ErrAudioApply, e.Err))
		}
		m.inputMuteFailures[e.Device] = inputMuteFailure{muted: e.Muted, awaitAudio: e.AwaitAudio}
		if e.AwaitAudio {
			a.add(CancelDeviceMuteRetry{Device: e.Device})
		} else {
			a.add(ScheduleDeviceMuteRetry{Device: e.Device})
		}
	}
	m.syncLEDs(a, false)
}

// deviceMuteUnconfirmed treats a failed adapter write like a refused
// SetDeviceMute of the owner's wish: M stays lit and the owner asks again
// (INPUT-03, LED-04, ADR 0049).
func (m *Mixer) deviceMuteUnconfirmed(a *actions, e DeviceMuteUnconfirmed) {
	if _, ok := m.deviceMutePending[e.Device]; ok {
		return // a write made after the failed one decides through its own result
	}
	for _, id := range m.inputTargets() {
		if m.deviceFor[id] == e.Device {
			want := m.effectiveMute(id)
			m.deviceMutePending[e.Device] = want
			m.deviceMuteResult(a, DeviceMuteResult{Device: e.Device, Muted: want, Err: e.Err, AwaitAudio: e.AwaitAudio})
			return
		}
	}
}

func (m *Mixer) retryDeviceMute(a *actions, dev string) {
	if failed, ok := m.inputMuteFailures[dev]; !ok || failed.awaitAudio {
		return
	}
	for _, id := range m.inputTargets() {
		if m.deviceFor[id] == dev {
			want := m.effectiveMute(id)
			a.notice(slog.LevelDebug, "retrying microphone mute", logattr.KeyDeviceName, dev, logattr.KeyMuted, want)
			m.sendDeviceMute(a, dev, want)
			return
		}
	}
	m.forgetDeviceMute(a, dev)
}

func (m *Mixer) confirmDeviceMute(a *actions, dev string, muted bool) bool {
	if _, failed := m.inputMuteFailures[dev]; !failed {
		return false
	}
	m.dropDeviceMuteFailure(a, dev)
	a.notice(slog.LevelInfo, "microphone mute confirmed", logattr.KeyDeviceName, dev, logattr.KeyMuted, muted)
	return true
}

func (m *Mixer) dropDeviceMuteFailure(a *actions, dev string) {
	if _, failed := m.inputMuteFailures[dev]; failed {
		delete(m.inputMuteFailures, dev)
		a.add(CancelDeviceMuteRetry{Device: dev})
	}
}

func (m *Mixer) forgetDeviceMute(a *actions, dev string) {
	delete(m.deviceMuteSent, dev)
	delete(m.deviceMutePending, dev)
	delete(m.deviceMuteFailed, dev)
	m.dropDeviceMuteFailure(a, dev)
}

// applyInputVolume leaves an unknown position alone (PRIO-04, INPUT-09, ADR 0038).
func (m *Mixer) applyInputVolume(a *actions, id, dev string) {
	if v, ok := m.positions[m.controlOf[id]]; ok {
		a.add(SetDeviceVolume{Device: dev, Volume: m.volume(id, v)})
	}
}

// answerDevice echoes input identities before guard defense resumes, without
// repeating releases emitted while choosing (INPUT-09, CTRL-06, ADR 0038).
func (m *Mixer) answerDevice(a *actions, d Device, from int) {
	if contains(m.deviceFor, d.Name) {
		a.add(KeepDevice{Device: d.Name, Generation: d.Generation})
		return
	}
	if !slices.ContainsFunc((*a)[from:], func(x Action) bool {
		r, ok := x.(ReleaseDevice)
		return ok && r.Device == d.Name
	}) {
		a.add(ReleaseDevice{Device: d.Name, Generation: d.Generation})
	}
}
