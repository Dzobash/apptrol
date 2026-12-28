package mixer

import (
	"log/slog"
	"sort"
	"strings"

	"github.com/Dzobash/apptrol/internal/leds"
	"github.com/Dzobash/apptrol/internal/logattr"
)

// The media keys ◀◀ ▶▶ ■ ▶ (MEDIA-05, MEDIA-06, ADR 0018). Unlike R they are
// not tied to a control: they act on any player that is not ignored.

// launch starts the app of a launcher button; without one, the button does
// nothing (LAUNCH-01). Only while the screen is unlocked, or, with
// when_locked, also while it is locked or another session is in front; never
// while it cannot be told (LAUNCH-13, LAUNCH-14, ADR 0024). Every press while
// locked is a warning (LAUNCH-15). The launcher logs what it starts.
func (m *Mixer) launch(a *actions, b LED) {
	l, ok := m.setup.Launchers[b]
	if !ok {
		a.notice(slog.LevelDebug, "button has no function: no launcher configured", m.aboutButton(b)...)
		return
	}
	switch {
	case m.screen == ScreenUnlocked:
	case m.screenLocked() && l.WhenLocked:
		a.notice(slog.LevelWarn, "launcher pressed while the screen is locked; started (when_locked)",
			m.lockedLaunch(b, l)...)
	case m.screenLocked():
		a.notice(slog.LevelWarn, "launcher pressed while the screen is locked; nothing started",
			m.lockedLaunch(b, l)...)
		m.tell(a, m.feedback(FeedbackLauncherBlocked, controlOfButton(b), b.String()))
		return
	default:
		a.notice(slog.LevelInfo, "launcher not started: the screen is not known to be unlocked",
			m.aboutButton(b, logattr.KeyScreenState, string(m.screen))...)
		m.tell(a, m.feedback(FeedbackLauncherBlocked, controlOfButton(b), b.String()))
		return
	}
	a.add(LaunchApp{Button: b, Launch: l})
	if b.Transport == Record {
		// Confirm the launch request, independently of the launcher's result
		// (LAUNCH-08, LED-10, ADR 0051).
		a.add(StartLEDAnswer{LED: b, Answer: leds.Flash})
	}
}

// controlOfButton is the control that a launcher or media button belongs to: the
// slider of R's column. A transport button belongs to none.
func controlOfButton(b LED) Control {
	if b.Transport != NoTransport {
		return Control{}
	}
	return Control{Slider, b.Column}
}

// aboutButton returns the log attributes of a press on b, with the control it belongs
// to, if any, and what is on that control (LOG-14).
func (m *Mixer) aboutButton(b LED, extra ...any) []any {
	attrs := append([]any{logattr.KeyButton, b.String()}, extra...)
	if c := controlOfButton(b); c.Valid() {
		return m.about(c, attrs...)
	}
	return attrs
}

// lockedLaunch returns the attributes of a launcher pressed while locked.
func (m *Mixer) lockedLaunch(b LED, l Launch) []any {
	attrs := m.aboutButton(b, logattr.KeyScreenState, string(m.screen))
	if l.DesktopID != "" {
		return append(attrs, logattr.KeyLauncherDesktopID, l.DesktopID)
	}
	return append(attrs, logattr.KeyLauncherCommand, strings.Join(l.Command, " "))
}

// screenLocked reports whether the screen is known to be locked, or another
// session is in front.
func (m *Mixer) screenLocked() bool { return m.screen == ScreenLocked || m.screen == ScreenInactive }

// lockedPress warns about a button pressed while the screen is locked
// (LAUNCH-15, ADR 0024). Launchers warn in launch, with what they did, and so do
// the media buttons while another session is in front, in mediaBlocked: one
// line per press (MEDIA-11, ADR 0030 point 4). Sliders and knobs are not
// reported.
func (m *Mixer) lockedPress(a *actions, b LED) {
	if !m.screenLocked() {
		return
	}
	if _, launcher := m.setup.Launchers[b]; launcher {
		return
	}
	if m.screen == ScreenInactive && m.isMediaButton(b) {
		return
	}
	a.notice(slog.LevelWarn, "button pressed while the screen is locked",
		logattr.KeyButton, b.String(), logattr.KeyScreenState, string(m.screen))
}

