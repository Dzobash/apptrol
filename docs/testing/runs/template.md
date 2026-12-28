# Test run vX.Y.Z-rcN

The blank record of a manual test run. Copy it to `runs/vX.Y.Z-rcN.md`, named after the
tag of the candidate you test, one record per tested candidate (see
[Running the release tests](../how-to-run-release-tests.md)), and leave this file as it is.

This record is public: no device names or IDs, process numbers, user names, home paths or
media titles. Use placeholders (`<pid>`, `<device>`, `/home/you`).

| | |
|---|---|
| **Version** | vX.Y.Z-rcN (the `service.version` in the log, not only `apptrol --version`) |
| **Date** | YYYY-MM-DD |
| **Distribution** | e.g. Ubuntu 26.04, KDE Plasma 6.x |
| **PipeWire** | e.g. 1.4.x (`pactl info`, *Server Name*) |
| **Hardware** | e.g. Korg nanoKONTROL2, USB 2 port |
| **Install** | `.deb`, `.rpm` or built from source |
| **Automated evidence** | Pass 0 commands or CI job links, tested SHA and results. Include the installed preflight `SUMMARY:` and the relevant check lines. Record each missing or skipped check as `NOT RUN` with its reason. [Runbook](../journeys.md) |
| **Real launcher integration** | Pass 4 `make test-launcher` on the tested SHA. Record Pass, Fail, or `NOT RUN` with its reason, including for a PATCH. |
| **Scope** | *Full* (MINOR), or *Patch*: the changed IDs, the cases they gave, the smoke set, and any case added with its reason ([ADR 0032](../../adr/0032-patch-releases-test-what-changed.md)); always also the 30-minute exploratory session |

## Results

One row per case, in the order run (the passes of [journeys.md](../journeys.md)). Result:
`Pass`, `Fail` or `Blocked`; a note for anything but a plain pass, with the issue for a
failure.

| ID | Fixture | Result | Notes |
|---|---|---|---|
| TC-…-001 | two-apps | | |

## Exploratory charter

```text
Explore   <the area or feature>
with      <the setup, the fixture, the tools>
to find   <the kind of problem>
```

**Time:** 30 minutes

**Notes:** what was tried, what was found.

## Summary

- **Passed:** n of m
- **Failed:** the case IDs, each with its issue
- **Blocked:** the case IDs, each with the reason

## Decision

The owner's decision ends the record; without it the run has not passed
([what passed means](../how-to-run-release-tests.md#what-passed-means)). The agent drafts
it, the owner confirms it. One line per case that did not pass; the first line alone when
every case passed.

```text
Decision: release vX.Y.Z — owner, YYYY-MM-DD
  TC-…-NNN   Blocked   waived: <why it is safe to release without it>
  TC-…-NNN   Fail      accepted: <why>, fix in vX.Y.Z (#n)
```
