package leds

import "time"

const step = 100 * time.Millisecond

// Driver draws patterns and one short answer. The service event loop owns
// the driver and its wake-ups (LED-10, ADR 0051, ADR 0015).
type Driver[LED comparable] struct {
	send     func(LED, bool) error
	patterns map[LED]Pattern
	order    []LED
	sent     map[LED]bool

	gridStart time.Time // origin of the shared grid, including between wake-ups
	wake      *time.Timer
	answer    shortAnswer[LED]
}

type shortAnswer[LED comparable] struct {
	led   LED
	shape Answer
	start time.Time // the instant of this answer's first tick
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
	d.schedule(time.Time{})
}

// Wake returns the channel for the next draw, or nil while idle.
func (d *Driver[LED]) Wake() <-chan time.Time {
	if d.wake == nil {
		return nil
	}
	return d.wake.C
}

// Draw writes the current frame and schedules the next wake-up. One timer
// drives the shared 100 ms grid without drifting if the loop is busy. It can
// also wake at a short answer's own tick boundary or to retry a failed write.
func (d *Driver[LED]) Draw() {
	now := time.Now()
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

	blinking, failed := false, false
	for _, led := range d.order {
		p := d.patterns[led]
		blinking = blinking || p == Blink
		on := p.lit(gridTick)
		if d.answer.shape != noAnswer && led == d.answer.led {
			on = d.answer.shape.lit(answerTick)
		}
		if sent, ok := d.sent[led]; ok && sent == on {
			continue
		}
		if err := d.send(led, on); err != nil {
			delete(d.sent, led)
			failed = true
			continue
		}
		d.sent[led] = on
	}

	if blinking {
		next = earlier(next, d.gridStart.Add(time.Duration(gridTick+1)*step))
	}
	if failed {
		next = earlier(next, time.Now().Add(step))
	}
	d.schedule(next)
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
