package mixer

import (
	"math"
	"slices"
	"time"
)

// FeedbackKind is the kind of an outcome for the on-screen display (OSD-11, OSD-12).
type FeedbackKind uint8

const (
	// FeedbackVolume is a level that a slider or knob set: Percent.
	FeedbackVolume FeedbackKind = iota + 1
	// FeedbackMute is the resulting mute of a target after M or a mute made
	// outside Apptrol (MUTE-07): Muted and Confirmed. A target that solo keeps
	// silent is muted, whatever M says.
	FeedbackMute
	// FeedbackHeld is the same for a microphone after a held button was pressed
	// or released (INPUT-07, INPUT-08).
	FeedbackHeld
	// FeedbackTalkOver is talk-over after its button was pressed or released: On.
	FeedbackTalkOver
	// FeedbackSolo is solo: On, or off.
	FeedbackSolo
	// FeedbackPlayer is what a player reports after Apptrol asked it to play or
	// pause: On while it plays.
	FeedbackPlayer
	// FeedbackCommand is a Stop, Next or Previous sent to a player: Command. Such
	// a command may change nothing that a player reports (OSD-12).
	FeedbackCommand
	// FeedbackLauncherBlocked is a launcher press that the screen's state does not
	// allow (LAUNCH-13, LAUNCH-14).
	FeedbackLauncherBlocked
	// FeedbackMediaBlocked is the same for a media button (MEDIA-11).
	FeedbackMediaBlocked
)

// Feedback is an outcome for the on-screen display (OSD-11, ADR 0052). The mixer
// returns it after the actions that it depends on, because the service knows only
// then whether the audio server or the player took them.
type Feedback struct {
	Kind   FeedbackKind
	Button string // the button that caused it, or ""

	// The control and what is on it, as in the log (LOG-14). A control without an
	// assignment has no target, and a player on no control has none of these. Name is
	// the configured name, never a player's own.
	Layout, Control, TargetID, Name, Type string

	Percent int
	Muted   bool
	// Confirmed says that Muted may be shown as a fact: the target is there, and no
	// mute of it failed. It is never set for a microphone: that needs the confirmation
	// of ADR 0051 section 3.1, which comes in a later version (OSD-15).
	Confirmed bool
	On        bool
	Command   string
}

// MicrophoneLive says that a read shows the microphone of target ID live, so that
// nothing on screen keeps calling it muted (OSD-15).
type MicrophoneLive struct{ TargetID string }

func (Feedback) isAction()       {}
func (MicrophoneLive) isAction() {}

// told is the outcome that Handle returned last. The display keeps at most one outcome
// that it has not sent yet, so this is the only one that can become untrue there
// (OSD-12, ADR 0052).
type told struct {
	Feedback
	player  *playerState // of FeedbackPlayer
	device  string       // that took a FeedbackVolume, "" for an app
	program string       // that a FeedbackCommand was sent to: its hold key
	session int          // the audio connection period a FeedbackVolume was told in
	refused bool         // an action that it is about was not taken
}

// Outcome is the feedback that Handle returned last, as it is now. The service asks for
// it when the actions before it are carried out. ok is false when it is not true, or no
// longer.
func (m *Mixer) Outcome() (f Feedback, ok bool) {
	if m.told == nil {
		return Feedback{}, false
	}
	return m.told.Feedback, true
}

// OutcomeOver reports whether the last event ended the outcome that was told before it:
// a message about it that is not sent yet would be untrue. The service asks before it
// carries out the actions, because those can take time.
func (m *Mixer) OutcomeOver() bool { return m.toldOver }

// About is what is known about the control of button b, for a record about it (LOG-14).
func (m *Mixer) About(b LED) Feedback { return m.feedback(0, controlOfButton(b), b.String()) }

// tell returns f as the outcome of this event, in place of an earlier one.
func (m *Mixer) tell(a *actions, f Feedback) {
	*a = slices.DeleteFunc(*a, func(x Action) bool { _, is := x.(Feedback); return is })
	m.told = &told{Feedback: f, device: m.deviceFor[f.TargetID] + m.outputFor[f.TargetID],
		session: m.audioSession}
	a.add(f)
}

