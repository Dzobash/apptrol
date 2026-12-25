---
name: homelab
description: Plan, review, or extend a home server or home network, such as Proxmox, storage, DNS, remote access, and self-hosted services. Use when the owner talks about the homelab, home server, or hosting something at home.
---

# Homelab

A good homelab is one that the owner can still understand, update, and restore in a year. Prefer fewer parts.

This guide gives no extra permissions. The owner runs everything on real devices, one step at a time. Real addresses, host names, domains, device names, and network plans are private data: use `192.0.2.10` and `nas.home.arpa` in every file, prompt, and example.

## Before a new service

Answer these in a few lines:

1. What problem does it solve, and does something existing already do that?
2. Is it maintained? Do the [dependency check](../../../.agents/dependencies.md#dependency-check).
3. What data does it hold, and how is that backed up?
4. Who may reach it: this computer, the home, or the internet?
5. Who else at home depends on it, and what happens when it is down?
6. How is it updated and removed?

## Good defaults

- **Everything in Git:** settings, a list of services, and how to rebuild them. No passwords and no real private data, also in a private repository. The owner keeps the real values outside Git.
- **Which tool:** OpenTofu creates machines, Ansible sets them up, and Podman runs services. Use Kubernetes only for several computers or for learning. One tool is enough at the start. Each has its own guide.
- **Virtual machine or container (Proxmox):** a VM for anything reachable from outside, or that runs containers itself. LXC, unprivileged, for small trusted services. Do not install apps on the Proxmox host itself.
- **Snapshots, RAID, and ZFS mirrors are not backups.** See `backup-restore`.
- **Basics first:** DNS, network, and backups must not depend on a service that needs them to start. Write down the start order.
- **Power and disks:** check disk health and free space regularly. Suggest a small UPS if a power cut could damage data.

## Network and access

- **From outside, use a VPN** such as WireGuard. Open no ports in the router for admin pages, SSH, NAS, or Proxmox.
- If something must be public: behind a reverse proxy with TLS and a login, on its own VM and network, with updates and backups working first.
- Separate the network when it is worth it: trusted devices, servers, smart home, and guests. Allow only the connections that are needed, and test that the others fail.
- Use `home.arpa` for local names, or a subdomain of a domain the owner has. Never invent an ending.
- If DNS runs at home, plan what happens when it is off, because then "the internet is down" for everyone.
- Every admin page gets its own password from the password manager, and a second factor where possible. SSH only with keys.

Changing network, firewall, DNS, or SSH can lock the owner out. First note the current settings and the way back, have a screen or console ready, and do it when nobody needs the network.

## Keep it healthy

- **Updates:** a fixed day, backup first, one system at a time, and read the notes for large versions.
- **Alerts for a few things only:** a service is down, a disk is full or failing, a backup is missing, a certificate runs out. At least one check must come from outside the homelab.
- **Emergency page** that can be read without the homelab: what runs where, start order, where the backups are, and how others at home get the internet back.

## Report

What changes, who can reach it, what depends on it, how to undo it, and what is `NOT RUN`.
