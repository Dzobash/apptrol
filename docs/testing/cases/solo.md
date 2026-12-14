# Solo tests

### TC-SOLO-002 — A closed soloed app is visible on S and in the log after a restart

Covers: SOLO-02, SOLO-08, STATE-04 · Phase 1.7
Config: two-apps
Type: Manual

**Setup**
- [ ] Start Apptrol with the controller plugged in and tone B audible
- [ ] Close tone A

**Steps**
- [ ] Press S1 → tone B goes silent, S1 lights steadily, and the journal says
  `solo on an app that is not playing; every other app is silent` once with
  `apptrol.solo.app_state=not_running` and `apptrol.button=S1`
- [ ] Wait two seconds → S1 blinks
- [ ] Restart Apptrol → the saved solo still silences tone B, the same info record
  appears once without `apptrol.button`, and S1 blinks after the wait
- [ ] Start tone A → S1 becomes steady and only tone A is audible
- [ ] Press S1 → S1 goes dark and tone B is audible again

**Result:** Pass / Fail / Blocked
**Notes:**

### TC-SOLO-003 — S ignores short pauses and blinks during a lasting pause

Covers: SOLO-08 · Phase 1.7
Config: two-apps
Type: Manual

**Setup**
- [ ] Start Apptrol with the controller plugged in
- [ ] Replace the fixture's tone A with a tone in an interactive terminal so Space
  can pause and resume it. Use
  `mpv --no-config --load-scripts=no --no-video --volume=40 --audio-client-name=apptrol-test-a av://lavfi:sine=frequency=440`

**Steps**
- [ ] Pause tone A → `pactl list sink-inputs` shows `Corked: yes` for
  `apptrol-test-a`. If it does not, restart tone A with `--ao=pulse` added to the
  command, because mpv's pulse output corks the stream on pause
- [ ] Press S1 → S1 lights steadily and the silent-solo info record reports
  `apptrol.solo.app_state=paused`
- [ ] Wait two seconds → S1 blinks
- [ ] Resume tone A → S1 immediately becomes steady
- [ ] Pause tone A again → S1 stays steady at first
- [ ] Resume tone A within two seconds of pausing → S1 has stayed steady, with no
  new silent-solo info record

**Result:** Pass / Fail / Blocked
**Notes:**
