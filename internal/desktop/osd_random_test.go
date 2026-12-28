package desktop

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/godbus/dbus/v5"

	"github.com/Dzobash/apptrol/internal/mixer"
)

// osdWorld is a model of all that is around the display: the notification service, its
// user, another program and Apptrol's own service. One of them acts between any two
// steps of the session, also between its choice of a command and the call. The model
// waits until each act has arrived, so Apptrol can know all of it. It checks each call
// when it is sent, and the screen whenever everything is quiet (ADR 0052, rules 1 to 13).
//
// The service keeps to the Desktop Notifications specification: a new notification gets an id
// that was never used, and a replacement keeps its id. It takes calls out of order: a close
// can overtake a Notify, and what that replaces is then gone. Such a late replacement comes
// under its old id again, as KDE does it, or under a new one. Closes are reported at any later
// time, those of the user too: also after the answer to a replacement that shows the same id
// again. A call that starts a service can reach the second one instead of the first, and
// strangers answer Apptrol's calls.
//
// What the model does not check: the occurrence number of a shared-problem copy is read
// from the current problem state when the message is collected, not when Apptrol sent it
// (the number is not in the D-Bus message). The harness prevents a drift here: beforeCall
// gates every call and collect runs after each step, with no model action in between;
// checking without that gate would need tracking the occurrence at send time. And the
// final count check rejects more than one copy always, but skips the "none or one" check
// while any problem is unsure, so an unclear problem can hide a missing copy of a clear
// one.
type osdWorld struct {
	*osdHarness
	test *testing.T
	rnd  *rand.Rand

	// The notification service, and what is on screen.
	names       int
	lastID      uint32
	screen      map[uint32]*osdCopy
	lastProblem *osdCopy       // last problemBox copy whose answer arrived
	noopClose   map[uint32]int // Apptrol closes of already-gone ids, which emit no report
	requests    []*osdRequest  // not looked at yet
	held        []*osdRequest  // carried out, but not answered
	former      []osdFormer    // from a previous service, to send late answers or closes
	reports     []osdReport    // of closes, still to be sent
	notifies    int            // since settle began to count
	// The service went at goneAt, and these warnings were wanted then: due, or 0.
	goneAt time.Time
	gone   [osdBoxes]int

	// What belongs on screen.
	state             mixer.ScreenState
	off, quit         bool
	logHeld           chan struct{}
	due               [osdBoxes]int // counts the changes; odd = the problem lasts
	want              [osdBoxes]bool
	repeated          bool
	newest, newestMic string // the feedback accepted last; "" = none
	sure              bool   // nothing can have kept it off the screen
	muted             map[string]bool

	// The shared notification: its problems, the most important first.
	problems    [3]osdProblemFact
	occurrences int
	reloads     uint64
	waitsUntil  time.Time // no Notify of it before (OSD-26)
}

// osdProblemFact is one problem of the shared notification.
type osdProblemFact struct {
	now  int  // the present occurrence; 0 = there is no problem
	gone bool // it was closed, or expired
	// unsure: it was closed when Apptrol could not tell which text was on screen.
	unsure bool
}

// The places in osdWorld.problems, and in osdProblemTexts.
const (
	noConfigFact = iota
	missingFact
	rejectedFact
)

var osdProblemTexts = [3]string{noConfigText, missingText, rejectedText}

type osdCopy struct {
	box        osdBox // osdBoxes = another program's
	text, mic  string // mic: which one the text calls muted
	problem    int    // due when it was sent; the occurrence in the shared notification
	lost       bool   // Apptrol had given up its call: it must go
	hidden     bool   // the screen was locked, or changed so, since it was sent
	beside     bool   // its replacement came under another id: it must go
	staleClose bool   // a late closedByCall for its id arrived after it replaced an older copy
}

type osdFormer struct {
	from string
	msg  *dbus.Message
	id   uint32
}

type osdRequest struct {
	msg     *dbus.Message
	call    osdSeen
	copy    *osdCopy // nil for a close
	id      uint32   // once carried out
	gone    bool     // reported closed before the answer
	updated bool     // replaced what was on screen
	before  *osdCopy // what it replaced
}