// isMediaButton reports whether b sends a command to a media player: ▶, ■,
// ◀◀, ▶▶, and R in mode play_pause (MEDIA-05, MEDIA-07, MEDIA-11).
func (m *Mixer) isMediaButton(b LED) bool {
	if b.Transport != NoTransport {
		_, key := mediaKeyCommands[b.Transport]
		return key || b.Transport == Play
	}
	return b.Button == ButtonR && m.rMode(b.Column) == ModePlayPause
}

// mediaBlocked reports whether a media button sends nothing because this
// session is not in front (inactive: Switch user, the login screen in front
// with at_login_screen = "keep"), and warns about the press. The session has
// lost the speakers there, so playing would start what nobody hears. It is
// checked before looking for a player, so every press is warned about, with or
// without one. Locked and unknown are not blocked: the lock screen keeps the
// speakers, and playing into nothing is harmless (MEDIA-11, ADR 0030).
func (m *Mixer) mediaBlocked(a *actions, b LED) bool {
	if m.screen != ScreenInactive {
		return false
	}
	a.notice(slog.LevelWarn, "media button pressed while this session is not in front; nothing sent",
		m.aboutButton(b, logattr.KeyScreenState, string(m.screen))...)
	m.tell(a, m.feedback(FeedbackMediaBlocked, controlOfButton(b), b.String()))
	return true
}

// mediaScreenChanged logs once per change whether the media buttons are
// blocked, when the screen state turns inactive or leaves it (MEDIA-11,
// ADR 0030 point 8). A repeat of the same state logs nothing.
func (m *Mixer) mediaScreenChanged(a *actions, before ScreenState) {
	switch {
	case before != ScreenInactive && m.screen == ScreenInactive:
		a.notice(slog.LevelInfo, "media buttons blocked: this session is not in front",
			logattr.KeyScreenState, string(m.screen))
	case before == ScreenInactive && m.screen != ScreenInactive:
		a.notice(slog.LevelInfo, "media buttons allowed: this session is in front",
			logattr.KeyScreenState, string(m.screen))
	}
}

// mediaKeyCommands maps the media keys to player commands; ▶ is decided by
// the player's status.
var mediaKeyCommands = map[TransportButton]string{
	Stop:        CommandStop,
	Rewind:      CommandPrevious,
	FastForward: CommandNext,
}

// mediaKeyPlayer returns the player the media keys act on and how it was
// chosen: with [media] player set, the most recent of that app's players, or
// of that output's (MEDIA-12, ADR 0045), else the most recent of all
// (MEDIA-06). "Most recent" is the player that
// last started playing while Apptrol ran; without that, a paused one before
// a stopped one, then by name. nil if there is none; a pinned app without a
// player gets nil too, never another app's player.
func (m *Mixer) mediaKeyPlayer() (p *playerInfo, selection string) {
	selection = "most_recent"
	pinned := m.setup.MediaPlayer
	if pinned != "" {
		selection = "pinned"
	}
	var candidates []*playerInfo
	for _, info := range m.players {
		if ignoredReason(info.BusName) != "" {
			continue
		}
		if pinned != "" && !m.playerMatches(info.Player, pinned) {
			continue
		}
		candidates = append(candidates, info)
	}
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.state.lastPlaying != b.state.lastPlaying {
			return a.state.lastPlaying > b.state.lastPlaying
		}
		if (a.state.status == StatusPaused) != (b.state.status == StatusPaused) {
			return a.state.status == StatusPaused
		}
		return a.BusName < b.BusName
	})
	if len(candidates) == 0 {
		return nil, selection
	}
	return candidates[0], selection
}

// playerMatches reports whether a player belongs to target id: by an app's
// match list, or by an output's player list (MEDIA-06, MEDIA-12, ADR 0045),
// whether or not the target is on a control: a pinned target need not be.
func (m *Mixer) playerMatches(p Player, id string) bool {
	for _, value := range []string{playerName(p.BusName), p.Identity, p.DesktopEntry} {
		value = strings.ToLower(value)
		for _, frag := range m.playerFragments[id] {
			if value != "" && strings.Contains(value, frag) {
				return true
			}
		}
	}
	return false
}

// mediaKeyPlaying reports whether the media-key player plays: the ▶ LED is
// lit then (LED-06), but not darkened by a pause shorter than the pause
// delay (MEDIA-09, ADR 0033).
func (m *Mixer) mediaKeyPlaying() bool {
	p, _ := m.mediaKeyPlayer()
	return p != nil && p.state.ledPlaying
}

