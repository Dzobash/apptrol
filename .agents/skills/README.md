# Skills

Ready-made ways of working that the owner starts with a short phrase. [`AGENTS.md`](../../AGENTS.md) and [`routing.md`](../routing.md) govern every skill. If a skill and those files disagree, those files win.

**Commands** start only when the owner asks for them, or from a command that the owner started. **Guides** explain how to do a kind of work. The coordinator or a task lead may also open a guide without being asked, when the task is about that topic. Builders, reviewers, and helpers open one only if their brief names it. A guide never gives permission for anything.

## Commands

| Skill | The owner says | Result |
|---|---|---|
| [council](council/SKILL.md) | "council" | Every maker reviews a change, and it is fixed until the three strongest models agree |
| [council-opinion](council-opinion/SKILL.md) | "council opinion", "ask all models" | Every maker answers a question, and weak answers are removed. Hard questions get more rounds |
| [sol-loop](sol-loop/SKILL.md) | "sol loop" | One independent reviewer checks a change until it is approved |
| [full-stop](full-stop/SKILL.md) | "full send", "do this full stop" | The task is done up to a PR that is ready for the owner to merge |
| [file-pr](file-pr/SKILL.md) | "file a PR" | A draft PR with review evidence |
| [babysit-pr](babysit-pr/SKILL.md) | "babysit the PR" | Checks and comments are watched and handled |
| [modernize](modernize/SKILL.md) | "modernize" | An old PR is updated, or found to be unneeded |
| [takeover](takeover/SKILL.md) | "take over" | Someone else's unfinished work is completed |
| [catch-up](catch-up/SKILL.md) | "catch me up" | A short summary of an old thread and its next step |
| [grill-me](grill-me/SKILL.md) | "grill me" | Questions until a plan is clear, then a summary to confirm |
| [prototype](prototype/SKILL.md) | "prototype" | A throwaway version that answers one design question |
| [wizard](wizard/SKILL.md) | "wizard" | A script that leads the owner through setup only they can do |
| [how](how/SKILL.md) | "explain how X works" | A one-page explanation, with weak points if asked |
| [wait-what](wait-what/SKILL.md) | "wait, what?" | The last message again in simpler words |
| [retro](retro/SKILL.md) | "retro" | Up to five improvements learned from this thread |

## Guides

| Skill | Topic | The owner can also say |
|---|---|---|
| [diagnose](diagnose/SKILL.md) | Hard bugs and slowdowns | "diagnose this" |
| [accessibility-engineering](accessibility-engineering/SKILL.md) | Keyboard, screen reader, contrast | "check accessibility" |
| [podman](podman/SKILL.md) | Services in rootless containers | "set this up with Podman" |
| [kubernetes](kubernetes/SKILL.md) | Clusters, k3s, Helm | "check my Kubernetes files" |
| [homelab](homelab/SKILL.md) | Home server and home network | "add this to my homelab" |
| [opentofu](opentofu/SKILL.md) | Servers and networks as code, also Terraform | "write this in OpenTofu" |
| [ansible](ansible/SKILL.md) | Setting up computers automatically | "make a playbook for this" |
| [bash-scripts](bash-scripts/SKILL.md) | Safe shell scripts | "write a script for this" |
| [secure-ci](secure-ci/SKILL.md) | GitHub Actions | "is my CI safe?" |
| [security-check](security-check/SKILL.md) | Security holes and leaks | "look for security holes" |
| [backup-restore](backup-restore/SKILL.md) | Backups that can really be restored | "check my backups" |
| [incident](incident/SKILL.md) | Service down, or a break-in | "incident", "it's down" |
| [writing-for-agents](writing-for-agents/SKILL.md) | Rules and skills | "improve this skill" |
| [leaving-pr-comments](leaving-pr-comments/SKILL.md) | The format for comments on GitHub | (used by other skills) |

## Setup and sources


Codex and Antigravity read this folder directly. Claude Code reads the links in `.claude/skills/`, one for each skill. After adding a skill, add its link: `ln -s ../../.agents/skills/<name> .claude/skills/<name>`. In a project whose checks refuse links, `.claude/skills/` holds exact copies instead.

Many skills are adapted from other projects under the MIT licence. The [third-party notices](LICENSE-third-party.md) name each source and author.
