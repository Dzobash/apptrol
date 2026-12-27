// Package leds renders the controller's LED shapes (LED-10, ADR 0051).
package leds

// Pattern is the state an LED shows until the mixer changes it.
type Pattern uint8

// The underlying shapes used by the driver.
const (
	Off Pattern = iota
	On
	Blink
	running // first of the eight running-light steps, one per column
)

// runningCycle is one pass of the running light: columns 1 to 8 one tick
// each, then four dark ticks (ADR 0051 section 2).
const runningCycle = 12

// columns is the number of controller columns the running light crosses.
const columns = 8

// Running returns the running light's pattern for column 1–8: lit on that
// column's own tick of the shared 1.2 s cycle, so every column's LEDs
// together form one light moving from column 1 to 8 (LED-12, ADR 0051).
// Any other column gets Off.
func Running(column int) Pattern {
	if column < 1 || column > columns {
		return Off
	}
	return running + Pattern(column-1)
}

// RunningColumn returns the column of a running-light pattern, 0 for any
// other pattern.
func (p Pattern) RunningColumn() int {
	if p < running || p >= running+columns {
		return 0
	}
	return int(p-running) + 1
}

// animated reports whether the pattern changes by itself on the shared grid.
func (p Pattern) animated() bool { return p == Blink || p.RunningColumn() != 0 }

// Steady returns the pattern for a steady LED level.
func Steady(on bool) Pattern {
	if on {
		return On
	}
	return Off
}

func (p Pattern) lit(tick int64) bool {
	if c := p.RunningColumn(); c != 0 {
		return tick%runningCycle == int64(c-1)
	}
	return p == On || p == Blink && tick%10 < 5
}

// Answer is a short overlay with its own first tick and a fixed end.
type Answer uint8

const (
	noAnswer Answer = iota
	// Flash lights for three ticks.
	Flash
	// Triple flashes three times, with two ticks on and two ticks off.
	Triple
)

func (a Answer) ticks() int64 {
	switch a {
	case Flash:
		return 3
	case Triple:
		return 12
	default:
		return 0
	}
}

func (a Answer) lit(tick int64) bool {
	return a == Flash || a == Triple && tick%4 < 2
}
