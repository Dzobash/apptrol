# Dependencies and Forge Security

Part of the rules in [`AGENTS.md`](../AGENTS.md), Section 6. Read this before you suggest, pin, update, or approve a direct third-party library, tool, container image, service, or repository, and when a repository is set up or its visibility or plan changes.

## Dependency check

1. **Open the official project page and its releases.** Never answer from model memory.
2. **Quote in the chat or ADR:**
   - Notices that it is deprecated, at its end of life, archived, feature-complete, or replaced by a successor. Deprecated and archived projects are **rejected**. There is no fixed age limit, so discuss other flags with the owner.
   - The latest version, its date, and how its releases are verified.
   - Open known vulnerabilities (OSV, CVE), how the maintainers responded, the security contact, and the visible maintainers.
3. **Record** approved direct dependencies and their sources in an ADR.
4. **Check again** at version updates and in scheduled local scans. Automated scans of the lockfile cover indirect dependencies.

The never-list in `AGENTS.md` (STD-32) always applies. For tooling, prefer isolated rootless containers that are built locally.

## Forge security

When a repository is set up, or its visibility or plan changes:

1. Read the forge's official documentation on security and dependencies for the actual plan and visibility. Assume no defaults.
2. Record in an ADR which features are on, and which are not available and why.
3. Use the forge's own scanning where it is available, together with the scheduled local scan.
