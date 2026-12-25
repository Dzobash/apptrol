package mixer

import (
	"log/slog"

	"github.com/Dzobash/apptrol/internal/logattr"
)

type audioKnowledge uint8 // zero until the audio adapter sends an event

const (
	audioKnown audioKnowledge = iota + 1
	audioLost
)

type soloAppState string

const (
	soloPlaying    soloAppState = "playing"
	soloUnknown    soloAppState = "unknown"
	soloPaused     soloAppState = "paused"
	soloNotRunning soloAppState = "not_running"
)

type soloFeedback struct {
	blink         bool
	noticePending bool   // decided at the first known app state after the press or restore
	button        string // empty for a restored solo
}

// soloPlayback classifies the app from current observations. One source can
// show playback, but both must be known to tell that an app is silent
// (SOLO-08, ADR 0051). A player plays when its program's shared status says
// Playing: the names of one program are one player (MEDIA-09, ADR 0033, #278).
// That is the raw status, not ledPlaying, so the R delay does not affect S.
func (m *Mixer) soloPlayback(id string, streamsKnown, playersKnown bool) soloAppState {
	matched := false
	if streamsKnown {
		for _, s := range m.streams {
			if s.target == id {
				if !s.Corked {
					return soloPlaying
				}
				matched = true
			}
		}
	}
	if playersKnown {
		for _, p := range m.players {
			if p.target == id {
				if p.state.status == StatusPlaying {
					return soloPlaying
				}
				matched = true
			}
		}
	}
	switch {
	case !streamsKnown || !playersKnown:
		return soloUnknown
	case matched:
		return soloPaused
	default:
		return soloNotRunning
	}
}

func soloWait(c Control) waitKey { return waitKey{WaitSolo, c.String()} }

func (m *Mixer) endSoloFeedback() {
	if m.solo != 0 {
		m.endWait(soloWait(Control{Slider, m.solo}))
	}
	m.soloFeedback = soloFeedback{}
}

// updateSoloFeedback handles changes to playback and source knowledge, plus
// the initial observation for a press or a restored solo (SOLO-08, ADR 0051).
func (m *Mixer) updateSoloFeedback(a *actions) {
	if m.solo == 0 {
		return
	}
	c := Control{Slider, m.solo}
	state := m.soloPlayback(m.setup.Assignments[c], m.audioState == audioKnown, m.playersKnown)
	feedback := &m.soloFeedback
	wait := soloWait(c)
	if state == soloPlaying || state == soloUnknown {
		m.endWait(wait)
		if state == soloPlaying {
			feedback.noticePending = false
		}
		if feedback.blink {
			feedback.blink = false
			if state == soloPlaying {
				a.notice(slog.LevelDebug, "S steady: the soloed app plays", m.about(c)...)
			}
			m.syncLEDs(a, false)
		}
		return
	}
	if feedback.noticePending {
		feedback.noticePending = false
		attrs := m.about(c, logattr.KeySoloAppState, string(state))
		if feedback.button != "" {
			attrs = append(attrs, logattr.KeyButton, feedback.button)
		}
		if state == soloNotRunning {
			// A player still being retried by the desktop adapter can
			// appear later. This record describes what was reported.
			attrs = append(attrs, logattr.KeySoloPlayerEvidence, "no matching player reported")
		}
		a.notice(slog.LevelInfo, "solo on an app that is not playing; every other app is silent", attrs...)
	}
	if _, pending := m.waits[wait]; !pending && !feedback.blink {
		m.after(a, wait)
	}
}

// soloElapsed runs only for the current solo's pending sequence. Playback,
// unknown state and a new solo all invalidate the wait before it gets here;
// it checks again anyway, so a later event that forgets to end the wait
// cannot make S blink for an app that plays (SOLO-08, ADR 0051).
func (m *Mixer) soloElapsed(a *actions) {
	if m.solo == 0 {
		return
	}
	c := Control{Slider, m.solo}
	state := m.soloPlayback(m.setup.Assignments[c], m.audioState == audioKnown, m.playersKnown)
	if state != soloPaused && state != soloNotRunning {
		return
	}
	m.soloFeedback.blink = true
	a.notice(slog.LevelDebug, "S blinks: the soloed app has not played for 2 s",
		m.about(c, logattr.KeySoloAppState, string(state))...)
	m.syncLEDs(a, false)
}
