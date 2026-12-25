# Solo tests

S on an app column solos it; pressing S again ends the solo without touching user mutes,
and the microphone is never soloed ([SOLO-01 to SOLO-05](../../requirements.md#44-solo-s)).

### TC-SOLO-001 — S solos one app, moves, ends without unmuting user-muted apps, and leaves the mic alone

Covers: SOLO-01, SOLO-02, SOLO-03, SOLO-04, SOLO-05, MUTE-04, LED-01, LED-02 · Phase 1
Config: two-apps
Type: Manual
Scope: release
Was: H-09, H-10, H-11, H-12, H-14

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone both` (tone A on slider 1, tone B
  on slider 2)
- [ ] Press S1
- [ ] With solo on slider 1, press S2, then press S2 again
- [ ] Press M2 (mute tone B), then press S1 (solo tone A), then press S1 again (end solo)
- [ ] For the microphone: apply `docs/testing/apply-fixture.sh full-layout --tone both`,
  solo slider 1, and watch the input column

**See & Hear**
- [ ] S1: only tone A is audible; S1 is lit on column 1 only; the other M LEDs are unchanged
- [ ] S2: the solo moves to column 2 (S2 lit, S1 dark), only tone B is audible
- [ ] S2 again: solo off; everything is audible except user-muted apps
- [ ] With tone B muted (M2) and solo on slider 1, ending the solo with S1: tone B stays
  muted (M2 still lit) — ending solo never unmutes a user-muted app
- [ ] Soloing an app column while the microphone is on slider 8: the mic is not affected
  (on `full-layout`, S8 and R8 stay lit and M8 stays dark under `hold_to_talk`, and the
  mic's mute state is unchanged)

**Auto-check**
- [ ] `docs/testing/release-helper.sh mark`, press S1, then S2, then S2 again, then
  `docs/testing/release-helper.sh check --expect-log '^[^"]*apptrol(\[[0-9]+\])?: (DEBUG|INFO|WARN|ERROR) solo on( [a-z.]+=|$)|(^| )msg="solo on"( |$)' --expect-log 'solo moved' --expect-log 'solo off' --stream apptrol-test-a --stream apptrol-test-b` →
  all three solo transitions are logged with their button, and the two streams report their
  mute state; the `solo on` expectation is matched on the full log message — the record at
  the start of the journal line (text format) or the message field (logfmt) — so the
  inactive-app warning cannot satisfy it (#342)

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SOLO-002 — A closed soloed app is visible on S and in the log after a restart

Covers: SOLO-02, SOLO-08, STATE-04 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps --tone b` (only tone B plays; tone A is
  not started, so the soloed app is "not playing")
- [ ] Run `release-helper.sh mark`, press S1, wait two seconds
- [ ] Run `systemctl --user restart apptrol`
- [ ] Start tone A again: `docs/testing/apply-fixture.sh --tone both`
- [ ] Press S1

**See & Hear**
- [ ] On S1: tone B goes silent and S1 lights steadily (tone A is not running yet, so
  everything is silent)
- [ ] After two seconds: S1 blinks
- [ ] After the restart: the saved solo still silences tone B, and S1 blinks after the wait
- [ ] When tone A starts: S1 becomes steady and only tone A is audible
- [ ] On the second S1: S1 goes dark and tone B is audible again

**Auto-check**
- [ ] `docs/testing/release-helper.sh check --expect-log 'solo on an app that is not playing; every other app is silent'` →
  the silent-solo record appears once per start with `apptrol.solo.app_state=not_running`,
  and again after the restart without `apptrol.button` (and `check` verifies no `ERROR`
  lines)

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SOLO-003 — S ignores short pauses and blinks during a lasting pause

Covers: SOLO-08 · Phase 1.7
Config: two-apps
Type: Manual
Scope: release

**Do**
- [ ] Apply `docs/testing/apply-fixture.sh two-apps` (silent by default)
- [ ] Replace the fixture's tone A with a tone in an interactive terminal so Space can
  pause and resume it. Use the gentle soft-rain tone A, not a sine:
  `mpv --no-config --load-scripts=no --no-video --volume=65 --af='lavfi=[lowpass=f=600]' --audio-client-name=apptrol-test-a "av://lavfi:anoisesrc=color=pink"`
- [ ] Run `release-helper.sh mark`, pause tone A with Space in its terminal
- [ ] Press S1, wait two seconds, resume tone A, pause it again, resume within two seconds

**See & Hear**
- [ ] On pause: `release-helper.sh check --stream apptrol-test-a` shows `Corked: yes`. If
  it does not, restart tone A with `--ao=pulse` added, because mpv's pulse output corks
  the stream on pause
- [ ] On S1: S1 lights steadily
- [ ] After two seconds: S1 blinks
- [ ] On resume: S1 immediately becomes steady
- [ ] On the second pause: S1 stays steady at first; resuming within two seconds keeps it
  steady, with no new silent-solo record

**Auto-check**
- [ ] `release-helper.sh check --expect-log 'solo on an app that is not playing; every other app is silent' --stream apptrol-test-a` →
  the paused-solo record reports `apptrol.solo.app_state=paused` once; the quick
  pause/resume adds none

**Result:** Pass / Fail / Blocked
**Notes:**