type osdReport struct {
	id     uint32
	reason closeReason
	copy   *osdCopy
	own    bool // caused by Apptrol's own CloseNotification
}

func newOSDWorld(t *testing.T, seed uint64) *osdWorld {
	w := &osdWorld{osdHarness: newOSDHarness(t), test: t, rnd: rand.New(rand.NewPCG(seed, 1)), muted: map[string]bool{},
		state: mixer.ScreenUnknown}
	t.Cleanup(func() { w.holdLog(false) })
	w.reconnect()
	return w
}

func (w *osdWorld) reconnect() {
	if w.osdBus != nil {
		w.serviceGoes(true)
		w.disconnect()
	}
	w.names = 0 // a new bus gives the same names again
	owner := ""
	if w.rnd.IntN(4) > 0 {
		owner = w.name()
	}
	w.emptyScreen()
	w.requests, w.former, w.newest, w.newestMic = nil, nil, "", ""
	w.setGate(true)
	w.connect(w.test, owner)
	if owner != "" {
		w.gone = [osdBoxes]int{}
		w.waitsUntil = time.Time{}
	}
}

// serviceGoes notes which warnings have to wait now: when a service disappears, or when
// the session bus disconnects (OSD-26).
func (w *osdWorld) serviceGoes(busLost bool) {
	if w.owner == "" && !busLost {
		return
	}
	w.goneAt, w.gone = time.Now(), [osdBoxes]int{}
	for box, wanted := range w.want {
		if wanted {
			w.gone[box] = w.due[box]
		}
	}
	if w.wantedProblem() >= 0 && !w.unsure() {
		w.waitsUntil = time.Now().Add(osdWarningRetry)
	}
}

// wantedProblem is the most important problem that was not closed, or -1.
func (w *osdWorld) wantedProblem() int {
	return slices.IndexFunc(w.problems[:], func(p osdProblemFact) bool { return p.now != 0 && !p.gone })
}

// mayShow reports that occurrence can be the wanted one, with all that is not sure.
func (w *osdWorld) mayShow(occurrence int) bool {
	for _, p := range w.problems {
		if p.now != 0 && p.now == occurrence {
			return !p.gone || p.unsure
		}
		if p.now != 0 && !p.gone && !p.unsure {
			return false
		}
	}
	return false
}

func (w *osdWorld) unsure() bool {
	return slices.ContainsFunc(w.problems[:], func(p osdProblemFact) bool { return p.now != 0 && p.unsure })
}

// eachProblem calls do for the problem that n is about, if it still lasts.
func (w *osdWorld) eachProblem(n *osdCopy, do func(*osdProblemFact)) {
	for i := range w.problems {
		if p := &w.problems[i]; n != nil && n.box == problemBox && !n.lost && p.now != 0 && p.now == n.problem {
			do(p)
		}
	}
}

// problemCopies are the shared notification's copies on screen that Apptrol did not give up.
func (w *osdWorld) problemCopies() (copies []*osdCopy) {
	for _, n := range w.screen {
		if n.box == problemBox && !n.lost {
			copies = append(copies, n)
		}
	}
	return copies
}

// changeProblems lets a problem of the shared notification begin or end, or a reload be
// rejected or succeed, as the service reports it.
func (w *osdWorld) changeProblems() {
	begin := func(i int) {
		w.occurrences++
		w.problems[i] = osdProblemFact{now: w.occurrences}
	}
	switch p := &w.problems; w.rnd.IntN(6) {
	case 0:
		if p[noConfigFact].now == 0 {
			begin(noConfigFact)
			p[rejectedFact] = osdProblemFact{}
		}
	case 1, 2:
		if p[missingFact].now == 0 {
			begin(missingFact)
		} else {
			p[missingFact] = osdProblemFact{}
		}
	case 3, 4: // a rejected reload is new each time
		w.reloads++
		if p[noConfigFact].now != 0 {
			begin(noConfigFact)
		} else {
			begin(rejectedFact)
		}
	case 5: // a good reload
		p[noConfigFact], p[rejectedFact] = osdProblemFact{}, osdProblemFact{}
	}
	if w.quit {
		w.problems = [3]osdProblemFact{}
	}
	var current []OSDProblem
	for i, p := range w.problems {
		if p.now != 0 {
			c := OSDProblem{Text: osdProblemTexts[i]}
			if i != missingFact {
				c.Reload = w.reloads
			}
			current = append(current, c)
		}
	}
	if w.quit { // too late
		current = []OSDProblem{{Text: noConfigText}}
	}
	w.o.Problems(current)
}

