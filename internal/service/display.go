package service

import (
	"fmt"
	"strings"

	"github.com/Dzobash/apptrol/internal/desktop"
	"github.com/Dzobash/apptrol/internal/launcher"
	"github.com/Dzobash/apptrol/internal/mixer"
)

// Display is the on-screen display (internal/desktop, ADR 0052). Its methods hand
// something over and return at once, and may be called on any goroutine; only Quit
// waits, for a moment (OSD-28). The screen's state is not here: the session watcher
// hands it to the display itself, ahead of the event queue (OSD-09).
type Display interface {
	SetEnabled(enabled bool)
	Show(f desktop.OSDFeedback)
	WithdrawMute(target string)
	WithdrawQueued()
	AudioOutage(due bool)
	LEDFault(due bool)
	MicOpenRejected()
	Problems(current []desktop.OSDProblem)
	Quit()
}

// noDisplay shows nothing.
type noDisplay struct{}

func (noDisplay) SetEnabled(bool)               {}
func (noDisplay) Show(desktop.OSDFeedback)      {}
func (noDisplay) WithdrawMute(string)           {}
func (noDisplay) WithdrawQueued()               {}
func (noDisplay) AudioOutage(bool)              {}
func (noDisplay) LEDFault(bool)                 {}
func (noDisplay) MicOpenRejected()              {}
func (noDisplay) Problems([]desktop.OSDProblem) {}
func (noDisplay) Quit()                         {}

// feedbackMessage turns an outcome of the mixer into what the screen shows (OSD-12 to
// OSD-14, OSD-17).
func feedbackMessage(f mixer.Feedback) desktop.OSDFeedback {
	msg := desktop.OSDFeedback{Target: f.TargetID, About: aboutFeedback(f)}
	// about is a text with a name, and the same one without it.
	about := func(name, text, generic string) {
		msg.Named, msg.Generic = name+": "+text, generic
	}
	switch f.Kind {
	case mixer.FeedbackVolume:
		msg.Event, msg.Percent = desktop.OSDVolume, f.Percent
		level := fmt.Sprintf("%d %%", f.Percent) // an unmuted 0 % is a level too (OSD-14)
		about(f.Name, level, "Volume: "+level)
	case mixer.FeedbackMute, mixer.FeedbackHeld:
		msg.Event = desktop.OSDMute
		text := muteText(f)
		about(f.Name, text, capital(text))
		// Only a microphone's "muted" is withdrawn when a read shows it live (OSD-15).
		msg.Muted = f.Muted && f.Confirmed && f.Type == mixer.Input.String()
	case mixer.FeedbackTalkOver:
		msg.Event = desktop.OSDMute
		msg.Named = "Talk-over " + onOff(f.On)
		msg.Generic = msg.Named
	case mixer.FeedbackSolo:
		msg.Event = desktop.OSDSolo
		msg.Named, msg.Generic = "Solo off", "Solo off"
		if f.On {
			msg.Named, msg.Generic = "Solo: "+f.Name, "Solo on"
		}
	case mixer.FeedbackPlayer:
		msg.Event = desktop.OSDTransport
		text := "paused"
		if f.On {
			text = "playing"
		}
		about(playerLabel(f), text, "Player: "+text)
	case mixer.FeedbackCommand:
		msg.Event = desktop.OSDTransport
		text := strings.ToLower(f.Command)
		about(playerLabel(f), text, "Player: "+text)
	case mixer.FeedbackLauncherBlocked:
		msg.Event = desktop.OSDLauncher
		msg.Named, msg.Generic = "Launcher blocked", "Launcher blocked" // OSD-09
	case mixer.FeedbackMediaBlocked:
		msg.Event = desktop.OSDTransport
		msg.Named, msg.Generic = "Media button blocked", "Media button blocked" // MEDIA-11
	}
	return msg
}

// aboutFeedback is what a record about f names (LOG-14).
func aboutFeedback(f mixer.Feedback) desktop.OSDAbout {
	return desktop.OSDAbout{Layout: f.Layout, Control: f.Control, AppID: f.TargetID, AppName: f.Name,
		AppType: f.Type, Button: f.Button}
}

// muteText keeps a requested mute apart from a confirmed one (OSD-12).
func muteText(f mixer.Feedback) string {
	held := f.Kind == mixer.FeedbackHeld
	switch {
	case f.Muted && !f.Confirmed:
		return "muting…"
	case f.Muted && held:
		return "muted (hold)"
	case f.Muted:
		return "muted"
	case held:
		return "live"
	default:
		return "unmuted"
	}
}

// playerLabel is the configured name of the player's control, never the name that the
// player gives itself (OSD-12).
func playerLabel(f mixer.Feedback) string {
	if f.Name == "" {
		return "Player"
	}
	return f.Name
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func capital(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

// launchMessage turns a launcher's outcome into what the screen shows (OSD-07 to
// OSD-09).
func launchMessage(about desktop.OSDAbout, o launcher.Outcome) desktop.OSDFeedback {
	msg := desktop.OSDFeedback{Event: desktop.OSDLauncher, About: about}
	name := o.Name.Text
	if o.Name.Source == launcher.NameFromNone || o.Name.Source == launcher.NameFromGeneric {
		name = ""
	}
	named := "" // stays empty without a name: then the generic text is shown
	switch o.Result {
	case launcher.Started:
		msg.Generic = "Launcher started"
		switch {
		case o.Name.Source == launcher.NameFromGeneric:
			named = o.Name.Text // "Command started"
		case name != "" && o.Command:
			named = "Started: " + name // the program started, not that it did its job
		case name != "":
			named = "Starting " + name
		}
	case launcher.AlreadyRunning:
		msg.Generic = "Launcher skipped"
		if name != "" {
			named = name + ": already running; skipped"
		}
	case launcher.Inconclusive:
		msg.Generic = "Launcher not started"
		if name != "" {
			named = "Could not tell whether " + name + " runs; not started"
		}
	default:
		msg.Generic = "Launcher not started"
		if name != "" {
			named = name + ": not started"
		}
	}
	if named == "" {
		named = msg.Generic
	}
	msg.Named = named
	return msg
}
