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
no `docs/requirements.md` edits, no changes to accepted ADRs, no menu.

## Context

**Why M can fail even while the controller is connected.** "Connected" means the input
device opened and reads flow (`openRaw` in `internal/controller/rawmidi/device.go`).
On Linux the LED writes travel separately to the controller: each `SetLED` is its own
`write()` to the raw MIDI device, bounded at 100 ms (`defaultLEDWriteTimeout`, SVC-05,
LED-08, HW-02). A write can fail — timeout, backpressure, device error — while reads
still work, so the controller is connected and M's write still fails. The LED driver
(`internal/leds/driver.go`) stops a whole frame at the first failed write and backs off
exponentially before retrying, so another LED earlier in the same frame can delay M.
Normal pacing alone is not a failure: the 2 ms `defaultLEDGap` between writes and the
100 ms bound are healthy behaviour, not faults.

**What Apptrol can detect.** Only the OS write failing (`SetLED` returning an error
other than `ErrNotConnected`, logged `led_failed`, warn once per outage by the
controller adapter, per-LED debug by the service — `docs/log-attributes.md`). It
cannot confirm physical illumination, and it cannot distinguish the controller's KORG
LED mode "Internal"/"External" today (HW-02, HW-03), so no warning may be raised just
for Internal mode or for pacing. This record makes no prediction about why a USB
write fails; it reacts only to the detected failure.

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

### 1. One shared current incident fact

