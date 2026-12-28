# 0049. Confirm microphone mute writes and retry refusals

- **Status:** Accepted
- **Date:** 2026-12-12

Owner decision. Requirements: INPUT-03, LED-04, MUTE-07, SVC-04, SVC-07.

## Context

The audio server can refuse a microphone mute write while keeping the connection open.
There may be no device notification or reconnect snapshot to correct the M LED or
apply the mute again. This matters when M is released in `hold_to_talk` and when
Apptrol stops.

## Decision

The service reports each input mute write's result to the mixer in action order after
the current action batch. A result for a superseded request is ignored. The owning
input's M LED stays lit during a pending mute and while a write is unconfirmed,
indicating that the microphone may be live. An accepted write or an outside change
that confirms the current setting clears the indication.

The service keeps at most one retry timer per microphone. It waits 500 ms after the
first refusal, then doubles the interval up to 8 seconds and continues at that rate
while refusals continue. A fresh request for a changed mute can be sent immediately.
When the timer fires, the mixer derives the mute from current ownership and button
state. Losing the device or changing its owner or mute mode cancels its old retry.
A missing device or server connection also leaves a write unconfirmed. The existing
removal or reconnect snapshot handles recovery in those cases (SVC-04).

The adapter records an expected PulseAudio echo only after a write is accepted. A
refused write leaves none, so a later outside change can still be recognised, and an
earlier accepted write's echo is still expected (MUTE-07). The new-device guard
retains its existing rules. When its own restore of a device's mute fails while the
server stays connected, `DeviceMuteUnconfirmed` is reported and the mixer treats it
like a refused write of the owner's current mute: M stays lit and the retry rules
above apply. Both restore paths report it: the service for a restore made on the
mixer's `KeepDevice` answer, and the adapter for a restore made on a change
notification, where a refusal no longer ends the connection. After the server
refuses a write of that mute, the guard's restore or the mixer's own write, the
guard sends it no more and leaves it to the mixer's retries, until a mute write is
accepted or no control holds the input any more. A refused restore of the volume is
logged and keeps the connection too, so a reconnect cannot send the mute before the
backoff. Under SVC-04, a reply timeout on a healthy socket now waits for a resync.
A transport failure ends the session. In either case the guard sends nothing
more until a fresh snapshot. If a
mute restore was due, it is reported as unconfirmed and waiting for the reconnect: on
a change notification the adapter sends `DeviceMuteUnconfirmed` before the session
ends, and a `KeepDevice` answered while no connection exists fails as not connected.
M stays lit without a timed retry, the final mute at shutdown covers the input, and
the resync or reconnect snapshot applies the mute again. A lost restore with no mute due, of
the volume only, lights nothing.

Confirmation here means the server accepted the write or reported the wanted
state. It does not implement the outage and read-order guarantees deferred in
ADR 0051 section 3.1. The display still says “muting…” for microphone mutes
(OSD-15). The tray reports controller and audio faults, not microphone state.

On shutdown the service reasserts the mute of each owned hold-to-talk microphone and
of each input whose mute is still unconfirmed and still wanted after held states end
(a cough ended at stop wants the microphone live). Events already queued when the
stop arrives are handled first, so a mute reported unconfirmed just then is
included. If a final input mute write fails,
it retries once immediately before closing audio. A failed final unmute, when a held
cough ends at stop, leaves the microphone muted and is logged as a warning.

| Level | Message | Attributes |
|---|---|---|
| Warn | `microphone mute unconfirmed` | Device name, requested mute, error |
| Debug | `retrying microphone mute` | Device name, requested mute |
| Info | `microphone mute confirmed` | Device name, confirmed mute |
| Debug | `retrying final microphone mute` | Device name, requested mute, error |
| Error | `final microphone mute failed; the microphone may still be live` | Device name, requested mute, error |
| Warn | `final microphone unmute failed; the microphone may stay muted` | Device name, requested mute, error |
| Info | `final microphone mute applied` | Device name |

### Alternatives considered

- Reading the actual mute back in the adapter and reporting `DeviceMuteChanged` would
  add a round trip on the failure path. The mixer would also need to tell a rejected
  write apart from a real outside change, which can change the control's saved mute.
- Treating a refused write as a lost connection would reconnect and reapply unrelated
  app and device settings. Reconnecting may leave the original refusal in place and
  repeat that work on every attempt.

## Consequences

`hold-to-talk input stays muted while Apptrol is stopped` (ADR 0020) is no longer
logged: the final mute is confirmed by `final microphone mute applied` or reported as
failed.

The mixer retains mute policy and the service owns retry timing. A microphone can
remain in its prior state while the server refuses every write, so the LED indicates
uncertainty and a failed final shutdown retry is reported explicitly. Output and
stream mute acknowledgements can be evaluated separately.