func (w *osdWorld) name() string {
	w.names++
	return fmt.Sprintf(":1.%d", w.names)
}

func (w *osdWorld) emptyScreen() {
	w.screen, w.lastProblem, w.noopClose, w.held, w.reports, w.lastID =
		map[uint32]*osdCopy{}, nil, map[uint32]int{}, nil, nil, 0
	w.sure = false
}

func (w *osdWorld) unlocked() bool { return w.state == mixer.ScreenUnlocked }

// changeService: the notifications and ids go with the former one. What was sent while
// there was none goes to the new one, also when that is already the second.
func (w *osdWorld) changeService(owner string) {
	if w.owner != "" {
		for _, r := range w.held {
			w.former = append(w.former, osdFormer{from: w.owner, msg: r.msg, id: r.id})
		}
		if len(w.former) > 8 {
			w.former = w.former[len(w.former)-8:]
		}
		var lost [osdBoxes]bool
		w.requests = slices.DeleteFunc(w.requests, func(r *osdRequest) bool {
			if !r.call.Start || r.copy.lost || lost[r.copy.box] { // Apptrol remembers one per box
				return true
			}
			r.copy.lost, lost[r.copy.box] = true, true
			return false
		})
		w.emptyScreen()
		w.serviceGoes(false)
	}
	w.setOwner(owner)
	if owner != "" {
		w.gone = [osdBoxes]int{}
		w.waitsUntil = time.Time{}
	}
	synctest.Wait()
}

// step lets the session go on until its next call.
func (w *osdWorld) step() {
	w.gateMu.Lock()
	waiting := w.waiting
	w.waiting = false
	w.gateMu.Unlock()
	if waiting {
		w.resume <- struct{}{}
	}
}

// collect takes in what Apptrol has sent.
func (w *osdWorld) collect() {
	w.t.Helper()
	for _, msg := range w.received() {
		r := &osdRequest{msg: msg, call: readCall(w.t, msg)}
		w.check(r.call)
		if r.call.Close == 0 {
			w.notifies++
			box := boxOf(r.call.Summary)
			r.copy = &osdCopy{box: box, text: r.call.Summary, problem: w.due[box]}
			if box == problemBox {
				r.copy.problem = w.problems[slices.Index(osdProblemTexts[:], r.call.Summary)].now
			}
			if strings.HasSuffix(r.call.Summary, "muted") {
				r.copy.mic = w.newestMic
			}
		}
		w.requests = append(w.requests, r)
	}
}

func boxOf(summary string) osdBox {
	switch summary {
	case audioWarningText:
		return audioBox
	case ledWarningText:
		return ledBox
	case noConfigText, missingText, rejectedText:
		return problemBox
	}
	return feedbackBox
}

func isNamed(text string) bool {
	return strings.HasPrefix(text, "App") || strings.HasPrefix(text, "Mic")
}

