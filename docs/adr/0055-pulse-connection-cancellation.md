# 0055. Cancellable audio server connections after the library was archived

- **Status:** Proposed
- **Date:** 2026-12-19

## Context

Apptrol talks to the audio server through `github.com/jfreymuth/pulse` (ADR 0003), using only
its `proto` package. The dial path does not take the service's deadline or cancellation:

- `dial` in `internal/audio/pulse/conn.go` calls `proto.Connect(server)` with no context. The
  2-second `requestTimeout` is set only after connect returns.
- `Backend.run` does not pass its context into `connect`. It checks the context only after the
  attempt ends.
- `apptrol list` calls `pulse.List("")`, and `List` dials with no bound at all.
- Service shutdown is bounded separately: `waitTimeout(&wg, 3*time.Second)` in
  `internal/service/service.go`. A stalled dial therefore delays shutdown by at most about
  3 seconds, but reconnects and `apptrol list` can stall for the kernel's connect timeout.

Issue #338 records this. The default local socket is not the case it describes. The exposure
needs a remote `PULSE_SERVER`, such as `tcp:192.0.2.10:4713`, whose packets are dropped.

### Upstream facts

Checked on 2026-12-19. No dependency action is approved.

- **`jfreymuth/pulse`** (MIT). Latest tag: v0.1.3, dated 2026-08-17 on the Go module proxy. It is
  an annotated tag (object `d6924710…`) that GitHub reports as **unsigned**. The module hash is in
  the Go checksum database (sum.golang.org). Two commits on `main` follow the tag, the last being
  "Abandon" on 2026-11-21. GitHub reports the repository as archived and read-only, and the README
  on `main` says "This project is no longer maintained". No upstream fixes or context support will
  follow. There are no GitHub releases, and OSV has no records. GitHub's security page says "No
  security policy detected" and "There aren't any published security advisories". The visible
  maintainer is `jfreymuth` (the owner account); 14 contributors are listed. GitHub counts 8 open
  items (4 issues and 4 pull requests). With the archive, no maintainer response should be
  expected. Upstream `proto/connect.go` dials with `net.Dial`, which has no deadline. Its
  handshake client is built with a hard-coded 1-second timeout that callers cannot change.
- **`gen2brain/pulse`** (MIT, no Go dependencies, `go 1.24`). Tag v0.1.0 is an annotated tag,
  dated 2026-11-30 (object `57432736…`). It carries a valid PGP signature by its maintainer, which
  GitHub verifies. Its commit `859f162…` is also GitHub-verified. The Go checksum database has the
  module hash. The repository is not archived and has no deprecation notice. It was last pushed
  2026-12-09, and its owner account is `gen2brain`. GitHub lists no open issues and one contributor,
  `gen2brain`. The tagged tree has no GitHub releases. GitHub's security page says "No security
  policy detected" and "There aren't any published security advisories". OSV has no records, which
  is not a safety finding. The tagged `client.go` uses `net.Dialer.DialContext` and passes the
  caller's context into the handshake. Its `events.go` queue has no size bound. The tagged tree
  lists no C sources, consistent with ADR 0013's `CGO_ENABLED=0`, and the README states "No CGo,
  no dependencies." Not every Go file was read; the C-source statement comes from the tree listing.

```text
2026-08-17  jfreymuth/pulse v0.1.3 tagged
2026-10-02  ADR 0003 review keeps the library
2026-11-21  jfreymuth/pulse last commit ("Abandon"); repository now archived
2026-11-30  gen2brain/pulse v0.1.0 tagged
2026-12-09  gen2brain/pulse last push
2026-12-19  owner chooses option A for 0.4.0 (no dependency change)
2026-12-19  #338 open; this record proposed
```

### Why a goroutine wrapper is not cancellation

