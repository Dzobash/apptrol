# 0048. Docker Sandboxes (`sbx`): what a trial showed, and where it could fit

- **Status:** Proposed
- **Date:** 2026-12-11

Would supersede the "Docker Sandboxes" bullet in ADR 0034 *Considered and left for
later*. Leaves ADR 0034's decision (rootless Podman through one script) as it is.
Related: ADR 0037, ADR 0040, AGENTS.md §1 (Containers), §4 (`full-auto`), §6 (STD-32).

## Context

ADR 0034 rejected Docker Sandboxes for three reasons: it solves another problem (the
agent, not the test), Docker listed only macOS and Windows (2026-10), and `make
test-audio`, the controller and the test runs need the host. Docker's documentation now
lists Ubuntu 24.04 or later, and the standalone `sbx` CLI (package `docker-sbx`) was
installed on the owner's machine. The owner allowed `sbx` commands for one trial, each
after an OK, with these limits: no `sudo`, `apt` or group changes, no widening of the
network policy, no `docker` or `podman` commands, one sandbox at a time.

A first attempt, before this trial, found two things: `sbx create --clone` adds a git
remote to the host checkout, and an agent in Codex's own sandbox cannot run `ip -br
link` (netlink is not permitted there).

What Docker Sandboxes are, from Docker's documentation
(<https://docs.docker.com/ai/sandboxes/>), as checked on 2026-12-11:

```text
Host
 ├─ sandboxd (sbx daemon) + host proxy  ← API keys stay here; adds them to requests
 │        ▲  Unix / vsock sockets (no host network interface seen in the trial)
 └─ microVM per sandbox (KVM, containerd's nerdbox runtime, own Linux kernel)
      └─ its own Docker Engine
           └─ agent container  (user `agent`, password-less sudo)
                eth0 ── VM-internal veth ── VM's docker0 ── proxy ── allowlisted hosts
```

- **Workspace.** By default the host folder is bind-mounted read-write at the same
  absolute path. `--clone` instead mounts the whole Git checkout read-only and lets the
  agent commit in a private clone; the host fetches the commits from a new
  `sandbox-<name>` remote. A sandbox can also be created with no mount at all, and
  `sbx cp` copies files in and out.
- **Network.** All outbound TCP goes through the host proxy. The default policy is
  deny, with about 195 allowed hosts: AI APIs, package managers (including
  `proxy.golang.org`, `sum.golang.org`, `dl.google.com`), OS archives, code hosts
  (`github.com`), registries. UDP is off; SSH (port 22) is not allowed.
- **Filesystem policy.** `fs:mount:read` and `fs:mount:write` allow `**` (any host
  path) and "cannot be modified with the CLI".
- **Credentials.** `sbx secret set` stores keys on the host; the proxy injects them, so
  "raw credential values never enter the VM". `sbx login` (Docker account) is required.
- **SSH agent.** Forwarding is **on by default** (`ssh.agentForwardingEnabled true`);
  only that host setting turns it off. `sbx create` has no flag for it.
- **Telemetry.** On by default, sent to Docker, Inc.: command, result, duration, host
  OS, Docker account ID. Not prompts or code. Off with `sbx settings set
  telemetry.disabled true`.
- **Supported agents.** Claude Code, Codex, OpenCode, Copilot, Cursor and others, plus
  `shell` (no agent). Gemini CLI is not listed.

## The trial (2026-12-11)

Setup chosen by the owner before any sandbox existed: telemetry off, SSH agent
forwarding off (both set by the owner as host settings), no workspace mount, the code as
`git archive` of one commit copied in with `sbx cp`. Two sandboxes, one after the other,
both removed; `sbx ls` showed none at the end.

```text
git archive <sha> → .tmp/sbx-trial/sbx-src.tar   (344 files, no .git, .tmp/, design/)
sbx create --name <trial> --memory 8g --no-progress --no-input shell
sbx cp .tmp/sbx-trial/sbx-src.tar <trial>:<sandbox-home>/
sbx exec <trial> tar -xf <sandbox-home>/sbx-src.tar -C <sandbox-home>
sbx exec <trial> sh -c '<tool, SSH-agent, network and init checks>'
sbx rm --force <trial>
```

`<sandbox-home>` is the home folder of the VM's `agent` user.

| Question | Result | Evidence |
|---|---|---|
| 1. Can `make check` run in a sandbox? | **No, not as shipped.** `make` 4.4.1 is there; Go and golangci-lint are not. Nothing was installed (owner's choice). | Image: "Docker Hardened Images / Debian 13", 16 CPUs, 7 GiB visible. Host `make check`: 54 s cold (empty caches), 3.5 s warm. |
| 2. Which targets could move? | **None today.** `test-systemd`, `test-launcher`: no systemd (`systemctl: not found`, PID 1 is `sh`). `test-install`, `container-run`: need rootless Podman in the VM; NOT RUN. `test-audio`, `apply-fixture`, `test-launcher`: need the host's audio, controller and user manager, so never. | `sbx exec` output |
| 3. How to give it the code? | **Works:** `git archive` + `sbx cp`, no mount. The VM sees no host path, no `.git`, no `.tmp/`. **Rejected:** `--clone` (mounts the whole checkout including `.tmp/` read-only, adds a remote to `.git/config`) and a plain mount (read-write, `.git/hooks` writable from the VM). | `sbx inspect`: `Workspace: -`, `Configured host mounts: none` |
| 4. Host network interfaces, NetworkManager? | **None seen.** The host's interface names stayed the same in 47 samples, one about every 2 s, while a sandbox was created and ran `sleep 60`; the NetworkManager journal had no entry in that window; the owner noticed no pop-up. No host TCP listener on the proxy port; the VM reaches it through sockets. | sampler + `journalctl -u NetworkManager`; first sandbox's snapshots taken while it may have idled are not counted |
| 5. Agents inside a sandbox? | **Possible, not tried.** See Decision 3. | docs; no `sbx secret` or agent run in this trial |
| 6. STD-32 | See Decision 4. | |

Other observations:

- The first `create` took 61 s (image pull), the second 4 s.
- A sandbox stops by itself when idle; `sbx exec` starts it again.
- Inside the VM `ip -br link` works (unlike in Codex's sandbox) and shows `lo`, an
  `eth0` veth and the VM's own `docker0`; none of them exist on the host.
- With forwarding off, `SSH_AUTH_SOCK` was empty and `ssh-add -l` failed inside the VM.
- `sbx diagnose` accepted `/dev/kvm` through the desktop session's ACL; the docs ask for
  the `kvm` group. Over SSH, without a seat session, this may fail (not tried).
- `sbx diagnose` reported the global policy as "balanced, modified", yet every rule
  listed was `Created via: default`. What was modified is unknown.

## Decision

Proposed, for the owner to accept or change:

1. **Tests stay on rootless Podman (ADR 0034).** `make check` keeps running on the host
   and in CI. No `make` target moves into a sandbox: the shipped image lacks Go and
   golangci-lint, and has no systemd for the checks that need it.

2. **ADR 0034's network objection does not apply to `sbx`.** The trial saw no host
   interface and no NetworkManager event. `sbx` does not need the host's Docker Engine.
   AGENTS.md's "never Docker" stays as written for `docker` commands; `sbx` is a
   separate tool and is not on any agent command list.

3. **Direction, not yet a rule: child agents in a sandbox for `full-auto`.** A child
   agent (Codex or Claude Code) inside a microVM would not see the owner's home folder,
   other repositories, `.tmp/handoffs/` or SSH keys, and its egress would be
   deny-by-default. Before any rule changes, a second trial must show:

   - **Who builds the `sbx create` line.** Mounts may name any host path (`**`, not
     editable). So agents never type `sbx create` themselves; a repository script
     builds it from a fixed template, as ADR 0034 does for Podman, and creates the
     sandbox with no mount.
   - **How code goes in and commits come back.** The preferred route needs no mount:
     the repository is public and `github.com:443` is on the default allowlist, so the
     VM clones it over HTTPS without a token, like CI. Results leave only as a
     `git bundle`, copied out with `sbx cp`; the VM holds no credentials and cannot
     push.

     ```text
     VM:   git clone https://github.com/<owner>/apptrol
           git switch -c <task-branch> origin/main   … agent commits …
           git bundle create out.bundle origin/main..HEAD
     host: sbx cp <vm>:<sandbox-home>/out.bundle .tmp/<run>/
           git fetch .tmp/<run>/out.bundle <task-branch>
           → privacy check, make check, cross-provider review, push with the owner's OK
     ```

     Work that builds on unpushed local commits goes in the other way: a `git bundle`
     made on the host and copied in with `sbx cp` (history only, no hooks, config or
     remotes). `--clone` stays rejected: it exposes the whole checkout, `.tmp/`
     included, and adds a remote to the host's `.git/config`. The privacy hook and its
     personal-pattern list never enter the VM; the check runs on the host after
     `git fetch`, and the `pre-push` hook remains the last gate.
   - **Cold starts.** Every sandbox clones and downloads Go modules from scratch (54 s
     cold on the host for `make check`). A template with the toolchain and module cache
     preloaded avoids that; `sbx volume` is cloud-only in v0.56.0.
   - **Tools.** A template with Go and golangci-lint at CI's versions, pinned by digest
     (STD-32 forbids `:latest`; the trial used `docker.io/sbx/shell:latest`, recorded
     as `sha256:ebc9bf5e15ad…3ee528`, as a one-off exception).
   - **Logins.** Whether subscription logins work through `sbx secret`, or only API
     keys. Not tested.
   - **Host settings.** `ssh.agentForwardingEnabled false` and `telemetry.disabled
     true` are host-wide settings that only the owner sets (AGENTS.md §2).

   `full-auto`'s hard ceiling (no push, no PR, no forge writes) stays: a sandbox makes
   damage smaller, it does not replace the review.

4. **STD-32 record for `sbx` 0.56.0.** From Docker's pages and the installed package,
   checked 2026-12-11 by a research task; individual CVE pages were not re-checked:

   | Item | Finding |
   |---|---|
   | Lifecycle | "recent stable releases"; the older Docker Desktop `docker sandbox` plugin is retired in favour of `sbx`. Kits and `sbx env` are experimental. |
   | Latest release | v0.56.0, 2026-12-09 (<https://github.com/docker/sbx-releases/releases>); about 17 stable releases in 3 months. |
   | Verification | Signed apt repository (`download.docker.com`); no official key fingerprint published in the Ubuntu install guide. GitHub assets have sha256 digests, a provenance file and an SBOM; provenance not verified. |
   | Advisories | None open for 0.56.0. 15 earlier CVEs, the newest fixed in 0.55.0 (<https://docs.docker.com/security/security-announcements/>). |
   | Security contact | The security address in Docker's `security.txt`, acknowledgment "within 72 hours" (<https://www.docker.com/.well-known/security.txt>). |
   | Licence | `sbx`: proprietary, Docker Subscription Service Agreement (package `copyright`). Guest kernel and `mkfs.erofs`: GPL-2.0. Runtime: containerd's nerdbox, Apache-2.0, a non-core containerd sub-project that labels itself "(Experimental)". |
   | Install path | Docker's docs use `curl https://get.docker.com \| sudo sh`, on the STD-32 never-list. Only the apt repository install is acceptable. |

   Acceptable for owner-run trials. Any wider use pins the version and rechecks this
   table on every update.

## Consequences

- **Nothing changes for agents today.** No agent may run `sbx`; it is not added to any
  tool's command list or to AGENTS.md. The owner runs or approves each `sbx` command.
- **If accepted:** ADR 0034's "Docker Sandboxes" bullet gets a note pointing here, and
  `docs/adr/README.md` gets the index line. Neither was edited in this draft.
- **If the second trial (Decision 3) succeeds,** a new ADR changes AGENTS.md: a script
  for `sbx` next to `make container-run`, the privacy hook on the host after fetching
  sandbox commits, and the setup for `full-auto` children.
- **Easier:** strong host isolation for a child agent, without Docker Engine's bridge on
  the host network, and API keys that never enter the VM.
- **Harder:** a proprietary tool, a Docker account, a fast release cadence with past
  CVEs, an experimental VM runtime, and a mount policy that the CLI cannot narrow.
- **Left open:** what "balanced, modified" means; whether KVM through the desktop ACL
  works over SSH; `make check` timing in a sandbox (needs Go installed).