The service/controller layer raises **one shared fact** — "outbound LED writes are
currently failing" — from detected write trouble only: a `SetLED` error other than
`ErrNotConnected`. The fact is independent of whether any microphone opens; it is
never inferred from microphone behaviour. Both desktop lanes (ADR 0052's notification
sender and ADR 0053's tray item, both in `internal/desktop` after those features exist)
read this one fact from the service.

- **Cleared on verified output recovery:** a successful write clears the controller's
  `lastWriteErr` today, so the fact ends when a write is accepted again — not when a
  timeout merely elapses.
- **Superseded** by the disconnected state (`ErrNotConnected`) and by a released
  controller (SVC-09), which already have their own tray conditions (ADR 0053).
- The fact is raised and cleared **even if no notification daemon exists** and even if
  there is no tray; the logs (`led_failed`) stay the always-on record, with no new log
  schema.

### 2. Desktop warning (owner-directed)

One **dismissible desktop notification, once per incident**, through ADR 0052's
desktop-notification route (never a native KDE OSD slot — problem notifications always
use the notification route, ADR 0052). It is sent when the incident becomes current;
the driver's retries do not produce repeated drafts. It does not depend on tray
visibility. If no daemon owns or can activate `org.freedesktop.Notifications`, the
absence is logged once per incident as ADR 0052 already does (`no notification daemon`),
and the fact still lives in the tray and the logs. The wording is generic and does not
assert any microphone state unless actually known (e.g. "Controller LED output is
failing" — never "your microphone is …").

- **Urgency: deliberately not settled in this record.** The LED-12 warning is critical
  (ADR 0052, decided 2026-12-19), but this fault's urgency depends on the open choice
  in section 4 below, so this record takes no accepted stance on urgency or severity.
  Proposed, pending section 4: default (non-critical) urgency, dismissible, once per
  incident.

### 3. Tray line (owner-directed)

While the incident is current, ADR 0053's tray carries **one sticky line** alongside
the other current conditions (section 1's fact is just another condition in the same
list): the `ToolTip` keeps listing every current line, so hover shows multiple issues
at once, and the icon keeps the highest active severity of all of them. The line
clears when the fact clears (verified recovery) or is superseded (disconnected /
released). No menu, no click action, no dependence of the notification on the tray.

- **Level: deliberately not settled here either** (same reason as urgency). Proposed,
  pending section 4: Warning, not Problem — the controller is connected and audio works;
  only the LED output is failing. Not accepted while section 4 is open.

### 4. Unresolved product choice: does a deliberate microphone open wait for a successful M-on?

**The situation.** On a microphone column, M lit means "live" and M dark means
"confirmed muted" (LED-04, ADR 0051 §3.1); when Apptrol cannot tell, M is lit, because
a wrong "live" makes you careful and a wrong "muted" could make you speak into a live
microphone. A deliberate open — an M press, or the start of a hold-to-talk hold —
wants M lit. If that M-on write fails while LED output is failing, M keeps its previous
state, so the indicator can disagree with the microphone.

**Option A — the open waits while M-on cannot be submitted successfully.** The
unmute is held until a write of M-on is accepted; then the mic opens and M is lit.
- *Effects:* there is never a live microphone with a dark M caused by a failed write;
  the LED-04 guarantee keeps holding. Cost: while LED output is failing, a deliberate
  open does nothing audible — the press looks dead until output recovers, and the
  first successful write both lights M and lets the open through.
- *Release during hold-to-talk:* releases always reach their job (ADR 0051 §3). If the
  user lets go while the open is still waiting, the wait is cancelled and the release
  applies the mute as usual — nothing stays half-open, and no unmute is left pending.

**Option B — the open proceeds without waiting for the LED.** The unmute goes out
immediately; the indicator retries conservatively in the background.
- *Effects:* the microphone opens at once, exactly as without any fault. Cost: during
  the fault the mic can be live while M shows its old (possibly dark) state — the one
  wrong direction LED-04 exists to exclude. The driver's conservative retry after
  recovery (re-sending the frame once a write succeeds again) fixes the indicator but
  is **not** the same as gating an unmute: recovery re-synchronises the LEDs, it does
  not by itself open or close anything.

**Recommendation: A.** Wait while M-on cannot be submitted successfully. The safe
error direction of LED-04 argues for it: a delayed open is annoying for seconds, a
live microphone with a dark M is a privacy incident. In every option, **mute, re-mute
and PipeWire recovery never wait for physical MIDI success** — closing the microphone is
always the safe direction and must stay immediate (a lit M on a muted mic is the safe
error); only a deliberate open waits.

## Suggested regression coverage (narrative only; no tests are authored by this record)

- A successful write clears the fault: the tray line disappears and no further
  notification is sent for the incident.
- An unrelated failed LED earlier in the same frame can delay M's write (the driver
  stops the frame at the first failure and backs off) — the fault is detected from any
  LED write, not only from M.
- With one unrelated tray condition already active, the new line appears alongside it
  and the icon keeps the higher severity; the tooltip lists all current lines
  (multiple lines on hover).
- Repeat failures deduplicate: one desktop notification per incident while the tray
  line stays active for the whole incident.
- No false warning just because the LED mode is "Internal" (HW-02, undetectable today)
  or because of normal pacing alone (the 2 ms gap, the 100 ms bound).

## Desktop trials — NOT RUN

The UI trials stay separate and are **NOT RUN** by this record: KDE Plasma hover
showing several current lines in the tooltip; GNOME with the AppIndicator extension
(no tooltip per its upstream README; whether a menu-less item shows at all awaits the
trial); bare GNOME (no tray). They belong to #346's and #31's pre-`0.4.0` trials
(#116), together with ADR 0052's and ADR 0053's.

## Consequences

- A detected LED write fault becomes visible twice: once as a dismissible desktop
  warning (ADR 0052's lane) and persistently as a tray line (ADR 0053's lane), both fed
  by one shared fact from the service/controller layer, so the two surfaces can never
  disagree about whether an incident is current.
- The warning works with no notification daemon and the tray line works with no watcher;
  the `led_failed` logs remain the record that needs neither.
- Nothing depends on tray visibility, on LED mode detection, or on any prediction of
  USB failure causes; wording stays generic and never asserts microphone state.
- Open decision left with the owner: section 4 (whether a deliberate microphone open
  waits for a successful M-on while LED output is failing — recommended: yes), and
  with it the accepted urgency/severity of both surfaces (proposed meanwhile:
  non-critical notification, Warning tray line). Accepting this ADR settles sections
  1–3; section 4 needs its own owner decision and would then be recorded here by a
  dated note or a superseding record.