Running `proto.Connect` in a goroutine and returning when the context ends frees the caller,
but it cancels nothing. The goroutine stays inside `connect(2)`, so the socket stays open until
the kernel gives up. If the dial later succeeds, the goroutine holds a connection that nobody
uses unless it closes it. That is an outer wait with late cleanup: the caller's wait ends, but
the OS socket and the goroutine remain.

Real cancellation needs the socket operation to observe the context: `DialContext` for the dial,
and closing the `net.Conn` during the handshake. Closing it makes the library's read loop fail,
and the library then fails every pending request. Option A below holds the connection itself,
so it can close it.

### What must stay the same

Today's behaviour comes from upstream's rules, and any replacement must reproduce them:

- An empty server string uses `PULSE_SERVER` if it is set, otherwise the socket
  `$XDG_RUNTIME_DIR/pulse/native`. A set but empty `PULSE_SERVER` fails with "no valid server";
  it does not fall back.
- A server string may list several whitespace-separated candidates, tried in order. The forms
  are `unix:` or an absolute path, `tcp:`, `tcp4:`, `tcp6:`, and a bare host or `host:port`
  (default port 4713). A `{name}` prefix keeps only candidates for this machine's host name.
  Upstream misbehaves in two cases, and a replacement must not copy them. An unclosed `{` prefix
  panics (`s[1:end]` with no `}`). A `{name}` filter that drops every candidate returns
  `(nil, nil, nil)`, so the caller gets no client and no error. Apptrol returns a clean error in
  both cases.
- Cookie: `PULSE_COOKIE` if set, otherwise `$HOME/.config/pulse/cookie`. A missing file sends 256
  zero bytes. Any other read error moves on to the next candidate.
- Apptrol's client properties are the application name, id, version, icon name, process id and
  binary. They must not gain upstream defaults silently.

Privacy: the tagged `gen2brain/pulse` `clientProperties` adds a machine ID, host name, user name
and `LANG` to every connection. `Options.Properties` can overwrite keys, but the tagged code has
no way to drop one. This record names those fields only; it contains no values.

## Options

