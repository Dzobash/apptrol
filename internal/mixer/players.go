package mixer

import (
	"log/slog"
	"sort"
	"strings"

	"github.com/Dzobash/apptrol/internal/logattr"
)

// Media players and the controls they belong to (MEDIA-02, MEDIA-03,
// ADR 0018). The desktop adapter reports the players; this file decides.

// mprisPrefix starts every media player's bus name.
const mprisPrefix = "org.mpris.MediaPlayer2."

// playerState is the playback state of one program. Several MPRIS bus names
// owned by one D-Bus connection share /org/mpris/MediaPlayer2 and therefore
// one playerState (MEDIA-01, MEDIA-09, ADR 0018, ADR 0033, #278). Names
// without a Connection each get their own playerState.
type playerState struct {
	status string // PlaybackStatus: Playing, Paused or Stopped
	// lastPlaying orders programs by when they last started playing while
	// Apptrol ran (MEDIA-06, MEDIA-07); 0 = not since Apptrol started.
	lastPlaying int
	// ledPlaying is what R and ▶ show: the program plays. It follows status,
	// except that a pause stays unshown while its wait is pending, so the short
	// pauses a browser makes while you seek do not blink the LEDs (MEDIA-09,
	// ADR 0033). Buttons always act on status.
	ledPlaying bool
	// holdKey is the key of the program's pending WaitPlayerPause, or "" when
	// none is pending. One program has one wait, however many names it owns:
	// its Connection when it has one, else its bus name (ADR 0033, ADR 0051,
	// #278).
	holdKey string
	// pauseCommanded is set when Apptrol itself sent Pause: that pause is
	// real and shows at once for every name of this program (ADR 0033, #278).
	pauseCommanded bool
	// asked is the feedback to show once the player reports the state that
	// Apptrol asked for, nil when it asked for none (OSD-12). askedAfter is
	// the dispatch epoch from which a report counts as arriving after that
	// command was sent (0 when unstamped, e.g. in mixer-only tests).
	// askedBefore, when non-zero, is the epoch recorded when the answer
	// deadline expired: reports stamped strictly before it still answer even
	// if delivered behind a slow unrelated player discovery read.
	asked       *Feedback
	askedAfter  uint64
	askedBefore uint64
}

// playerInfo is a player name and the target it belongs to ("" if none).
type playerInfo struct {
	Player
	state     *playerState // shared by every name on the same non-empty Connection
	target    string
	control   Control // the target's control when it was matched
	matchedBy string  // bus_name, identity or desktop_entry
}

// StatusPlaying and StatusPaused are MPRIS PlaybackStatus values.
const (
	StatusPlaying = "Playing"
	StatusPaused  = "Paused"
)

// playerName is the bus name without the MPRIS prefix and without an
// ".instance…" suffix: "org.mpris.MediaPlayer2.chromium.instance1234" is
// "chromium". The instance number changes on every start, so it would only
// match by accident.
func playerName(busName string) string {
	name := strings.TrimPrefix(busName, mprisPrefix)
	if i := strings.Index(name, ".instance"); i >= 0 {
		name = name[:i]
	}
	return name
}

// ignoredReason says why a player is never matched, or "" (MEDIA-02):
// players on other devices, proxies and duplicates. It is checked before
// matching, because e.g. a phone's Spotify reports "Spotify" too.
func ignoredReason(busName string) string {
	switch name := strings.TrimPrefix(busName, mprisPrefix); {
	case strings.HasPrefix(name, "kdeconnect."):
		return "other_device"
	case name == "playerctld":
		return "proxy"
	case name == "plasma-browser-integration":
		return "duplicate"
	}
	return ""
}

// matchPlayer returns the target a player belongs to and what matched: a
// fragment of an app's match list (MEDIA-03), or of an output's player list
// (MEDIA-12, ADR 0045), in the player's name, Identity or DesktopEntry.
// Several matches go to the first control, sliders 1–8, then knobs 1–8, as
// for streams (CFG-12), whether they are apps or outputs (ADR 0045 point 3).
// Inputs have no players.
//
//	slider1 = output speakers  player = ["spotifast"]  ← gets the player
//	slider2 = app music        match  = ["spotifast"]
func (m *Mixer) matchPlayer(p Player) (id, matchedBy string) {
	fields := []struct{ by, value string }{
		{"bus_name", playerName(p.BusName)},
		{"identity", p.Identity},
		{"desktop_entry", p.DesktopEntry},
	}
	for _, c := range m.assignedControls() {
		id := m.setup.Assignments[c]
		for _, f := range fields {
			value := strings.ToLower(f.value)
			for _, frag := range m.playerFragments[id] {
				if value != "" && strings.Contains(value, frag) {
					return id, f.by
				}
			}
		}
	}
	return "", ""
}