func (w *osdWorld) check(c osdSeen) {
	w.t.Helper()
	fail := func(why string) { w.t.Helper(); w.t.Fatalf("%+v: %s", c, why) }
	if c.To != w.owner && (w.owner != "" || c.To != notificationsName) {
		fail("the service is " + w.owner + " (OSD-18)")
	}
	if n := w.screen[c.Close+c.Replaces]; n != nil && n.box == osdBoxes {
		fail("another program's notification (OSD-18)")
	}
	if c.Close != 0 {
		if n := w.screen[c.Close]; n != nil && !n.lost && n.box != feedbackBox && n.problem == w.due[n.box] && w.want[n.box] {
			fail("the warning belongs on screen (OSD-25)")
		}
		if i := w.wantedProblem(); i >= 0 && !w.unsure() {
			if n := w.screen[c.Close]; n != nil && n.problem == w.problems[i].now && !n.beside && !n.staleClose {
				w.eachProblem(n, func(*osdProblemFact) { fail("the problem belongs on screen (OSD-27)") })
			}
		}
		return
	}
	box := boxOf(c.Summary)
	for _, r := range slices.Concat(w.requests, w.held) {
		if r.copy != nil && r.copy.box == box && !r.copy.lost {
			fail("this box has an open Notify (OSD-19)")
		}
	}
	switch {
	case w.quit:
		fail("Quit was called (OSD-28)")
	case box == problemBox:
		w.checkProblem(c, fail)
	case box != feedbackBox:
		if !w.want[box] || c.Replaces != 0 {
			fail("no such problem, or it was closed (OSD-23, OSD-25, OSD-31)")
		}
		if c.Start && w.gone[box] == w.due[box] && time.Since(w.goneAt) < osdWarningRetry {
			fail("it starts the service that has just gone (OSD-26)")
		}
	case w.off:
		fail("feedback is off (OSD-05)")
	case isNamed(c.Summary) && !w.unlocked():
		fail("a name on a locked screen (OSD-17)")
	case c.Summary != w.newest:
		fail(fmt.Sprintf("the newest is %q (OSD-15, OSD-17, OSD-27)", w.newest))
	}
}

// checkProblem checks a Notify of the shared notification.
func (w *osdWorld) checkProblem(c osdSeen, fail func(string)) {
	w.t.Helper()
	if now := time.Now(); now.Before(w.waitsUntil) {
		fail(fmt.Sprintf("it has to wait %v more (OSD-26)", w.waitsUntil.Sub(now)))
	}
	p := w.problems[slices.Index(osdProblemTexts[:], c.Summary)]
	if p.now == 0 || !w.mayShow(p.now) {
		fail("this problem is over, was closed, or is not the most important (OSD-27)")
	}
	for id, n := range w.screen {
		leaving := slices.ContainsFunc(w.requests, func(r *osdRequest) bool { return r.call.Close == id })
		if n.box == problemBox && !n.lost && !n.staleClose && n.problem == p.now && !leaving && !w.unsure() {
			fail("it is on screen already (OSD-19)")
		}
	}
}

// carryOut lets the service take a request, and then answer it, keep the answer, or fail.
// Requests can be taken in any order: a close can overtake a Notify, and calls of
// different boxes can reorder.
func (w *osdWorld) carryOut(answer, fail bool) {
	if len(w.requests) == 0 {
		return
	}
	next := 0
	if w.rnd.IntN(2) == 0 {
		next = w.rnd.IntN(len(w.requests))
	}
	r := w.requests[next]
	w.requests = slices.Delete(w.requests, next, next+1)
	if r.copy == nil {
		if w.screen[r.call.Close] != nil {
			w.remove(r.call.Close, closedByCall, true)
		} else {
			w.noopClose[r.call.Close]++
		}
		return
	}
	if fail {
		if r.copy.text == w.newest && !r.copy.lost {
			w.sure = false
		}
		if r.copy.box == problemBox && !r.copy.lost {
			w.waitsUntil = time.Now().Add(osdWarningRetry)
		}
		if w.owner != "" && w.rnd.IntN(3) == 0 {
			w.reply(r.msg, uint32(0)) // invalid id counts as an error (OSD-18)
			synctest.Wait()
			return
		}
		name := []string{"org.example.Error", "org.freedesktop.DBus.Error.NoReply"}[w.rnd.IntN(2)]
		if w.owner == "" {
			name = noneErr
		}
		w.fail(r.msg, name)
		synctest.Wait()
		return
	}
	if w.owner == "" {
		w.changeService(w.name()) // the bus starts one
	}
	r.id = r.call.Replaces
	r.updated = r.id != 0 && w.screen[r.id] != nil && w.rnd.IntN(8) > 0 // else the old one stays beside it
	if !r.updated && (r.id == 0 || w.screen[r.id] != nil || w.rnd.IntN(2) == 0) {
		r.id = w.newID()
	}
	if old := w.screen[r.call.Replaces]; old != nil && r.id != r.call.Replaces {
		old.beside = true
	}
	if r.updated {
		r.before = w.screen[r.id]
	}
	w.screen[r.id] = r.copy
	w.held = append(w.held, r)
	if answer {
		w.answer(len(w.held) - 1)
	}
}