// recheck ends what is no longer true: last, told before this event, and what this event
// told. A mute that is asked for but not settled any more stays, as "muting…".
func (m *Mixer) recheck(last *told) {
	m.toldOver = last != nil && (m.told == nil || !m.holds(last)) // nil: a reload
	if m.told == nil || m.holds(m.told) {
		return
	}
	if t := m.told; t.Confirmed {
		t.Confirmed = false
		if m.holds(t) {
			return
		}
	}
	m.told = nil
}

// contradictMute marks a waiting mute outcome for id as disproved by a read of
// muted, so the service withdraws it before any corrective audio write runs
// (OSD-12). An unconfirmed mute ("muting…") is not disproved by a live read:
// it never claimed that the target was muted.
func (m *Mixer) contradictMute(id string, muted bool) {
	t := m.told
	if t == nil || t.TargetID != id {
		return
	}
	if (t.Kind == FeedbackMute || t.Kind == FeedbackHeld) && t.Muted != muted && (!t.Muted || t.Confirmed) {
		t.refused = true
	}
}

// invalidatePendingMute marks a waiting settled mute outcome for id as
// unconfirmed whenever a new mute write is queued for that target, so the
// service withdraws it before Audio.Apply runs (OSD-12).
func (m *Mixer) invalidatePendingMute(id string) {
	t := m.told
	if t == nil || t.TargetID != id {
		return
	}
	if (t.Kind == FeedbackMute || t.Kind == FeedbackHeld) && (!t.Muted || t.Confirmed) {
		t.refused = true
	}
}

// invalidatePendingDeviceMute is invalidatePendingMute for a device target of
// the given kind (Input or Output), so a microphone and an output that share
// a device name never invalidate each other's outcomes (OSD-12).
func (m *Mixer) invalidatePendingDeviceMute(kind TargetKind, dev string) {
	t := m.told
	if t == nil || t.device != dev || m.setup.Targets[t.TargetID].Kind != kind {
		return
	}
	if (t.Kind == FeedbackMute || t.Kind == FeedbackHeld) && (!t.Muted || t.Confirmed) {
		t.refused = true
	}
}

// invalidatePendingVolume marks a waiting volume outcome for id as unconfirmed
// whenever a new stream volume write is queued for that target, so the service
// withdraws it before Audio.Apply runs (OSD-12).
func (m *Mixer) invalidatePendingVolume(id string) {
	if t := m.told; t != nil && t.Kind == FeedbackVolume && t.TargetID == id {
		t.refused = true
	}
}

// holds reports whether t is still true. A command and a blocked press are over when they
// are told, so nothing later makes them untrue.
func (m *Mixer) holds(t *told) bool {
	if t.refused {
		return false
	}
	id := t.TargetID
	switch t.Kind {
	case FeedbackVolume:
		// A volume told in another connection period of the audio server is
		// no longer true: the devices keep their own volumes across a loss
		// and a reconnect, which nobody reported in between (OSD-12,
		// OSD-13, ADR 0038).
		if t.session != m.audioSession ||
			t.device != m.deviceFor[id]+m.outputFor[id] || t.Percent != percent(m.appliedVolume(id, m.positions[m.controlOf[id]])) {
			return false
		}
		for _, s := range m.streams { // also a change made outside Apptrol (PRIO-02)
			if s.target == id && s.levelKnown && percent(s.level) != t.Percent {
				return false
			}
		}
	case FeedbackMute, FeedbackHeld:
		if t.device != m.deviceFor[id]+m.outputFor[id] {
			return false
		}
		return m.effectiveMute(id) == t.Muted && (t.Muted && !t.Confirmed || m.muteSettled(id))
	case FeedbackTalkOver:
		return m.talkingOver() == t.On
	case FeedbackSolo:
		return t.On && m.solo == m.controlOf[id].Column || !t.On && m.solo == 0
	case FeedbackPlayer:
		for _, p := range m.players {
			if p.state == t.player {
				return t.On && p.state.status == StatusPlaying || !t.On && p.state.status == StatusPaused
			}
		}
		return false
	}
	return true
}

func percent(volume float64) int { return int(math.Round(volume * 100)) }

// feedback starts the feedback about control c.
func (m *Mixer) feedback(kind FeedbackKind, c Control, button string) Feedback {
	f := Feedback{Kind: kind, Button: button}
	if !c.Valid() {
		return f
	}
	f.Layout, f.Control = m.layoutName(), c.String()
	if id, ok := m.setup.Assignments[c]; ok {
		t := m.setup.Targets[id]
		f.TargetID, f.Name, f.Type = id, t.Name, t.Kind.String()
	}
	return f
}

