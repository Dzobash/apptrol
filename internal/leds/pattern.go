// Package leds renders the controller's LED shapes (LED-10, ADR 0051).
package leds

// Pattern is the state an LED shows until the mixer changes it.
type Pattern uint8

// The underlying shapes used by the driver.
const (
	Off Pattern = iota
	On
	Blink
)

// Steady returns the pattern for a steady LED level.
func Steady(on bool) Pattern {
	if on {
		return On
	}
	return Off
}

func (p Pattern) lit(tick int64) bool {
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