func (w *osdWorld) newID() uint32 {
	w.lastID++
	return w.lastID
}

func (w *osdWorld) answer(i int) {
	if i >= len(w.held) {
		return
	}
	r := w.held[i]
	w.held = slices.Delete(w.held, i, i+1)
	if r.copy.box == problemBox && !r.copy.lost {
		w.lastProblem = r.copy
	}
	w.reply(r.msg, r.id)
	synctest.Wait()
	if r.gone {
		w.closeKnown(r.copy)
	}
}

// report sends one of the reports that are late: the oldest one about the same id as i.
func (w *osdWorld) report(i int) {
	if i >= len(w.reports) {
		return
	}
	i = slices.IndexFunc(w.reports, func(n osdReport) bool { return n.id == w.reports[i].id })
	n := w.reports[i]
	w.reports = slices.Delete(w.reports, i, i+1)
	w.closed(w.owner, n.id, n.reason)
	synctest.Wait()
	if n.own {
		if cur := w.screen[n.id]; cur != nil && cur.box == problemBox {
			cur.staleClose = true
		}
		return
	}
	if n.reason == closedByCall && n.copy.box == problemBox && w.noopClose[n.id] > 0 {
		// An earlier CloseNotification of this id found nothing on screen and emitted no
		// report, so Apptrol takes this unasked closedByCall for that own close.
		w.noopClose[n.id]--
		if cur := w.screen[n.id]; cur != nil && cur.box == problemBox {
			cur.staleClose = true
		}
		w.eachProblem(n.copy, func(p *osdProblemFact) { p.unsure = true })
		return
	}
	unsure := func(p *osdProblemFact) { p.unsure = true }
	for _, r := range w.held {
		if r.copy == n.copy {
			if n.copy.box == problemBox && r.id == r.call.Replaces {
				w.eachProblem(n.copy, unsure)
				w.eachProblem(r.before, unsure)
				w.eachProblem(w.lastProblem, unsure)
				return
			}
			r.gone = true // Apptrol cannot tell before the answer
			return
		}
	}
	if n.copy.box == problemBox && (n.copy.beside || w.lastProblem != n.copy) {
		w.eachProblem(n.copy, unsure)
		w.eachProblem(w.lastProblem, unsure)
		return
	}
	w.closeKnown(n.copy)
}

// stranger answers any of Apptrol's calls, before the service does, or a former service
// sends a late answer or close.
func (w *osdWorld) stranger() {
	if len(w.former) > 0 && w.rnd.IntN(2) == 0 {
		f := w.former[w.rnd.IntN(len(w.former))]
		if f.from != w.owner {
			switch w.rnd.IntN(3) {
			case 0:
				w.replyFrom(f.from, f.msg, f.id)
			case 1:
				w.failFrom(f.from, f.msg, noneErr)
			case 2:
				w.closed(f.from, f.id, closedDismissed)
			}
			synctest.Wait()
			return
		}
	}
	calls := slices.Concat(w.requests, w.held)
	if len(calls) == 0 {
		return
	}
	msg := calls[w.rnd.IntN(len(calls))].msg
	if w.rnd.IntN(2) == 0 {
		w.replyFrom(stranger, msg, uint32(1+w.rnd.IntN(9)))
	} else {
		w.failFrom(stranger, msg, noneErr)
	}
	synctest.Wait()
}