// playerAttrs are the log attributes of a player; DesktopEntry only when the
// player has one.
func playerAttrs(p Player) []any {
	attrs := []any{logattr.KeyPlayerBusName, p.BusName, logattr.KeyPlayerIdentity, p.Identity}
	if p.DesktopEntry != "" {
		attrs = append(attrs, logattr.KeyPlayerDesktopEntry, p.DesktopEntry)
	}
	return attrs
}

type placeMode int

const (
	placeAdded    placeMode = iota // PlayerAdded
	placeSnapshot                  // PlayerSnapshot (replaces all players)
	placeRematch                   // ConfigChanged (re-matches existing players quietly)
)

// peerState returns the shared state of another player on the same D-Bus
// connection, or nil when conn is empty or no other name of conn is known.
func (m *Mixer) peerState(busName, conn string) *playerState {
	if conn == "" {
		return nil
	}
	for _, p := range m.players {
		if p.BusName != busName && p.Connection == conn {
			return p.state
		}
	}
	return nil
}

// setPlayerStatus updates st's status and keeps every name sharing st in sync.
func (m *Mixer) setPlayerStatus(st *playerState, status string) {
	st.status = status
	for _, p := range m.players {
		if p.state == st {
			p.Status = status
		}
	}
}

// onlyName reports whether busName is the only name, ignored or not, that
// shares st (MEDIA-09, ADR 0033, #278).
func (m *Mixer) onlyName(st *playerState, busName string) bool {
	for _, p := range m.players {
		if p.state == st && p.BusName != busName {
			return false
		}
	}
	return true
}

// refreshStatus sets st's status from a fresh read of the only name of a
// program the mixer already knew: the LEDs show it at once, a pending pause
// delay ends, and a pause that Apptrol asked for is no longer waited for. The
// read can catch a real short pause, e.g. while a browser seeks; the LEDs then
// show it, as before names were grouped (MEDIA-09, ADR 0033, #278).
func (m *Mixer) refreshStatus(st *playerState, status string) {
	m.setPlayerStatus(st, status)
	m.endHold(st)
	st.pauseCommanded = false
	clearAsked(st)
	st.ledPlaying = status == StatusPlaying
	if status == StatusPlaying {
		st.lastPlaying = m.nextPlaySeq()
	}
}

// holdSubject returns a non-ignored player sharing st to name in the pause
// debug logs: preferred if it still belongs to st and is not ignored, else the
// first non-ignored name sharing st by bus name, or nil when every name of st
// is ignored (MEDIA-02, MEDIA-09, ADR 0033, #278).
func (m *Mixer) holdSubject(st *playerState, preferred *playerInfo) *playerInfo {
	if preferred != nil && preferred.state == st && ignoredReason(preferred.BusName) == "" {
		return preferred
	}
	var best *playerInfo
	for _, p := range m.players {
		if p.state != st || ignoredReason(p.BusName) != "" {
			continue
		}
		if best == nil || p.BusName < best.BusName {
			best = p
		}
	}
	return best
}

// holdKeyOf is the key of p's program's pause wait: the D-Bus connection that
// owns all its names, or the bus name of a player without one. A connection
// is never reused on one bus, so a program that goes away never matches the
// timer of its predecessor; a name without a connection is alone in its
// state, so its bus name is unique among the pending waits (ADR 0051, #278).
func holdKeyOf(p *playerInfo) string {
	if p.Connection != "" {
		return p.Connection
	}
	return p.BusName
}

// startHold keeps the LEDs lit through the pause of st and asks for the one
// pause delay of its program, whatever name reported it (ADR 0033, ADR 0051).
func (m *Mixer) startHold(a *actions, st *playerState, subject *playerInfo) {
	st.holdKey = holdKeyOf(subject)
	m.after(a, waitKey{WaitPlayerPause, st.holdKey})
}

