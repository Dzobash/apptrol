# Quadlet Files

Check every key against the official `podman-systemd.unit` page for the installed version.

## Where they go

- Files for one user: `~/.config/containers/systemd/`
- Files an administrator controls for a user: `/etc/containers/systemd/users/<UID>/`

Avoid two files with the same name in these places, because one hides the other. Never add `User=` to make a system service rootless. Put the file in the user's own place instead.

## Example

This shows the shape. Adapt every line to the app. The digest, port, and health command here are made up.

`app.network`

```ini
[Network]
```

`app-data.volume`

```ini
[Volume]
```

`app.container`

```ini
[Unit]
Description=Example app

[Container]
# version 1.2.3
Image=registry.example.com/app@sha256:<digest>
Network=app.network
NetworkAlias=app
PublishPort=127.0.0.1:18080:8080
Volume=app-data.volume:/var/lib/app
Secret=app-secret,type=mount
NoNewPrivileges=true
DropCapability=all
ReadOnly=true
HealthCmd=/app/healthcheck
Notify=healthy

[Service]
Restart=on-failure

[Install]
WantedBy=default.target
```

- Names ending in `.network` and `.volume` create the dependencies by themselves.
- For a folder on the host, use `:Z` if one container uses it and `:z` if several do, on systems with SELinux. This changes labels, so never use it on a home folder or a system folder.
- Memory and process limits have their own keys only in newer versions. On older ones, use `MemoryMax=` and `TasksMax=` in `[Service]`, or `PodmanArgs=`.
- A slow first download can hit systemd's start limit. Raise `TimeoutStartSec=` for that service.

## Check without starting anything

```bash
QUADLET_UNIT_DIRS=<folder> /usr/lib/systemd/system-generators/podman-system-generator --user --dryrun
```

The path can differ between distributions. This runs Podman's own generator, so an agent asks first or gives the command to the owner.

## Commands for the owner

```bash
systemctl --user daemon-reload
systemctl --user start app.service
systemctl --user status app.service
journalctl --user -u app.service -b --no-pager
```

If the start fails, look at the log and the generated service first. A manual `podman run` hides the real problem.

## From Compose to Quadlet

Read a Compose file from someone else as untrusted. Look for host folders, `privileged`, devices, host network, open ports, passwords, and `latest`.

Move the meaning, not the lines:

| Compose | Quadlet |
|---|---|
| service | `.container` |
| network, volume | `.network`, `.volume` |
| `ports` | `PublishPort=`, with an address |
| `depends_on` | `Requires=` and `After=`, plus a health check on the other service |
| `restart` | `Restart=` in `[Service]` |
| passwords in `environment` | `Secret=` |
| `image: …:latest` | a fixed digest |

`podman compose` is only a wrapper around another program. Find out which one before you rely on its behaviour.

**Data first:** before a move, the owner makes a backup and tests it. Never let the old and the new service use the same data at the same time. Keep the old setup until the new one has survived a reboot.
