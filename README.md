# runintosh

Turn a fresh Mac into a GitHub Actions self-hosted runner, a [Sandcastle](https://github.com/mattpocock/sandcastle) host for sandboxed coding agents, or both.

> **Early preview:** `runintosh` sets up a runner whose jobs run directly on your Mac. Setting up Sandcastle and running jobs in a Linux VM aren't available yet.

## Install

Paste this into Terminal:

```sh
curl -fsSL https://raw.githubusercontent.com/calinbogdan/runintosh/main/install.sh | bash
```

It installs `runintosh` in `~/.local/bin`, adds that folder to your `PATH` if needed, and starts `runintosh init`. You don't need an administrator password, Homebrew or developer tools.

To update later, run `runintosh update`. Your saved answers and your runner are kept. On v0.2.0 or older, run the install command again instead.

**Requirements:** macOS 13 or later, on Apple silicon or Intel. Setting core and memory limits needs Apple silicon and macOS 26 or later.

## Set up a runner

`runintosh init` asks what you want, then offers to set it up:

1. **Log in to GitHub.** Your browser opens and you enter a one-time code. If `runintosh` logged you in, it logs you out again when it's done, so jobs can't use your login.
2. **Pick a private repository** you're an admin of. `runintosh` downloads GitHub's runner, registers it and starts it.
3. **Choose workflow jobs to move to your Mac.** You see the exact changes first, and they go into a pull request.

To run just one part again:

| Command | What it does |
|---|---|
| `runintosh init` | Change your answers |
| `runintosh setup` | Set up this Mac from your saved answers |
| `runintosh workflows` | Move workflow jobs to this Mac |
| `runintosh start` | Run jobs in this window, if you chose to start the runner yourself |
| `runintosh status` | Watch this Mac's runners and jobs live |
| `runintosh reset` | Undo the setup and delete your answers and job history |

## Watch your jobs

`runintosh status` shows every runner that `runintosh` set up on this Mac, and refreshes every 2 seconds until you press `q`:

- **Running jobs:** name, workflow, branch, current step, time so far, and CPU and memory use
- **Finished jobs:** the last 3, with their result and how long they took
- **This Mac:** CPU, memory and free disk space
- **GitHub Actions equivalent:** what this Mac's jobs would have cost on GitHub's own runners, this month and in all
- **Running time:** how much less, or more, time this month's jobs took here than on GitHub

It doesn't need a GitHub login. To print the status once instead, run `runintosh status --once`.

100% CPU means every core is busy. The details come from the runner's own log files, which GitHub can change, so some may show as "unknown" after the runner updates itself.

### How the comparison works

- **Price:** GitHub's list price for the runner each job used before it moved, with each job rounded up to a whole minute. If that runner isn't known, the total uses the standard macOS price and is marked as an estimate.
- **Minutes:** GitHub's usual time for the job, if it succeeded at least 3 times there before. Otherwise, and for jobs that fail or are cancelled, the time it took on this Mac.
- **Not included:** the free usage in your GitHub plan, so your real bill may have been lower. Running time leaves out how long jobs wait to start.

The runner deletes its logs after 30 days, so `runintosh setup` adds a login item that records finished jobs every hour. If you start the runner yourself, `runintosh start` and `runintosh status` record them instead.

If you set up your runner with an older version, run `runintosh setup` again to add the login item and look up how your jobs ran on GitHub. Prices are built in, so a price change on GitHub arrives with a `runintosh` update, and applies to jobs recorded from then on.

## Good to know

- **Jobs run as you** and can read your files. Only use a private repository whose contributors you trust.
- **If your Mac is off or asleep, its jobs wait.** They don't fall back to GitHub's runners.
- **By default, your Mac runs one job at a time.** To run more at once, change the number in `runintosh init`. They share the Mac's cores and memory, plus things like simulators and the keychain, so start with 2.
- **The runner starts when you log in**, not when the Mac turns on. For a Mac that restarts unattended, turn on automatic login in System Settings, which needs FileVault off.
- **Most jobs need Apple's command line developer tools.** If they're missing, setup opens Apple's installer, which asks for an administrator password.
- **Jobs that use Docker or service containers need Linux**, so they can't move.

## Uninstall

```sh
runintosh reset
rm ~/.local/bin/runintosh
```

If the installer added a line ending in `# added by runintosh` to `~/.zshrc` or `~/.bash_profile`, you can delete that too.

## Licence

[Apache 2.0](LICENSE)