// remove takes a notification off the screen. Apptrol hears of it later.
func (w *osdWorld) remove(id uint32, reason closeReason, own bool) {
	w.reports = append(w.reports, osdReport{id, reason, w.screen[id], own})
	delete(w.screen, id)
}

// closeKnown: Apptrol knows now that somebody else closed n.
func (w *osdWorld) closeKnown(n *osdCopy) {
	if n.lost {
		return
	}
	switch {
	case n.box == feedbackBox:
		w.sure = w.sure && n.text != w.newest
	case n.box == problemBox:
		w.eachProblem(n, func(p *osdProblemFact) { p.gone = true })
	case n.box < osdBoxes && n.problem == w.due[n.box]:
		w.want[n.box] = false
	}
}

func (w *osdWorld) show(f OSDFeedback) {
	if !w.off && !w.quit {
		w.newest, w.newestMic, w.sure = f.Generic, "", true
		if w.unlocked() {
			w.newest = f.Named
		}
		if f.Muted {
			w.newestMic = f.Target
		}
	}
	w.o.Show(f)
}

func (w *osdWorld) problem(box osdBox) {
	w.due[box]++
	w.want[box] = w.due[box]%2 == 1 && !w.quit
	if box == audioBox {
		w.o.AudioOutage(w.due[box]%2 == 1)
	} else {
		w.repeated = false
		w.o.LEDFault(w.due[box]%2 == 1)
	}
}

func (w *osdWorld) startQuit() {
	w.quit, w.newest, w.sure, w.want = true, "", false, [osdBoxes]bool{}
	w.problems = [3]osdProblemFact{}
}

// holdLog makes the log hang, or lets it go on.
func (w *osdWorld) holdLog(on bool) {
	if w.logHeld != nil {
		w.log.hold(nil)
		close(w.logHeld)
		w.logHeld = nil
	}
	if on {
		w.logHeld = make(chan struct{})
		w.log.hold(w.logHeld)
	}
}

func (w *osdWorld) setScreen(state mixer.ScreenState) {
	if state != w.state && state != mixer.ScreenUnlocked {
		w.newest, w.sure = "", false
		for _, n := range w.screen {
			n.hidden = n.hidden || n.box == feedbackBox
		}
		for _, r := range w.requests {
			if r.copy != nil {
				r.copy.hidden = r.copy.hidden || r.copy.box == feedbackBox
			}
		}
	}
	w.state = state
	w.o.SetScreen(state)
}

// act lets one thing happen.
func (w *osdWorld) act() {
	mic := []string{"MicA", "MicB", "MicC"}[w.rnd.IntN(3)]
	switch w.rnd.IntN(32) {
	case 0, 1, 2, 3, 4, 5:
		w.step()
	case 6, 7:
		w.carryOut(true, false)
	case 8:
		w.carryOut(false, false)
	case 9:
		w.carryOut(false, true)
	case 10, 11:
		if len(w.held) > 0 {
			w.answer(w.rnd.IntN(len(w.held)))
		}
	case 12: // the user, a timeout or another program closes something
		if ids := slices.Sorted(maps.Keys(w.screen)); len(ids) > 0 {
			reason := []closeReason{closedExpired, closedDismissed, closedByCall, closedUndefined}[w.rnd.IntN(4)]
			w.remove(ids[w.rnd.IntN(len(ids))], reason, false)
		}
	case 13: // another program shows something
		if w.owner != "" {
			w.screen[w.newID()] = &osdCopy{box: osdBoxes}
		}
	case 14, 15:
		w.show(appLevel(w.rnd.IntN(100)))
	case 16:
		w.muted[mic] = true
		w.show(OSDFeedback{Target: mic, Event: OSDMute, Named: mic + ": muted", Generic: "muted", Muted: true})
	case 17:
		w.muted[mic] = false
		if w.newestMic == mic {
			w.newest, w.newestMic, w.sure = "", "", false
		}
		w.o.WithdrawMute(mic)
	case 18:
		state := []mixer.ScreenState{mixer.ScreenUnlocked, mixer.ScreenUnlocked, mixer.ScreenLocked, mixer.ScreenInactive, mixer.ScreenUnknown}[w.rnd.IntN(5)]
		w.setScreen(state)
	case 19:
		w.off = w.rnd.IntN(3) == 0
		w.newest, w.newestMic, w.sure = "", "", false // a reload drops what waits
		w.o.SetEnabled(!w.off)
	case 20:
		w.problem([]osdBox{audioBox, ledBox}[w.rnd.IntN(2)])
	case 21:
		if w.due[ledBox]%2 == 1 && !w.want[ledBox] && !w.repeated && !w.quit {
			w.want[ledBox], w.repeated = true, true
		}
		w.o.MicOpenRejected()
	case 22, 23:
		w.holdLog(w.logHeld == nil)
	case 24: // nonsense from the service
		w.closed(w.owner, 0, closedDismissed)
		w.closed(w.owner, 1<<30, closedExpired)
	case 25:
		w.stranger()
	case 26:
		if len(w.reports) > 0 {
			w.report(w.rnd.IntN(len(w.reports)))
		}
	case 27: // the last outcome is not true any more
		w.newest, w.newestMic, w.sure = "", "", false
		w.o.WithdrawQueued()
	case 28, 29, 30:
		w.changeProblems()
	case 31:
		switch w.rnd.IntN(6) {
		case 0:
			w.reconnect()
		case 1:
			w.changeService(w.name())
		case 2:
			if w.owner != "" {
				w.changeService("")
			}
		default:
			time.Sleep(time.Duration(w.rnd.IntN(40)) * time.Second)
		}
	}
	w.collect()
}

