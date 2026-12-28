# 0054. A detected controller LED write fault: a desktop warning and a tray line

- **Status:** Accepted (2026-12-25)
- **Date:** 2026-12-19

Accepted by the owner on 2026-12-25 (all four open choices decided as Option A;
section 4 decided on 2026-12-19 as Option A with cough model A1), taking effect with
the owner's merge. Serves [#100](https://github.com/Dzobash/apptrol/issues/100)
(problems on the controller), [#31](https://github.com/Dzobash/apptrol/issues/31)
(Phase 1.7 on-screen feedback, ADR 0052) and
[#346](https://github.com/Dzobash/apptrol/issues/346) (the status tray icon, ADR 0053).
Builds on ADR 0015 (service architecture; the mixer has no clock), ADR 0017 (one shared
session-bus connection, `internal/desktop`), ADR 0020 (microphone column buttons),
ADR 0051 (the LED language, LED-04 and §3.1, LED-12), ADR 0052 (desktop notifications)
and ADR 0053 (status tray icon). Built in Phase 1.7 after #100, #346 and #31.

**2026-12-27:** ADR 0052 got a
[simple version](0052-on-screen-display.md#2026-12-27-simple-version) of its rules.
Section 2 is adjusted where it cited a rule that no longer exists: after an error the
notification is tried again every 30 s, not on the next rejected open.

**2026-12-28:** sections 1 to 4 are built
([#371](https://github.com/Dzobash/apptrol/issues/371)): the 2 s LED write fault, tray
line and desktop warning (LED-13, OSD-31, TRAY-02, TRAY-03, TRAY-07), `Driver.WriteOn`,
pure mixer open detection and rejected-open handling (`Mixer.MicOpens`,
`Mixer.HandleRejectedMicOpens`), and the service's per-press/reload M-on gate with
`Display.MicOpenRejected` repeat (LED-14). On `ConfigChanged`, previously unowned capture
devices whose initial server mute state is unknown are gated fail-closed so a newly
assigned microphone never goes live with a dark M LED. The write-side unplug errors
(`ENODEV`/`EOF`) are inferred from the read side and have not been checked on real
hardware; desktop and hardware trials remain open.

**2026-12-28 (later):** a retry whose write spans the 2 s no longer swallows the warning
it was due. While the fault's deadline is pending, the one raw MIDI write leaves the
service's event loop and the service publishes the due moment for both surfaces before
that write answers; a write that lands together with the deadline suppresses the warning
only when it completes the full frame — otherwise the elapsed deadline is kept so a
following write, an incomplete frame, a direct M-on write or the event loop itself still
publishes it (section 1,
LED-13, LED-14, OSD-31, TRAY-02,
[#371](https://github.com/Dzobash/apptrol/issues/371)).

At a glance:

| # | Question | Decided | Section |
|---|---|---|---|
| D1 | Tray level and priority-table slot | A: `Warning` (the amber tile's dark `!`, `Active`), after `controller_missing` and before `reload_rejected` | 3 |
| D2 | Notification urgency, `expire_timeout` and lock screen | A: normal urgency, daemon default `expire_timeout`, dismissible, unchanged across `locked`/`inactive`/`unknown` | 2 |
| D3 | When do the notification and tray line appear? | A: after 2 s without a complete frame delivered (both surfaces share that moment); section 4's mic gate is immediate | 1 |
| D4 | Rejected microphone open while the fault lasts | A: once the notification was shown and gone (closed or expired), the first rejected open shows it once more (at most one repeat per fault) | 2, 4 |
| §4 | Deliberate microphone open while M-on cannot be sent *(2026-12-19)* | Option A with cough model A1: reject the open per press via direct M-on write; latch cough S release and reload opens as saved user mutes | 4 |

## Context

**Why M can fail even while the controller is connected.** "Connected" means the raw
MIDI device opened and button reads flow (`openRaw` in
`internal/controller/rawmidi/device.go`). The device is one file descriptor opened
read-write: reads (button events) and writes (LED messages) are separate operations on
the same fd, so reads flowing does not mean writes are accepted. Each `SetLED` is its
own `write()` to that fd, bounded at 100 ms (`defaultLEDWriteTimeout`, SVC-05, LED-08,
HW-02). A write can fail — timeout, backpressure, device error — while reads still
work. The LED driver (`internal/leds/driver.go`) sends a frame LED by LED, stops the
whole frame at the first failed write and backs off exponentially (100 ms doubling to
3.2 s) before retrying, so an unrelated LED earlier in the frame can delay M. Normal
pacing alone — the 2 ms `defaultLEDGap` between writes and the 100 ms write bound — is
healthy behaviour, not a fault.

**What Apptrol can and cannot detect.** Apptrol only learns whether the operating
system accepted or rejected the `write()`: the driver's `sent` cache records submitted
LED state, never physical illumination. **Apptrol cannot detect** LED mode `"Internal"`
(HW-02, HW-03), a broken LED, or a controller that accepts MIDI writes but hangs or
drops them. None of those raise a warning, and section 4's microphone protection does
not help there either. Outside unmutes in `mode = "mute"` remain governed by MUTE-07
(section 4). Nobody has observed an LED write fault on real hardware as far as we know;
this record predicts no failure cause and reacts only to detected write failures.
Warning texts are generic, carry no device path or device name, and never assert
microphone state.

**Two surfaces, no tray dependency.** Today a failed LED write appears only in the
logs. A sustained detected LED write fault gets **both** a desktop warning (ADR 0052)
and a sticky line in the status tray icon (ADR 0053). Under ADR 0053, `ToolTip` joins
every current line with `\n` while the icon shows the highest active severity; on KDE
Plasma hovering shows all current issues at once. The GNOME AppIndicator extension's
upstream README lists no tooltip, whether it shows a menu-less item awaits the trial,
and bare GNOME has no tray. Nothing depends on tray visibility.

## Decision

### 1. Fault lifecycle: active fault vs. due fault (2 s delay; D3 A)

The service — which owns the LED driver, clocks and I/O (ADR 0015) — distinguishes the
**active fault** from the moment it becomes **due**:

- **Fault opens:** when a normal `Draw()` while the controller is connected and owned
  (not released, SVC-09) fails with a non-unplug write error, the service opens a fault
  and starts **one** 2 s timer. Further failures, partial frames or backoff retries
  while the fault is already open do **not** restart that timer.
  - **Unplug errors never open a fault.** A write returning `rawmidi.ErrNotConnected`
    (which can happen in `Draw()` before a queued `ControllerDisconnected` is drained
    while `s.connected` is still `true`, as already guarded in `service.sendLED` in
    `internal/service/service.go`) **MUST NOT** open a fault. Likewise, in the second
    unplug window between physical unplug and `rawmidi.Device.session` clearing `d.cur`
    (`internal/controller/rawmidi/device.go`), a write error that `rawmidi.reason()`
    treats as an unplug (`ENODEV` or `EOF`) **MUST NOT** open a fault; the
    `ControllerDisconnected` that follows reports the unplug through the existing tray
    condition. *(The write-side errno is inferred from the read-side `reason()`
    classification, not hardware-verified. Implementation note: `rawmidi.reason()` is
    unexported, so expose a small classifier such as `rawmidi.IsUnplug(error) bool`.)*
  - **Frame-delivery source only.** The fault comes from normal `Draw()` frame
    delivery, not from raw per-call `SetLED` errors, `rawmidi`'s `lastWriteErr` or
    `ledsOff()` (which calls `s.leds.Suspend()` and writes directly via `s.ctl.SetLED`,
    bypassing `Draw()`). It is independent of whether any microphone opens. A failed
    direct M-on write under section 4 does not itself open a fault or change the
    driver's retry schedule; instead, the service **MUST** call one normal `Draw()` in
    the same event-loop turn (section 4, rule 2). Because rule 1 deleted M's `sent`
    entry, that frame writes M's current pattern again: if it fails, the fault opens
    and the 2 s timer starts; during backoff `Draw()` skips, because the fault is
    already open.
- **Becomes due at 2 s (D3, decided 2026-12-25: Option A):** once the fault has lasted
  **2 s without a complete active `Draw()` frame delivered**, it becomes **due** —
  mirroring LED-12's 2 s audio-outage delay (ADR 0051 §4). A fault that recovers before
  2 s cancels the timer and ends cleanly: neither the desktop notification nor the tray
  line appears. Both surfaces read this one **due** fact from the service, so they
  never disagree. Section 4's microphone gate is **not** delayed by this timer: it
  depends only on that action's own direct M-on write. `driver.go`'s exponential
  backoff retries land at about 0.1 s, 0.3 s, 0.7 s, 1.5 s and 3.1 s after the first
  failure when writes fail immediately, or about 0.1 s, 0.4 s, 0.9 s, 1.8 s and 3.5 s
  when each write hits the 100 ms timeout; in either case a controller that recovers
  after the fourth retry (e.g. at 1.6 s or 1.9 s) still triggers the warning at 2 s
  until the fifth retry (~3.1 s or ~3.5 s) delivers a complete frame and clears it — an
  accepted consequence of keeping the existing backoff schedule.
  - **Served while a frame write is out *(2026-12-28)*:** the service draws in its one
    event loop and a single `SetLED` can occupy that loop for as long as the controller
    takes to answer, so the deadline can pass inside `Draw()`. The service therefore
    moves **only that one raw MIDI write** off its event loop while the deadline is
    pending, and its own callback waits for the write's single result *and* the
    deadline. If the deadline comes first, the due transition is published there, on the
    service goroutine and before the write answers: both surfaces get it at once, so the
    warning is genuinely sent while the frame is incomplete. The one result is then
    joined and the driver carries on. At most one write is ever in flight, no worker
    touches the driver, the fault state, the tray icon or the log, and frame writes,
    direct M-on writes, retries, disconnect, release and shutdown keep their strict
    order; without a pending deadline the write stays on the event loop. When the write
    result and the deadline are both ready together, the service does not publish yet —
    because that write might be the last one of a complete frame — and keeps the elapsed
    deadline pending: a complete active `Draw()` frame still clears it without a warning,
    while a following write in the same frame, an incomplete non-unplug frame, a direct
    M-on write or the event loop itself still publishes it.
  - **An unplug error at the deadline neither publishes nor clears the fault**
    *(owner's decision of 2026-12-28)*: a fault is already open and its 2 s timer is
    running. A later frame ends in an unplug error at about the moment the deadline
    arrives. The unplug error neither publishes nor clears the fault, so the deadline
    stays readable, and the event loop may handle it before `ControllerDisconnected`.
    Then `Controller LED output is failing` shows for a moment, until the disconnect
    clears the fault and `Controller not connected` replaces it. *Reason:* the warning
    is true, because no complete frame was written for 2 s, and it goes away with the
    disconnect. *Rejected alternative:* ending the fault on the unplug error itself.
    Which errors a pulled cable causes has not been checked on real hardware, so a
    controller that is still connected but reports such an error could hide a real LED
    problem. An unplug error alone still never **opens** a fault (see above).
  - *Rejected alternative (D3 B):* warn at the first failed write. *Cost:* warns and
    pops up on tiny transient hiccups that `driver.go`'s first four retries (within 2 s:
    ~0.1–1.5 s on immediate errors, or ~0.1–1.8 s on 100 ms timeouts) resolve.
- **Cleared only on verified frame recovery:** one complete active `Draw()` frame
  delivered with no failed and no pending writes — the same moment
  `internal/leds/driver.go` resets its whole-frame backoff — ends the fault (cancelling
  the 2 s timer if not yet due, or ending the due state if already due). **Cannot clear
  the fault:** a retry wake that skips work during backoff, a partial frame (some LEDs
  accepted, then a later LED fails), a single successful LED write on its own, or time
  merely elapsing.
  - **A direct write alone never clears the fault, but the next `Draw()` that finds
    every light's wanted state accepted is a complete frame and does** *(owner's
    decision of 2026-12-28)*: when a frame fails on M, the fault opens, a direct M-on
    write succeeds (caching M's state in the driver), and the next `Draw()` after the
    backoff finds every light already accepted, writes nothing and returns
    `Complete` — that clears the fault. The reason: a warning would be wrong once every
    light has its right state. *Accepted cost:* with a controller that fails only now
    and then, the warning can come later, because each recovery ends the fault and the
    next failed frame starts a new 2 s timer. *Rejected alternative:*
    ending the fault only after a frame that wrote something — that could keep the
    warning on screen for minutes although all lights are right. A later failed frame
    opens a new fault with a new 2 s timer.
- **Superseded:**
  - `ControllerDisconnected`: clears the fault (cancelling the 2 s timer or ending the
    due state) and supersedes it with `"Controller not connected"` (`controller_missing`)
    **immediately, with no 5 s grace** (ADR 0053 §2 / TRAY-02: the 5 s grace runs only
    after service start and after `TakeController`, never on unplugging a connected
    controller). The two conditions never stack.
  - Deliberate release (`ReleaseController`, SVC-09): clears and suppresses the fault;
    no tray condition (TRAY-02). `ledsOff()` bypasses `Draw()`.
  - Shutdown: clears the fault; `ledsOff()` bypasses `Draw()`.
- **No surface dependency; always-on logs:** the fault and due state run even without a
  notification daemon or tray watcher. Existing `led_failed` logs stay the always-on
  record (warn once per outage by the controller adapter, per-LED debug by the
  service). Implementation adds one new warning-level log message (section 4, rule 3)
  and one new fixed `apptrol.tray.reason` value (`led_output_failing`, section 3); no
  new attribute keys. Because `TestLogDocListsEverything` in `make check` checks
  `docs/log-attributes.md` against `internal/logattr`, `docs/log-attributes.md` is
  updated in the implementation PR alongside the code constants, not here.

```text
Draw() non-unplug failure ── fault opens (2 s service timer starts; mic gate already active per press)
  ├── complete active Draw() before 2 s ──▶ fault ends, timer cancelled (neither surface shown)
  ├── disconnect / release / shutdown   ──▶ fault ends, timer cancelled (superseded)
  └── 2 s without a complete Draw()     ──▶ fault becomes DUE (also mid-retry):
                                              • tray Warning line active (section 3)
                                              • desktop notification sent once (section 2)
        ├── error answer                                ──▶ sent again every 30 s (repeat untouched)
        ├── rejected mic open after popup confirmed shown & gone ──▶ shown once more (max 1 repeat)
        └── complete active Draw() / disconnect / release / shutdown
                                        ──▶ fault ends: tray line cleared, notification withdrawn
```

### 2. Desktop warning (D2 A, D4 A)

Sent through ADR 0052's desktop-notification route — never a native KDE OSD slot, never
switched off by `[osd] enabled = false`, and given a box of its own (ADR 0052, simple
version). Generic text carrying no
device path or name and asserting no microphone state:
`Controller LED output is failing`. If there is no notification service,
`no notification daemon` is logged once per outage of that service (ADR 0052 / OSD-18); the fault still lives in the tray and
the logs.

- **Urgency, `expire_timeout` and lock screen (D2, decided 2026-12-25: Option A):**
  **normal (default) urgency** (not critical) and the **daemon's default
  `expire_timeout`** (not `0`), **dismissible**. It stays **unchanged across
  `locked`/`inactive`/`unknown`** — neither withdrawn, replaced nor re-sent on screen
  state changes — because its text names nothing (exempt from OD-1 B's entry withdrawal
  and marking alongside LED-12; ADR 0052 amended). LED-12 remains the only critical /
  `expire_timeout = 0` notification.
  - *Rejected alternative (D2 B):* critical urgency (`urgency` byte 2) and
    `expire_timeout = 0` (never expiring), like LED-12. *Cost:* pushes a persistent
    critical banner past busy/fullscreen/banner-off rules even though audio controls
    still work and section 4 already blocks deliberate microphone opens while M-on
    cannot be sent.
- **Once when due, plus at most one repeat on a rejected microphone open (D4, decided
  2026-12-25: Option A):**
  - Sent once (`replaces_id = 0`) when the fault becomes **due** (at 2 s). Driver
    retries never send repeated copies.
  - **Before 2 s (fault open, not yet due):** a rejected open (section 4) is only
    logged; nothing is sent and the repeat budget is untouched. If the fault lasts to
    2 s, the normal warning follows.
  - **While still visible or awaiting its reply:** while the notification is on screen, or
    its `Notify` has no answer yet (ADR 0052, simple version, rule 4), a rejected open
    sends nothing (logged only), so no duplicate is stacked.
  - **If not yet confirmed shown (decided 2026-12-25: Option A, changed 2026-12-27):** if
    the notification could not be shown (no service yet, or a D-Bus error), it is sent
    again every 30 s while the fault lasts, or at once when a service appears (ADR 0052,
    simple version, rule 5). A rejected open no longer needs to try. Attempts that were
    not shown do **not** use up the one-repeat budget.
    - *Rejected alternative (Option B — log only when initial send failed):* never
      retry on rejected opens if the initial send failed. *Cost:* a fault that becomes
      due at login, before the notification service is running, would leave later M
      presses silently blocked without any popup even after the desktop is ready.
  - **After the notification was confirmed shown and is gone:** once a notification for
    this fault was confirmed shown and is now gone — `NotificationClosed` arrived for
    it (expired, dismissed, or closed externally, also before its answer) — while the
    fault still lasts (still due), the **first** rejected open
    after that sends the notification **once more** (`replaces_id = 0`). That is **at
    most one repeat per fault**; any further rejected open during the same fault is
    only logged. **Possible limit (unverified):** detecting "gone" relies on
    `NotificationClosed`. GNOME Shell may move an expired banner into its message list
    without emitting `NotificationClosed`; if so, the repeat would not show. Checked in
    the GNOME trial; if confirmed, any change is an owner decision.
  - **After a restart of the notification service or a session-bus reconnect** (changed
    2026-12-27): a notification that was not closed is shown again by itself (ADR 0052,
    simple version, rule 7). That is not the repeat.
  - *Rejected alternative (D4 B):* log only on rejected opens. *Cost:* after the
    normal-urgency popup expires, a user whose M press does nothing has no on-screen
    explanation unless they check a tray tooltip (absent on GNOME) or the logs.
- **End-of-fault withdrawal:** when the fault clears (verified complete `Draw()` frame)
  or is superseded (disconnect, release, shutdown), the notification is closed; if its
  `Notify` has no answer yet, as soon as the answer comes. Per-fault notification state
  (shown, gone, repeat used) resets for the next fault.

### 3. Tray line (D1 A)

While the fault is **due** (the same 2 s moment as section 2), ADR 0053's tray carries
one sticky line alongside any other active conditions: `ToolTip` joins every current
line with `\n` (Problem lines first, then Warning lines in priority order) and the icon
shows the highest active severity. Cleared when the fault clears or is superseded. No
menu, no click action, no dependence of the notification on the tray. The Status line
(SVC-13) is unchanged.

- **Level (D1, decided 2026-12-25: Option A):** **`Warning`** (the amber tile's dark
  "!", `Status = Active`). The controller is connected and audio controls still work; only
  LED frame delivery is failing.
  - *Rejected alternative (D1 B):* **`Problem`** (the red tile's white "×",
    `Status = NeedsAttention`). *Cost:* pulls the tray icon into view and flags the
    service red even though audio controls keep working and section 4 protects
    deliberate microphone opens.
- **Priority-table slot (D1, decided 2026-12-25: Option A):** **after
  `controller_missing` and before `reload_rejected`**:
  `audio_outage` → `no_config` → `controller_missing` → `led_output_failing` →
  `reload_rejected`. Because disconnect supersedes the fault, `controller_missing` and
  `led_output_failing` do not coexist, and an active hardware indicator fault ranks
  above a rejected reload whose previous valid configuration still runs. *(Rejected
  alternative slot: after `reload_rejected`, letting a rejected reload headline over a
  failing hardware indicator.)*
- **Fixed text and log reason:** tooltip/title line `Controller LED output is failing`;
  `apptrol.tray.reason` adds `led_output_failing` in ADR 0053 §6's logging table
  (constant in `internal/logattr` and row in `docs/log-attributes.md` added on
  implementation).

### 4. Deliberate microphone opens rejected while M-on cannot be sent (decided 2026-12-19: Option A, cough model A1)

**The situation.** On a microphone column, M lit means "live" and M dark means
"confirmed muted" (LED-04, ADR 0051 §3.1). A deliberate open on a microphone column —
pressing M in `mode = "mute"` while muted only by M (during a cough, pressing M clears
`m.muted[c]` while `effectiveMute` stays true, so nothing opens), pressing M in
`mode = "hold_to_talk"` to start a hold, **releasing S** in `mode = "cough"` **while
`held[S]` is still set and M is not muted** (pressing S mutes and wants M dark, ADR
0020 §3, INPUT-02; releasing S while M is already muted, or after a device switch or
other event already ended the cough and cleared `held[S]`, is not an open and changes
nothing), or a config reload that would make a muted mic live — wants M lit. If that
M-on write fails, M stays dark while the mic goes live.

**Decided (2026-12-19, after a five-model council): Option A with cough model A1.**
While the controller is connected and owned (not unplugged and not released, SVC-09),
a deliberate microphone open is rejected when that column's M-on cannot be sent; the
mic stays muted and recovery never opens it by itself. **This gate is immediate and
per-press:** it is **not** delayed by section 1's 2 s timer, and the open goes ahead
exactly when that action's own direct M-on write succeeds — never because an earlier
fault cleared. **Unplug errors on direct M-on (owner's decision of 2026-12-28):** if the
direct M-on write returns an unplug error (`rawmidi.ErrNotConnected`, `ENODEV` or `EOF`,
section 1's classification), it is **not** an LED write fault — do not latch
`m.muted[c] = true` and do not log `microphone open rejected; LED output is failing`.
An opening M press met by an unplug error is **dropped entirely**: the microphone stays
muted, with no saved mute, no warning, no rejection feedback and no LED fault, and the
press never reaches the mixer. A cough S release, and the columns of a reload that have
no ordinary rejection, go on as for a disconnected controller. After an unplug error no
further direct write is made in that attempt, and ordinary rejections collected before
it are kept.

**Cough model A1 (decided).** When releasing S at the end of a cough cannot get M-on,
the cough still ends (`held[S]` clears) and the column is latched muted as a saved user
mute (`m.muted[c] = true`). Because it is a normal user mute, it is saved (STATE-01,
STATE-03) and survives a restart (the safe direction), and it ends M `talk_over`
(ADR 0020 §2, INPUT-04). One fresh M press whose direct M-on write succeeds reopens the
mic.

**Rules of Option A:**

1. **M-on goes first.** For a gated open, the service writes that column's M-on
   directly ahead of the rest of the frame (bounded like `ledsOff` via `s.ctl.SetLED`,
   bypassing `Draw()`) and updates the driver's `sent` cache (`internal/leds/driver.go`),
   applying the open only if that write succeeds. Healthy-path latency is one write
   (about 1–2 ms normally, at most the 100 ms `defaultLEDWriteTimeout`,
   `internal/controller/rawmidi/device.go`), and an unrelated LED failure earlier in
   `d.order` cannot delay M. *(Implementation note: `Driver.sent` is unexported, so add
   a small exported driver method that writes one LED directly, updates `sent` on
   success and deletes M's entry `delete(d.sent, led)` on failure like `Draw()` does.)*
2. **Backoff fails fast; rejected opens trigger one `Draw()`.** While the driver is in
   backoff (`retryAt`, up to 3.2 s), a gated open never waits out the backoff or queues
   behind recovery: it makes the single direct M-on write of rule 1. A failed direct
   M-on write does not itself open a fault or change the driver's retry schedule
   (`retryAt`/`retryDelay`), and its success does not reset the backoff. On a
   non-unplug failed direct M-on write, the service **MUST** then call one normal
   `Draw()` in the same event-loop turn. Because rule 1 deleted M's `sent` entry, that
   frame writes M's current pattern again: on an idle controller with no fault open
   yet, if it fails, the fault opens and the 2 s timer starts; during backoff `Draw()`
   skips immediately because the fault is already open. Worst-case event-loop cost of a
   single-column rejected open is therefore **two bounded writes** — about **204 ms**
   (each at most one 2 ms `defaultLEDGap` plus 100 ms `defaultLEDWriteTimeout`): the
   direct M-on attempt plus the follow-up `Draw()` write when idle (or one write, about
   102 ms, during backoff). A configuration reload that would open several microphone
   columns costs up to one direct bounded write per gated column plus the follow-up
   `Draw()`.
3. **Every rejected open is logged** at warning level as one fixed message:
   `microphone open rejected; LED output is failing`, carrying LOG-14's existing
   attributes (layout, control, app, button) and `error.type=led_failed` (LOG-12) — no
   new attribute keys (unplug errors are not LED faults and do not log this record).
   For desktop feedback on a rejected open, section 2's rule (D4 A) applies: before 2 s
   log only; while the fault is due, show at most one repeat once the notification was
   confirmed shown and is gone.
4. **Other open paths are covered.** `S` held → `M` press → `S` release during a fault
   still gates the S release and latches `m.muted[c] = true` (A1). While the controller
   is connected and owned, any configuration reload that would make a muted microphone
   live **on a slider column after the reload** — such as `hold_to_talk` → `mute`
   (where `dropHoldToTalkMutes` deleted `m.muted[c]` on entry per INPUT-03) or
   `cough` → `off` (ending the held cough, INPUT-07) — goes through the same M-on-first
   gate and latches `m.muted[c] = true` as a saved user mute on failure. A reload while
   the controller is unplugged or released is not an LED fault and behaves as today
   (no latch and no `LED output is failing` record). A microphone removed from the
   layout or moved to a knob by the reload has no M LED and follows INPUT-09 as today.

- **A gated reload's closing mutes go before the direct M-on writes.** The event
  loop is single-threaded, so a blocked direct M-on write of rule 1 would also
  hold back every other write of the same reload. For a gated reload the service
  therefore issues the reload's closing device mutes — the `SetDeviceMute{Muted:
  true}` writes the reload itself would issue for devices still bound to an input
  after it — before the first direct M-on write, so a slow or blocked write on one
  microphone column cannot delay the mute another column needs. Only closing
  mutes are written early: never an unmute, and never a device the reload removes
  or no longer manages. The reload itself still runs once, unchanged: a mute
  whose early write succeeded is not written a second time, a failed early write
  is left to the reload's own normal error bookkeeping and retry (SVC-04), and an
  intervening unmute of the same device always goes through, so a later mute of
  the same batch is never suppressed by the early write.

- **No queued unmute and no lingering intent.** The direct write per gated column (and
  the follow-up `Draw()` of rule 2 on failure) finish within the same event-loop turn,
  so no open intent outlives that event. Clearing the
  fault never opens a microphone spontaneously (including while a `hold_to_talk` M is
  still held); a fresh action whose direct M-on write succeeds is required. A rejected
  `hold_to_talk` M press **MUST NOT** leave `held[M]` set (otherwise the next
  `applyChange` would open the mic); its subsequent release reaches its normal mute job
  as always (ADR 0051 §3, LED-11), while cough S release is the one carved-out
  exception (A1, ADR 0051 amended). A rejected open never starts talk-over ducking. A
  cough ended by controller disconnect, controller release, microphone device switch or
  Apptrol stopping stays ungated and reopens the microphone as today (INPUT-07).
- **What never waits on MIDI:** mute (M mute on any column, S press to start a cough,
  M release in `hold_to_talk`, closing a mic on disconnect / release / reload /
  shutdown), `hold_to_talk` re-mute (INPUT-03), app and output controls, volume moves
  including microphone volume, solo, standalone S `talk_over`, 3 s guard defence
  (OUT-05, OUT-16, INPUT-09) and `AudioSnapshot` / PipeWire recovery (SVC-04).
- **Limits of Option A:**
  - **Undetectable LED failures:** Apptrol only sees OS write acceptance; LED mode
    `"Internal"` (HW-02), a broken LED, or a controller that accepts MIDI writes and
    hangs pass the direct M-on write with no error, so neither the warning nor the
    microphone gate helps there.
  - **Outside unmutes (MUTE-07):** only `mode = "hold_to_talk"` (INPUT-03) undoes an
    outside unmute (after the audio server reports it). In `mode = "mute"` (MUTE-07),
    Apptrol takes over an outside unmute as live, so an outside unmute during an LED
    write fault leaves the microphone live while M cannot be lit until writes recover.
  - **Non-release cough endings (INPUT-07):** a cough ended by disconnect, release,
    device switch or stop stays ungated and reopens the microphone as today.
- **Costs and architecture:** when M-on fails, deliberate opens are rejected until a
  fresh action's M-on write succeeds; healthy-path opens add one direct write per gated
  column (~1–2 ms typical, ≤ 102 ms worst case), and a rejected open on an idle
  controller costs up to one direct write per gated column plus the follow-up `Draw()`
  (~204 ms worst case for one column). The mixer
  stays pure and the service owns clocks and I/O (ADR 0015): the service gates the
  event synchronously within the same event-loop turn before applying the open in the
  mixer. Exit cost: relaxing the gate is one condition, but changing shipped press
  semantics needs a changelog entry and release note.

**Rejected alternatives (kept as the record):**

- **Option B — open proceeds immediately; warn only (rejected).** *Cost:* can leave a
  live microphone with a dark M (the failure LED-04 / ADR 0051 §3.1 exist to prevent),
  while the warnings are generic and GNOME has no tray tooltip.
- **Model A2 — separate non-saved transient fault-mute state (rejected).** *Cost:* adds
  a new mute kind to INPUT-05 and LED-04 with an undefined stop/restart behaviour
  (INPUT-07 ends held states on stop).
- **Model A3 — exempt cough S release from the gate (rejected).** *Cost:* same LED-04
  dark-M live-mic failure as Option B if writes fail while S is held.

### 5. Follow-on amendments and order of work

Applied with acceptance on 2026-12-25:

- **ADR 0020** (`docs/adr/0020-microphone-column-buttons.md`): dated note amending
  §1–§3 for the per-press M-on gate, A1 cough latch and talk-over interaction.
- **ADR 0051** (`docs/adr/0051-the-controllers-led-language.md`): dated note amending
  §3's release rule and §11's `LED-11` for A1's gated cough S release.
- **ADR 0052** (`docs/adr/0052-on-screen-display.md`): dated note adding this fault to
  problem notifications (normal urgency, daemon default `expire_timeout`, 2 s due
  delay, unchanged across `locked`/`inactive`/`unknown` — amending OD-1 B entry items
  2–3 and the reply-table marking rules of that time — withdrawn on clear/supersession,
  then at most one repeat once shown and gone).
- **ADR 0053** (`docs/adr/0053-status-tray-icon.md`): dated note adding the 2 s-delayed
  `Warning` condition (`Controller LED output is failing`), priority slot after
  `controller_missing` and before `reload_rejected`, immediate supersession on
  disconnect without grace, suppression on release, and `apptrol.tray.reason` value
  `led_output_failing`.
- **`docs/requirements.md`:** planned Phase 1.7 rows `LED-13`, `LED-14` and `OSD-31`
  added (`LED-12` was reserved for ADR 0051 / #100 at that point; #100 has since
  implemented it); `TRAY-02`, `TRAY-03`, `TRAY-07`,
  `OSD-05`, `OSD-17`, `OSD-19`, `OSD-20` updated; planned ADR 0054 notes added to
  `MUTE-01`, `LED-04`, `LED-11`, `INPUT-02`, `INPUT-04`, `INPUT-05`, `STATE-01` and
  `STATE-03`.
- **`docs/roadmap.md`** and **`docs/adr/README.md`**: Phase 1.7 updated (built after
  #100, #346 and #31) and index status set to Accepted.
- **`docs/log-attributes.md`** is checked against `internal/logattr` by
  `TestLogDocListsEverything` (`make check`) and is therefore updated with the
  implementation PR, not here.

## Suggested regression coverage (narrative only; tests land with implementation)

- **2 s due delay:** a fault that recovers with a complete active `Draw()` frame before
  2 s shows neither the notification nor the tray line and cancels the timer. A fault
  lasting 2 s without a complete frame makes both due at the same moment (normal
  urgency, daemon default `expire_timeout`, dismissible; tray `Warning` / `Active` with
  `led_output_failing`).
- **Recovery and partial frames:** a complete active `Draw()` frame after 2 s clears
  the tray line and closes the notification, also one whose answer comes later —
  including one that finds every light already accepted (e.g. after a direct M-on write
  supplied the missing light) and writes nothing. A partial frame, a backoff retry skip
  or a single successful LED write on its own
  neither clears the fault nor restarts the 2 s timer nor sends another popup. An
  unrelated failed LED earlier in the frame opens the fault (not only M).
- **Lock screen:** entering or leaving `locked`/`inactive`/`unknown` leaves the
  notification untouched (never withdrawn, replaced or re-sent).
- **One repeat on rejected open:** a rejected open before 2 s is logged only (no popup,
  repeat budget untouched; normal popup still fires at 2 s if the fault lasts). While
  the popup is visible or its call has no answer yet, a rejected open sends nothing. If
  the initial send at 2 s failed (no service or an error), it is tried again every 30 s
  without using up the repeat budget. Once confirmed shown and gone (closed
  or expired), the first rejected open sends it once more; a second rejected open in
  the same fault is logged only.
- **Immediate per-press mic gate and idle controller:** a deliberate open is gated
  immediately (even before 2 s) on its own direct M-on write; on an idle controller
  with no fault open yet, a failed direct M-on write deletes M's `sent` entry and
  triggers one normal `Draw()` in the same event-loop turn, which opens the fault and
  starts the 2 s timer if it fails (during backoff `Draw()` skips). Recovery never
  opens spontaneously; a rejected `hold_to_talk` M press does not leave `held[M]` set
  (so a later `applyChange` does not open the mic); cough S release while M is muted,
  or after a device switch or other event already cleared `held[S]`, is not gated and
  changes nothing, while S release with `held[S]` set and M unmuted is gated and
  latches `m.muted[c] = true` (saved); a cough ended by disconnect, release, device
  switch or stop stays ungated (INPUT-07). An unplug error (`ErrNotConnected`,
  `ENODEV`, `EOF`) on the direct M-on write is not an LED fault (no latch, no
  `LED output is failing` log): an opening M press is dropped entirely (the microphone
  stays muted, no saved mute, no warning, no rejection feedback, the press never
  reaches the mixer); a cough S release and reload columns with no ordinary rejection
  go on as for a disconnected controller; no further direct write is made in that
  attempt, and ordinary rejections collected before it are kept. Gated
  config-reload opens latch `m.muted[c] = true` only while connected and owned and only
  for microphones on a slider column after the reload (disconnected/released reloads
  and microphones removed or moved to a knob behave as today). Mute, `hold_to_talk`
  re-mute, app/output controls, volume moves, solo, standalone S `talk_over`, guard
  defence and `AudioSnapshot` recovery never wait on MIDI.
- **Disconnect, release, unplug windows:** disconnect supersedes immediately (before or
  after 2 s) with no 5 s grace; `rawmidi.ErrNotConnected` and `ENODEV`/`EOF` in the
  unplug windows do not open a fault; release clears/suppresses with no tray condition;
  `ledsOff()` bypasses `Draw()`.
- **Tray coexistence and non-faults:** with `Problem` active, the icon stays red
  (`NeedsAttention`); `led_output_failing` sorts above `reload_rejected`; `ToolTip`
  lists all current lines. No warning for LED mode `"Internal"`, a broken LED, a
  controller that accepts writes and hangs, or normal 2 ms / 100 ms pacing.

## Desktop and hardware trials — NOT RUN

Neither desktop trials nor hardware trials have been run for this record: KDE Plasma
hover with multiple tooltip lines, GNOME AppIndicator (no tooltip per README; menu-less
item support unconfirmed), GNOME Shell's `NotificationClosed` behaviour when an expired
normal-urgency banner moves to the message list (whether D4's repeat fires after
expiry; owner decision if confirmed), and bare GNOME (no tray) belong to the
pre-`0.4.0` trials (#116) alongside ADR 0052 and ADR 0053. No trial on real controller
hardware forcing an LED write fault has been run, and nobody has observed this fault on
real hardware as far as we know.

## Consequences

- A sustained detected LED write fault (2 s without a complete frame) surfaces together
  as a normal-urgency, dismissible desktop warning (ADR 0052) and a sticky `Warning`
  tray line after `controller_missing` and before `reload_rejected` (ADR 0053), fed by
  one service-owned due state so both surfaces always agree.
- Deliberate microphone opens are protected immediately per press (Option A + cough
  model A1), and a user whose press is rejected after the popup closed or expired gets
  one explanatory repeat popup per fault (relying on `NotificationClosed`; possible
  GNOME Shell limit checked in the GNOME trial, owner decision if confirmed).
- Neither surface depends on the other; `led_failed` and the rejected-open warning
  remain the always-on log record.
- Documented limits stay explicit everywhere the warning is specified: Apptrol detects
  only OS write acceptance (not LED mode `"Internal"`, a broken LED, or a controller
  that accepts writes and hangs), and outside unmutes in `mode = "mute"` follow
  MUTE-07.
- Implemented in Phase 1.7 after #100, #346 and #31.
