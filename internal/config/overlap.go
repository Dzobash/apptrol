package config

import (
	"fmt"
	"strings"
)

// overlaps warns about apps of the active layout that can catch the same
// streams or devices (CFG-12). Such a stream goes to only one app: the one on
// the first control, in the order slider1–slider8, then knob1–knob8. That is
// fine when intended, but a surprise otherwise, because the other app's
// control then does nothing for it.
//
// Two fragments overlap when one contains the other: every name that contains
// the longer one also contains the shorter one.
//
// Two controls of one kind that both set device = "default" overlap as well,
// because the server has one default device at a time and the first control
// owns it (CFG-12, ADR 0038).
func overlaps(cfg *Config) []Warning {
	var warnings []Warning
	as := cfg.Layout().Assignments // sorted: sliders, then knobs
	for i, first := range as {
		a := cfg.Apps[first.AppID]
		for _, second := range as[i+1:] {
			b := cfg.Apps[second.AppID]
			// First-control ownership applies within each target kind
			// (CFG-12, OUT-04, ADR 0035).
			if a.Type != b.Type {
				continue
			}
			kind, what, device := "apps", "streams", "stream"
			if a.Type == TypeInput {
				kind, what, device = "inputs", "input devices", "input device"
			}
			if a.Type == TypeOutput {
				kind, what, device = "outputs", "output devices", "output device"
			}
			// Two controls of one kind that both follow the audio server's
			// default device always collide: a control earlier in control
			// order owns the default whenever there is one — the first of
			// them, or an earlier fixed target that is that device — so the
			// later one never controls anything. The message names no owner
			// for that reason (CFG-12, CFG-20, INPUT-09, ADR 0038). A default and a
			// fixed target stay allowed without a warning: they overlap only
			// while the default is that very device, and the mixer logs that
			// at info (OUT-04, ADR 0038).
			if a.Device == DeviceDefault && b.Device == DeviceDefault {
				warnings = append(warnings, warnf(
					"%s %q (%s) and %q (%s) both follow the default %s; an earlier control always owns it, so %q on %s never controls anything",
					kind, a.ID, first.Control, b.ID, second.Control, device, b.ID, second.Control))
				continue
			}
			if why := sharedFragment(a.Match, b.Match); why != "" {
				warnings = append(warnings, warnf(
					"%s %q (%s) and %q (%s) can match the same %s (%s); those go to %q on %s",
					kind, a.ID, first.Control, b.ID, second.Control, what, why, a.ID, first.Control))
			}
		}
	}
	return warnings
}

// sharedFragment explains the first overlap between two match lists, or
// returns "" if there is none.
func sharedFragment(a, b []string) string {
	for _, x := range a {
		lx := strings.ToLower(x)
		for _, y := range b {
			ly := strings.ToLower(y)
			switch {
			case lx == ly:
				return fmt.Sprintf("both match %q", x)
			case strings.Contains(ly, lx):
				return fmt.Sprintf("%q is part of %q", x, y)
			case strings.Contains(lx, ly):
				return fmt.Sprintf("%q is part of %q", y, x)
			}
		}
	}
	return ""
}
