# 0053. A status tray icon in 0.4.0: three levels, no menu

- **Status:** Accepted (2026-12-19)
- **Date:** 2026-12-19

Brings forward the status part of ADR 0021 point 3 from Phase 3 (`0.8.0`) to
Phase 1.7 (`0.4.0`), without the menu. Builds on ADR 0017 (one session-bus
connection, godbus, `internal/desktop`), ADR 0015 (the mixer has no clock), ADR 0014
(the mark), ADR 0051 (problems and the audio outage, LED-12) and ADR 0052 (the LED-12
warning is shown once per outage — its 2026-12-19 update lands together with this
record). Requirement IDs TRAY-01 … TRAY-07 are added to `docs/requirements.md` §4.16
with this record. The owner accepted it on 2026-12-19; the KDE and GNOME checks run
before the `0.4.0` release, and what they find changes this record by a dated note.
Tracked in [#346](https://github.com/Dzobash/apptrol/issues/346).

## Context

Apptrol's problem signals today all fade or hide:

- **Desktop notifications** (ADR 0052) show once. The owner decided on 2026-12-19
  that the LED-12 audio-outage warning, once closed, stays away until the next outage.
- **The LEDs** have no column left for the audio pattern when all eight sliders are
  microphones (LED-12), and show nothing for an unplugged controller.
- **The Status line** (`systemctl --user status apptrol`, SVC-13) is always right, but
  only someone who opens a terminal sees it.

ADR 0021 point 3 already decided a tray icon in the service — a StatusNotifierItem on
the shared session bus, pure Go, status only — but scheduled it for `0.8.0` together
with a menu and `apptrol setup`. The menu is the large part: it needs a second
protocol (`com.canonical.dbusmenu`). The status icon alone is small, and it is the
one lasting, glanceable signal.

A council of seven models (Claude Opus, GPT Sol, Gemini Neon, Mistral 5 Flash,
GLM-5.3, DeepSeek V4.1 Flash, Grok 4.7; 2026-12-19) agreed unanimously that a
status-only icon is worth doing before `0.8.0`, that the LED-12 rule must not depend
on it, and that the icon should be built into the binary. The owner then decided
three levels instead of two and the release.

**Facts checked against upstream (2026-12-19, Sources):**

1. The GNOME AppIndicator extension owns `org.kde.StatusNotifierWatcher` on
   `/StatusNotifierWatcher`; Plasma's watcher serves the same object path (its bus
   name is claimed outside the file read; the KDE trial confirms it).
2. `RegisterStatusNotifierItem` accepts an object path in both: the watcher keys the
   item on the caller's bus name plus the path, and drops it when that name leaves
   the bus. Plasma accepts it only if the item object answers.
3. The item's `Status` is `Passive`, `Active` or `NeedsAttention`. Hosts may hide a
   `Passive` item and should emphasise a `NeedsAttention` one, which shows its
   `AttentionIconName` / `AttentionIconPixmap`.
4. `IconPixmap` is `a(iiay)`: width, height and ARGB32 pixels in network byte order.
5. The GNOME AppIndicator extension does not show tooltips (its README); its
   accessible name is `AttentionAccessibleDesc` while `NeedsAttention`, else
   `IconAccessibleDesc`, falling back to the app name and `Title`. Plain GNOME Shell shows no tray icons at all, nor do
   XEmbed-only trays.
6. On Plasma the watcher runs in kded, not in the panel: a panel restart does not
   change the watcher's owner. On GNOME the watcher is part of the extension, so a
   shell restart does.

## Decision

### 1. What it is

A StatusNotifierItem exported by the service on the shared session-bus connection
(ADR 0017), at `/StatusNotifierItem`, with three interfaces:

- **`org.kde.StatusNotifierItem`** — the name Plasma and the GNOME AppIndicator
  extension call (not the spec page's `org.freedesktop.` spelling). Its signals
  `NewIcon`, `NewAttentionIcon`, `NewTitle` and `NewToolTip` carry no argument;
  `NewStatus` carries the status string.
- **`org.freedesktop.DBus.Properties`** — `Get` and `GetAll`; hosts load the item with
  `GetAll`, which returns one coherent snapshot.
- **`org.freedesktop.DBus.Introspectable`** — the watcher checks the item answers.

**No menu:** `ItemIsMenu = false`, `Menu = "/NO_DBUSMENU"` (an object path both hosts
treat as "no menu"; nothing is exported there), and `Activate`, `SecondaryActivate`,
`ContextMenu` and `Scroll` do nothing. No click action, no configuration key to turn
it off, no XEmbed fallback, no new dependency. `Category = ApplicationStatus`,
`Id = apptrol`, `IconName`, `AttentionIconName`, `OverlayIconName` and
`IconThemePath` empty, `OverlayIconPixmap` empty, `WindowId = 0`. The menu stays in
Phase 3 (ADR 0021, amended). Whether the GNOME AppIndicator extension shows a
menu-less item is confirmed in the GNOME trial; if it does not, GNOME support waits
for the Phase 3 menu — a documented limit, not a reason to add a menu now.

### 2. Three levels, by one rule: can Apptrol still do its job?

| Level | Icon | `Status` | When |
|---|---|---|---|
| **OK** | the mark | `Active` | none of the below |
| **Warning** | the amber tile with the logo and a dark "!" | `Active` | the controller is not connected and no grace runs (below); a configuration reload failed — removed, unreadable or invalid — and the previous valid configuration still runs (CFG-07, ADR 0051 §4) |
| **Problem** | the red tile with the logo and a white "×" | `NeedsAttention` | the audio outage is due (ADR 0051: the first `AudioLost`, then 2 s without an `AudioSnapshot` — the same moment as LED-12); no valid configuration is loaded (SVC-13's `waiting for a valid configuration`) |

- Problem wins over Warning. A rejected-reload warning lasts until a reload succeeds
  or Apptrol restarts; a failed reload while no valid configuration is loaded stays
  Problem, and loading a valid one clears both.
- **Controller grace.** The service runs a 5 s grace after it starts and after it
  takes the controller back (SVC-11's two windows; the service has the clock, ADR
  0015). While it runs, a missing controller is not a warning; it ends early on
  a real `ControllerConnected` (not the LED re-send `ControllerConnected{Resync:
  true}`, and not while released), a release cancels it, and when it expires the
  level is evaluated again even if no controller event arrives — so an unplugged
  controller shows Warning 5 s after start, and unplugging later shows it at once.
- The rejected-reload condition is raised only while a valid configuration runs; a
  failed reload while waiting adds nothing to the Problem.
- **Not a warning:** the controller released for another user (SVC-09: this session
  is not in front, so nobody sees the icon), OBS, a missing player, the screen state,
  a missing notification daemon. Without a session
  bus there is no icon at all, which cannot be told apart from Apptrol not running —
  a documented limit.
- **Why `NeedsAttention` only for Problem:** hosts pull such an item into view; a
  warning that stays for hours (a laptop away from its controller) should not.

```text
              ┌───────────────────────────────┐
              │ outage due?  no valid config? │── yes ──▶ PROBLEM  (red tile with ×, NeedsAttention)
              └───────────────┬───────────────┘
                              no
              ┌───────────────┴───────────────┐
              │ controller missing?           │── yes ──▶ WARNING  (amber tile with !, Active)
              │ reload rejected?              │
              └───────────────┬───────────────┘
                              no
                              ▼
                             OK      (the mark, Active)
```

### 3. Text

One fixed line per condition, generic, with no app, device or player names:
`Audio server not reachable`, `No valid configuration`, `Controller not connected`,
`Configuration reload rejected; previous configuration active`. With several, they are
listed in the order of the table above, Problem first.

- `ToolTip` (`(sa(iiay)ss)`): no icon name, no pixmap, title `Apptrol`, description
  every current line joined with `\n` (or `Running` when OK).
- `Title`, `IconAccessibleDesc` and `AttentionAccessibleDesc`: `Apptrol` when OK,
  else `Apptrol: <first line>` — the only text GNOME's AppIndicator offers.
- The Status line's own text (SVC-13) does not change.
- The tray and the Status line (SVC-13) read the same status facts; the service
  builds both texts, the mixer only exposes read-only facts (ADR 0015).

### 4. Icons

Built into the binary, served as `IconPixmap` / `AttentionIconPixmap` at 16, 24 and
32 px. `go:embed` cannot reach `docs/assets/brand/png/` from `internal/desktop`, so the
three PNGs (`apptrol-16`, `-24`, `-32`) are copied next to the tray code and a
`make check` test fails if a copy differs from its original in
`docs/assets/brand/png/`. They are decoded with the standard library's `image/png`
and converted through `image.NRGBA` to straight (not premultiplied) ARGB32 in network
byte order. Per level: OK and Warning set `IconPixmap` to their image; Problem sets
both `IconPixmap` and `AttentionIconPixmap` to the problem image, so a host that
ignores the attention icon still shows the white "×"; outside Problem,
`AttentionIconPixmap` equals `IconPixmap`. In Warning and Problem the image is
drawing D, "logo + sign", drawn by code over the whole square: a full rounded
tile — 16 px on a 16×16 grid, corner radius 3.5, transparent outside the
corners — with the simplified logo (the button frame with its hole, the first
slider and, in Warning only, the second slider with its knob) and the level's
sign: a dark "!" (`#1B1B1E`) on the amber tile (`#FFC400`), a white "×" on the
red tile (`#E01B24`). The "×" spans a 7×7 square centred on its diagonals, so
it is symmetric with an even stroke weight; anti-aliasing touches only the
tile's rounded corners. 32 px is the exact double of the 16 px drawing; 24 px
is the same drawing at 1.5×, snapped to whole pixels so no straight edge is
blurred. **Shape, not only colour**, tells the two states apart — the "!" with
its second slider against the "×" — for colour-blind users and at 16 px. No
`IconName`: an icon-theme name exists only for packaged installs (`.goreleaser.yaml`
installs the mark into hicolor), and Plasma prefers `IconName` over a pixmap, which
would hide the tiles.

### 5. Lifecycle on the shared connection

```text
service starts ─▶ export /StatusNotifierItem ─▶ add match NameOwnerChanged(org.kde.StatusNotifierWatcher)
               ─▶ GetNameOwner ─▶ owner U? ── yes ─▶ RegisterStatusNotifierItem("/StatusNotifierItem") to U
                                       │ no
                                       ▼
                             wait for NameOwnerChanged with a new owner
watcher owner changes to V (GNOME shell restart, kded restart) ─▶ register with V
session bus reconnects (DESK-02) ─▶ export, match, GetNameOwner, register again
level or text changes ─▶ NewStatus("…") / NewIcon / NewAttentionIcon / NewToolTip / NewTitle
```

- The object is exported **before** registering; Plasma's watcher checks it answers.
- **Ownership order, as for media players (ADR 0018):** the `NameOwnerChanged` match
  for `org.kde.StatusNotifierWatcher` is added before `GetNameOwner`, signals come
  through the connection's existing signal queue (`internal/desktop`; never
  `conn.Signal`) and are accepted only from `org.freedesktop.DBus`; the
  connection's sequence numbers order the `GetNameOwner` reply against queued
  owner changes, so an owner that appears in between is not missed. Only a
  non-empty new owner triggers a registration; a watcher that leaves triggers none.
- `RegisterStatusNotifierItem` goes to the observed **unique** owner with
  `NO_AUTO_START`: an unowned or exiting watcher is never activated (DESK-03). A reply
  counts only if its owner and connection are still current; a late success from an
  old owner, or from before a reconnect, is discarded. A failed registration is
  logged at debug and tried again on the next owner change or reconnect, never in a
  loop.
- **Off the event loop.** The service only swaps an immutable snapshot of the level
  and text and wakes the tray with a one-slot channel (latest wins — at most one
  pending update). One tray goroutine in `internal/desktop` does every tray call and
  signal, so a slow reply stalls only that goroutine; the event loop never runs
  tray work and never waits for a tray reply. **Limit of the shared connection
  (ADR 0017):** a stalled session-bus socket blocks every writer on it — godbus
  serialises sends — so media commands wait behind a blocked tray write just as they
  already wait behind each other — the event loop sends media commands inline
  (ADR 0018), so during such a stall a media press can hold the loop, and shutdown
  with it, exactly as it can today. This exposure is not new and this record does
  not fix it. *Test:* a withheld watcher reply leaves the event loop and a media
  command running; the event loop never waits for a tray reply; a blocked fake send
  is documented as the known limit (no test promises more).
- Property calls run on godbus's goroutine and read the snapshot, never mixer state.
- A tray failure never affects audio, LEDs, players or notifications.
- **With ADR 0052 (as updated on 2026-12-19, the same day):** closing the LED-12
  popup leaves the tray at Problem until the `AudioSnapshot`; the popup's
  once-per-outage rule does not look at the tray. A builder follows ADR 0052's
  updated LED-12 rule, not the earlier re-send-after-dismissal text.

### 6. Logging

All records carry `apptrol.component=desktop`; new attributes get a constant in
`internal/logattr` and a row in `docs/log-attributes.md` (ADR 0016).

| Level | Message | Attributes |
|---|---|---|
| info | `tray icon level changed` | `apptrol.tray.level` (`ok`, `warning`, `problem`), `apptrol.tray.reason` (fixed values: `audio_outage`, `no_config`, `controller_missing`, `reload_rejected`, `none` — the first current condition in that order, the same as the title); only when the level changes, not at startup's first level nor when a second condition joins the same level |
| debug | `tray icon registered` | — |
| debug | `no status notifier watcher; tray icon waits` | once per session-bus connection |
| debug | `tray icon registration failed` | `error.type=tray_register_failed`, `exception.message` (fixed local value, LOG-12) |
| debug | `tray icon update failed` | `error.type=tray_update_failed`, `exception.message` (fixed local value, LOG-12); a change signal could not be sent; once until a whole round went through (added 2026-12-27) |

### 7. Requirements (`docs/requirements.md` §4.16)

TRAY-01 … TRAY-07, one per point above: the item and no menu (1); the three levels
and their conditions (2); the text (3); the icons (4); registration and
re-registration (5); tray work off the event loop, with the shared-connection limit, and never affecting audio (5); logging (6).

### 8. Order of work

1. This record and the requirement rows (accepted 2026-12-19).
2. One code PR. The service gains what SVC-13 does not have yet: the 5 s controller
   grace timer, a rejected-reload flag, and the outage "due" fact shared with ADR
   0051 PR 4 (#100) — whichever lands first adds it, the other uses it. Then the item
   in `internal/desktop`, the tile drawing and the PNG sync test. Tests with a fake
   watcher on a private bus (`dbus-run-session`, QA-13): late watcher; an owner that
   appears between the match and `GetNameOwner`; owner change with an old
   registration reply still outstanding; session reconnect; level changes and the
   grace expiry; no watcher; a failed registration; a withheld watcher reply that
   leaves the event loop running; `GetAll` returning one snapshot.
3. Manual cases in `docs/testing/cases/` and a check on KDE and on GNOME with the
   AppIndicator extension, together with ADR 0052's trials (#116).

## Options considered

- **A. Status-only icon in `0.4.0`, three levels (decided).**
- **B. Two levels (rejected).** The council's first proposal. Cost: an unplugged
  controller is either red for hours or not shown at all.
- **C. Keep the tray in `0.8.0` (rejected).** Cost: with the LED-12 warning shown once,
  a closed warning leaves no visible signal for four releases.
- **D. The full tray with a menu now (rejected).** Cost: `dbusmenu` doubles the work
  and the D-Bus surface in an already full release.

## Consequences

- Plasma users see Apptrol's state at a glance. On GNOME with the AppIndicator
  extension the icon is expected to need a menu path before it shows (its source maps
  `/NO_DBUSMENU` to none); the GNOME check confirms it, and if so GNOME shows the icon
  only once the Phase 3 menu exists. Plain GNOME and XEmbed-only trays show nothing,
  and nothing depends on the icon (ADR 0021).
- `internal/desktop` exports its first object on the shared connection; a session-bus
  reconnect now also re-registers it.
- ADR 0021 point 3 is amended: the status icon ships in `0.4.0`, the menu stays in
  Phase 3. The roadmap and the requirement outline move accordingly.
- `0.4.0` grows by one feature; the release notes say the icon needs a tray.

## Sources (checked 2026-12-19)

- StatusNotifierItem spec: <https://specifications.freedesktop.org/status-notifier-item/latest/status-notifier-item.html> (`Status`, attention icons, `ItemIsMenu`), <https://specifications.freedesktop.org/status-notifier-item/latest/icon-pixmap.html> (`a(iiay)`, ARGB32 network byte order).
- Plasma `v6.2.0` watcher: <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/statusnotifierwatcher/statusnotifierwatcher.cpp> (kded module; `/StatusNotifierWatcher`; path registration keyed on the sender plus path, after checking the item answers; cleanup when the sender leaves).
- GNOME AppIndicator extension: <https://github.com/ubuntu/gnome-shell-extension-appindicator> (README "missing features": no tooltips), <https://raw.githubusercontent.com/ubuntu/gnome-shell-extension-appindicator/master/statusNotifierWatcher.js> (owns `org.kde.StatusNotifierWatcher`; path registration uses the sender), <https://raw.githubusercontent.com/ubuntu/gnome-shell-extension-appindicator/master/appIndicator.js> (attention icon; accessible name).

## Notes

- 2026-12-27: review follow-up to section 5, corrected the same day. A failed
  announcement, or a failed watcher discovery (the `AddMatch` or the `GetNameOwner` of
  the ownership order), is now
  repaired while the connection lives, by one retry timer in the tray goroutine, fixed
  at 30 s: it runs only while something below is
  open and stops when nothing is. While the announcement mark is open, every status
  change — an unchanged status included — sends all change signals of the item for the
  current published status, not the difference from the last one, because a host may
  have read a status in between; one signal that fails does not hold back the others,
  and the mark clears only when all were sent. The discovery
  repeats the match first, and asks the owner question again on every tick, whatever
  the match gave — also while it keeps failing: a watcher that already runs can still
  show the icon, and a failed owner lookup is
  never an absent watcher. A repeated answer that names the owner the tray already
  knows registers nothing and drops no registration that still waits for its answer;
  a real owner-change signal newer than what the tray knew always counts, also to the
  same owner — a watcher that released and re-took its name has lost the item — and
  registers again, exactly once however many words say so. A failure that repeats logs
  its record once, until it
  succeeds or the connection ends. A registration the watcher refused or did not answer
  is still tried again only on the next owner change or reconnect, as section 5 says,
  no tray failure closes the shared connection, and nothing is sent once the session has
  ended. TRAY-05 and TRAY-06 carry these rules now; `internal/desktop` tests them on the
  fake bus, and the running goroutine with its 30 s timer under `testing/synctest`.
- 2026-12-27: step 2 is built. The service's part: the 5 s controller grace as one
  timer channel in the event loop (`Options.ControllerGrace`, zero: 5 s, so tests run
  fast), the rejected-reload flag raised only while a valid configuration runs and
  cleared by a successful reload, the outage fact of #100's `Mixer.AudioOutageDue`, and
  the calls to `Bus.SetTray` — the first status once at start, then only changes, with
  the level-change record of section 6. A connect now ends the grace only when it names
  the releases the service has carried out: the controller adapter stamps its own
  release count into every `ControllerConnected` (the mixer ignores it), so a queued
  connect of an already released session — the seat can change twice before it
  arrives — neither ends the newer grace nor says the controller is there, for which
  no disconnect would correct it after a release (SVC-09, ADR 0029).
  The fake-watcher tests this section asks for
  exist: the late watcher, an owner that appears before the `GetNameOwner` answer, a
  silent watcher replaced by a new one, the reconnect, level changes, no watcher,
  refused and failed registrations, the withheld answer that holds nothing up, and the
  one-snapshot `GetAll` (`internal/desktop`, `make test-desktop`); the grace expiry is
  covered by the service's own tests. What remains open is step 3's manual KDE and
  GNOME checks. The LED write fault's warning line (ADR 0054) was added on 2026-12-28
  ([#371](https://github.com/Dzobash/apptrol/issues/371)).
- 2026-12-25: [ADR 0054](0054-led-write-fault-warning-and-tray-line.md) (accepted
  2026-12-25) adds a fifth condition to §2, §3 and §6: a detected LED write fault that
  has lasted **2 s** without a complete active LED frame delivered (the same moment as
  the desktop warning; OS write acceptance only — not LED mode `"Internal"`, a broken
  LED, or a controller that accepts writes and hangs). Level: **Warning** (`Active`,
  the warning tile's dark "!"); fixed line: `Controller LED output is failing`;
  `apptrol.tray.reason`: `led_output_failing` (constant in `internal/logattr` and row
  in `docs/log-attributes.md` added on implementation). Priority order in §2/§3/§6
  becomes `audio_outage`, `no_config`, `controller_missing`, `led_output_failing`,
  `reload_rejected` (after `controller_missing` and before `reload_rejected`). Cleared
  on one complete active LED frame delivered; superseded immediately on disconnect with
  no 5 s grace (so `controller_missing` and `led_output_failing` do not coexist) and
  cleared/suppressed on deliberate release (SVC-09) or shutdown. Status line (SVC-13)
  unchanged.
- 2026-12-26: the owner chose drawing D, "logo + sign", for the Warning and Problem
  images of §4 (and of TRAY-04): a full rounded tile over the whole square with the
  simplified logo and the level's sign replaces the earlier mark-plus-badge in the
  bottom-right quarter. The normal image stays the unchanged brand mark. §2's table
  and §4 were rewritten accordingly; ADR 0054's icon descriptions follow the same
  change.