// markerSetPressed uses the configured launcher or shows the media-key
// player (MEDIA-13, CFG-25, ADR 0051). The answer only shows an LED and works
// in every screen state while Apptrol holds the controller.
func (m *Mixer) markerSetPressed(a *actions) {
	button := LED{Transport: MarkerSet}
	if _, launcher := m.setup.Launchers[button]; launcher {
		m.launch(a, button)
		return
	}
	if m.setup.Buttons[button].Mode == ModeOff {
		a.notice(slog.LevelDebug, "button has no function: its mode is off", logattr.KeyButton, button.String())
		return
	}
	p, selection := m.mediaKeyPlayer()
	if p == nil {
		a.notice(slog.LevelDebug, "no media player for the media keys; nothing shown",
			logattr.KeyButton, button.String(), logattr.KeyPlayerSelection, selection)
		return
	}

	// Use the player's own first match (MEDIA-12), even if a different
	// target pinned it. R belongs to its slider and must follow players.
	led := LED{Transport: Play}
	if c := p.control; c.Kind == Slider && c.Valid() && m.rMode(c.Column) == ModePlayPause {
		led = LED{Button: ButtonR, Column: c.Column}
	}
	a.add(StartLEDAnswer{LED: led, Answer: leds.Triple})
	attrs := []any{logattr.KeyButton, button.String(), logattr.KeyPlayerBusName, p.BusName,
		logattr.KeyPlayerIdentity, p.Identity, logattr.KeyPlayerSelection, selection, logattr.KeyLED, led.String()}
	if p.target != "" {
		attrs = m.about(p.control, attrs...)
	}
	a.notice(slog.LevelInfo, "media keys control this player", attrs...)
}

// transportPressed handles the media keys, Marker Set and launchers.
func (m *Mixer) transportPressed(a *actions, b TransportButton) {
	switch b {
	case MarkerSet:
		m.markerSetPressed(a)
		return
	case Record, MarkerPrev, MarkerNext:
		m.launch(a, LED{Transport: b})
		return
	}
	command, isMediaKey := mediaKeyCommands[b]
	if b != Play && !isMediaKey {
		a.notice(slog.LevelDebug, "button has no function yet", logattr.KeyButton, b.String())
		return
	}
	if m.mediaBlocked(a, LED{Transport: b}) { // before the player: no player still warns (MEDIA-11, ADR 0030)
		return
	}
	p, selection := m.mediaKeyPlayer()
	if p == nil {
		msg := "button has no function: no media player"
		if selection == "pinned" {
			msg = "button has no function: the pinned app has no media player"
		}
		a.notice(slog.LevelDebug, msg, logattr.KeyButton, b.String(), logattr.KeyPlayerSelection, selection)
		return
	}
	if b == Play {
		// Pause while playing; otherwise Play, also after ■: the player then
		// starts the track again, or does nothing without one (MEDIA-05).
		command = CommandPlay
		if p.state.status == StatusPlaying {
			command = CommandPause
			p.state.pauseCommanded = true // its Paused shows at once for every name of this program (ADR 0033, #278)
		}
	}
	var c Control // none for a player on no control
	if p.target != "" {
		c = m.controlOf[p.target]
	}
	a.add(PlayerCommand{BusName: p.BusName, Connection: p.Connection, BusSession: p.BusSession, Command: command})
	if b == Play {
		// The wait starts right after the command, before the notice, as with
		// R: the service carries out actions in order, so a notice in between
		// would delay the wait and lose a report that comes early (OSD-12).
		m.askPlayer(a, p, c, b.String())
	}
	attrs := []any{logattr.KeyButton, b.String(), logattr.KeyPlayerBusName, p.BusName,
		logattr.KeyPlayerIdentity, p.Identity, logattr.KeyPlayerCommand, command, logattr.KeyPlayerSelection, selection}
	if p.target != "" {
		attrs = m.aboutTarget(p.target, attrs...)
	}
	a.notice(slog.LevelInfo, "media key", attrs...)
	if b == Play {
		return
	}
	f := m.feedback(FeedbackCommand, c, b.String())
	f.Command = command
	m.tell(a, f)
	m.told.program = holdKeyOf(p) // a send that fails refuses only this program's outcome (OSD-12)
}