// settle lets the service answer everything, and then compares the screen with what
// belongs there.
func (w *osdWorld) settle() {
	w.t.Helper()
	for quiet := 0; quiet < 3; quiet++ {
		w.notifies = 0
		for range 20 {
			w.step()
			w.collect()
			w.carryOut(true, false)
			w.answer(0)
			w.report(0)
			w.collect()
			if len(w.requests)+len(w.held)+len(w.reports) > 0 {
				quiet = 0
			}
		}
		if w.notifies > int(osdBoxes) {
			w.t.Fatalf("%d Notify calls although nothing happened (OSD-19)", w.notifies)
		}
		time.Sleep(osdWarningRetry)
		w.collect()
	}
	var count [osdBoxes + 1]int
	for id, n := range w.screen {
		count[n.box]++
		switch {
		case n.box == feedbackBox && isNamed(n.text) && !w.unlocked():
			w.t.Errorf("%d %q: a name on a locked screen (OSD-17)", id, n.text)
		case n.box < osdBoxes && w.quit:
			w.t.Errorf("%d %q: after Quit (OSD-28)", id, n.text)
		case n.lost:
			w.t.Errorf("%d %q: from a call that was given up (OSD-18)", id, n.text)
		case n.beside:
			w.t.Errorf("%d %q: stayed beside its replacement (OSD-17)", id, n.text)
		case n.hidden:
			w.t.Errorf("%d %q: from before a change of the screen (OSD-17)", id, n.text)
		case n.mic != "" && !w.muted[n.mic]:
			w.t.Errorf("%d %q: %s is live (OSD-15)", id, n.text, n.mic)
		case n.box == feedbackBox && w.sure && n.text != w.newest:
			w.t.Errorf("%d %q: the newest is %q (OSD-27)", id, n.text, w.newest)
		case (n.box == audioBox || n.box == ledBox) && n.problem != w.due[n.box]:
			w.t.Errorf("%d %q: from an earlier problem (OSD-25)", id, n.text)
		}
	}
	if count[feedbackBox] > 1 || w.sure && count[feedbackBox] == 0 {
		w.t.Errorf("%d feedback notifications, sure of %q: %v (OSD-27)", count[feedbackBox], w.newest, w.sure)
	}
	copies, wanted := w.problemCopies(), w.wantedProblem()
	if len(copies) > 1 || !w.unsure() && (len(copies) == 1) != (wanted >= 0) {
		w.t.Errorf("the shared notification is on screen %d times, problems: %+v (OSD-27)", len(copies), w.problems)
	}
	for _, n := range copies {
		if !w.mayShow(n.problem) {
			w.t.Errorf("%q does not belong on screen, problems: %+v (OSD-27)", n.text, w.problems)
		}
	}
	for _, box := range []osdBox{audioBox, ledBox} {
		if count[box] > 1 || (count[box] == 1) != w.want[box] {
			w.t.Errorf("warning %d is on screen %d times, wanted: %v (OSD-25, OSD-26, OSD-31)", box, count[box], w.want[box])
		}
	}
	if w.t.Failed() {
		w.t.FailNow()
	}
}

