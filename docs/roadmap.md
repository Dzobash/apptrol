# Apptrol — Roadmap

Each phase ends with a tagged release. Detailed requirements live in
[requirements.md](requirements.md); decisions and their reasons in [adr/](adr/).

| Phase | Name | Topic | Version | Status |
|---|---|---|---|---|
| 0 | It's Dangerous to Go Alone! Take This. | Project setup | 0.0.1 | ✅ Done |
| 1 | Turn Down for What | Core mixer: sliders, knobs, M, S | 0.1.0 | ✅ Released 2026-09-30 |
| 1.5 | You Get a Button! And You Get a Button! | Media, launcher and column buttons | 0.2.0 | ✅ Released 2026-10-04 |
| 1.6 | These Go to Eleven | Output volume | 0.3.0 | ✅ Released 2026-11-02 |
| 1.7 | Show Me What You Got | On-screen display and LEDs | 0.4.0 | ⚪ Planned |
| 1.8 | We'll Do It Live! | OBS | 0.5.0 | ⚪ Planned |
| 1.9 | Put Your Foot Down | Multiple devices and foot pedals | 0.6.0 | ⚪ Planned |
| 1.95 | M-VAVE SMC-Mixer | Second MIDI mixer | 0.6.5 | ⚪ Planned |
| 2 | Multiverse of Madness | Layouts | 0.7.0 | ⚪ Planned |
| 3 | I'm In | Setup and tray | 0.8.0 | ⚪ Planned |
| – | Soon™ | Backlog | – | ⚪ Unscheduled |

`1.0.0` is released once Phases 1–3 are stable and the config format is frozen.

<p align="center">
  <img src="assets/photos/nanokontrol2-controls.png" alt="The controller with its controls marked by version: sliders, knobs, S and M since 0.1.0; R buttons, the transport buttons as media keys, and Marker and Record as launchers since 0.2.0; Track and Cycle for layouts planned for 0.7.0" width="800">
</p>

---

## Phase 0 — It's Dangerous to Go Alone! Take This.

*Project setup · `0.0.1` · ✅ Done*

**Goal:** everything the project needs before the first feature: repository, CI,
releases and the first decisions.

- [x] Requirements, roadmap, configuration reference, decision records
- [x] License (MIT), README, changelog, contributing guide
- [x] Git repository on GitHub (public since the first release, v0.1.0)
- [x] Go module and project skeleton (`cmd/apptrol`, `internal/…`)
- [x] Testing strategy and QA requirements ([ADR 0012](adr/0012-testing-strategy.md), [testing.md](testing.md))
- [x] CI with GitHub Actions: lint, tests (race, coverage gate, two Go versions), `govulncheck`, build
- [x] Release pipeline with GoReleaser on version tags: binaries (x86_64, arm64), .deb, .rpm, checksums ([ADR 0013](adr/0013-release-packaging.md), [releasing.md](releasing.md)); first test release `v0.0.1`
- [x] Dependabot for Go modules and GitHub Actions
- [x] Issue templates (bug report, feature request), pull request template, security policy
- [x] Logo and brand guide: SVG mark and wordmark, PNG sizes, social preview ([brand.md](brand.md), [ADR 0014](adr/0014-logo-and-visual-identity.md))

**Done when:** CI checks every push, a tagged test release (`v0.0.1`) builds binaries and
packages, and the requirements, roadmap and first ADRs are in the repository.

## Phase 1 — Turn Down for What

*Core mixer · `0.1.0` · ✅ Released 2026-09-30*

**Goal:** every app and microphone on its own slider, with mute, solo and LEDs, kept
across restarts.

Requirement areas: HW, CTRL, PRIO, MUTE, SOLO, LED, BTN, STATE, CFG, LOG, SVC, NFR, QA.
Design: [architecture.md](architecture.md), [ADR 0015](adr/0015-service-architecture.md).

