# 0054. A detected controller LED write fault: a desktop warning and a tray line

- **Status:** Proposed
- **Date:** 2026-12-19

Proposed only; local to this branch until the owner accepts it. Number 0054 checked
against public `origin/main` (base `813fb5e697eb159850018d946ab7cbbe366ce9c0`, whose
highest ADR is 0053) and an open issue/PR search ("0054": no hits). Serves
[#100](https://github.com/Dzobash/apptrol/issues/100) (problems on the controller),
[#31](https://github.com/Dzobash/apptrol/issues/31) (Phase 1.7 on-screen feedback,
ADR 0052) and [#346](https://github.com/Dzobash/apptrol/issues/346) (the status tray
icon, ADR 0053). Builds on ADR 0015 (service architecture), ADR 0017 (one shared
session-bus connection, `internal/desktop`), ADR 0051 (the LED language, LED-04 and
§3.1 the microphone mute, LED-12 the audio outage), ADR 0052 (desktop notifications;
the LED-12 warning is critical and shown once per outage) and ADR 0053 (the tray
icon: three levels, `ToolTip` carries every current line, the icon shows the highest
active severity). Scope of this record: the decision text only — no code, no tests,
no `docs/requirements.md` edits, no changes to accepted ADRs, no menu. Revised on
2026-12-19 after independent exact-SHA reviews; still Proposed as a whole, nothing
accepted.

## Context

**Why M can fail even while the controller is connected.** "Connected" means the raw
MIDI device opened and button reads flow (`openRaw` in
`internal/controller/rawmidi/device.go`). The device is one file descriptor opened
read-write: reads (button events) and writes (LED messages) are separate operations on
the same fd, so reads flowing does not mean writes are being accepted. Each `SetLED`
is its own `write()` to that fd, bounded at 100 ms (`defaultLEDWriteTimeout`, SVC-05,
LED-08, HW-02). A write can fail — timeout, backpressure, device error — while reads
still work, so the controller is connected and M's write still fails. The LED driver
(`internal/leds/driver.go`) sends a frame LED by LED, stops the whole frame at the
first failed write and backs off exponentially (100 ms doubling to 3.2 s) before the
retry, so another LED earlier in the same frame can delay M. Normal pacing alone is
not a failure: the 2 ms `defaultLEDGap` between writes and the 100 ms bound are
healthy behaviour, not faults.

**What Apptrol can detect.** Only the OS accepting or rejecting a write: the driver's
`sent` cache records successfully *submitted* LED state — write acceptance, not
verified physical illumination. Apptrol cannot confirm that an LED lit, and it cannot
distinguish the controller's KORG LED mode "Internal"/"External" today (HW-02, HW-03);
a detected write failure says nothing about those undetectable external behaviours,
and no warning may be raised just for Internal mode or for pacing. This record makes
no prediction about why a write fails; it reacts only to the detected failure. Warning
texts never carry device paths or device names.

**The two surfaces the owner directed.** Today a failed LED write is visible only in
the logs. The owner wants a detected LED write fault to get **both** a desktop warning
and a persistent line in the planned ADR 0053 tray icon, for #100, #31 and #346.

**Hover and multiple issues.** Under ADR 0053 the icon shows the highest active
severity while the `ToolTip` description joins **every current line** with `\n`, so on
KDE Plasma (hover planned) hovering shows all current issues at once — which can differ
from the last saved configuration's errors, because active issues are live facts. The
GNOME AppIndicator extension's upstream README explicitly lists **no tooltip**, and
whether it shows a menu-less item at all awaits the trial; bare GNOME has no tray.
Nothing may depend on the tray being visible.

## Decision (proposed; nothing here is accepted yet)

### 1. One shared current incident fact: failed frame delivery while connected and owned

The service — which owns the LED driver, clocks and I/O (ADR 0015) — raises **one
shared fact**, "the last attempted LED frame was not fully delivered", when a normal
`Draw()` while the controller is connected and owned (not released, SVC-09) fails with
a non-`rawmidi.ErrNotConnected` write error or leaves writes pending after such a
failure. A failed write returning `rawmidi.ErrNotConnected` — which can happen in
`Draw()` before the queued `ControllerDisconnected` event is drained while
`s.connected` is still `true` (the race already guarded in `service.sendLED` in
`internal/service/service.go`) — **MUST NOT** raise the LED write-fault incident.
There is also a second unplug window: between the physical unplug and the read loop in
`rawmidi.Device.session` clearing `d.cur` (`internal/controller/rawmidi/device.go`), a
`Draw()` write can fail with a real OS error such as `ENODEV` instead of
`ErrNotConnected`; that raises the incident and the `ControllerDisconnected` that
follows supersedes and withdraws it, so a warning may flash once (implementation may
debounce this window). The fact comes from frame delivery, not from raw per-call
`SetLED` errors or the controller's per-call `lastWriteErr`. It is independent of
whether any microphone opens; it is never inferred from microphone behaviour. Both
desktop lanes (ADR 0052's notification sender and ADR 0053's tray item, both in
`internal/desktop` after those features exist) read this one fact from the service.

- **Cleared only on verified frame recovery:** one complete active `Draw()` frame
  delivered with no failed and no pending writes — the same moment the driver resets
  its whole-frame backoff (`internal/leds/driver.go`: only a whole frame resets the
  retry state). This requires meaningful delivery after the fault, not just the
  passage of time.
- **Cannot clear the incident:** a retry wake that skips work during backoff; a soft
  or stale abort of a frame; a single successful LED write in a frame that fails again
  later (a partial frame — an ordinary LED accepted, then the frame stalls at M once
  more — is still the same incident, with one popup across those retries); or a timeout
  merely elapsing.
- **Superseded** by the disconnected state (`ControllerDisconnected`): unplugging or
  losing a connected controller supersedes the fault with the existing "Controller not
  connected" tray condition **immediately**, with **no** 5 s grace — under ADR 0053 §2
  / TRAY-02, the 5 s controller grace runs only after service start and after
  `TakeController`, never when an already-connected controller disconnects. The fault
  line does not stack on "Controller not connected". Also superseded by a deliberate
  release (SVC-09): the fault is cleared and suppressed, because ADR 0053 / TRAY-02
  gives a released controller no tray condition (the systemd Status line already says
  released). On release or shutdown, `ledsOff()` calls `s.leds.Suspend()` and then
  writes the all-off LEDs directly via `s.ctl.SetLED`, bypassing `Draw()`, so it
  cannot raise another incident.
- The fact is raised and cleared **even if no notification daemon exists** and even if
  there is no tray; the logs (`led_failed`, warn once per outage by the controller
  adapter, per-LED debug by the service — `docs/log-attributes.md`) stay the always-on
  record, with no new log messages or attribute keys (only one new fixed
  `apptrol.tray.reason` value, `led_output_failing`, on acceptance — section 3).

### 2. Desktop warning (owner-directed)

One **dismissible desktop notification, once per incident**, through ADR 0052's
desktop-notification route (never a native KDE OSD slot — problem notifications always
use the notification route, ADR 0052). It is sent when the incident becomes current;
the driver's retries do not produce repeated copies of it. It does not depend on tray
visibility. Like every problem notification it is **not switched off by
`[osd] enabled = false`** (ADR 0052's rule for problem notifications). If no daemon
owns or can activate `org.freedesktop.Notifications`, the absence is logged once per
incident as ADR 0052 already does (`no notification daemon`); the fact still lives in
the tray and the logs. The wording is generic, carries no device path or name, and does
not assert any microphone state unless actually known (e.g. "Controller LED output is
failing" — never "your microphone is …").

- **Desired end-of-incident withdrawal:** when the incident clears (section 1) or is
  superseded, the notification is withdrawn — `CloseNotification` with the stored id,
  owner-scoped, as ADR 0052 does for the LED-12 warning when an `AudioSnapshot` ends the
  outage — if a copy is still stored; the reply-table details are ADR 0052's.
- **Urgency, `expire_timeout` and lock-screen behaviour (open owner decision):** The
  LED-12 warning is critical (`urgency` byte 2), sets `expire_timeout = 0`, and shows
  unchanged while `locked`/`inactive`/`unknown` because its text names nothing (ADR
  0052, decided 2026-12-19), and ADR 0052 explicitly states that LED-12 is currently
  the only notification with those rules. This fault's text also names nothing, but
  this record does **not** automatically equate it with LED-12: urgency (default vs.
  critical), `expire_timeout` (daemon default vs. `0`), and lock-screen behaviour
  (unchanged across lock/unlock vs. withdrawn under OD-1 B's entry rule) depend on the
  open choice in section 4 and stay open until acceptance. Proposed meanwhile, pending
  section 4: default (non-critical) urgency, daemon default `expire_timeout`,
  dismissible, once per incident, and unchanged while locked because the wording names
  nothing (which, like critical urgency or `expire_timeout = 0`, would require amending
  ADR 0052's LED-12 exclusivity rules on acceptance).

### 3. Tray line (owner-directed)

While the incident is current, ADR 0053's tray carries **one sticky line** alongside
the other current conditions (section 1's fact is just another condition in the same
list): the `ToolTip` keeps listing every current line in ADR 0053's deterministic order
(Problem lines first, then Warning lines, in the table's order), so hover shows
multiple issues at once, and the icon keeps the highest active severity of all of them.
The line clears when the fact clears or is superseded (disconnected / released /
shutdown). No menu, no click action, no dependence of the notification on the tray.
On acceptance (once the level and table slot are chosen), the line adds one fixed
`apptrol.tray.reason` value (proposed name: `led_output_failing`) to ADR 0053 §6's
existing set, logged on level change with no new log messages or attribute keys. The
Status line (SVC-13) is unchanged by this proposal.

- **Level (open owner decision):** `Warning` (`Active`, yellow triangle "!") vs.
  `Problem` (`NeedsAttention`, red circle "×"). Proposed, pending section 4: `Warning`
  — the controller is connected and audio controls still work; only LED frame delivery
  is failing. `Problem` fits if the owner treats an unreliable M indicator (especially
  under section 4 Option B) as a high-severity privacy risk that should pull the tray
  icon into view.
- **Exact slot in ADR 0053's priority table (open owner decision):** ADR 0053 §2/§3/§6
  orders active conditions deterministically (`audio_outage`, `no_config`,
  `controller_missing`, `reload_rejected`), and the first active condition determines
  `Title`, `IconAccessibleDesc`, `AttentionAccessibleDesc`, and `apptrol.tray.reason`.
  Recommended slot for each level option:
  - *If `Warning` (proposed):* **after `controller_missing` and before
    `reload_rejected`** (`audio_outage` → `no_config` → `controller_missing` →
    `led_output_failing` → `reload_rejected`). Because disconnect supersedes the fault,
    `controller_missing` and `led_output_failing` do not coexist, and an active
    hardware indicator fault ranks above a rejected reload whose previous valid
    configuration still runs. *(Alternative: after `reload_rejected` if config errors
    should headline ahead of LED output.)*
  - *If `Problem`:* **after `audio_outage` and `no_config`** (`audio_outage` →
    `no_config` → `led_output_failing` → `controller_missing` → `reload_rejected`).
    When the audio server is unreachable or no valid configuration is loaded, Apptrol
    cannot control audio at all, whereas audio controls still work during an LED write
    fault. *(Alternative: first, or between `audio_outage` and `no_config`, if the
    owner wants the indicator fault to headline above a missing configuration.)*

### 4. Unresolved product choice: is a deliberate microphone open rejected while its M-on cannot be submitted?

**The situation.** On a microphone column, M lit means "live" and M dark means
"confirmed muted" (LED-04, ADR 0051 §3.1); when Apptrol cannot tell, M is lit, because
a wrong "live" makes you careful and a wrong "muted" could make you speak into a live
microphone. A deliberate open on a microphone column — pressing M in `mode = "mute"`
while muted only by M (no cough held; during a cough, pressing M clears `m.muted[c]`
while `effectiveMute` stays true, so nothing opens), pressing M in `mode =
"hold_to_talk"` to start a hold, or **releasing S** in `mode = "cough"` **while M is
not muted** (pressing S in `mode = "cough"` *mutes* the microphone and wants M dark,
ADR 0020 §3, INPUT-02, `internal/mixer/mixer.go`; releasing S while M is already muted
is *not* an open) — wants M lit. If that M-on write fails while LED frame delivery is
failing, M keeps its previous state, so the indicator can disagree with the microphone.

**Option A — a deliberate open is rejected until its own M-on is successfully submitted
(recommended).** Every deliberate open waits for its column's M-on write to be
successfully submitted on a verified active controller (connected and owned) before
sending the unmute; while the appropriate M-on cannot be submitted, the attempted open
is rejected and the unmute is not sent. Only that specific column's valid M-on
submission for the current session and device identity — or an equivalent current
confirmed-sent state — makes the request indicator-ready; an unrelated LED's successful
write cannot permit an open.

- **No queued unmute.** After recovery there is no spontaneous unmute — also not while
  a hold-to-talk hold is still held; the user must act again with a fresh press. For an
  M release in `mode = "hold_to_talk"`, letting go cancels any pending open intent:
  that release always reaches its job (ADR 0051 §3), so letting go applies the mute as
  usual and nothing stays half-open. (An S release in `mode = "cough"` is different,
  because its job is the reopen — see the post-S-release models below.)
- Any in-flight handshake is bound to the current action and is cancelled by: a new
  press, a held release (such as releasing M in `hold_to_talk`), a lost or released
  controller, a configuration change or device switch, audio loss, and shutdown.
- **Cough release (candidate post-S-release state models for the owner):** releasing S
  while M is already muted (`m.muted[c] == true`) is **not** an open — it simply clears
  `m.held[S]` and leaves the microphone muted by M. When M is *not* muted
  (`m.muted[c] == false`), cough only exists in `mode = "mute"` (ADR 0020 §3, CFG-14)
  and the mute comes solely from `m.held[S]` (INPUT-05), so the S release's normal job
  (`buttonReleased` → `applyChange`, `internal/mixer/mixer.go`) is to end the cough and
  reopen the microphone. Holding back that reopen conflicts with ADR 0051 §3 ("Releases
  always arrive. A button's release always reaches its normal job"; a cough "ends when
  you let go") and with LED-11 ("a release MUST always reach its job"). Simply clearing
  `m.held[S]` without reopening while leaving `m.muted[c] == false` is incoherent: a
  later M press after recovery would toggle `m.muted[c]` from `false` to `true`
  (muting an already muted microphone instead of reopening it). Conversely, latching
  `m.muted[c] = true` alters saved mute state (STATE-01, STATE-03, blurring INPUT-05)
  and ends `talk_over = true` on M (ADR 0020 §2, INPUT-04 — whereas a normal cough does
  not end M talk-over). If the owner picks Option A, one of these post-S-release models
  is needed:
  - *Model A1 — Latch user mute (`m.muted[c] = true`):* releasing S clears `m.held[S]`
    and sets `m.muted[c] = true`, keeping the mic muted until one fresh M press after
    recovery unmutes it. *Cost:* withholds the S release's reopen, so ADR 0051 §3 /
    LED-11 needs an amendment; turns a transient held cough into a persisted user mute
    (saved to disk under STATE-01/STATE-03, blurring INPUT-05's separation from held
    states); and ends M's `talk_over` (ADR 0020 §2, INPUT-04).
  - *Model A2 — Separate non-saved transient fault-mute state (`m.muted[c]` stays
    `false`):* releasing S clears `m.held[S]` and sets a transient, unsaved "held
    closed after rejected reopen" flag on that column; a fresh M press after recovery
    clears that flag to reopen (instead of toggling `m.muted[c]` to `true`). *Cost:*
    withholds the S release's reopen, so ADR 0051 §3 / LED-11 needs an amendment; keeps
    saved mute (STATE-01/03) intact, but adds a fourth mute cause to INPUT-05's list
    and to LED-04 — introducing a new transient mute state in the mixer that requires
    explicit rules for whether M's `talk_over` pauses or continues while fault-muted,
    what M does if pressed again during the fault, whether disconnect / release /
    config reload / device switch keep it muted or clear it (clearing it while
    `m.muted[c] == false` would reopen the mic), and what happens on stop and restart
    (INPUT-07 ends held states when Apptrol stops, so does a fault-muted mic reopen at
    stop?).
  - *Model A3 — Exempt cough release from the gate:* releasing S always ends the cough
    and reopens the microphone immediately; only M-press opens are gated. A3 is the
    only model that keeps the release rule (ADR 0051 §3 / LED-11). *Cost:* keeps
    `m.muted[c]`, STATE-03, INPUT-05, M `talk_over` and the release rule untouched, but
    leaves a gap in Option A's LED-04 guarantee if LED writes fail while S is held.
- A rejected open must not start talk-over ducking, and hold/cough bookkeeping must not
  silently replay an unmute later.
- **What never waits on MIDI:** mute (M mute on any column, S press to start a cough,
  M release in `hold_to_talk`, and closing a mic on disconnect / release / reload /
  shutdown), `hold_to_talk` re-mute (INPUT-03), app and output controls, volume moves
  including microphone volume, solo, standalone S `talk_over`, guard defence (3 s
  device/output/input restore defence, OUT-05 / OUT-16 / INPUT-09), and `AudioSnapshot`
  / PipeWire recovery (SVC-04) — all proceed independently of LED writes. Closing the
  microphone stays immediate: a lit M on a muted mic is the safe error direction of
  LED-04.
- **Outside unmute (limit of Option A):** only in `mode = "hold_to_talk"` (INPUT-03)
  does Apptrol undo/re-mute an outside unmute, and only after the audio server reports
  it. In `mode = "mute"` (MUTE-07), Apptrol **takes over** an outside unmute (e.g.
  from a desktop applet or mute key) as the live state rather than undoing it — so an
  outside unmute arriving in `mode = "mute"` during an LED write fault leaves the mic
  live while M cannot be lit until writes recover.
- *Effects:* no Apptrol-initiated deliberate open (subject to the chosen cough model
  above) makes a microphone live with a dark M caused by a failed write; outside
  unmutes remain governed by MUTE-07 (`mode = "mute"`) and INPUT-03 (`mode =
  "hold_to_talk"`).
- *Costs:*
  - **During a fault:** a deliberate open is rejected — the press does nothing audible
    until output recovers and the user acts again.
  - **Healthy-path latency:** every deliberate open waits for its column's M-on write
    before unmuting. That write can sit behind other LEDs in `d.order`
    (`internal/leds/driver.go`) at a 2 ms `defaultLEDGap` each, and each write is
    bounded by the 100 ms `defaultLEDWriteTimeout`
    (`internal/controller/rawmidi/device.go`). When only M changes on a healthy bus,
    that adds one write (under 1 ms on USB full-speed plus at most one 2 ms gap);
    during a full-frame re-send in `ledStates()` order (`S1, M1, R1, …, S8, M8, R8`,
    then transport LEDs), M8 sits behind 22 earlier column LEDs — roughly 44–46 ms of
    pacing (up to ~60 ms across all 30 physical LEDs) — plus M8's own write bounded at
    100 ms (~146 ms if only M8 nears the timeout, or roughly ~2.3 s for 23 × 102 ms in
    the extreme slow-but-succeeding case where every preceding write also nears the
    100 ms bound before a write times out and aborts the frame).
- *Architecture effort and exit cost:* option A needs a handshake/state decision
  between service-side delivery state and the mixer-owned audio and held-button state;
  the mixer stays pure and the service keeps clocks and I/O (ADR 0015) — this record
  does not prescribe that mechanism in detail. Exit cost: relaxing the gate later is
  one condition, but shipping it changes press semantics for everyone, so reversing it
  afterwards needs a changelog entry and a release note.

**Option B — the open proceeds immediately; only the warning surfaces.** The unmute goes
out at once and the desktop warning still fires; the indicator retries in the
background.

- *Effects:* the microphone opens at once, exactly as without a fault. Cost: during the
  fault the mic can be live while M shows its old, possibly dark state — the one wrong
  direction LED-04 exists to exclude; if chosen, this weakens LED-04 for the fault
  window and needs its own accepted wording. The driver's conservative retry after
  recovery (a whole frame re-sent once writes succeed again) fixes the indicator but
  is **not** gating an unmute: recovery re-synchronises the LEDs, it does not by itself
  open or close anything.
- *Architecture effort and exit cost:* no new handshake, so less work now. Exit cost:
  moving to A later changes behaviour mid-fault for users who learned "the press worked
  anyway", and the LED-04 wording would have to be narrowed and later re-widened.

**Recommendation: A.** Reject the open while its own M-on cannot be submitted. The safe
error direction of LED-04 argues for it: a rejected press is annoying for seconds, a
live microphone with a dark M is a privacy incident.

### 5. Open owner decisions blocking acceptance & follow-on amendments

This ADR stays **Proposed** as a whole until the owner decides all four open items
below (there is no partial acceptance of sections 1–3 alone):

1. **Section 4 policy (failed-LED unmute):** Option A (recommended) vs. Option B — and,
   if Option A is chosen, the post-S-release cough state model (A1, A2, or A3).
2. **Notification urgency, `expire_timeout`, and lock-screen behaviour** (section 2):
   default urgency vs. critical, daemon default `expire_timeout` vs. `0`, and whether
   the notification stays unchanged across `locked`/`inactive`/`unknown` (like LED-12)
   or follows OD-1 B's general withdrawal/re-send rule.
3. **Tray level** (section 3): `Warning` (`Active`, proposed) vs. `Problem`
   (`NeedsAttention`).
4. **Exact slot of `led_output_failing` in ADR 0053's priority table** (section 3):
   recommended after `controller_missing` and before `reload_rejected` if `Warning`, or
   after `audio_outage` and `no_config` if `Problem`.

**Follow-on amendments acceptance will require** (none made while this record is
Proposed):

- **ADR 0051 (`docs/adr/0051-the-controllers-led-language.md`):** conditional on
  Option A with Model A1 or A2, amend §3's release rule ("Releases always arrive. A
  button's release always reaches its normal job"; a cough "ends when you let go") and
  §11's `LED-11` wording to carve out a cough S release whose reopen is withheld during
  an LED write fault. (Not required under Model A3 or Option B.)
- **ADR 0052 (`docs/adr/0052-on-screen-display.md`):** add the detected LED write fault
  to ADR 0052's problem notifications (always desktop-notification route, never a
  native slot, never suppressed by `[osd] enabled = false`, once per incident,
  withdrawn on clear/supersession via `CloseNotification` and the reply table), and
  amend ADR 0052's LED-12 exclusivity clauses if critical urgency, `expire_timeout = 0`,
  or lock-screen exemption is chosen for this fault.
- **ADR 0053 (`docs/adr/0053-status-tray-icon.md`):** add the LED write-fault condition,
  chosen level (`Warning` or `Problem`), fixed tooltip/title text, exact priority-table
  slot (§2/§3), immediate supersession on disconnect without grace, suppression on
  release, and the single new fixed `apptrol.tray.reason` value (`led_output_failing`)
  in §6's logging table (with the corresponding constant in `internal/logattr` and row
  in `docs/log-attributes.md` on implementation).
- **`docs/requirements.md`:** amend `TRAY-02`, `TRAY-03`, and `TRAY-07` (§4.16) for the
  new tray condition, order, and reason; add the LED write-fault incident and desktop
  warning requirement; and update `LED-04` (plus `LED-11` if Option A with Model A1 or
  A2 is chosen, and `INPUT-02`, `INPUT-04`, `INPUT-05`, `INPUT-07`, and `STATE-03`
  where the chosen Option A cough model touches them, or `LED-04`'s fault-window
  wording if Option B is chosen).

## Suggested regression coverage (narrative only; no tests are authored by this record)

- A complete frame delivered after the fault clears it: the tray line disappears, the
  notification is withdrawn, and no further popup is sent for the incident.
- A partial frame — an ordinary LED accepted, then the frame stalls at M again — keeps
  the same incident and produces no second popup across those retries.
- A retry wake during backoff, or a single successful LED write before a later failure,
  does not clear the incident.
- An unrelated failed LED earlier in the same frame can delay M's write (the driver
  stops the frame at the first failure) — the fault is detected from any LED in the
  frame, not only from M.
- A rejected press during the outage opens nothing, and at recovery there is no
  spontaneous unmute — a fresh press is required; releasing a held `hold_to_talk` M
  cancels the pending intent. Releasing S in `mode = "cough"` while M is already muted
  is not an open; releasing S while M is not muted follows the chosen post-S-release
  model (A1/A2/A3). Mute, `hold_to_talk` re-mute, app/output controls, volume moves
  incl. mic volume, solo, standalone S `talk_over`, guard defence, and `AudioSnapshot`
  recovery never wait on LED writes.
- A disconnect supersedes the fault with the existing "Controller not connected"
  condition **immediately**, with no 5 s grace (ADR 0053 §2 / TRAY-02: the grace runs
  only after service start and after `TakeController`, never on unplugging a connected
  controller); a `Draw()` write failing with `rawmidi.ErrNotConnected` while
  `s.connected` is still `true` (before `ControllerDisconnected` is drained) does not
  raise the LED write-fault incident. A deliberate release clears/suppresses the fault
  and adds no tray condition (TRAY-02); `ledsOff()` on release or shutdown calls
  `s.leds.Suspend()` and writes all-off directly via `s.ctl.SetLED`, bypassing `Draw()`,
  and cannot raise an incident.
- Second unplug window: if a `Draw()` write fails with an OS error such as `ENODEV`
  between physical unplug and `rawmidi.Device.session` clearing `d.cur`, the
  `ControllerDisconnected` that follows supersedes and withdraws the incident (and if
  the implementation debounces this window, no warning flashes on unplug).
- With one unrelated tray condition already active, the new line appears alongside it
  in ADR 0053's deterministic order and the icon keeps the higher severity; the tooltip
  lists all current lines (multiple lines on hover).
- Repeat failures deduplicate: one desktop notification per incident while the tray
  line stays active for the whole incident.
- No false warning just because the LED mode is "Internal" (HW-02, undetectable today)
  or because of normal pacing alone (the 2 ms gap, the 100 ms bound).

## Desktop and hardware trials — NOT RUN

The UI trials stay separate and are **NOT RUN** by this record: KDE Plasma hover
showing several current lines in the tooltip; GNOME with the AppIndicator extension
(no tooltip per its upstream README; whether a menu-less item shows at all awaits the
trial); bare GNOME (no tray). They belong to #346's and #31's pre-`0.4.0` trials
(#116), together with ADR 0052's and ADR 0053's. Likewise NOT RUN: any trial on real
controller hardware that forces an LED write fault (e.g. a wedged controller), which
needs the live-setup lock and is out of scope here.

## Consequences

- A detected LED write fault becomes visible twice: once as a dismissible desktop
  warning (ADR 0052's lane) and persistently as a tray line (ADR 0053's lane), both fed
  by one shared fact from the service layer, so the two surfaces can never disagree
  about whether an incident is current.
- The warning works with no notification daemon and the tray line works with no watcher;
  the `led_failed` logs remain the record that needs neither.
- Nothing depends on tray visibility, on LED mode detection, or on any prediction of
  write-failure causes; wording stays generic, carries no device paths, and never
  asserts microphone state.
- This record stays **Proposed** as a whole until the owner decides the four open items
  in section 5: the section 4 unmute policy (Option A with cough-release model A1, A2,
  or A3 vs. Option B), notification urgency / `expire_timeout` / lock-screen behaviour,
  tray level (`Warning` vs. `Problem`), and the exact slot of `led_output_failing` in
  ADR 0053's priority table. Acceptance will then require the follow-on amendments to
  ADR 0051 (if Option A with Model A1 or A2 is chosen), ADR 0052, ADR 0053, and
  `docs/requirements.md` listed in section 5.