// endHold cancels the pause wait of st, if one is pending, and says whether
// there was one. It never touches ledPlaying: callers know what the LEDs show.
func (m *Mixer) endHold(st *playerState) bool {
	if st.holdKey == "" {
		return false
	}
	m.endWait(waitKey{WaitPlayerPause, st.holdKey})
	st.holdKey = ""
	return true
}

// dropUnusedHold clears a running pause hold once no non-ignored name remains
// on st, so its timer cannot log an LED message for an ignored player.
func (m *Mixer) dropUnusedHold(st *playerState) {
	if st.holdKey != "" && m.holdSubject(st, nil) == nil {
		m.endHold(st)
		st.ledPlaying = false
	}
}

// placePlayer matches a player and logs the decision with its reason
// (LOG-15). In placeRematch, a player whose target did not change is not
// logged again (configuration reloads).
func (m *Mixer) placePlayer(a *actions, p Player, mode placeMode) {
	before, known := m.players[p.BusName]
	var st *playerState
	hadState := false
	if known && before.Connection == p.Connection {
		st, hadState = before.state, true
	} else if peer := m.peerState(p.BusName, p.Connection); peer != nil {
		st, hadState = peer, true
	} else {
		st = &playerState{status: p.Status, ledPlaying: p.Status == StatusPlaying}
		if p.Status == StatusPlaying {
			st.lastPlaying = m.nextPlaySeq()
		}
	}
	info := &playerInfo{Player: p, state: st}
	if hadState {
		info.Status = st.status // reconciled below if p.Status differs
	}
	if reason := ignoredReason(p.BusName); reason != "" {
		m.players[p.BusName] = info
		if mode != placeRematch || !known {
			a.notice(slog.LevelDebug, "media player ignored", append(playerAttrs(p), logattr.KeyPlayerIgnoredReason, reason)...)
		}
	} else {
		info.target, info.matchedBy = m.matchPlayer(p)
		info.control = m.controlOf[info.target]
		m.players[p.BusName] = info
		if mode != placeRematch || !known || before.target != info.target || before.control != info.control {
			if info.target == "" {
				a.notice(slog.LevelDebug, "media player not matched", playerAttrs(p)...)
			} else {
				a.notice(slog.LevelInfo, "media player matched",
					m.aboutTarget(info.target, append(playerAttrs(p), logattr.KeyPlayerMatchedBy, info.matchedBy)...)...)
			}
		}
	}
	if known && before.state != st {
		m.dropUnusedHold(before.state)
	}
	// An empty status means the desktop adapter could not read PlaybackStatus:
	// unknown never replaces what another name of the program reported (#278).
	if hadState && p.Status != "" && p.Status != st.status {
		switch {
		case mode == placeSnapshot:
			m.setPlayerStatus(st, p.Status)
			st.ledPlaying = p.Status == StatusPlaying
			if p.Status == StatusPlaying && st.lastPlaying == 0 {
				st.lastPlaying = m.nextPlaySeq()
			}
		case mode == placeAdded && known && before.Connection == p.Connection && m.onlyName(st, p.BusName):
			// A new read of a name already known on the same connection. The
			// desktop adapter no longer sends one for the startup scan's queued
			// replay of the name's acquisition: its owner guard skips that replay
			// (MEDIA-01, ADR 0018, #277). The mixer still defines the case and
			// does not rely on the adapter: a program with this one name takes
			// the new status at once, without a pause delay, as before names were
			// grouped, even when the read caught a real short pause (MEDIA-09,
			// ADR 0033, #278). A program with more names goes through
			// statusChanged below: its other names would still wait for the
			// queued signal of that pause, which would find the status already
			// Paused and could not start the hold any more.
			m.refreshStatus(st, p.Status)
		default:
			m.statusChanged(a, info, p.Status, false)
		}
	}
}

// playersChanged applies a player event.
func (m *Mixer) playersChanged(a *actions, ev Event) {
	switch e := ev.(type) {
	case PlayerSnapshot:
		m.playersKnown = true
		m.forgetPlayers()
		for _, p := range e.Players {
			m.placePlayer(a, p, placeSnapshot)
		}
	case DesktopDisconnected:
		m.playersKnown = false
		m.forgetPlayers()
	case PlayerAdded:
		m.placePlayer(a, e.Player, placeAdded)
	case PlayerRemoved:
		if removed, ok := m.players[e.BusName]; ok {
			delete(m.players, e.BusName)
			m.dropUnusedHold(removed.state)
		}
	case PlayerStatusChanged:
		if p, ok := m.players[e.BusName]; ok {
			can := m.canAnswer(p.state, e)
			m.statusChanged(a, p, e.Status, can)
			if !can && p.state.asked != nil && p.state.askedBefore != 0 && e.Arrived >= p.state.askedBefore {
				clearAsked(p.state)
			}
		}
	}
	m.updateSoloFeedback(a)
	m.syncLEDs(a, false) // a player playing, pausing or going changes the R LED (MEDIA-09)
}

