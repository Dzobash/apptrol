# 0053. A status tray icon in 0.4.0: three levels, no menu

- **Status:** Proposed
- **Date:** 2026-12-19

Brings forward the status part of ADR 0021 point 3 from Phase 3 (`0.8.0`) to
Phase 1.7 (`0.4.0`), without the menu. Builds on ADR 0017 (one session-bus
connection, godbus, `internal/desktop`), ADR 0015 (the mixer has no clock), ADR 0014
(the mark), ADR 0051 (problems and the audio outage, LED-12) and ADR 0052 (the LED-12
warning is shown once per outage). Proposed IDs TRAY-01 … TRAY-07 are added to
`docs/requirements.md` §4.16 with this record.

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
(ADR 0017). **No menu:** `ItemIsMenu = false`, no `com.canonical.dbusmenu` object,
and `Activate`, `SecondaryActivate`, `ContextMenu` and `Scroll` do nothing. No click
action, no configuration key to turn it off, no XEmbed fallback, no new dependency.
`Category = ApplicationStatus`, `Id = apptrol`. The menu stays in Phase 3 (ADR 0021,
amended).

### 2. Three levels, by one rule: can Apptrol still do its job?

| Level | Icon | `Status` | When |
|---|---|---|---|
| **OK** | the mark | `Active` | none of the below |
| **Warning** | the mark with a yellow triangle "!" | `Active` | the controller is not connected (SVC-13's `controller not found`, after SVC-11's start grace); a configuration reload was rejected and the previous one still runs (CFG-07, ADR 0051 §4) |
| **Problem** | the mark with a red circle "×" | `NeedsAttention` | the audio outage is due (ADR 0051: the first `AudioLost`, then 2 s without an `AudioSnapshot` — the same moment as LED-12); no valid configuration is loaded (SVC-13's `waiting for a valid configuration`) |

- Problem wins over Warning. A rejected-reload warning lasts until a reload succeeds
  or Apptrol restarts.
- **Not a warning:** the controller released for another user (SVC-09: this session
  is not in front, so nobody sees the icon), the 5 s open grace (SVC-11), OBS, a
  missing player, the screen state, a missing notification daemon. Without a session
  bus there is no icon at all, which cannot be told apart from Apptrol not running —
  a documented limit.
- **Why `NeedsAttention` only for Problem:** hosts pull such an item into view; a
  warning that stays for hours (a laptop away from its controller) should not.

```text
              ┌───────────────────────────────┐
              │ no valid config?  outage due? │── yes ──▶ PROBLEM  (red ×, NeedsAttention)
              └───────────────┬───────────────┘
                              no
              ┌───────────────┴───────────────┐
              │ controller missing?           │── yes ──▶ WARNING  (yellow !, Active)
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

- `ToolTip`: title `Apptrol`, description the lines (or `Running` when OK).
- `Title`, `IconAccessibleDesc` and `AttentionAccessibleDesc`: `Apptrol` when OK,
  else `Apptrol: <first line>` — the only text GNOME's AppIndicator offers.
- The tray and the Status line (SVC-13) read the same status facts; the service
  builds both texts, the mixer only exposes read-only facts (ADR 0015).

### 4. Icons

Built into the binary, served as `IconPixmap` / `AttentionIconPixmap` at 16, 24 and
32 px from the existing PNGs in `docs/assets/brand/png/` (embedded with `go:embed`,
decoded with the standard library's `image/png`). The badges are drawn by code over
the bottom-right quarter: a yellow triangle with a dark "!" and a red circle with a
white "×", each with a light outline. **Shape, not only colour**, tells them apart —
for colour-blind users and at 16 px, where the mark's own red-orange square sits. No
`IconName`: an icon-theme name exists only for packaged installs (`.goreleaser.yaml`
installs the mark into hicolor), and Plasma prefers `IconName` over a pixmap, which
would hide the badges.

### 5. Lifecycle on the shared connection

```text
service starts ─▶ export /StatusNotifierItem ─▶ watcher owned? ── yes ─▶ RegisterStatusNotifierItem("/StatusNotifierItem")
                                                    │ no
                                                    ▼
                                          wait for NameOwnerChanged
watcher owner changes (GNOME shell restart, kded restart) ─▶ register again
session bus reconnects (DESK-02) ─▶ export and register again
level or text changes ─▶ NewStatus / NewIcon / NewAttentionIcon / NewToolTip / NewTitle
```

- The object is exported **before** registering; the watcher may check it.
- The watcher is followed with `NameOwnerChanged` through the connection's existing
  signal queue (`internal/desktop`; never `conn.Signal`), the same way as media
  players. An unowned watcher is never called (DESK-03): no activation.
- Registration and signals are asynchronous with the connection's call timeout;
  nothing waits in the event loop. A failed registration is logged at debug and
  retried on the next owner change or reconnect, never in a loop.
- Property `Get`s run on godbus's goroutine: they read an immutable snapshot of the
  level and text, swapped atomically by the service, never mixer state.
- A tray failure never affects audio, LEDs, players or notifications.

### 6. Logging

All records carry `apptrol.component=desktop`; new attributes get a constant in
`internal/logattr` and a row in `docs/log-attributes.md` (ADR 0016).

| Level | Message | Attributes |
|---|---|---|
| info | `tray icon level changed` | `apptrol.tray.level` (`ok`, `warning`, `problem`), `apptrol.tray.reason` (fixed values: `controller_missing`, `reload_rejected`, `audio_outage`, `no_config`, `none`) |
| debug | `tray icon registered` | — |
| debug | `no status notifier watcher; tray icon waits` | once per session-bus connection |
| debug | `tray icon registration failed` | `error.type=tray_register_failed`, `exception.message` (fixed local value, LOG-12) |

### 7. Requirements (proposed, `docs/requirements.md` §4.16)

TRAY-01 … TRAY-07, one per point above: the item and no menu (1); the three levels
and their conditions (2); the text (3); the icons (4); registration and
re-registration (5); never blocking and never affecting audio (5); logging (6).

### 8. Order of work

1. This record and the requirement rows; the owner accepts it.
2. One code PR: the status facts the service already has for SVC-13, plus the outage
   "due" fact shared with ADR 0051 PR 4 (#100) — whichever lands first adds it, the
   other uses it; the item in `internal/desktop`; the badge drawing; tests with a
   fake watcher on a private bus (`dbus-run-session`, QA-13): late watcher, owner
   change, session reconnect, level changes, no watcher, a failed registration.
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

- Plasma users see Apptrol's state at a glance; GNOME users with the AppIndicator
  extension see the icon and its title, without a tooltip; plain GNOME and
  XEmbed-only trays show nothing, and nothing depends on the icon (ADR 0021).
- `internal/desktop` exports its first object on the shared connection; a session-bus
  reconnect now also re-registers it.
- ADR 0021 point 3 is amended: the status icon ships in `0.4.0`, the menu stays in
  Phase 3. The roadmap and the requirement outline move accordingly.
- `0.4.0` grows by one feature; the release notes say the icon needs a tray.

## Sources (checked 2026-12-19)

- StatusNotifierItem spec: <https://specifications.freedesktop.org/status-notifier-item/latest/status-notifier-item.html> (`Status`, attention icons, `ItemIsMenu`), <https://specifications.freedesktop.org/status-notifier-item/latest/icon-pixmap.html> (`a(iiay)`, ARGB32 network byte order).
- Plasma `v6.2.0` watcher: <https://raw.githubusercontent.com/KDE/plasma-workspace/v6.2.0/statusnotifierwatcher/statusnotifierwatcher.cpp> (kded module; `/StatusNotifierWatcher`; path registration keyed on the sender plus path, after checking the item answers; cleanup when the sender leaves).
- GNOME AppIndicator extension: <https://github.com/ubuntu/gnome-shell-extension-appindicator> (README "missing features": no tooltips), <https://raw.githubusercontent.com/ubuntu/gnome-shell-extension-appindicator/master/statusNotifierWatcher.js> (owns `org.kde.StatusNotifierWatcher`; path registration uses the sender), <https://raw.githubusercontent.com/ubuntu/gnome-shell-extension-appindicator/master/appIndicator.js> (attention icon; accessible name).
