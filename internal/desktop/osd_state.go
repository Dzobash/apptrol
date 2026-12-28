package desktop

import (
	"errors"
	"slices"
	"time"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// osdState holds the on-screen display's rules (ADR 0052, simple version): what is
// shown, what is wanted, and the one command that brings the two together. It knows
// no bus, no clock and no log, so every race is an order of calls in a test.
//
//	reports, answers, signals ──► osdState ──► next: one command
//	                                  ▲           │
//	                                  └── start ◄─┘ right before it is sent
//
// There are four boxes, each with at most one notification on screen and at most one
// Notify without an answer (OSD-19, OSD-27).
//
// An id belongs to one notification for good, as the Desktop Notifications specification
// says; only a replacement keeps it (OSD-18, ADR 0052).
type osdState struct {
	connected bool              // the signals are subscribed to and the owner is known
	owner     string            // the service's unique name; "" = none
	screen    mixer.ScreenState // names are shown only on an unlocked one (OSD-17)
	off       bool              // `[osd] enabled = false` (OSD-05)
	quitting  bool

	boxes    [osdBoxes]osdBoxState
	lastCall callID

	// problems are the current problems of problemBox, the most important first.
	problems       []osdOccurrence
	lastOccurrence uint64

	noneTold bool        // `no notification daemon` is logged for this outage of the service
	records  []osdRecord // to log, at most maxRecords
	dropped  int         // records that did not fit
}

type osdBox int

const (
	feedbackBox osdBox = iota // all targets together
	audioBox                  // LED-12's warning
	ledBox                    // LED-13's warning
	problemBox                // the most important of osdState.problems (OSD-27)
	osdBoxes
)

// callID names one Notify; it is never used twice.
type callID uint64

// osdContent is what a box shows, or shall show.
type osdContent struct {
	event   OSDEvent
	text    string // safe to show and of bounded length
	percent int    // the `value` hint, for an OSDVolume
	target  string
	muted   bool // the text calls the microphone target muted (OSD-15)
	about   OSDAbout
	// occurrence is osdOccurrence.number, for problemBox only: the same text about a
	// newer occurrence is other content.
	occurrence uint64
}

// osdOccurrence is one time that a problem of problemBox came up. What happens to its
// notification counts for this one only, never for a later one with the same text.
type osdOccurrence struct {
	OSDProblem
	number uint64 // never used twice
	gone   bool   // closed by the user, or expired
}

type osdBoxState struct {
	// want is what is to be shown: for feedback the newest result that is not sent
	// yet, for a warning its text as long as it belongs on screen.
	want *osdContent
	open *osdOpen // the Notify without an answer

	// id is the box's last notification from the present service, also once it is closed:
	// a lock closes it in any case (OSD-17). 0 = none.
	id        uint32
	visible   bool       // id is on screen, as far as known
	shown     osdContent // what id showed last, until Apptrol closes it
	leave     bool       // id must be closed
	ownCloses int        // Apptrol's own closes of id on problemBox whose report has not arrived yet
	// wrong: it calls a live microphone muted, and open replaces it. If that fails, it
	// must be closed (OSD-15).
	wrong bool

	// strays are notifications of this box that can be on screen beside the one it knows:
	// the answer named another id than the one to replace, or it came after the service
	// had changed. They are closed at once.
	strays []uint32
	lost   *osdOpen // the last open Notify that was given up when the service changed

	// Only for the audio and the LED warning.
	due      bool // the problem lasts
	repeated bool // the one repeat of OSD-31 is used up

	// For all boxes but the feedback.
	retryAt time.Time // not before, after an error or the loss of the service (OSD-26)
}

// osdOpen is a Notify without an answer.
type osdOpen struct {
	call    callID
	to      string // the service it went to; "" = the well-known name
	content osdContent
	since   time.Time
	late    bool // logged as unanswered
	drop    bool // close it when the answer names it (OSD-15, OSD-17, OSD-25)

	// closed, only for the warnings and problemBox: what was reported closed meanwhile,
	// as the answer may name one of these ids (OSD-23).
	closed []osdClosedID
}

type osdClosedID struct {
	id     uint32
	reason closeReason
}

const (
	// maxClosedIDs bounds osdOpen.closed: a service can report closes of other programs'
	// notifications without end while it does not answer. The newest stay. If the user's
	// close is among the older ones, the warning counts as visible (OSD-23).
	maxClosedIDs = 64

	// osdWarningRetry is the wait after an error or the loss of the service (OSD-26).
	osdWarningRetry = 30 * time.Second
)

// osdCommand is one call to the service.
type osdCommand struct {
	box     osdBox
	owner   string // "" only for a Notify that may start the service
	close   bool   // CloseNotification of id; otherwise a Notify that replaces id
	id      uint32
	content osdContent
}

func osdWarning(box osdBox) osdContent {
	if box == audioBox {
		return osdContent{event: osdProblem, text: audioWarningText}
	}
	return osdContent{event: osdProblem, text: ledWarningText}
}

// next returns the one command that fits everything known now. It changes nothing, so
// asking again tells whether a command still fits.
func (s *osdState) next(now time.Time) (osdCommand, bool) {
	if !s.connected {
		return osdCommand{}, false
	}
	for i := range s.boxes {
		b := &s.boxes[i]
		cmd := osdCommand{box: osdBox(i), owner: s.owner, close: true}
		switch {
		case b.leave:
			cmd.id = b.id
		case len(b.strays) > 0:
			cmd.id = b.strays[0]
		case osdBox(i) == problemBox && s.problemOver(now):
			cmd.id = b.id
		default:
			continue
		}
		return cmd, true
	}
	for _, i := range []osdBox{audioBox, ledBox, problemBox, feedbackBox} {
		b := &s.boxes[i]
		if b.want == nil || b.open != nil || now.Before(b.retryAt) {
			continue
		}
		if i != feedbackBox && b.visible && b.shown == *b.want {
			// Any close was handled above. This non-feedback box already shows the
			// wanted content, so skip only a duplicate Notify and leave it visible.
			continue
		}
		cmd := osdCommand{box: i, owner: s.owner, content: *b.want}
		if b.visible {
			cmd.id = b.id
		}
		return cmd, true
	}
	return osdCommand{}, false
}

// start notes that cmd, which next has just returned, is being sent.
func (s *osdState) start(cmd osdCommand, now time.Time) callID {
	b := &s.boxes[cmd.box]
	if cmd.close {
		b.strays = slices.DeleteFunc(b.strays, func(id uint32) bool { return id == cmd.id })
		if cmd.id == b.id {
			b.gone()
			b.leave = false
			if cmd.box == problemBox {
				b.ownCloses++
			}
		}
		return 0
	}
	s.lastCall++
	b.open = &osdOpen{call: s.lastCall, to: cmd.owner, content: cmd.content, since: now}
	if cmd.box == feedbackBox {
		b.want = nil
	}
	return s.lastCall
}

// gone: Apptrol closes the notification that the box knows, or its service is gone.
func (b *osdBoxState) gone() {
	b.visible, b.shown, b.wrong = false, osdContent{}, false
}

// withdraw takes the box off the screen, also when its answer is still to come.
func (b *osdBoxState) withdraw() {
	b.want = nil
	b.leave = b.leave || b.visible
	if b.open != nil {
		b.open.drop = true
	}
}

// closeFeedback closes the last known feedback even if it seems gone; one close too many
// does no harm (OSD-17, OSD-28).
func (s *osdState) closeFeedback() {
	b := &s.boxes[feedbackBox]
	b.withdraw()
	b.leave = b.id != 0
}

// openBox returns the box that waits for the answer to call, or nil: its service is
// gone, and so is what it showed (OSD-18).
func (s *osdState) openBox(call callID) *osdBoxState {
	for i := range s.boxes {
		if b := &s.boxes[i]; b.open != nil && b.open.call == call {
			return b
		}
	}
	return nil
}

// expects reports whether an answer to call still matters.
func (s *osdState) expects(call callID) bool {
	return s.openBox(call) != nil ||
		slices.ContainsFunc(s.boxes[:], func(b osdBoxState) bool { return b.lost != nil && b.lost.call == call })
}

// answered takes in that the present service shows call's notification as id.
func (s *osdState) answered(call callID, id uint32, now time.Time) {
	b := s.openBox(call)
	if b == nil {
		s.answeredLost(call, id)
		return
	}
	if id == 0 { // names nothing that could be replaced or closed
		s.failed(call, errOSDNoID, now)
		return
	}
	open := b.open
	b.open = nil
	s.record(recordSent(open.content))
	// Not replaced, so it can still be on screen, also if it was reported closed: that can
	// have been about the content before the last replacement (OSD-17).
	if b.id != 0 && b.id != id {
		b.strays = append(b.strays, b.id)
		b.ownCloses = 0
	}
	if i := slices.IndexFunc(open.closed, func(c osdClosedID) bool { return c.id == id }); i >= 0 {
		s.record(recordClosed(id, open.closed[i].reason))
		b.gone()
		b.id, b.leave, b.ownCloses = 0, false, 0
		if !open.drop {
			s.dismissed(b, open.content, open.closed[i].reason)
		}
		return
	}
	// What must not stay is closed now, whatever was closed before: the service can have
	// taken Apptrol's close first and then have shown the id again (OSD-17). For the same
	// reason feedback counts as visible, although a close was reported meanwhile.
	b.id, b.visible, b.shown, b.leave, b.wrong = id, true, open.content, open.drop, false
}

// answeredLost takes in the present service's answer to a Notify that was given up. Its
// notification is closed: the box has started again (OSD-18).
func (s *osdState) answeredLost(call callID, id uint32) {
	for i := range s.boxes {
		if b := &s.boxes[i]; b.lost != nil && b.lost.call == call {
			b.lost = nil
			if id != 0 {
				b.strays = append(b.strays, id)
			}
		}
	}
}

// failed takes in an error answer to call, as one of osdError's: feedback is dropped, a
// warning waits (OSD-26). What was to be replaced is still on screen.
func (s *osdState) failed(call callID, err error, now time.Time) {
	b := s.openBox(call)
	if b == nil {
		s.answeredLost(call, 0) // it shows nothing
		return
	}
	open := b.open
	b.open = nil
	b.leave = b.leave || b.wrong
	if !open.drop && b != &s.boxes[feedbackBox] {
		b.retryAt = now.Add(osdWarningRetry)
	}
	switch {
	case !errors.Is(err, errOSDNoService) || s.owner != "":
		s.record(recordNotSent(open.content, err))
	case !s.noneTold:
		s.noneTold = true
		s.record(recordNoService(open.content))
	}
}

// closed takes in a NotificationClosed.
func (s *osdState) closed(from string, id uint32, reason closeReason) {
	if id == 0 || s.owner == "" || from != s.owner { // 0 is never an id
		return
	}
	for i := range s.boxes {
		b := &s.boxes[i]
		if b.id != id && !slices.Contains(b.strays, id) {
			continue
		}
		s.record(recordClosed(id, reason))
		if b.id != id {
			return // a stray is closed all the same
		}
		own := b == &s.boxes[problemBox] && reason == closedByCall && b.ownCloses > 0
		if own {
			b.ownCloses--
		}
		if b != &s.boxes[feedbackBox] {
			if b.visible && !b.leave && !own {
				s.dismissed(b, b.shown, reason)
			}
			b.leave = false
		}
		// Feedback that must be closed is closed all the same (OSD-17). What it showed is
		// kept: the report can be about older content, and a "muted" still there (OSD-15).
		b.visible = false
		return
	}
	for _, i := range []osdBox{audioBox, ledBox, problemBox} {
		if o := s.boxes[i].open; o != nil {
			if len(o.closed) == maxClosedIDs {
				o.closed = slices.Delete(o.closed, 0, 1)
			}
			o.closed = append(o.closed, osdClosedID{id, reason})
		}
	}
}

// dismissed: content was closed, by the user or because it expired. A warning stays away
// then (OSD-23, OSD-25), in problemBox only this occurrence of it.
func (s *osdState) dismissed(b *osdBoxState, content osdContent, reason closeReason) {
	if b == &s.boxes[problemBox] {
		for i := range s.problems {
			if s.problems[i].number == content.occurrence {
				s.problems[i].gone = true
			}
		}
		s.wantProblem()
		return
	}
	if b.want == nil {
		return
	}
	b.want = nil
	if b == &s.boxes[audioBox] {
		s.record(recordWarningClosed(reason))
	}
}

// connect starts on a new connection.
func (s *osdState) connect(owner string, now time.Time) {
	s.connected = true
	s.setOwner(owner, now)
}

// disconnect: a new bus can give the same names again, so nothing learned on the old one
// counts (OSD-18).
func (s *osdState) disconnect(now time.Time) {
	if !s.connected {
		return // nothing was sent, so no warning has to wait
	}
	s.connected = false
	s.owner = ""
	s.forget(now)
	for i := range s.boxes {
		s.boxes[i].lost = nil // its answer went with the connection
	}
	s.boxes[feedbackBox].want = nil // old news by the time there is a bus
}

// setOwner takes in who the service is now. The first one after none is the one that
// an open Notify has started; any other change ends what the former one had. A service
// that appears gets every wanted warning at once (OSD-26).
func (s *osdState) setOwner(owner string, now time.Time) {
	if owner == s.owner {
		return
	}
	if s.owner != "" {
		s.forget(now)
	}
	s.owner = owner
	if owner == "" {
		return
	}
	s.noneTold = false
	for i := range s.boxes {
		s.boxes[i].retryAt = time.Time{}
	}
}

// forget: the service is gone, and with it what it showed and will answer. The wanted
// warnings wait from now on.
func (s *osdState) forget(now time.Time) {
	for i := range s.boxes {
		b := &s.boxes[i]
		held := b.want != nil || b.open != nil || b.visible || now.Before(b.retryAt)
		if b.open != nil {
			b.lost = b.open
		}
		b.gone()
		b.id, b.leave, b.open, b.strays, b.ownCloses = 0, false, nil, nil, 0
		// A service that crashes on a warning and is started by it would go on without end.
		if held && osdBox(i) != feedbackBox {
			b.retryAt = now.Add(osdWarningRetry)
		}
	}
}

func (s *osdState) show(f OSDFeedback) {
	if !s.connected || s.off || s.quitting {
		return
	}
	c := &osdContent{event: f.Event, text: f.Generic, percent: f.Percent, target: f.Target, muted: f.Muted,
		about: f.About}
	if s.screen == mixer.ScreenUnlocked {
		c.text = f.Named
	}
	s.boxes[feedbackBox].want = c
}

// live: the microphone target is not muted. What calls it muted is closed; while a
// Notify is open, the answer tells what is on screen (OSD-15).
func (s *osdState) live(target string) {
	b := &s.boxes[feedbackBox]
	claims := func(c *osdContent) bool { return c != nil && c.muted && c.target == target }
	if claims(b.want) {
		b.want = nil
	}
	if claims(&b.shown) {
		b.wrong = b.open != nil
		b.leave = b.leave || b.open == nil
	}
	if b.open != nil && claims(&b.open.content) {
		b.open.drop = true
	}
}

// withdrawQueued drops feedback that was not sent yet. What a launcher did stays true.
func (s *osdState) withdrawQueued() {
	if b := &s.boxes[feedbackBox]; b.want != nil && b.want.event != OSDLauncher {
		b.want = nil
	}
}

// setScreen: every step into another state than unlocked closes the feedback, also
// from one such state to the next (OSD-17).
func (s *osdState) setScreen(screen mixer.ScreenState) {
	if screen != s.screen && screen != mixer.ScreenUnlocked {
		s.closeFeedback()
	}
	s.screen = screen
}

// setEnabled takes in a configuration. What still waits is from before it, and dropped
// also if the display stays on.
func (s *osdState) setEnabled(on bool) {
	s.off = !on
	s.boxes[feedbackBox].want = nil
}

// problem takes in that the audio or the LED warning's problem is due, or over.
func (s *osdState) problem(box osdBox, due bool) {
	b := &s.boxes[box]
	if due == b.due || due && s.quitting {
		return
	}
	b.withdraw() // also what an earlier problem left
	b.due, b.repeated, b.retryAt = due, false, time.Time{}
	if due {
		want := osdWarning(box)
		b.want = &want
	}
}

// micRejected: the LED warning was shown and is gone, so it comes once more (OSD-31).
func (s *osdState) micRejected() {
	if b := &s.boxes[ledBox]; b.due && b.want == nil && !b.repeated {
		want := osdWarning(ledBox)
		b.want, b.repeated = &want, true
	}
}

// setProblems takes in the current problems of problemBox. One that was there before is
// still the same occurrence; any other is a new one, also a rejected reload with the text
// of the last. No wait ends with it (OSD-26).
func (s *osdState) setProblems(current []OSDProblem) {
	if s.quitting {
		return
	}
	var problems []osdOccurrence
	for _, p := range current {
		i := slices.IndexFunc(s.problems, func(o osdOccurrence) bool { return o.OSDProblem == p })
		if i >= 0 {
			problems = append(problems, s.problems[i])
			continue
		}
		s.lastOccurrence++
		problems = append(problems, osdOccurrence{OSDProblem: p, number: s.lastOccurrence})
	}
	s.problems = problems
	s.wantProblem()
}

// wantProblem picks the most important occurrence that is not gone.
func (s *osdState) wantProblem() {
	b := &s.boxes[problemBox]
	b.want = nil
	for _, o := range s.problems {
		if !o.gone {
			b.want = &osdContent{event: osdProblem, text: o.Text, occurrence: o.number}
			return
		}
	}
}

// problemOver reports that what problemBox last showed must be closed: its text is no
// longer a current problem (and either nothing is wanted or the replacement waits after
// an error), or nothing is wanted while it is still visible. Checking b.shown rather than
// b.visible alone handles a late close report of older content after a replacement (OSD-27).
func (s *osdState) problemOver(now time.Time) bool {
	b := &s.boxes[problemBox]
	if b.shown.text == "" {
		return false
	}
	current := slices.ContainsFunc(s.problems, func(o osdOccurrence) bool { return o.Text == b.shown.text })
	return (b.want == nil && (b.visible || !current)) || (now.Before(b.retryAt) && !current)
}

// quit takes all four boxes off the screen (OSD-28).
func (s *osdState) quit() {
	s.setProblems(nil)
	s.quitting = true
	s.problem(audioBox, false)
	s.problem(ledBox, false)
	s.closeFeedback()
}

// quitWaits reports that an answer is still needed to close what must not stay. A call
// that was given up counts too, if the service that is there now can have got it. When it
// was a former one that got it, Quit takes its whole time.
func (s *osdState) quitWaits() bool {
	return slices.ContainsFunc(s.boxes[:], func(b osdBoxState) bool {
		return b.open != nil || b.lost != nil && (b.lost.to == "" || b.lost.to == s.owner)
	})
}

// noteLate logs each Notify that has had no answer for callTimeout, once. It stays open
// (OSD-19).
func (s *osdState) noteLate(now time.Time) {
	for i := range s.boxes {
		if o := s.boxes[i].open; o != nil && !o.late && !now.Before(o.since.Add(callTimeout)) {
			o.late = true
			s.record(recordNotSent(o.content, errOSDTimeout))
		}
	}
}

// retry returns when the next warning's wait ends; zero = none waits.
func (s *osdState) retry(now time.Time) (at time.Time) {
	for i := range s.boxes {
		b := &s.boxes[i]
		if b.want != nil && b.open == nil && now.Before(b.retryAt) && (at.IsZero() || b.retryAt.Before(at)) {
			at = b.retryAt
		}
	}
	return at
}

// record adds a record for the log. If the log hangs, the newest are only counted.
func (s *osdState) record(r osdRecord) {
	if len(s.records) == maxRecords {
		s.dropped++
		return
	}
	s.records = append(s.records, r)
}
