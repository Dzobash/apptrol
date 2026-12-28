package leds

import "time"

const step = 100 * time.Millisecond

// Start at one tick and cap retries at 3.2 s to give the event loop time to
// work during a long write outage while still probing for recovery (SVC-05,
// ADR 0051).
const maxRetryDelay = 32 * step

// Driver draws patterns and one short answer. The service event loop owns
// the driver and its wake-ups (LED-10, ADR 0051, ADR 0015).
type Driver[LED comparable] struct {
	send     func(LED, bool) error
	patterns map[LED]Pattern
	order    []LED
	sent     map[LED]bool

	gridStart  time.Time // origin of the shared grid, including between wake-ups
	wake       *time.Timer
	answer     shortAnswer[LED]
	retryAt    time.Time
	retryDelay time.Duration
}

type shortAnswer[LED comparable] struct {
	led   LED
	shape Answer
	start time.Time // the instant of this answer's first tick
}

// Frame says what became of one Draw. The zero value is a draw that wrote nothing
// because the driver waits for its next retry: it says nothing about the controller.
type Frame struct {
	Complete bool  // every LED is as it should be: nothing failed and nothing is left
	Err      error // the write that ended the frame early
}

// NewDriver uses send to write each changed LED.
func NewDriver[LED comparable](send func(LED, bool) error) *Driver[LED] {
	return &Driver[LED]{send: send, patterns: make(map[LED]Pattern), sent: make(map[LED]bool)}
}

// Set updates the underlying pattern, even while an answer covers it.
func (d *Driver[LED]) Set(led LED, p Pattern) {
	if _, known := d.patterns[led]; !known {
		d.order = append(d.order, led)
	}
	d.patterns[led] = p
}

// StartAnswer replaces any running answer and starts the new shape at tick zero.
func (d *Driver[LED]) StartAnswer(led LED, shape Answer) {
	if _, known := d.patterns[led]; !known {
		d.Set(led, Off)
	}
	d.answer = shortAnswer[LED]{led: led, shape: shape, start: time.Now()}
}

// EndAnswer ends the current answer, if any.
func (d *Driver[LED]) EndAnswer() {
	d.answer = shortAnswer[LED]{}
}

// EndAnswerOn ends the current answer only if on reports true for its LED,
// e.g. an answer on a column that has just become a microphone column
// (LED-11, ADR 0051 section 1). Without an answer it does nothing.
func (d *Driver[LED]) EndAnswerOn(on func(LED) bool) {
	if d.answer.shape != noAnswer && on(d.answer.led) {
		d.EndAnswer()
	}
}

// Resend forgets the successful writes so the next draw sends the full frame
// (LED-07, LED-09). The current patterns and the answer's phase survive.
func (d *Driver[LED]) Resend() {
	clear(d.sent)
}

// Suspend stops drawing while the controller is unavailable. The base
// patterns are kept so they can be drawn when the controller comes back.
func (d *Driver[LED]) Suspend() {
	d.EndAnswer()
	d.Resend()
	d.retryAt = time.Time{}
	d.retryDelay = 0
	d.schedule(time.Time{})
}

// Wake returns the channel for the next draw, or nil while idle.
func (d *Driver[LED]) Wake() <-chan time.Time {
	if d.wake == nil {
		return nil
	}
	return d.wake.C
}

// WriteOn writes one LED on directly, ahead of the frame, and reports that
// write's error unchanged. The service gates a deliberate microphone open on
// it: M is lit only when it can be written, so the write goes out at once,
// before the next Draw and also while the driver waits for a retry (LED-14,
// ADR 0054 section 4 rule 1). A successful write is remembered like a frame
// write, so Draw leaves that LED alone while it should be on; a failed one is
// forgotten, so Draw writes it again. The retry schedule, the wake, the grid,
// the answer and the frame's LEDs stay as they are: one LED's write says
// nothing about the rest of the controller.
func (d *Driver[LED]) WriteOn(led LED) error {
	if err := d.send(led, true); err != nil {
		delete(d.sent, led)
		return err
	}
	d.sent[led] = true
	return nil
}

// Draw writes the current frame and schedules the next wake-up. One timer
// drives the shared 100 ms grid without drifting if the loop is busy. It can
// also wake at a short answer's own tick boundary or to retry a failed write.
// The result tells the service about an LED write fault (LED-13, ADR 0054).
func (d *Driver[LED]) Draw() Frame {
	now := time.Now()
	if now.Before(d.retryAt) {
		return Frame{} // the wake is already scheduled, even if an event asks for a draw
	}
	if d.gridStart.IsZero() {
		d.gridStart = now
	}
	gridTick := int64(now.Sub(d.gridStart) / step)
	var next time.Time
	var answerTick int64
	if d.answer.shape != noAnswer {
		answerTick = int64(now.Sub(d.answer.start) / step)
		if answerTick >= d.answer.shape.ticks() {
			d.EndAnswer()
		} else {
			next = d.answer.start.Add(time.Duration(answerTick+1) * step)
		}
	}

	blinking := false
	for _, led := range d.order {
		p := d.patterns[led]
		blinking = blinking || p.animated()
		on := p.lit(gridTick)
		if d.answer.shape != noAnswer && led == d.answer.led {
			on = d.answer.shape.lit(answerTick)
		}
		if sent, ok := d.sent[led]; ok && sent == on {
			continue
		}
		if err := d.send(led, on); err != nil {
			delete(d.sent, led)
			d.retryDelay = min(max(d.retryDelay*2, step), maxRetryDelay)
			d.retryAt = time.Now().Add(d.retryDelay)
			d.schedule(d.retryAt)
			return Frame{Err: err} // the whole frame shares one device and one retry deadline
		}
		d.sent[led] = on
	}
	// Only a whole frame resets the backoff: a slow controller that takes the
	// first write and stalls on the next must not keep retrying every tick
	// (SVC-05, ADR 0051).
	d.retryAt = time.Time{}
	d.retryDelay = 0

	if blinking {
		next = earlier(next, d.gridStart.Add(time.Duration(gridTick+1)*step))
	}
	d.schedule(next)
	return Frame{Complete: true}
}

func earlier(a, b time.Time) time.Time {
	if a.IsZero() || b.Before(a) {
		return b
	}
	return a
}

func (d *Driver[LED]) schedule(next time.Time) {
	switch {
	case next.IsZero():
		if d.wake != nil {
			d.wake.Stop()
			d.wake = nil
		}
	case d.wake == nil:
		d.wake = time.NewTimer(time.Until(next))
	default:
		d.wake.Reset(time.Until(next))
	}
}
