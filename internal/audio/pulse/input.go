package pulse

import (
	"errors"
	"fmt"
	"time"

	"github.com/Dzobash/apptrol/internal/logattr"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// sourceEvent holds new-device restores away from saved mutes and waits for
// ownership after identity changes, as outputs do (INPUT-09, ADR 0038).
// The caller holds wire; read is replaceable for deterministic tests (QA-11).
func (b *Backend) sourceEvent(k *conn, t *tracker, index uint32, removed bool, read func(uint32) (SourceInfo, bool, error)) ([]mixer.Event, error) {
	old, known := t.devices[index]
	if !removed {
		d, ok, err := read(index)
		if err != nil && !IsGone(err) {
			return nil, err
		}
		if err == nil && !ok {
			return nil, nil // monitors never become inputs (CFG-21, ADR 0026)
		}
		if err == nil {
			wasMuted := t.devMute[index]
			muteChanged := known && old.Name == d.Name && wasMuted != d.Muted
			b.mu.Lock()
			b.devChans[d.Name] = d.Channels
			g := b.devGuard[d.Name]
			if !known {
				g = newGuardNow()
				b.devGuard[d.Name] = g
			}
			same := known && old.Name == d.Name && old.Description == d.Description
			if !same {
				b.inputGeneration++
				d.Generation = b.inputGeneration
				if g != nil {
					g.generation, g.answered = d.Generation, false
				}
			} else {
				d.Generation = old.Generation
			}
			hold := false
			if g != nil {
				volume, muted := d.Volume, d.Muted
				g.read, g.readMuted = &volume, &muted
				hold = time.Now().Before(g.until) && (g.muted != nil || g.released || !g.answered)
				// A read after the window is outside and cancels old mute debt;
				// defense must not overwrite it before reporting it (INPUT-09,
				// MUTE-07, ADR 0038).
				if hold {
					g.owedMute = g.muted != nil && *g.muted != d.Muted
				} else if wasMuted != d.Muted {
					g.owedMute = false
				}
			}
			// Classify a held change before defense can record a new expected
			// echo. A restore leaves that expectation for the matching change
			// (INPUT-09, MUTE-07, ADR 0038).
			if hold && muteChanged {
				if w, ok := b.devMuteWant[d.Name]; ok && w.muted == d.Muted {
					delete(b.devMuteWant, d.Name)
					b.log.Debug("input mute echo ignored: matches Apptrol's write",
						logattr.KeyDeviceName, d.Name, logattr.KeyMuted, d.Muted)
				} else {
					b.log.Debug("input mute change not taken over: the new-input guard holds the mute",
						logattr.KeyDeviceName, d.Name, logattr.KeyMuted, d.Muted)
				}
			}
			b.mu.Unlock()
			t.devices[index], t.devMute[index] = d.Device, d.Muted
			var unconfirmed error
			if same {
				if err := b.defendDevice(k, d); err != nil {
					// A refused mute restore may leave the microphone live:
					// report it as KeepDevice's failure is, so M stays lit
					// and the mixer retries. A volume refusal beside it is
					// logged, not returned, so the mute's report is not lost
					// with the session. A broken connection still ends the
					// session (INPUT-03, INPUT-09, ADR 0049).
					// A refused volume restore whose mute was accepted, or
					// left to the mixer's backoff after a refusal, is
					// logged too: ending the session would make the
					// reconnect send that mute before the backoff
					// (INPUT-03, ADR 0049).
					// A restore lost with the connection ends the session; a
					// mute restore it left unconfirmed is reported first,
					// waiting for the reconnect, so M stays lit and the final
					// mute covers the input (LED-04, SVC-07, SVC-04, ADR 0049).
					var restore muteRestoreError
					var volumeOnly VolumeRestoreError
					var lost guardLost
					switch {
					case errors.As(err, &lost):
						if !lost.mute {
							return nil, err
						}
						return []mixer.Event{mixer.DeviceMuteUnconfirmed{Device: d.Name, Err: err, AwaitAudio: true}}, err
					case errors.As(err, &restore) && isServerError(restore.err) &&
						(restore.volume == nil || isServerError(restore.volume)):
						unconfirmed = restore.err
						if restore.volume != nil {
							b.logVolumeRefused(d.Name, restore.volume)
						}
					case errors.As(err, &volumeOnly) && isServerError(volumeOnly.Err):
						b.logVolumeRefused(d.Name, volumeOnly.Err)
					default:
						return nil, err
					}
				}
			}
			var evs []mixer.Event
			if muteChanged && !hold && b.outsideDeviceMute(d.Name, d.Muted) {
				evs = append(evs, mixer.DeviceMuteChanged{Name: d.Name, Muted: d.Muted})
			}
			if unconfirmed != nil {
				evs = append(evs, mixer.DeviceMuteUnconfirmed{Device: d.Name, Err: unconfirmed})
			}
			if !same {
				evs = append(evs, mixer.DeviceAdded{Device: d.Device})
			}
			return evs, nil
		}
	}
	if !known {
		return nil, nil
	}
	delete(t.devices, index)
	delete(t.devMute, index)
	b.mu.Lock()
	delete(b.devChans, old.Name)
	delete(b.devGuard, old.Name)
	delete(b.devMuteWant, old.Name)
	b.mu.Unlock()
	return []mixer.Event{mixer.DeviceRemoved{Name: old.Name}}, nil
}

// keepDevice answers only the newest identity, then settles its held restore
// even when the guard's window ended while waiting (INPUT-09, ADR 0038).
func (b *Backend) keepDevice(name string, generation uint64) error {
	b.mu.Lock()
	g := b.devGuard[name]
	if g == nil {
		b.mu.Unlock()
		return nil
	}
	if g.generation != generation {
		current := g.generation
		b.mu.Unlock()
		b.logInputAnswer("KeepDevice", name, generation, current)
		return nil
	}
	g.answered = true
	d := SourceInfo{Device: mixer.Device{Name: name}, Channels: b.devChans[name]}
	if g.read != nil {
		d.Volume = *g.read
	}
	if g.readMuted != nil {
		d.Muted = *g.readMuted
	}
	k := b.cur
	// Without a connection a due mute restore cannot be sent. It reads as
	// ErrNotConnected, so the service keeps M lit until the reconnect
	// snapshot and the final mute covers the input; nothing due keeps M as
	// it is (LED-04, SVC-07, SVC-04, ADR 0049).
	if k == nil || k.resyncPending.Load() {
		_, muted, _ := g.due(d.Volume, d.Muted)
		b.mu.Unlock()
		if muted != nil {
			return fmt.Errorf("%w: the input's mute waits for the reconnect", ErrNotConnected)
		}
		return nil
	}
	b.mu.Unlock()
	started := b.nowTime()
	return b.onApplyErr(k, b.defendDevice(k, d), started)
}

// logVolumeRefused logs a guard volume restore the server refused, which
// keeps the session (INPUT-03, ADR 0049).
func (b *Backend) logVolumeRefused(name string, err error) {
	b.log.Warn("audio server refused to restore the volume of a new input",
		logattr.KeyDeviceName, name, logattr.Error(logattr.ErrAudioApply, err))
}

// logInputAnswer makes stale input decisions visible (INPUT-09, ADR 0038).
func (b *Backend) logInputAnswer(action, name string, answer, current uint64) {
	b.log.Debug("input ownership answer ignored; a newer identity was reported",
		logattr.KeyDeviceName, name, logattr.KeyAction, action,
		logattr.KeyOwnerAnswerGeneration, answer, logattr.KeyOwnerGeneration, current)
}

// setSourceMute attributes both mixer and guard writes to Apptrol. The
// caller holds wire, so an accepted write supersedes an earlier read and
// settles its pending correction before the next notification (INPUT-09,
// MUTE-07, ADR 0038).
func (b *Backend) setSourceMute(k *conn, name string, muted bool) error {
	write := k.setSourceMute
	if b.sourceMuteWrite != nil {
		write = b.sourceMuteWrite
	}
	if err := write(name, muted); err != nil {
		// A refused write has no echo, and an earlier accepted write's echo
		// is still due. Its notification waits for wire, so recording only
		// after success misses nothing (MUTE-07, ADR 0049).
		// A server's refusal, of the mixer's write or the guard's, is
		// retried on the mixer's backoff: the guard must not send it again
		// before (INPUT-03, INPUT-09, ADR 0049).
		if isServerError(err) && !IsGone(err) {
			b.mu.Lock()
			if g := b.devGuard[name]; g != nil {
				g.muteRefused = true
			}
			b.mu.Unlock()
		}
		return err
	}
	b.mu.Lock()
	if b.devMuteWant != nil {
		b.devMuteWant[name] = muteWant{muted: muted, until: time.Now().Add(ownMute)}
	}
	if g := b.devGuard[name]; g != nil {
		// An accepted write, such as the mixer's retry, lets the guard defend
		// the mute again (INPUT-03, INPUT-09, ADR 0049).
		g.readMuted, g.owedMute, g.muteRefused = &muted, false, false
	}
	b.mu.Unlock()
	return nil
}