// Forget only the players' waits on a session bus reset (DESK-02, ADR 0051).
func (m *Mixer) forgetPlayers() {
	for _, p := range m.players {
		m.endHold(p.state)
	}
	clear(m.players)
}

// playerPauseElapsed ends a program's pause wait once its timer fires
// (MEDIA-09, ADR 0033, ADR 0051). The key names the program, not one bus name,
// so a wait started under one name of a multi-name connection still settles
// its remaining names when that first name was removed meanwhile (#278).
func (m *Mixer) playerPauseElapsed(a *actions, key string) {
	var st *playerState
	for _, p := range m.players {
		if p.state.holdKey == key {
			st = p.state
			break
		}
	}
	if st == nil {
		return
	}
	st.holdKey, st.ledPlaying = "", false
	if subject := m.holdSubject(st, nil); subject != nil {
		a.notice(slog.LevelDebug, "pause shown on the LEDs", playerAttrs(subject.Player)...)
	}
	m.syncLEDs(a, false)
}

// statusChanged applies a program's new status across all names on its D-Bus
// connection and decides what the LEDs show. Playing lights them at once. A
// pause that Apptrol did not ask for keeps them lit and starts one pause
// delay for the program; any other status, or a pause Apptrol asked for,
// darkens them at once (MEDIA-09, ADR 0033, #278). A program whose names are
// all ignored also darkens at once, without a delay: no LED ever follows an
// ignored player (MEDIA-02), so there is nothing to hold and nothing to log
// (LOG-15).
func (m *Mixer) statusChanged(a *actions, p *playerInfo, status string, canAnswer bool) {
	st := p.state
	before := st.status
	if status == before {
		// A repeated report can still be the player's first report of playing
		// or paused after Apptrol's own Play or Pause, which is the answer
		// the screen waits for, whichever it is (OSD-12, ADR 0052). Reports
		// that arrived before the command was sent cannot consume that wait.
		// It changes nothing else: not the LEDs and their timing, not which
		// program played last, and no command.
		if canAnswer {
			m.playerAnswered(a, st)
		}
		return
	}
	if status == StatusPlaying {
		st.lastPlaying = m.nextPlaySeq()
	}
	m.setPlayerStatus(st, status)
	if canAnswer {
		m.playerAnswered(a, st)
	}
	held := m.endHold(st)
	commanded := st.pauseCommanded
	st.pauseCommanded = false
	subject := m.holdSubject(st, p)
	switch {
	case status == StatusPlaying:
		if held && subject != nil {
			a.notice(slog.LevelDebug, "short pause not shown on the LEDs", playerAttrs(subject.Player)...)
		}
		st.ledPlaying = true
	case status == StatusPaused && before == StatusPlaying && st.ledPlaying && !commanded && subject != nil:
		m.startHold(a, st, subject)
	default:
		st.ledPlaying = false
	}
}

func (m *Mixer) nextPlaySeq() int {
	m.playSeq++
	return m.playSeq
}

// ---- R on app and player output columns (MEDIA-07 to MEDIA-09, MEDIA-12) ------

// rMode returns what R on the column does: the configured mode, or by default
// play_pause on a column whose slider target has players (an app, or an output
// with a player list) and off elsewhere (MEDIA-07, OUT-09, MEDIA-12, ADR 0045).
func (m *Mixer) rMode(col int) Mode {
	if mode := m.setup.Buttons[LED{Button: ButtonR, Column: col}].Mode; mode != ModeDefault {
		return mode
	}
	if id, ok := m.setup.Assignments[Control{Slider, col}]; ok && m.hasPlayers(id) {
		return ModePlayPause
	}
	return ModeOff
}

