# Mac constraints

Limits imposed by GitHub, Sandcastle, Homebrew and macOS. Checked 2026-12-24; follow the source link before relying on a version or a limit.

## Runner

Sources: [runner reference](https://docs.github.com/en/actions/reference/runners/self-hosted-runners), [secure use](https://docs.github.com/en/actions/reference/security/secure-use), [REST API](https://docs.github.com/en/rest/actions/self-hosted-runners), [`svc.sh` template](https://github.com/actions/runner/blob/main/src/Misc/layoutbin/darwin.svc.sh.template).

- **Public repos are dangerous.** Anyone who can open a pull request may get code running on the Mac, and GitHub says self-hosted runners should almost never serve public repos. Check the target repo's visibility before registering.
- **Linux-only jobs.** Docker container actions and service containers need a Linux runner, even when Docker is installed on the Mac.
- **The service is a LaunchAgent.** `svc.sh` refuses to run under `sudo` and writes to `~/Library/LaunchAgents`, so the runner starts when its user logs in, not at boot. Surviving a reboot unattended needs automatic login, which FileVault blocks.
- **Sleep takes the runner offline.** A LaunchAgent running `caffeinate -s` keeps the Mac awake on mains power without an administrator password, while its user is logged in. `pmset` needs the password.
- **Registration tokens last one hour.** Creating one needs admin access to the repo (`repo` scope on a classic token). Fetch it at the moment of registration.
- **Read a runner's labels from the API.** `config.sh --help` names different defaults from GitHub's docs.
- **The registration token can stay off the command line**, where every process could read it: pass it as `ACTIONS_RUNNER_INPUT_TOKEN`.
- **The runner updates itself.** With `--disableupdate`, GitHub stops assigning jobs unless it is updated within 63 days of a new release. A packaged runner version therefore goes stale; download the runner during setup.
- **One runner takes one job at a time.** There is no setting for more: each extra job at once needs another runner in its own folder, with its own registration and service.
- **Only the runner's logs describe a running job locally.** `_diag/Worker_*.log` holds the job's details and steps, `_diag/Runner_*.log` each job's start and result. The format is undocumented and can change when the runner updates itself. Read from the source of v2.339.0, not yet checked against a real job.
- **The runner deletes its logs after 30 days**, by default. All-time totals need our own record: `internal/ledger`.
- **A job is matched to its past runs on GitHub by workflow file and display name.** The jobs API gives no job key; the display name includes matrix values. Not yet checked against a real job.
- **GitHub's prices are in `internal/ledger/price.go`.** Its docs list self-hosted runners as free. Sources: [prices](https://docs.github.com/en/billing/reference/actions-runner-pricing), [billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions).
- **Ephemeral means one job, not a clean Mac.** `--ephemeral` and just-in-time runners deregister after a job, but files left on the disk remain.

## GitHub login

Source: `gh auth login --help`, [`gh` login source](https://github.com/cli/cli/blob/trunk/pkg/cmd/auth/shared/login_flow.go).

- **Interactive `gh auth login` offers to change Git's settings.** With `GH_PROMPT_DISABLED=1` it skips that, but no longer opens the browser.
- **`gh` runs Git during login.** On a Mac without the Command Line Tools that opens Apple's installer, so install the tools first.
- **Current `gh auth logout` revokes the token**, not just the local copy.

## Sandcastle host

Sources: [quick start](https://github.com/mattpocock/sandcastle/blob/main/docs/guide/quick-start.md), [Seatbelt guide](https://github.com/mattpocock/sandcastle/blob/main/docs/guide/guide-seatbelt.md).

- **Seatbelt needs no Docker.** It is Sandcastle's recommended sandbox on macOS, ships with the OS, and needs macOS 14 or later.
- **Sandcastle is installed per project**, as the npm dev dependency `@ai-hero/sandcastle`, then set up by `sandcastle init` in that repo. The host itself needs Git, Node and a coding agent such as Claude Code.
- **Agent logins come from env vars.** The sandbox hides logins stored on the Mac; for Claude Code, `claude setup-token` produces the value for `CLAUDE_CODE_OAUTH_TOKEN` in `.sandcastle/.env`.
- **Seatbelt sandboxes cannot nest.** Start Sandcastle outside any other Seatbelt sandbox.

## Resource limits

Sources: `man launchd.plist`, `man setrlimit`, [apple/container](https://github.com/apple/container).

- **macOS cannot cap a direct job's cores or total memory.** launchd's `ResidentSetSize` is per process and only a hint when memory is tight; `ProcessType` lowers priority without setting a budget. Seatbelt has no CPU or memory options.
- **The Linux VM is Apple's `container` tool.** It needs macOS 26 or later, and its installer asks for an administrator password. Linux VMs cannot run Xcode.
- **VMs cannot start on GitHub-hosted Macs.** `container` installs and its service starts, but booting fails because `kern.hv_support` is 0. Test anything inside the VM on a physical Mac.
- **Untested:** the GitHub runner and Sandcastle inside an apple/container VM. Prove both before building on them.

## Measuring use

Sources: `man ps`, `<mach/mach_host.h>` in the macOS SDK, and measurements on an Apple Silicon Mac with macOS 26.6.2 on 2026-12-30.

- **runintosh reads whole-Mac CPU time with the Mach call `host_statistics`.** No sysctl was found that has it (measured), and `ps`'s percentage averages over up to a minute. Releases are built without cgo, so runintosh calls it through [purego](https://github.com/ebitengine/purego).
- **Those counters are cached.** Measured: they stayed unchanged for up to 1 s at a time, so two reads close together can be equal. Sample further apart than that.
- **One process's CPU use over an interval comes from `ps`'s `time` column**, its total so far (user and system) to a hundredth of a second, read twice. A process that has ended takes its total with it, so sums over processes lean low. `etime`, its age, is in whole seconds.

## Homebrew

Sources: [installation](https://docs.brew.sh/Installation), [taps](https://docs.brew.sh/Taps), [acceptable formulae](https://docs.brew.sh/Acceptable-Formulae).

- **A fresh Mac lacks Homebrew.** `brew install` only works once the user has installed it; the install script is the path for everyone else.
- **Homebrew supports macOS 15 or later on Apple Silicon.** macOS 11 to 14 may work but is unsupported.
- **Ship bottles or a cask.** Those install on Apple Silicon without Command Line Tools; building from source requires them.
- **Our own tap** must be a repo named `homebrew-<name>`. The fully qualified `brew install <user>/<name>/runintosh` trusts only that formula, so document that form. `homebrew/core` additionally requires an open source licence and a stable tagged release.
