# Release runbook: the journeys

The linear order to run the manual test cases of one release in, batched into passes so
the tester switches fixtures, tones and users as few times as possible ([ADR 0031](../adr/0031-manual-test-cases-as-docs.md),
point 7). This file is an index only: the steps of each case live in its
[area file](cases/README.md), and this page never repeats them.

```text
Pass 0  pre-flight, zero hardware     ─► Pass 1  controller, core audio, state, mic
                                        ─► Pass 2  outputs (virtual, then real)
                                        ─► Pass 3  media players & Phase 1.7 LEDs and on-screen display
                                        ─► Pass 4  one combined session pass
                                        ─► Pass 5  exploratory session + --restore
```

How to run a case (apply its fixture, do its `**Do**` steps, read its `**Auto-check**`,
write the result in the run record) is in
[Running the release tests](how-to-run-release-tests.md); the case format is in
[Test cases](cases/README.md). Fixtures are applied with
`apply-fixture.sh <fixture> [--tone a|b|both|off]` and undone with `apply-fixture.sh --restore`
([apply-fixture.sh](apply-fixture.sh)); `release-helper.sh mark` / `check` bracket the
steps whose log a case quotes ([release-helper.sh](release-helper.sh)).

A **MINOR** release runs every pass below. A **PATCH** release runs Pass 0 for
its selected cases, the live launcher check in Pass 4, and the
[smoke set](#the-patch-smoke-set) plus the cases whose `Covers:` names a requirement
changed since the last release ([ADR 0032](../adr/0032-patch-releases-test-what-changed.md));
the run record's *Scope* row says which. `Scope: dev-tooling` cases
([TC-QA-005](cases/qa.md#tc-qa-005--ci-summarizes-only-this-attempts-systemd-results),
[TC-QA-006](cases/qa.md#tc-qa-006--make-test-clean-removes-kept-failed-runs-including-files-of-other-user-ids),
[TC-QA-007](cases/qa.md#tc-qa-007--make-test-systemd-runsn-repeats-the-check-in-one-call),
[TC-QA-009](cases/qa.md#tc-qa-009--opencode-applies-the-repositorys-permission-file))
run only when their listed trigger files changed since the last release.

## Pass 0 — Automated evidence and pre-flight (zero hardware)

Collect evidence for the selected cases before touching the controller. Record the
command or CI job, full candidate SHA, and result. Use the case files' test names
to identify the evidence. See [Recording automated evidence](how-to-run-release-tests.md#recording-automated-evidence)
for what to do when a required check did not run.

- [ ] **Local source tests** — `make check` includes the ordinary Go tests. Record
  cases such as [TC-INPUT-004 and TC-INPUT-006](cases/input.md),
  [TC-OUT-004](cases/out.md#tc-out-004--several-matching-outputs-the-first-by-name-with-a-warning)
  and the unit-test portions of the D-Bus cases below.
- [ ] **Private D-Bus tests** — `make test-desktop` checks TC-MEDIA-004 and
  TC-MEDIA-005 and the D-Bus portions of TC-MEDIA-007, TC-MEDIA-008, TC-LAUNCH-003
  and TC-OSD-005. It also exercises tray watchers and fake logind. Check the real
  tray icons, notifications and lock screen in their manual passes.
- [ ] **PipeWire integration** — Use verified headless CI results for the selected
  cases. A local `make test-audio` run uses the tester's running audio server;
  agents need the owner's live-setup grant. Record which tests ran.
- [ ] **CI evidence** — A Test job on the exact candidate SHA can supply both the
  ordinary Go test and private D-Bus results above, plus the headless PipeWire
  tests. Check which tests ran, especially where a scenario can skip at runtime.
  The tag workflow's ordinary Go test step leaves integration tests off.
  Record Packaging and Systemd in containers evidence separately.
- [ ] **Rootless containers** — For selected QA cases, `make test-systemd` checks Status and limits for
  [TC-QA-003](cases/qa.md#tc-qa-003--rootless-systemd-reports-each-status-transition);
  run its sample recipe and check its audit and cleanup steps as listed in the case.
  `make snapshot` followed by `make test-install` checks apt, dnf and the installed
  Status lines for [TC-QA-004](cases/qa.md#tc-qa-004--the-packages-install-with-apt-and-dnf-and-start-with-the-status-line).
  Record each distro's result and follow the case for the package rejection checks.
  The install target uses snapshots built from that checkout's commit.
- [ ] **Installed-candidate preflight** — Run `docs/testing/release-helper.sh preflight`
  with `--deb <path>` if testing a Debian package. Record the `SUMMARY` and relevant
  `PASS` and `FAIL` lines, and record skips as `NOT RUN`. If the Debian artifact
  is missing, record lintian as `NOT RUN` too. Preflight supplies evidence for parts of
  [TC-SVC-002](cases/svc.md#tc-svc-002--the-unit-has-apptrols-summary-as-its-title-and-still-starts-at-once),
  [TC-CFG-008](cases/cfg.md#tc-cfg-008--output-selectors-appear-in-the-installed-command)
  and [TC-NFR-001](cases/nfr.md#tc-nfr-001--the-debian-package-includes-descriptive-text-copyright-and-licenses).
  See [Preflight boundaries](how-to-run-release-tests.md#preflight-boundaries).
- [ ] **Real launcher integration** — Record its result during [Pass 4](#pass-4--one-combined-session-pass-status-launchers-lock-screen-suspend--switch-user)
  on every release run, including PATCH runs with no other selected Pass 4 cases.

## Pass 1 — Controller, core audio, mute, solo, state & mic

One fixture family at a time; switch tones with `apply-fixture.sh --tone …` between cases
instead of re-applying the fixture.

| Order | Case | Fixture |
|---|---|---|
| 1 | [TC-HW-001](cases/hw.md#tc-hw-001--every-control-and-led-answers-in-apptrol-test) | `minimal` |
| 2 | [TC-HW-002](cases/hw.md#tc-hw-002--the-controller-connects-on-plug-in-and-restores-its-leds-after-a-replug) | `minimal` |
| 3 | [TC-CTRL-001](cases/ctrl.md#tc-ctrl-001--sliders-and-knobs-set-volume-keep-priority-over-the-desktop-mixer-and-ignore-unassigned-controls) | `two-apps --tone a`, then `full-layout --tone both` for the knob |
| 4 | [TC-MUTE-001](cases/mute.md#tc-mute-001--m-mutes-and-unmutes-an-app-and-apptrol-follows-outside-mutes) | `two-apps --tone a`, then `full-layout --tone a` for the mic |
| 5 | [TC-SOLO-001](cases/solo.md#tc-solo-001--s-solos-one-app-moves-ends-without-unmuting-user-muted-apps-and-leaves-the-mic-alone) | `two-apps --tone both`, then `full-layout --tone both` for the mic |
| 6 | [TC-SOLO-002](cases/solo.md#tc-solo-002--a-closed-soloed-app-is-visible-on-s-and-in-the-log-after-a-restart) | `two-apps --tone b` |
| 7 | [TC-SOLO-003](cases/solo.md#tc-solo-003--s-ignores-short-pauses-and-blinks-during-a-lasting-pause) | `two-apps` + interactive tone A |
| 8 | [TC-STATE-001](cases/state.md#tc-state-001--reload-invalid-config-protection-saved-mutesolo-pipewire-restart-and-the-log-format-hold-together) | `two-apps --tone both` (edited in place; `full-layout` for the log file) |
| 9 | [TC-CTRL-002](cases/ctrl.md#tc-ctrl-002--max_volume--150-amplifies-smoothly-above-100-) | `two-apps --tone a` (hearing safety) |
| 10 | [TC-CFG-002](cases/cfg.md#tc-cfg-002--an-input-in-the-old-form-still-loads-with-a-warning-naming-its-table) | `old-input-form` |
| 11 | [TC-CFG-003](cases/cfg.md#tc-cfg-003--an-input-in-its-own-table-loads-without-a-warning) | `full-layout` |
| 12 | [TC-CFG-008](cases/cfg.md#tc-cfg-008--output-selectors-appear-in-the-installed-command) (live part) | `outputs-table` |
| 13 | [TC-INPUT-003](cases/input.md#tc-input-003--microphone-column-leds-mute-cough-hold-to-talk-talk-over-and-unplug-safety) | `full-layout --tone both` |
| 14 | [TC-INPUT-001](cases/input.md#tc-input-001--default-microphone-saved-mute-cough-and-ownership) | `input-default` |
| 15 | [TC-INPUT-002](cases/input.md#tc-input-002--a-held-m-cannot-open-the-new-default-microphone) | `input-default-hold --tone a` |

## Pass 2 — Outputs (virtual, then real speakers/headphones)

The virtual test output (`apptrol-test-mic-sink` and friends) first; the real
speakers/headphones listening pass ([TC-OUT-011](cases/out.md#tc-out-011--real-speakers-and-headphones-a-listening-pass-on-the-output-controls))
last, with its hearing-safety setup.

| Order | Case | Fixture |
|---|---|---|
| 1 | [TC-OUT-003](cases/out.md#tc-out-003--the-first-matching-control-owns-an-output) | `output-fixed` |
| 2 | [TC-OUT-006](cases/out.md#tc-out-006--output-mute-outside-changes-and-saved-state) | `output-fixed`, `output-mute` |
| 3 | [TC-OUT-007](cases/out.md#tc-out-007--ms-led-on-an-output-column-s-does-nothing) | `output-fixed` |
| 4 | [TC-OUT-008](cases/out.md#tc-out-008--the-default-output-is-followed-an-overlap-goes-to-the-first-control) | `output-default` |
| 5 | [TC-OUT-009](cases/out.md#tc-out-009--a-new-output-that-becomes-the-default-at-once-headphones-plugged-in) | `output-default-plug` |
| 6 | [TC-OUT-010](cases/out.md#tc-out-010--output-volume-keeps-channel-balance) | `output-balance` |
| 7 | [TC-OUT-011](cases/out.md#tc-out-011--real-speakers-and-headphones-a-listening-pass-on-the-output-controls) | `outputs-table` + your real outputs |

## Pass 3 — Media players & Phase 1.7 LEDs and on-screen display

The media-player cases and TC-OSD-006 need real players: a browser, a music app, VLC/Elisa
for volume steps (not Spotify, #67). TC-LED-002, TC-LED-003 and TC-OSD-001 to TC-OSD-004
need no media player; they run on their fixtures as listed.

| Order | Case | Fixture |
|---|---|---|
| 1 | [TC-MEDIA-009](cases/media.md#tc-media-009--real-media-players-transport-keys-pinned-player-r-on-browser-tabs-non-mpris-apps-restart-and-ignored-players) | `browser-player` |
| 2 | [TC-MEDIA-002](cases/media.md#tc-media-002--seeking-a-browser-video-with-the-mouse-does-not-blink-r-and-) | `browser-player` |
| 3 | [TC-MEDIA-003](cases/media.md#tc-media-003--r-on-an-output-with-a-player-list-plays-and-pauses-that-player) | `output-player` |
| 4 | [TC-MEDIA-006](cases/media.md#tc-media-006--marker-set-identifies-the-media-key-player-with-three-blinks) | `browser-player` |
| 5 | [TC-LED-002](cases/led.md#tc-led-002--without-a-valid-configuration-a-running-light-crosses-s-m-and-r) | `broken` (reloaded in place with `two-apps.toml`) |
| 6 | [TC-LED-003](cases/led.md#tc-led-003--two-seconds-without-the-audio-server-run-a-light-on-m-and-r-never-on-the-microphone) | `full-layout` |
| 7 | [TC-OSD-001](cases/osd.md#tc-osd-001--each-press-and-move-shows-one-notification-that-the-next-one-replaces) | `full-layout`, once on KDE and once on GNOME |
| 8 | [TC-OSD-002](cases/osd.md#tc-osd-002--a-locked-screen-shows-no-name) | `full-layout`, lock screen, once on KDE and once on GNOME |
| 9 | [TC-OSD-003](cases/osd.md#tc-osd-003--the-audio-warning-stays-until-the-audio-server-is-back-also-with-enabled--false) | `two-apps` |
| 10 | [TC-OSD-004](cases/osd.md#tc-osd-004--a-rejected-reload-an-invalid-configuration-and-an-unplugged-controller-share-one-notification-that-closes-when-the-problem-ends) | `two-apps`, then `broken` |
| 11 | [TC-OSD-006](cases/osd.md#tc-osd-006--play-and-pause-show-the-reported-state-inside-the-two-second-answer-window) | `browser-player` |

## Pass 4 — One combined session pass (Status, launchers, lock screen, suspend & Switch User)

Everything that needs the session, the lock screen, suspend or a second user, in one go,
so the second-user *Switch user* round-trip happens once per run (plus one quick
cancel-back check for `at_login_screen = "release"`).

- [ ] **Real launcher integration (live)** — Run `make test-launcher` using the
  tester's systemd user manager. Agents need the owner's live-setup grant. Record
  the result separately from TC-LAUNCH-005 and TC-LAUNCH-006. The target starts and
  removes harmless test units and checks LAUNCH-04, LAUNCH-07 and LAUNCH-11.

| Order | Case | Fixture / session |
|---|---|---|
| 1 | [TC-SVC-001](cases/svc.md#tc-svc-001--the-status-line-starts-with-the-version-and-says-what-apptrol-is-doing) *(non-Switch-User steps; Switch-User step runs in Order 9)* | `two-apps` |
| 2 | [TC-SVC-003](cases/svc.md#tc-svc-003--the-status-line-names-an-active-solo) | `two-apps`, tones via `--tone a` / `--tone off` |
| 3 | The KDE tray icon cases: [TC-TRAY-001](cases/tray.md#tc-tray-001--starting-on-kde-plasma-shows-the-normal-icon-with-the-tooltip-running-clicking-it-does-nothing-a-panel-restart-brings-it-back), [TC-TRAY-002](cases/tray.md#tc-tray-002--a-controller-that-is-missing-at-start-shows-the-warning-icon-only-after-5-seconds-plugging-it-in-returns-the-normal-icon), [TC-TRAY-003](cases/tray.md#tc-tray-003--unplugging-the-controller-while-apptrol-runs-shows-the-warning-icon-at-once), [TC-TRAY-004](cases/tray.md#tc-tray-004--a-rejected-configuration-reload-shows-the-warning-icon-until-a-good-reload-succeeds), [TC-TRAY-006](cases/tray.md#tc-tray-006--a-stopped-audio-server-shows-the-problem-icon-after-about-2-seconds-and-the-normal-icon-returns-when-the-server-returns), [TC-TRAY-007](cases/tray.md#tc-tray-007--with-a-problem-and-a-warning-at-once-the-tooltip-lists-the-problem-line-first), [TC-TRAY-008](cases/tray.md#tc-tray-008--the-warning-icon-and-the-problem-icon-are-told-apart-by-shape-at-the-panels-normal-icon-size-on-a-light-and-on-a-dark-theme) | `two-apps`; TC-TRAY-008 switches the desktop theme and stops the audio server, restoring both at the end |
| 4 | [TC-TRAY-005](cases/tray.md#tc-tray-005--starting-with-no-valid-configuration-shows-the-problem-icon-correcting-the-file-in-place-returns-the-normal-icon) | `broken`, corrected in place to `two-apps` |
| 5 | [TC-TRAY-010](cases/tray.md#tc-tray-010--a-watcher-restart-while-apptrol-runs-brings-the-icon-back) | `two-apps`, plasma-kded restart |
| 6 | [TC-LAUNCH-005](cases/launch.md#tc-launch-005--app-and-command-launchers-start-survive-a-service-restart-and-if_running--skip-skips-a-running-app) | `full-layout` |
| 7 | [TC-LAUNCH-006](cases/launch.md#tc-launch-006--the-lock-screen-blocks-normal-launchers-and-allows-when_locked--true) | `full-layout`, lock screen |
| 8 | [TC-LED-001](cases/led.md#tc-led-001--waking-from-suspend-or-hibernate-resends-every-led-within-5-seconds) | `full-layout`, suspend/hibernate |
| 9 | **Combined Switch-User pass:** [TC-SVC-004](cases/svc.md#tc-svc-004--one-combined-multi-user-and-login-screen-pass-switch-user-at_login_screen-and-an-optional-ssh-second-user) + [TC-MEDIA-001](cases/media.md#tc-media-001--at-the-login-screen-after-switch-user-the-media-buttons-send-nothing) + TC-SVC-001's Switch-User step + [TC-TRAY-011](cases/tray.md#tc-tray-011--switching-to-another-user-and-back-shows-no-warning-for-a-released-controller-then-the-5-second-grace) | `minimal --tone a`, second user account |
| 10 | [TC-TRAY-009](cases/tray.md#tc-tray-009--on-gnome-the-icon-with-the-appindicator-extension-and-nothing-breaks-without-it) | `minimal --tone a`, the GNOME virtual machine (mpv installed), with and without the AppIndicator extension |
| 11 | Optional: the KDE Discover GUI glance of [TC-NFR-001](cases/nfr.md#tc-nfr-001--the-debian-package-includes-descriptive-text-copyright-and-licenses) | the installed candidate |

## Pass 5 — Exploratory session (30 min) and restore

- Write the exploratory charter in the run record first, then explore 30 minutes without a
  script ([how to run](how-to-run-release-tests.md#the-exploratory-charter)).
- Finish with `docs/testing/apply-fixture.sh --restore`, write the summary, and commit the
  run record (`runs/vX.Y.Z-rcN.md`).

## The PATCH smoke set

For a PATCH release, collect Pass 0 evidence and run the live launcher check in Pass 4.
Run these four smoke cases (they replace the old H-00, H-01, H-03,
H-08 smoke set — [ADR 0032](../adr/0032-patch-releases-test-what-changed.md) point 5):

[TC-HW-001](cases/hw.md#tc-hw-001--every-control-and-led-answers-in-apptrol-test) ·
[TC-HW-002](cases/hw.md#tc-hw-002--the-controller-connects-on-plug-in-and-restores-its-leds-after-a-replug) ·
[TC-CTRL-001](cases/ctrl.md#tc-ctrl-001--sliders-and-knobs-set-volume-keep-priority-over-the-desktop-mixer-and-ignore-unassigned-controls) ·
[TC-MUTE-001](cases/mute.md#tc-mute-001--m-mutes-and-unmutes-an-app-and-apptrol-follows-outside-mutes)

plus the cases whose `Covers:` names a requirement changed since the last release, and the
exploratory session.