**A. Apptrol-side bootstrap in `internal/audio/pulse`** (the narrow route for #338)

- `dial` uses `net.Dialer.DialContext` with a finite deadline, as `internal/launcher/systemd.go`
  already does. It closes the connection if the caller's context ends during the handshake
  (`context.AfterFunc`). It then uses the library's exported `proto.Client` and `proto.Auth` for
  the handshake, in this order: `SetTimeout` is called before `Request`, because a zero timeout
  expires at once (`proto/client.go`); after the auth reply, `SetVersion(authReply.Version)` runs
  (upstream `proto/connect.go`), before `SetClientName` is sent. Requests after connect do not
  change.
- Cost: Apptrol carries a copy of the server, cookie and handshake rules above, and tests must
  pin it to today's behaviour. The library stays archived, so a protocol bug has no upstream fix.
- Keeps the approved pin: `go.mod` does not change, no new module, no new dependency approval.
- Exit cost: low. Delete the copy once a maintained library supports context. Until then the
  copy can drift only if the archived code changes, which it will not.
- Detail for the change: `Client.Callback` must be set before `Open` starts the read loop.

**B. Maintained narrow fork of `jfreymuth/pulse`** (the fallback ADR 0003 names)

- A fork adds a context-aware connect that uses `DialContext` and closes on cancel. The rest of
  the library keeps its semantics, so Apptrol changes little.
- Cost: owner maintenance (issues, security reports, Go upgrades, tags). It is a new direct
  module that needs an STD-32 review (provenance, who publishes, signed tags) and a review round.
  How Apptrol references a fork needs checking first: a `replace` directive is local to this
  module, so a published Apptrol version may not get the fork under `go install`. Not verified here.
- Exit cost: moderate. Drop the patch once a maintained upstream supports context.

**C. Migrate to `gen2brain/pulse`**

- Gains: `Connect(ctx, Options)` with `DialContext`, zero Go dependencies, MIT, a `go 1.24`
  directive that Apptrol's `go 1.26.0` satisfies, and an active repository.
- Not a drop-in. Its `Subscribe` returns a channel, where `proto` uses a callback. Three
  behaviour gaps need work first:
  1. Its event queue has no bound. Apptrol caps its queue at 1024 and then re-reads everything.
     OUT-15 (ADR 0039) requires an overflow resync to discard cached output balance. ADR 0051
     §3.1 (#100) invalidates microphone mute confirmation on every `AudioSnapshot`, including
     those an overflow resync emits. A migration must keep that bound or an equivalent resync,
     and the resync must still discard balance and invalidate mute confirmation.
  2. Its default properties would be sent on every connection, including remote ones. This needs
     an explicit no-regression check.
  3. Maturity: one tag, under three weeks old at this record; no releases; no security policy.
- Exit cost: high. It is an adapter change that is hard to reverse once tuned.
- Gate: a full STD-32 review and compatibility tests before any adoption.

**D. Deferral.** If no remote `PULSE_SERVER` is in use or planned for 0.4.0, the blackhole case
does not affect current users. Keep #338 open and record the limit as a known issue. Shutdown stays
bounded at 3 seconds, and `apptrol list` stays unbounded. No code changes.

## Decision

This record stays Proposed. The owner accepts it at merge.

- **Decided by the owner on 2026-12-19:** for #338 in 0.4.0, option A. Apptrol opens the socket
  itself and runs a bounded, cancellable handshake, while keeping `jfreymuth/pulse` (`proto`) for
  protocol operations. It keeps the approved pin and is not the final upstream answer. The
  acceptance scenarios below apply.
- **The long-term client choice stays open** among three options: keeping the archived library
  (status quo), B (a fork of `jfreymuth/pulse`) and C (`gen2brain/pulse`). ADR 0003's fork fallback
  still applies until a choice is made. C is not a drop-in and is gated separately on STD-32 and
  compatibility. B and C each need their own proposal and STD-32 review before one is chosen.
- **No dependency action is approved.** No fork is approved, no module is added, forked or
  replaced, no pin changes, and nothing here adopts or accepts a library.

## Consequences

- Easier: a stalled dial or handshake ends at a finite deadline, and `apptrol list` can take the
  same bound later.
- Harder: Apptrol owns part of the protocol bootstrap, which is more code to test. A protocol bug
  in the archived library has no upstream fix.
- Unchanged: the approved use of `proto` (ADR 0003), the pin, reconnect behaviour, and the
  1024-event cap.

### Acceptance scenarios for option A

All are hermetic: localhost only, a fake dialer where needed, no live server, no real addresses.

- A dialer that never completes: `dial` returns at the deadline with the context's error, and the
  attempt does not keep running in the background.
- A localhost TCP listener that accepts and never answers the handshake: the call returns at the
  deadline, and the listener sees the connection close, which shows the socket was really closed.
- Cancelling during the handshake: the caller's cancel closes the connection before the deadline.
- Late success: a dial that completes after the deadline returns no connection, and the attempt
  closes the one it received.
- Resolution parity: a table test over each form (absolute path, `unix:`, `tcp:`, `tcp4:`, `tcp6:`,
  bare host with port 4713), candidate order and fallback, the `{name}` filter, an unclosed `{`
  and a `{name}` filter that matches nothing (both clean errors), and an empty `PULSE_SERVER`
  failing without fallback.
- Cookie parity: `PULSE_COOKIE`, the default path, a missing file (256 zero bytes), and an
  unreadable file (next candidate).
- Property parity: the properties sent today, with no machine, host, user or language keys.
- Existing hermetic tests keep passing: `TestSVC04_RunKeepsRetryingUntilCanceled`,
  `TestListWithoutServer`, and the lifecycle test that injects `dial`. The live tests behind
  `APPTROL_PULSE_TEST=1` are outside this record.