// muteFeedback reports the resulting mute of the target on c (OSD-12). A target that
// is not there, or whose last mute failed, is not known to be muted, and never
// reported as live or unmuted:
//
//	app without a stream   M pressed ── "muting…"   M again ── nothing
func (m *Mixer) muteFeedback(a *actions, kind FeedbackKind, c Control, button string) {
	id, ok := m.setup.Assignments[c]
	if !ok {
		return
	}
	f := m.feedback(kind, c, button)
	f.Muted = m.effectiveMute(id)
	settled := m.muteSettled(id)
	if !f.Muted && !settled {
		return
	}
	f.Confirmed = settled && m.setup.Targets[id].Kind != Input
	m.tell(a, f)
}

// muteSettled reports whether target id is on the audio server and has the mute that
// was last sent or read, as far as anything told the mixer.
func (m *Mixer) muteSettled(id string) bool {
	if m.audioState != audioKnown {
		return false
	}
	switch m.setup.Targets[id].Kind {
	case App:
		playing := false
		for _, s := range m.streams {
			if s.target != id || s.gone {
				continue
			}
			if !s.muteKnown || s.muteFailed {
				return false
			}
			playing = true
		}
		return playing
	case Input:
		dev, ok := m.deviceFor[id]
		_, failed := m.inputMuteFailures[dev]
		// A new opening supersedes the earlier refusal. The service reports
		// its own failure before showing feedback (OSD-12, ADR 0049).
		_, pending := m.deviceMutePending[dev]
		return ok && (!failed || pending) && !m.deviceMuteFailed[dev]
	case Output:
		dev, ok := m.outputFor[id]
		return ok && !m.outputMuteFailed[dev]
	}
	return false
}

// actionFailed remembers what was not carried out, for the screen only: the mixer keeps
// what it sent, so it repeats no write because of it. A failed mute counts until the next
// write or read of it.
func (m *Mixer) actionFailed(e ActionFailed) {
	// A microphone and an output may share one name: only a failure of the
	// same kind of target refuses a told level (OSD-12).
	volume := func(kind TargetKind, id, dev string) {
		if t := m.told; t != nil && t.Kind == FeedbackVolume && m.setup.Targets[t.TargetID].Kind == kind &&
			t.device == dev && (dev != "" || t.TargetID == id) {
			t.refused = true
		}
	}
	switch act := e.Action.(type) {
	case SetStreamMute:
		if s := m.streams[act.StreamID]; s != nil && s.muteKnown && s.muteSent == act.Muted {
			s.gone, s.muteFailed = e.Gone, !e.Gone
		}
	case SetDeviceMute:
		if sent, ok := m.deviceMuteSent[act.Device]; ok && sent == act.Muted {
			m.deviceMuteFailed[act.Device] = true
		}
	case SetOutputMute:
		if sent, ok := m.outputMuteSent[act.Device]; ok && sent == act.Muted {
			m.outputMuteFailed[act.Device] = true
		}
	case SetStreamVolume:
		if s := m.streams[act.StreamID]; s != nil && !e.Gone { // a stream that ended needs no level
			volume(App, s.target, "")
		}
	case SetDeviceVolume:
		volume(Input, "", act.Device)
	case SetOutputVolume:
		volume(Output, "", act.Device)
	case PlayerCommand:
		switch act.Command {
		case CommandPlay, CommandPause:
			// No answer will come, so the wait for it ends (OSD-12). The
			// outcome of a Play or a Pause is never told before its answer,
			// so nothing on the screen changes because of this failure.
			if p := m.players[act.BusName]; p != nil {
				clearAsked(p.state)
				m.endWait(waitKey{WaitAnswer, holdKeyOf(p)})
			}
		default:
			// A Stop, Next or Previous that was not sent refuses only the
			// outcome of that same command to that same program (OSD-12):
			// another command's outcome, or another program's, keeps its
			// place.
			key := act.Connection
			if key == "" {
				key = act.BusName
			}
			if t := m.told; t != nil && t.Kind == FeedbackCommand && t.Command == act.Command && t.program == key {
				t.refused = true
			}
		}
	}
}

