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
2026-12-19 after an independent exact-SHA review of the first draft; still Proposed,
nothing accepted.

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
`Draw()` while the controller is connected and owned (not released, SVC-09) ends in a
failed write or leaves writes pending. The fact comes from frame delivery, not from raw
per-call `SetLED` errors or the controller's per-call `lastWriteErr`. It is independent
of whether any microphone opens; it is never inferred from microphone behaviour. Both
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
- **Superseded** by the disconnected state (`ErrNotConnected`): that is the separate,
  existing "Controller not connected" tray condition with ADR 0053's 5 s grace — the
  fault line does not stack on it. Also superseded by a deliberate release (SVC-09):
  the fault is cleared and suppressed, because ADR 0053 / TRAY-02 gives a released
  controller no tray condition (the systemd Status line already says released). The
  all-off frame of `ledsOff` on release or shutdown goes through `Suspend()` and cannot
  raise another incident.
- The fact is raised and cleared **even if no notification daemon exists** and even if
  there is no tray; the logs (`led_failed`, warn once per outage by the controller
  adapter, per-LED debug by the service — `docs/log-attributes.md`) stay the always-on
  record, with no new log schema.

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
- **Urgency and lock behaviour: deliberately not settled in this record.** The LED-12
  warning is critical, never expires, and shows unchanged while locked because its text
  names nothing (ADR 0052, decided 2026-12-19). This fault's text also names nothing,
  but this record does **not** claim the same lock or urgency behaviour automatically:
  urgency, `expire_timeout` and lock behaviour for this notification depend on the open
  choice in section 4 and stay open until acceptance. Proposed meanwhile, pending
  section 4: default (non-critical) urgency, dismissible, once per incident.

### 3. Tray line (owner-directed)

While the incident is current, ADR 0053's tray carries **one sticky line** alongside
the other current conditions (section 1's fact is just another condition in the same
list): the `ToolTip` keeps listing every current line in ADR 0053's deterministic order
(Problem lines first, then Warning lines, in the table's order), so hover shows
multiple issues at once, and the icon keeps the highest active severity of all of them.
The line clears when the fact clears or is superseded (disconnected / released /
shutdown). No menu, no click action, no dependence of the notification on the tray.
Once the level is chosen, the line gets one fixed `apptrol.tray.reason` value from
ADR 0053's fixed set (proposed name: `led_output_failing`), logged on level change as
ADR 0053 §6 does. The Status line (SVC-13) is unchanged by this proposal.

- **Level: deliberately not settled here** (same reason as urgency). Proposed,
  pending section 4: Warning, not Problem — the controller is connected and audio works;
  only LED frame delivery is failing. Not accepted while section 4 is open.

### 4. Unresolved product choice: is a deliberate microphone open rejected while its M-on cannot be submitted?

**The situation.** On a microphone column, M lit means "live" and M dark means
"confirmed muted" (LED-04, ADR 0051 §3.1); when Apptrol cannot tell, M is lit, because
a wrong "live" makes you careful and a wrong "muted" could make you speak into a live
microphone. A deliberate open — an M press, or the start of a hold-to-talk hold or a
cough (S) on the microphone's column — wants M lit. If that M-on write fails while LED
frame delivery is failing, M keeps its previous state, so the indicator can disagree
with the microphone.

**Option A — a deliberate open is rejected until its own M-on is successfully submitted
(recommended).** The attempted open is rejected while the appropriate M-on has not been
successfully submitted on a verified active controller (connected and owned) for the
attempted microphone; the unmute is not sent. Only that specific column's valid M-on
submission for the current session and device identity — or an equivalent current
confirmed-sent state — makes the request indicator-ready; an unrelated LED's successful
write cannot permit an open.

- **No queued unmute.** After recovery there is no spontaneous unmute — also not while
  a hold-to-talk hold is still held; the user must act again with a fresh press. A
  release cancels the pending intent: releases always reach their job (ADR 0051 §3), so
  letting go applies the mute as usual and nothing stays half-open.
- Any in-flight handshake is bound to the current action and is cancelled by: a new
  press, a held release, a lost or released controller, a configuration change or
  device switch, audio loss, and shutdown.
- **Cough:** an S release is an unmute; under option A, with a detected indicator
  failure, it cannot reopen. A coherent next explicit action (e.g. press M again after
  recovery) is left to acceptance/implementation.
- A rejected open must not start talk-over ducking, and hold/cough bookkeeping must not
  silently replay an unmute later.
- **What never waits on MIDI:** mute, re-mute and audio-server (`AudioSnapshot`)
  recovery proceed regardless of LED writes, held or failed; an outside unmute can
  only be observed and corrected after the server reports the change. Closing the
  microphone stays immediate — a lit M on a muted mic is the safe error direction of
  LED-04.
- *Effects:* there is never a live microphone with a dark M caused by a failed write.
  Cost: during the fault a deliberate open is rejected — the press does nothing audible
  until output recovers and the user acts again.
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

**Policy versus direction, restated.** The accepted owner direction covers only the two
alert surfaces of sections 2–3. Open policy, left to the owner: the notification's
urgency and lock behaviour, the tray level, and the entire input semantic of section 4.
Accepting this ADR's sections 1–3 would settle the requested surfaces and the shared
incident lifecycle — not urgency or level, and not the unmute policy.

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
  spontaneous unmute — a fresh press is required; releasing a held hold cancels the
  pending intent.
- A disconnect supersedes the fault with the existing "Controller not connected"
  condition (ADR 0053's grace); a deliberate release clears/suppresses the fault and
  adds no tray condition (TRAY-02).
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
- Open decisions left with the owner: section 4 (whether a deliberate microphone open
  is rejected while its M-on cannot be submitted — recommended: yes, with a fresh
  action required after recovery), and with it the accepted urgency/lock behaviour and
  tray level of both surfaces (proposed meanwhile: non-critical notification, Warning
  tray line). Accepting sections 1–3 settles the alert surfaces and the shared incident
  lifecycle only; section 4 and the policy items need their own owner decision and
  would then be recorded here by a dated note or a superseding record.
