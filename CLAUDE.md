# runintosh

A CLI that turns a **fresh Mac** with Apple silicon into either or both of:

- a **runner**: a GitHub Actions self-hosted runner
- a **Sandcastle host**: a machine ready to run [Sandcastle](https://github.com/mattpocock/sandcastle) agents in local sandboxes

It is for people, mostly developers, setting up one of two Macs:

- a **dedicated Mac**, such as a Mac mini bought for the job: always on, often unattended
- a **personal Mac** in daily use: ask before changing system-wide settings such as sleep or login

Users are comfortable in a terminal, but a fresh Mac has no Homebrew, Node, `gh` or Xcode Command Line Tools. runintosh installs or guides the user through each missing prerequisite itself.

Homebrew and a one-line install script are both supported install paths; keep them equivalent. `runintosh update` must pick the same release as `install.sh`, and leave Homebrew installs to Homebrew.

Jobs and agents run either **directly** on the Mac or in a **Linux VM**. Core and memory limits exist only for the VM.

`runintosh init` only records choices, then hands over to `setup`. Commands that change the Mac read its saved config, and re-check the repo's visibility before registering a runner. Whatever `setup` adds, `reset` removes.

Jobs run as the Mac's user, so runintosh logs out of any GitHub login it created. Workflow files change only through a pull request.

The first version runs sandboxes on the Mac only. Orchestrating remote sandboxes, such as Fly.io Sprites, is a possible later direction: leave room for it, build it when asked.

Before designing or changing setup steps, the runner service, sandboxing or packaging, read `docs/agents/mac-constraints.md`: the platform limits that rule out obvious designs.

## Agent skills

### Issue tracker

Issues and specs live in this repo's GitHub Issues, managed with the `gh` CLI. See `docs/agents/issue-tracker.md`.

### Triage labels

The five default labels: `needs-triage`, `needs-info`, `ready-for-agent`, `ready-for-human`, `wontfix`. See `docs/agents/triage-labels.md`.

### Domain docs

Single-context: one `GLOSSARY.md` and `docs/adr/` at the repo root. See `docs/agents/domain.md`.
