---
name: podman
description: Design, review, or debug services that run in rootless Podman, including Quadlet files, networks, storage, secrets, and moving from Docker Compose. Use for any task about running containers on a Linux computer or server. Not for Kubernetes.
---

# Podman Services

This guide gives no extra permissions. Agents write and check files. Containers run only through the audited runner in `AGENTS.md` Section 1. Commands that start, stop, or change a real service are for the owner to run, one at a time, with what to expect.

## First find out

- **Which Podman version** runs on the target? Ask the owner to run `podman version`. Options differ a lot between versions, so check each one in the official docs for that version. If the version is unknown, say so.
- Which user runs the service, which ports and networks exist, and what data must survive?
- Does the project already have its own pattern? Then follow it.

## Defaults

| Topic | Default |
|---|---|
| User | Rootless, and a normal user inside the container where the image allows it |
| Permanent services | Quadlet files, managed by systemd. Compose only for development, or if the owner wants it |
| Image | Full name and digest: `registry.example.com/app@sha256:…`, with the version in a comment. A pinned image needs a plan for updates |
| Ports | Only what must be reachable. `127.0.0.1:18080:8080` unless other devices need it. Databases get no port |
| Networks | One named network per group of containers that must talk to each other. No host network |
| Rights | `NoNewPrivileges=true`, `DropCapability=all`, and add back only what the app proves it needs |
| Files | `ReadOnly=true` where the app supports it, with named volumes for its data |
| Limits | `Memory=` and `PidsLimit=`, based on real use |
| Secrets | Podman secrets as files. Never in Quadlet files, images, Git, or environment variables if avoidable |

If something does not work, find the one setting responsible and loosen only that. Never use `--privileged`, switch off SELinux or seccomp, or mount the Podman socket to make an error go away. Write down why a default was loosened.

Read [quadlet.md](quadlet.md) when you write or debug a Quadlet file, or convert a Compose file.

## Easy to get wrong

- Quadlet services are generated. `systemctl enable` does not work on them. Use `[Install]` with `WantedBy=default.target` in the file.
- A rootless service stops when its user logs out, unless lingering is on for that user.
- The container of `app.container` is called `systemd-app` by default. Set `NetworkAlias=app` if others should find it as `app`.
- `After=` waits for the start, not until the service is ready. Use a real health check with `Notify=healthy` for that.
- Rootless containers cannot use ports below 1024 by default. Solve that at the reverse proxy or in the host's settings, not by running as root.
- With normal rootless port forwarding, the app may not see the visitor's real address. Test it before building a block list on it.
- Podman secrets are not encrypted storage. The original belongs in a password manager.
- Two computers with the same files are not a failover.

## Before it counts as done

1. The files generate without errors, and `systemd-analyze --user --generators=true verify <name>.service` finds nothing wrong. The owner runs this on the target.
2. The service is healthy, and what should be private cannot be reached from another device.
3. Data survives when the container is created again, and the service returns after a reboot.
4. Backup and restore are planned. See the `backup-restore` skill.

Report every step that nobody has run on the real computer as `NOT RUN`.
