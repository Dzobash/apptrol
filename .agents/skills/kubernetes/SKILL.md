---
name: kubernetes
description: Design, review, or debug Kubernetes setups, including k3s, manifests, Helm, and Kustomize. Use for tasks about a cluster or its files. For containers on a single computer without a cluster, use podman.
---

# Kubernetes

This guide gives no extra permissions. Agents write and check files. The owner runs everything that talks to a cluster. Never read a kubeconfig, because it is a secret.

**Is it needed?** For a few services on one computer, Podman is simpler and easier to restore. Kubernetes makes sense for several computers, or when learning it is the goal. Say this once, then respect the choice. For small setups suggest a light version such as k3s.

## First find out

The Kubernetes version, the distribution, and what handles network, incoming traffic, storage, and secrets. APIs disappear between versions, so check them in the official docs for that version.

## Defaults for every app

- Its own namespace. A `Deployment` for apps without data, a `StatefulSet` for those with data. Never a bare `Pod`.
- Image with version and digest, never `latest`.
- `requests` for CPU and memory, and a memory `limit`, based on real use.
- `readinessProbe`: can it take traffic? `livenessProbe` only if a restart really helps. It must not test other services, or one failure restarts everything.
- Security: `runAsNonRoot: true`, `allowPrivilegeEscalation: false`, `readOnlyRootFilesystem: true` where possible, `capabilities: {drop: ["ALL"]}`, and `seccompProfile: {type: RuntimeDefault}`.
- `automountServiceAccountToken: false` unless the app talks to the cluster. Give only the rights it needs, never `cluster-admin`.
- A `NetworkPolicy` that blocks by default. It has no effect if the network plugin does not support it, so test it.

**Incoming traffic:** prefer the Gateway API or a maintained controller. The community's `ingress-nginx` was retired in March 2026 and gets no security fixes, so do not use it for anything new, and suggest a move if you find it.

**Secrets** in Kubernetes are only encoded, not encrypted. Never commit one. Use SOPS, Sealed Secrets, or an external password store.

**Data:** check what happens to a volume when its claim is deleted (`reclaimPolicy`). Local storage lives on one computer only. See `backup-restore`, and include the cluster's own data.

**Helm:** read what a foreign chart creates with `helm template` before using it. Pin its version, and keep your values in Git.

If Git manages the cluster (Argo CD, Flux), change only Git. Manual changes are undone or cause confusion.

## Check

- Without a cluster: `kustomize build` or `helm template`, and a schema check such as `kubeconform`, if installed.
- The owner: `kubectl diff -f <file>`, after checking `kubectl config current-context`. Many accidents are the right command on the wrong cluster.

## Debug

Give the owner read-only commands, one at a time, in this order: `kubectl get pods`, then `describe pod` (read the events at the end), `logs --previous`, and `get events --sort-by=.lastTimestamp`.

| State | Look at |
|---|---|
| `Pending` | not enough resources, or a volume that is missing |
| `ImagePullBackOff` | image name, digest, or login |
| `CrashLoopBackOff` | the previous log, settings, or a liveness probe that is too strict |
| `OOMKilled` | memory limit, or a leak |
| Running, but no traffic | readiness, the labels of the `Service`, ports, then `NetworkPolicy` |

Deleting a pod or namespace is not a diagnosis. Deleting a namespace deletes everything in it.

**Upgrades:** a tested backup first, read the release notes, search for removed APIs, and go one minor version at a time.

Report what did not run on a real cluster as `NOT RUN`.