func playOSDWorld(t *testing.T, seed uint64) {
	synctest.Test(t, func(t *testing.T) {
		w := newOSDWorld(t, seed)
		quitAt := 0
		if w.rnd.IntN(3) == 0 {
			quitAt = 1 + w.rnd.IntN(200)
		}
		for i := range 240 {
			if i+1 == quitAt {
				w.startQuit()
				go w.o.Quit()
				w.collect()
			}
			w.act()
			if w.rnd.IntN(60) == 0 {
				w.settle()
			}
		}
		w.settle()
		if !w.quit { // what the user closed does not come back (OSD-23)
			w.changeService(w.name())
			w.settle()
		}
		w.act()
		w.setScreen(mixer.ScreenLocked) // every play ends with a check for names
		w.collect()
		w.settle()
	})
}

// TestOSD19_RandomPlays plays fixed random orders of events.
func TestOSD19_RandomPlays(t *testing.T) {
	plays := uint64(300)
	if testing.Short() {
		plays = 30
	}
	for seed := range plays {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			playOSDWorld(t, seed)
		})
	}
}

// TestOSD28_QuitAtAnyPoint: whatever has happened, a service that answers has nothing of
// Apptrol on screen after Quit, although the connection ends right after it, and the
// log hangs in some plays.
func TestOSD28_QuitAtAnyPoint(t *testing.T) {
	plays := uint64(300)
	if testing.Short() {
		plays = 30
	}
	for seed := range plays {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				w := newOSDWorld(t, seed)
				for range w.rnd.IntN(100) {
					w.act()
				}
				w.startQuit()
				quit := make(chan struct{})
				served := make(chan struct{})
				go func() { // the desktop
					defer close(served)
					time.Sleep(time.Duration(w.rnd.IntN(3)) * time.Millisecond) // Quit's closes can overtake
					for {
						w.collect()
						for len(w.requests)+len(w.held) > 0 {
							w.carryOut(true, false)
							w.answer(0)
							w.collect()
						}
						select {
						case <-quit:
							return
						case <-time.After(time.Millisecond):
						}
					}
				}()
				begin := time.Now()
				opened := make(chan struct{})
				go func() { // a call may be prepared right now; it goes on after Quit began
					time.Sleep(time.Millisecond)
					w.setGate(false)
					close(opened)
				}()
				w.o.Quit()
				// Nobody can tell whether a former service got a call that was given up,
				// and will never answer it.
				limit := 20 * time.Millisecond
				w.o.mu.Lock()
				if slices.ContainsFunc(w.o.state.boxes[:], func(b osdBoxState) bool { return b.lost != nil }) {
					limit = osdQuitWait
				}
				w.o.mu.Unlock()
				w.stop()
				_ = w.conn.Close()
				if took := time.Since(begin); took > limit {
					t.Errorf("Quit took %v", took)
				}
				close(quit)
				<-served
				<-opened
				w.collect() // written before the end
				for len(w.requests) > 0 {
					w.carryOut(false, false)
				}
				for id, n := range w.screen {
					if n.box < osdBoxes {
						t.Errorf("%d %q is still on screen", id, n.text)
					}
				}
			})
		})
	}
}

// FuzzOSD plays others: go test -fuzz FuzzOSD ./internal/desktop (QA-08).
func FuzzOSD(f *testing.F) {
	f.Add(uint64(1 << 40))
	f.Fuzz(playOSDWorld)
}