- [x] Architecture and controller access decided
- [x] Read MIDI from the controller; handle plug / unplug
- [x] Connect to PipeWire (pulse protocol); track playback streams and capture devices; reconnect
- [x] Match streams and inputs against configured apps
- [x] Sliders and knobs set volume; new streams get the control's position
- [x] M (mute) and S (solo) with the agreed semantics
- [x] LED feedback, including the input-column style
- [x] State saving and restore
- [x] TOML config with layout structure, validation, automatic reload
- [x] `apptrol list`, `apptrol check`, `apptrol test`, `apptrol --version`
- [x] `max_volume` per app, up to 150 % (CTRL-03); warning for overlapping match lists (CFG-12)
- [x] Logging to journald and/or a rotating file
- [x] systemd user unit; packaged in .deb / .rpm
- [x] Interfaces and fakes for the controller and audio server (QA-06)
- [x] Tests for matching, mute/solo logic, config validation and state handling, named after requirement IDs (QA-07)
- [x] Fuzz tests for config parsing and MIDI decoding, run briefly in CI (QA-08)
- [x] Integration tests against headless PipeWire in CI (QA-09)
- [x] Raise the coverage minimum as code grows (QA-04): 75 %
- [x] Manual hardware checklist completed ([testing.md](testing.md), QA-12): release candidates rc1 to rc3

**Done when:** all Phase 1 MUST requirements are met, and the hardware checklist passes on
an installed release candidate. (The original goal of a week as the only volume control
was dropped: three release candidates were tested on hardware and daily use showed no
problems. Anything found later ships as a patch release, `0.1.x`.)

## Phase 1.5 — You Get a Button! And You Get a Button!

*Media, launcher and column buttons · `0.2.0` · ✅ Released 2026-10-04*

**Goal:** every button except the layout buttons gets a function.

Requirement areas: DESK, MEDIA, LAUNCH, INPUT; CFG-13 to CFG-17, LOG-15, LOG-16, LED-09.
Design: [ADR 0017](adr/0017-desktop-services-over-dbus.md), [ADR 0018](adr/0018-media-players-through-mpris.md), [ADR 0019](adr/0019-launcher-and-column-buttons.md), [ADR 0020](adr/0020-microphone-column-buttons.md), [ADR 0022](adr/0022-launcher-command-safety.md), [ADR 0023](adr/0023-leds-after-resume-from-sleep.md), [ADR 0024](adr/0024-launchers-only-when-unlocked.md).

- [x] Decision records (ADR 0017–0019), requirements and hardware checklist (H-23 to H-42)
- [x] D-Bus connection in the service, following the media players (DESK-01 to DESK-03, MEDIA-01; also used by Phases 1.7 and 3)
- [x] ◀◀ ▶▶ ■ ▶ via MPRIS; most recent player by default, optionally pinned; ▶ lit while it plays
- [x] Record (●) and the Marker buttons start apps (desktop ID or command), each in its own systemd unit; already-running behaviour configurable
- [x] `apptrol list apps [search]` shows desktop IDs; `apptrol check` warns about unknown ones
- [x] R on an app column: play / pause that app (MPRIS), LED lit while it plays
- [x] R can be overridden per column as a launcher; launchers and overrides set per layout
- [x] Button configuration per layout, checked on load (CFG-13 to CFG-17)
- [x] M on an input column: mute (toggle) or hold-to-talk, optionally turning apps down while you talk
- [x] S on an input column: hold to mute (cough), or hold to turn apps down (talk-over)
- [x] `--log-level` flag for one run (LOG-16)
- [x] LEDs are sent again after the computer wakes from sleep, told by logind (LED-09)
- [x] Launchers start nothing while the screen is locked, unless set to `when_locked`; presses at the lock screen are logged as warnings (LAUNCH-13 to LAUNCH-15)

**Done when:** all Phase 1.5 MUST requirements are met, and the full hardware checklist
passes on an installed release candidate.

## Phase 1.6 — These Go to Eleven

*Output volume · `0.3.0` · ✅ Released 2026-11-02*

**Goal:** control whole outputs (speakers, headphones), not only apps.