// hasPlayers reports whether target id can have media players: every app
// (MEDIA-03), and an output with a player list (MEDIA-12, ADR 0045).
func (m *Mixer) hasPlayers(id string) bool {
	switch m.setup.Targets[id].Kind {
	case App:
		return true
	case Output:
		return len(m.playerFragments[id]) > 0
	}
	return false
}

// appPlayers returns the players matched to target id, by bus name.
func (m *Mixer) appPlayers(id string) []*playerInfo {
	var out []*playerInfo
	for _, p := range m.players {
		if p.target == id {
			out = append(out, p)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BusName < out[j].BusName })
	return out
}

// rPressed handles R on a column.
func (m *Mixer) rPressed(a *actions, col int, button string) {
	c := Control{Slider, col}
	switch m.rMode(col) {
	case ModePlayPause:
		if m.mediaBlocked(a, LED{Button: ButtonR, Column: col}) { // before the player (MEDIA-11, ADR 0030)
			return
		}
		m.playPause(a, c, button)
	case ModeLauncher:
		m.launch(a, LED{Button: ButtonR, Column: col})
	default:
		a.notice(slog.LevelDebug, "button has no function: its mode is off", m.about(c, logattr.KeyButton, button)...)
	}
}

// playPause pauses every playing player of the column's app, or of its
// output with a player list (MEDIA-12, ADR 0045); if none plays, it plays the
// paused one that played most recently, or the first paused one by name. A
// stopped player is never started, as with the keyboard's play / pause key
// (MEDIA-07, MEDIA-08). It never touches the output device, so an output
// whose device an earlier control owns still plays and pauses its players
// (OUT-04, OUT-09, ADR 0045 point 4).
func (m *Mixer) playPause(a *actions, c Control, button string) {
	id := m.setup.Assignments[c]
	players := m.appPlayers(id)
	if len(players) == 0 {
		a.notice(slog.LevelDebug, "button has no function: no media player for this app", m.about(c, logattr.KeyButton, button)...)
		return
	}
	var resume *playerInfo
	paused := false
	seen := map[*playerState]bool{}
	for _, p := range players {
		if seen[p.state] {
			continue
		}
		seen[p.state] = true
		switch p.state.status {
		case StatusPlaying:
			a.add(PlayerCommand{BusName: p.BusName, Connection: p.Connection, BusSession: p.BusSession, Command: CommandPause})
			m.askPlayer(a, p, c, button)
			p.state.pauseCommanded = true // its Paused shows at once for every name of this program (ADR 0033, #278)
			a.notice(slog.LevelInfo, "paused", m.about(c, logattr.KeyButton, button, logattr.KeyPlayerBusName, p.BusName)...)
			paused = true
		case StatusPaused:
			if resume == nil || p.state.lastPlaying > resume.state.lastPlaying {
				resume = p
			}
		}
	}
	switch {
	case paused:
	case resume == nil:
		a.notice(slog.LevelDebug, "button has no function: no paused media player for this app", m.about(c, logattr.KeyButton, button)...)
	default:
		a.add(PlayerCommand{BusName: resume.BusName, Connection: resume.Connection, BusSession: resume.BusSession, Command: CommandPlay})
		m.askPlayer(a, resume, c, button)
		a.notice(slog.LevelInfo, "playing", m.about(c, logattr.KeyButton, button, logattr.KeyPlayerBusName, resume.BusName)...)
	}
}

// rLit reports whether the R LED of an app column, or of an output column
// with a player list (MEDIA-12, ADR 0045), is lit: in play_pause mode, while
// one of the target's media players reports Playing, ignoring a pause
// shorter than the pause delay (MEDIA-09, ADR 0033). Lit means pressing R
// pauses; dark means it resumes, or does nothing; the one exception is the
// pause delay, when the LED still shows a player that is already paused and R
// resumes it. The player's status arrives right after a press, while apps cork
// their stream only seconds after pausing (ADR 0018, note of 2026-10-02).
func (m *Mixer) rLit(col int, id string) bool {
	if m.rMode(col) != ModePlayPause {
		return false
	}
	for _, p := range m.appPlayers(id) {
		if p.state.ledPlaying {
			return true
		}
	}
	return false
}

// rematchPlayers matches every player again after a configuration change,
// logging only those whose control changed.
func (m *Mixer) rematchPlayers(a *actions) {
	names := make([]string, 0, len(m.players))
	for n := range m.players {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		m.placePlayer(a, m.players[n].Player, placeRematch)
	}
}