// heldFeedback reports what pressing or releasing the held button b did (OSD-12).
func (m *Mixer) heldFeedback(a *actions, b LED) {
	c := Control{Slider, b.Column}
	switch m.mode(b) {
	case ModeHoldToTalk, ModeCough:
		m.muteFeedback(a, FeedbackHeld, c, b.String())
	case ModeTalkOver:
		f := m.feedback(FeedbackTalkOver, c, b.String())
		f.On = m.talkingOver()
		m.tell(a, f)
	}
}

func clearAsked(st *playerState) {
	st.asked = nil
	st.askedFrom, st.askedUntil = time.Time{}, time.Time{}
}

// askPlayer remembers that Apptrol asked a player to play or pause, so that the player's
// own report is what the screen shows (OSD-11, OSD-12). c is the control of its target, if
// it has one. A newer question replaces an older one and its wait, and the timer of a wait
// that is over changes nothing (ADR 0051).
func (m *Mixer) askPlayer(a *actions, p *playerInfo, c Control, button string) {
	f := m.feedback(FeedbackPlayer, c, button)
	p.state.asked = &f
	p.state.askedFrom, p.state.askedUntil = time.Time{}, time.Time{}
	m.after(a, waitKey{WaitAnswer, holdKeyOf(p)})
}

// PlayerCommandWindow arms the timestamped answer window of the pending wait
// started by cmd's Play or Pause: sentAt is the timestamp (carrying Go's
// monotonic clock reading) recorded when the D-Bus send call returned, and
// deadline is the exclusive cutoff (OSD-12, #396). A report whose ReceivedAt
// falls in [sentAt, deadline) answers regardless of event delivery order; an
// untimestamped report, a report received before sentAt (including during the
// send call), or a report received at or after deadline never answers. A zero
// sentAt, zero deadline, or non-positive window leaves the wait untimestamped.
func (m *Mixer) PlayerCommandWindow(cmd PlayerCommand, sentAt, deadline time.Time) {
	if cmd.Command != CommandPlay && cmd.Command != CommandPause {
		return
	}
	if sentAt.IsZero() || deadline.IsZero() || !deadline.After(sentAt) {
		return
	}
	if p := m.players[cmd.BusName]; p != nil && p.state.asked != nil {
		p.state.askedFrom, p.state.askedUntil = sentAt, deadline
	}
}

// canAnswer reports whether e is eligible to answer st's pending Play or Pause
// wait. With a timestamped window (PlayerCommandWindow), only a report with a
// non-zero ReceivedAt in [askedFrom, askedUntil) answers; without one (e.g. a
// Desktop that only implements Apply or a mixer-only unit test), any status
// report before Elapsed answers (OSD-12, #396).
func (m *Mixer) canAnswer(st *playerState, e PlayerStatusChanged) bool {
	if !st.askedFrom.IsZero() {
		return !e.ReceivedAt.IsZero() &&
			!e.ReceivedAt.Before(st.askedFrom) && e.ReceivedAt.Before(st.askedUntil)
	}
	return true
}

// answerElapsed ends an untimestamped wait for the program with key. A
// timestamped window does not end here: its own deadline rejects late reports
// even before Elapsed arrives, and timely reports delayed behind unrelated
// discovery still answer after Elapsed (OSD-12, #396).
func (m *Mixer) answerElapsed(key string) {
	for _, p := range m.players {
		if holdKeyOf(p) != key {
			continue
		}
		if !p.state.askedFrom.IsZero() {
			continue
		}
		clearAsked(p.state)
	}
}

// forgetAnswers ends every wait for an answer: after a reload, the control that asked
// may have another target (CFG-06).
func (m *Mixer) forgetAnswers() {
	for _, p := range m.players {
		clearAsked(p.state)
	}
}

// playerAnswered shows the first report of playing or paused after the question, whichever
// of the two it is, and ends the wait. It is what the player really does, also when
// something else than Apptrol's command caused it (OSD-12, ADR 0052).
func (m *Mixer) playerAnswered(a *actions, st *playerState) {
	if st.asked == nil || st.status != StatusPlaying && st.status != StatusPaused {
		return
	}
	f := *st.asked
	clearAsked(st)
	f.On = st.status == StatusPlaying
	m.tell(a, f)
	m.told.player = st
}