Output volume added on 2026-10-07 (#85, #86). Split from the on-screen display on
2026-10-15: output volume is fully designed and needs no other desktop to test, while the
on-screen display still needs a trial on GNOME. The on-screen display moved to Phase 1.7.

- [x] Decision records for separate configuration tables and output volume ([ADR 0026](adr/0026-separate-tables-for-apps-inputs-outputs.md), [ADR 0027](adr/0027-output-volume.md))
- [x] Separate tables `[apps]`, `[inputs]`, `[outputs]`; the old `type = "input"` still read with a warning until 1.0 (CFG-18 to CFG-22, #86). Fixed outputs (`match`) reach the mixer since #85's first step, outputs with `device = "default"` since its last ([ADR 0038](adr/0038-default-output-follows-the-server.md)).
- [x] Output volume on a slider or knob: a fixed device, or the system's default output; M and R on output columns, no solo ([ADR 0036](adr/0036-no-solo-on-outputs.md)); outputs in `apptrol list` (OUT-01 to OUT-13, #85)
  Fixed output volume and M are implemented; overlapping matches use the first
  control (ADR 0035). A mute the server restores on a device that just appeared is
  set back (#177). M's LED is lit while an output is muted; outputs have no solo (ADR 0036,
  PR 2c). `device = "default"` follows the system's default output; when it is a
  fixed output's device too, the first control owns it ([ADR 0038](adr/0038-default-output-follows-the-server.md),
  PR 3a). A device that becomes the default as it appears (headphones plugged in)
  gets the control's mute defended, and an earlier owner's volume is no longer
  defended on it (ADR 0038 note of 2026-10-26, PR 3b, [TC-OUT-009](testing/cases/out.md)).
- [x] Decide output channel balance: always preserve it, loudest channel follows the
  control, inputs and apps unchanged (OUT-14 to OUT-16,
  [ADR 0039](adr/0039-output-volume-keeps-channel-balance.md), #156).
- [x] Implement and test output balance before v0.3.0-rc1, including zero volume,
  surround and balanced guard retries ([TC-OUT-010](testing/cases/out.md#tc-out-010--output-volume-keeps-channel-balance), #156).
- [x] Decision record for three screen states: locked, switched away, logged out ([ADR 0030](adr/0030-three-screen-states.md))
- [x] At the login screen after *Switch user*, the media buttons and R send nothing; each press is logged as a warning (ADR 0030, #60)
- [x] `systemctl --user status apptrol` shows a Status line: the version, then the state; the unit's title is Apptrol's summary (SVC-13, [ADR 0007](adr/0007-systemd-user-service.md), [TC-SVC-001](testing/cases/svc.md), #99)
- [x] The Status line names an active app solo, also when the app is not playing or the controller is away (SVC-13, [TC-SVC-003](testing/cases/svc.md#tc-svc-003--the-status-line-names-an-active-solo), #168). The blinking S and extra solo logs remain in #101.
- [x] Rootless container runner and local Status checks on Ubuntu and Fedora (QA-16,
  [ADR 0034](adr/0034-containers-through-one-script.md), [container cases](testing/cases/qa.md), #170)
- [x] Run those container checks in CI (#171)
- [x] Show this CI attempt's per-distro result and time in the job summary (QA-16, [TC-QA-005](testing/cases/qa.md#tc-qa-005--ci-summarizes-only-this-attempts-systemd-results), #196)
- [x] Install the snapshot `.deb` with `apt` and the `.rpm` with `dnf` in the containers and check the Status line (QA-17, [TC-QA-004](testing/cases/qa.md), #172, #116)
- [x] `make test-clean` removes the folders and logs that failed container runs keep (QA-18, [TC-QA-006](testing/cases/qa.md), #195)
- [x] Require the container check, once each distro has its evidence: `make test-systemd RUNS=<n>` collects 300 runs per distro in one call, 8 at once (QA-16, [TC-QA-007](testing/cases/qa.md), PR #207, #172)
- [x] Validate the Debian DEP-5 copyright file and record Discover's license display on a release candidate ([TC-NFR-001](testing/cases/nfr.md), NFR-09, #97): passed on v0.3.0-rc1; Discover still shows the license of a local deb as `Unknown` (#97)

**Done when:** all Phase 1.6 MUST requirements are met, configurations in the old form
still load with a warning, and the hardware checklist, including the new output rows,
passes on an installed release candidate.

**Unreleased follow-up after 0.3.0:** inputs follow the server's default microphone, using
the same selector and ownership rule as outputs. Switching ends held states;
hold-to-talk needs a fresh press (INPUT-09, CFG-20, #221,
[input cases](testing/cases/input.md)). The installed-candidate checks are pending.

## Phase 1.7 — Show Me What You Got

*On-screen display and LEDs · `0.4.0` · ⚪ Planned*

**Goal:** see every change on screen, and let the LEDs say more than on and off.

Split from Phase 1.5 on 2026-10-02, and from output volume on 2026-10-15: the on-screen
display differs per desktop and needs a trial on GNOME first (#116).

- [ ] Trial: on-screen display and tray icon on KDE and GNOME, before the `0.4.0` release ([ADR 0052](adr/0052-on-screen-display.md), accepted 2026-12-19; the tray icon's check from ADR 0053)
- [x] Unreleased: on-screen feedback: a desktop notification by default. KDE's native volume OSD is no longer an opt-in of `0.4.0`; it is planned for a later release ([#31](https://github.com/Dzobash/apptrol/issues/31), [ADR 0052, simple version of 2026-12-27](adr/0052-on-screen-display.md#2026-12-27-simple-version))
- [x] Unreleased: config switch `[osd] enabled` to turn on-screen feedback off (OSD-05, [ADR 0052](adr/0052-on-screen-display.md))
- [x] Unreleased: desktop notifications when something needs attention: a rejected reload, no valid configuration and an unplugged controller share the fourth problem box, with the tray's texts and priority ([ADR 0021](adr/0021-no-desktop-gui.md), [ADR 0052, fourth-box decision](adr/0052-on-screen-display.md#2026-12-27-a-fourth-box-for-the-other-problems-owners-decision)). The audio and LED warnings keep their own boxes (OSD-20, OSD-27)
- [x] Unreleased: status tray icon: OK, Warning (controller missing, LED output failing, reload rejected) and Problem (audio server gone, no valid configuration); no menu ([#346](https://github.com/Dzobash/apptrol/issues/346), [ADR 0053](adr/0053-status-tray-icon.md), [ADR 0054](adr/0054-led-write-fault-warning-and-tray-line.md))
- [x] Unreleased: detected LED write fault and microphone open gate: after 2 s without a complete LED frame, a normal-urgency desktop warning (at most one repeat on a rejected microphone open after it is gone) and a Warning tray line; deliberate microphone opens gated immediately on a direct M-on write ([#371](https://github.com/Dzobash/apptrol/issues/371), [ADR 0054](adr/0054-led-write-fault-warning-and-tray-line.md))
- [x] Decision record for the LED language: steady, blinking by itself, blinking on request, per screen state ([ADR 0051](adr/0051-the-controllers-led-language.md), accepted 2026-12-13)
- [x] Unreleased: LEDs show problems, solo on a silent app, and the media keys' column ([#100](https://github.com/Dzobash/apptrol/issues/100), [#101](https://github.com/Dzobash/apptrol/issues/101), [#103](https://github.com/Dzobash/apptrol/issues/103), [ADR 0051](adr/0051-the-controllers-led-language.md)); the service menu ([#108](https://github.com/Dzobash/apptrol/issues/108)) moved to Phase 2 (0.7.0)
- [x] Unreleased: R plays and pauses a player that plays into its own output: `player` on outputs, also for `[media] player` ([#231](https://github.com/Dzobash/apptrol/issues/231), [ADR 0045](adr/0045-a-player-list-on-outputs.md))
- [x] Media players: every player name of one program is followed, and a player that is ready a moment after taking its name is found (MEDIA-01, [#254](https://github.com/Dzobash/apptrol/issues/254), [ADR 0018](adr/0018-media-players-through-mpris.md), [media cases](testing/cases/media.md))

**Done when:** all Phase 1.7 MUST requirements are met, volume and mute changes show on
KDE and as a notification on GNOME, the tray icon shows its three levels on KDE (and on
GNOME with the AppIndicator extension, or its limit is recorded), the LED language is
decided and built, and the hardware checklist passes on an installed release candidate.

## Phase 1.8 — We'll Do It Live!

*OBS · `0.5.0` · ⚪ Planned*

**Goal:** control OBS from the controller: start and stop recording and streaming, see on
the LEDs whether OBS records or is live, and put OBS's audio sources on faders.

Planned on 2026-10-31 ([#216](https://github.com/Dzobash/apptrol/issues/216)). Apptrol
talks to OBS's built-in WebSocket server (obs-websocket v5), so no OBS plugin is needed.
OBS targets do not depend on layouts; only Cycle's pinned layout does, and comes
with Phase 2. The security base comes first, then the features, one PR each:

```
security base                 features
  #209 network  ─┐              #211 transport buttons
  #210 secrets  ─┴──────────→   #212 OBS record and stream  (uses #100's LED patterns)
                                #213 OBS audio sources on faders
```

- [ ] Network: outgoing connections only, to hosts in a `[network] allow` list (`localhost` too); when TLS is required; a rule for choosing dependencies; `govulncheck` every week in CI (ADR 0041, [#209](https://github.com/Dzobash/apptrol/issues/209))
- [ ] Secrets: the OBS password in the keyring (Secret Service) or a password file only its owner can read (`0600`); `apptrol secret set` / `delete` (ADR 0042, [#210](https://github.com/Dzobash/apptrol/issues/210))
- [ ] Transport buttons (◀◀ ▶▶ ■ ▶) can be configured; media keys stay the default ([#211](https://github.com/Dzobash/apptrol/issues/211))
- [ ] OBS record and stream: ● starts and stops recording, lit while OBS records or streams; ▶ starts the stream, ■ stops it after a hold (3 s by default); nothing starts or stops while the screen is locked; OBS offline shown with an LED pattern from [#100](https://github.com/Dzobash/apptrol/issues/100) (ADR 0043, [#212](https://github.com/Dzobash/apptrol/issues/212))
- [ ] OBS audio sources on faders; M blinks while the fader is not at OBS's level (SHOULD, [#213](https://github.com/Dzobash/apptrol/issues/213))
- [ ] Finishes recording control beyond starting an app ([#62](https://github.com/Dzobash/apptrol/issues/62))
- [ ] Show microphone button states and hints, e.g. "cough has no use with hold-to-talk: release M to mute" (moved from Phase 1.7 on 2026-12-28, [#399](https://github.com/Dzobash/apptrol/issues/399), ADR 0020)

**Done when:** all Phase 1.8 MUST requirements are met, recording and streaming start
and stop from the controller and REC shows their state against a real OBS, Apptrol
connects only to allowed hosts and keeps the OBS password out of `config.toml`, a
microphone button that has no effect in the current mode shows a short on-screen hint,
and the hardware checklist passes on an installed release candidate.

## Phase 1.9 — Put Your Foot Down

*Multiple devices and foot pedals · `0.6.0` · ⚪ Planned*

**Goal:** run several input devices at the same time, e.g. the nanoKONTROL2 and a foot
pedal next to it, so hold-to-talk, cough or play/pause work with the foot.

Planned on 2026-11-14 ([#245](https://github.com/Dzobash/apptrol/issues/245)). The
pedals reuse the actions of Phase 1.8's configurable transport buttons
([#211](https://github.com/Dzobash/apptrol/issues/211)). New devices come before
layouts, so that each one is tested without layouts in the way. The Elgato Stream Deck
Pedal is a USB HID device, read in pure Go; the M-VAVE Chocolate Plus speaks MIDI. One
PR each, in this order:

```
ADR 0047             the pedal as a HID device, multiple devices in the service
#243 pedal reader    find the pedal, read it, apptrol test shows presses  (no behaviour)
#242 devices         the service runs any number; each connects and disconnects on its own
#242 guard           unplugging one device ends only its own held states  (own PR)
#243 pedal config    pedal_left / pedal_middle / pedal_right with #211's actions
#244 Chocolate Plus  a profile for its four switches, once the device arrives
```

- [ ] Decision record for the pedal as a HID device and multiple devices in the service, including two devices of the same kind and pedal jobs per layout or once for all (ADR 0047)
- [ ] Multiple input devices at the same time, with no fixed limit: each connects and disconnects on its own, and the Status line and the logs name the device ([#242](https://github.com/Dzobash/apptrol/issues/242))
- [ ] Unplugging one device ends only the held states it started; a pedal still down when its device comes back needs a fresh press (own PR, [#242](https://github.com/Dzobash/apptrol/issues/242))
- [ ] Stream Deck Pedal: found by its USB ID, read through hidraw, presses shown in `apptrol test`; a udev rule for older systems in the install guide ([#243](https://github.com/Dzobash/apptrol/issues/243))
- [ ] `pedal_left`, `pedal_middle` and `pedal_right` with the actions of [#211](https://github.com/Dzobash/apptrol/issues/211); a pedal does nothing until it is configured ([#243](https://github.com/Dzobash/apptrol/issues/243))
- [ ] M-VAVE Chocolate Plus: a controller profile for its four switches, once the device is checked ([#244](https://github.com/Dzobash/apptrol/issues/244))
- [ ] Takes the "two at once" part of [#64](https://github.com/Dzobash/apptrol/issues/64) before 1.0; the M-VAVE SMC-Mixer is planned for `0.6.5` (Phase 1.95, [#387](https://github.com/Dzobash/apptrol/issues/387)); support for further MIDI controllers stays in Soon™

**Done when:** all Phase 1.9 MUST requirements are met, the nanoKONTROL2 and the Stream
Deck Pedal (and the Chocolate Plus) work at the same time, unplugging one device ends
only its own held states, the pedals do what the config says and nothing when they are
not configured, and the hardware checklist passes on an installed release candidate.

## Phase 1.95 — M-VAVE SMC-Mixer

*M-VAVE SMC-Mixer · `0.6.5` · ⚪ Planned*

**Goal:** a second mixer with 8 faders, knobs and buttons, next to the nanoKONTROL2 or
instead of it.

Planned on 2026-12-27 ([#387](https://github.com/Dzobash/apptrol/issues/387)). First
check the device: what the faders, knobs and buttons send, whether the computer can set
its lights, and whether it works over USB without its app. As far as known (not yet
checked), it speaks the Mackie Control protocol: faders send pitch bend, buttons send
notes. That needs a second MIDI decoder as well as a controller profile. It builds on
support for several devices at once ([#242](https://github.com/Dzobash/apptrol/issues/242), Phase 1.9).

- [ ] Check what the faders, knobs and buttons send
- [ ] Check whether the computer can set its lights
- [ ] Check whether it works over USB without its app
- [ ] Add a second MIDI decoder and a controller profile

**Done when:** the device checks are done, the SMC-Mixer works next to the nanoKONTROL2
or instead of it, and the hardware checklist passes on an installed release candidate.

## Phase 2 — Multiverse of Madness

*Layouts · `0.7.0` · ⚪ Planned*

**Goal:** several sets of assignments (e.g. *Work*, *Gaming*), switched from the
controller.

```
◀ Track ▶       step to the previous / next layout
Cycle (alone)   switch to the pinned layout (set in the config), Cycle LED lit;
                press again: back to the previous unpinned layout
```

- [ ] Multiple layouts with their own assignments and saved state
- [ ] Switch behaviour per layout: fixed value (with per-control overrides), last values, carry over
- [ ] Pick-up after a switch; blinking M LED while a control is waiting
- [ ] Track ◀ / ▶ to step through layouts
- [ ] A service menu, moved from Phase 1.7 because layouts need the same button tracking and transport LEDs ([#108](https://github.com/Dzobash/apptrol/issues/108))
- [ ] A pinned layout, named in the config (e.g. `pinned = "Stream"`): Cycle tapped alone switches to it, Cycle LED lit while it is active; pressing Cycle again returns to the previous unpinned layout. (Cycle + S / M / R to jump to a layout was dropped on 2026-10-31, [#216](https://github.com/Dzobash/apptrol/issues/216).)
- [ ] Optional automatic switching by running application
- [ ] Resolve open question Q-1

**Done when:** layouts step with Track ◀ / ▶, Cycle switches to the pinned layout and
back, each layout brings back its own positions, mutes and solo, pick-up works with a
blinking M LED, Q-1 is decided, and the hardware checklist passes on an installed
release candidate.

## Phase 3 — I'm In

*Setup and tray · `0.8.0` · ⚪ Planned*

**Goal:** set up Apptrol without editing a file, and open it from the tray icon's menu.

No desktop GUI ([ADR 0021](adr/0021-no-desktop-gui.md)): the binary stays pure Go, and
`config.toml` stays the only place settings live.

- [ ] `apptrol setup` in the terminal (bubbletea, bubbles, huh, lipgloss): the layout as columns, apps picked from what is playing, button settings
- [ ] Save to `config.toml` keeping its comments and layout (Q-6)
- [ ] Tests without a terminal (teatest); a GIF of the setup in the README (vhs)
- [ ] Menu for the tray icon: *Open configuration*, *Show log*, *Set up…* (the status icon ships in 0.4.0, [ADR 0053](adr/0053-status-tray-icon.md))

**Done when:** a layout can be set up completely in `apptrol setup`, saving keeps the
file's comments, the tray icon's menu works on KDE, and the hardware checklist passes on
an installed release candidate.

## Soon™

*Backlog · unscheduled*

**Goal:** ideas worth keeping that have no release yet.

- A Home Assistant adapter ([#214](https://github.com/Dzobash/apptrol/issues/214))
- Mute and deafen in Discord through its RPC; needs Discord's approval first ([#215](https://github.com/Dzobash/apptrol/issues/215))
- Read the controller's LED mode over SysEx and warn only when it is "Internal" (see HW-03) ([#63](https://github.com/Dzobash/apptrol/issues/63))
- Support for further MIDI controllers; the M-VAVE SMC-Mixer is planned for `0.6.5` (Phase 1.95, [#387](https://github.com/Dzobash/apptrol/issues/387)); multiple devices at once come earlier, in Phase 1.9 ([#64](https://github.com/Dzobash/apptrol/issues/64))
- Native journald protocol for structured log fields (Q-5) ([#65](https://github.com/Dzobash/apptrol/issues/65))
- Man page and shell completions (bash, zsh, fish) in the packages, written without a command-line framework (ADR 0021) ([#66](https://github.com/Dzobash/apptrol/issues/66))

---

## Out of roadmap

Ideas that were dropped or will not be done, and why.

| Idea | Why not | Decided in |
|---|---|---|
| A desktop GUI program | Needs cgo, and would keep settings in a second place; `apptrol setup` and the tray icon replace it | [ADR 0021](adr/0021-no-desktop-gui.md) |
| Moving an app to another output with R | R plays or pauses its app, or starts an app; no press is left for it | [#61](https://github.com/Dzobash/apptrol/issues/61) |
| Apptrol as a virtual keyboard | Launchers already cover it: a desktop shortcut by its name, an app's own switch, or ydotool | [config.md](config.md#a-button-as-a-key-or-shortcut) |
| Hold-to-talk for apps started by a launcher (e.g. voice typing) | Such apps only offer "toggle" from outside; one lost release would leave them recording | [config.md](config.md#a-button-as-a-key-or-shortcut) |
| An LED mark or blinking on output columns | More complicated than it is worth; output columns light like app columns | [ADR 0027](adr/0027-output-volume.md) |
| Cycle + S / M / R to jump to a layout (up to 24) | Cycle tapped alone switches to one pinned layout and back instead; Track ◀ / ▶ step through the rest. Simpler to remember | [#216](https://github.com/Dzobash/apptrol/issues/216) |
| A microphone "bleep" and other audio effects | Audio effects and routing are out of scope | [requirements §2.3](requirements.md#23-never-in-scope) |
| Windows and macOS | Apptrol is built on PipeWire, systemd and Linux's MIDI devices | [requirements §2.3](requirements.md#23-never-in-scope) |
| Replacing an audio interface's own software | Apptrol works next to it, e.g. next to the GoXLR utility | [requirements §2.3](requirements.md#23-never-in-scope) |

## How this roadmap changes

- Phases are delivered **in order**; each ends with a tagged release. Before `1.0.0`, a
  phase raises the minor version ([releasing.md](releasing.md)).
- The roadmap changes **through pull requests**, like the code; the decisions behind a
  change are recorded in an [ADR](adr/).
- New ideas start as an **issue**. Without a planned release they get the label
  `backlog` and are listed under *Soon™*.
- Each release, a patch too, has a **milestone** on GitHub, `<version> — <phase name>`,
  that shows what is left in it; this roadmap keeps the why and the order, and a change
  to it matches the milestones and their issues in the same step
  ([CONTRIBUTING › Milestones](https://github.com/Dzobash/apptrol/blob/main/CONTRIBUTING.md#milestones)).
- Dropped ideas are **closed as *not planned*** with the reason, removed from the phases
  and listed under *Out of roadmap*
  ([CONTRIBUTING › Issues](https://github.com/Dzobash/apptrol/blob/main/CONTRIBUTING.md#issues)).
- A phase is done when its **Done when** line is met. After its release, its list stays
  as it was.

## Scope

**Vision:** a hardware mixer for Linux: every app, microphone and output on a physical
fader under your fingers.

**In scope**

- Volume and mute of apps, inputs and outputs, and solo of apps, from a MIDI
  controller, the Korg nanoKONTROL2 first (outputs have no solo, ADR 0036)
- Buttons for media keys and for starting apps
- OBS from the controller: recording, streaming and its audio sources, over OBS's own
  WebSocket server
- Foot pedals next to the controller (the Stream Deck Pedal first), and multiple
  devices at the same time
- Layouts: several sets of assignments, switched from the controller
- A setup in the terminal and a tray icon
- Any Linux desktop with PipeWire (or PulseAudio) and systemd
- One pure Go binary, without C libraries

**Out of scope**

- Audio routing and effects (EQ, compression, mixing streams, a "bleep")
- Windows and macOS
- Replacing an audio interface's own software
- A desktop GUI program
- Code that needs cgo
