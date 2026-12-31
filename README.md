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

**Requirements:** a Mac with Apple silicon and macOS 13 or later. Setting core and memory limits needs macOS 26 or later.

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
| `runintosh telemetry` | Choose where to send metrics, or turn them off |
| `runintosh reset` | Undo the setup and delete your answers, job history, metrics key and log |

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

## Send metrics

`runintosh init` asks whether to send metrics about your Mac to a service you choose, such as PostHog, Datadog or your own OpenTelemetry collector. They are off unless you say yes, and only offered for a runner that runs directly on the Mac.

If your runner is already set up, run `runintosh telemetry` instead. It asks only about metrics, applies your answers straight away and leaves the runner alone.

You give it two things:

- **The metrics URL:** the full OTLP over HTTP URL your service takes metrics on, such as `http://localhost:4318/v1/metrics` for a local collector. It is used exactly as given.
- **Headers:** whatever your service needs to accept them, as `name=value,name=value`. PostHog uses `Authorization=Bearer <token>`, Datadog `dd-api-key=<key>`. A local collector usually needs none.

`runintosh setup` then adds a login item that reads your Mac and its runners every 10 seconds and sends the readings once a minute. To turn it off, run `runintosh telemetry` and answer no.

To do the same without questions, pass the headers in a variable, which other programs can't read from the command line:

```sh
OTEL_EXPORTER_OTLP_METRICS_HEADERS="dd-api-key=$KEY" \
  runintosh init --yes --metrics-endpoint https://example.com/v1/metrics
runintosh setup
```

`--metrics-endpoint ""` turns them off.

After an update, whether by `runintosh update` or Homebrew, the reporter restarts on the new version by itself.

### Check that they arrive

`setup` sends one test reading. In your service, look for `runintosh.mac.memory.limit` with your Mac's name as `host.name`. Check even if `setup` reports success, because some services, such as PostHog, accept readings sent with a wrong key.

If the test fails, `setup` says why and still sets up your runner. If sending fails later, `~/.local/share/runintosh/metrics.log` says when it started, why, and when it recovered. The headers are never written there. `setup` prints the log's location.

### What is sent

| Metric | What it is |
|---|---|
| `runintosh.mac.cpu.utilization` | Share of all cores in use, from 0 to 1 |
| `runintosh.mac.memory.usage` | Memory in use, in bytes |
| `runintosh.mac.memory.limit` | Memory the Mac has, in bytes |
| `runintosh.mac.disk.free` | Free disk space, in bytes |
| `runintosh.runners.cpu.utilization` | Share of all cores used by all runners and their jobs, from 0 to 1 |
| `runintosh.runners.memory.usage` | Memory used by all runners and their jobs, in bytes |
| `runintosh.jobs.running` | Jobs running now |
| `runintosh.jobs.limit` | Jobs the Mac can run at once: its number of runners |
| `runintosh.runner.up` | 1 if the runner is running, 0 if it has stopped |
| `runintosh.runner.cpu.utilization` | Share of all cores used by one runner and its job, from 0 to 1 |
| `runintosh.runner.memory.usage` | Memory used by one runner and its job, in bytes |
| `runintosh.job.cpu.utilization` | Share of all cores used by a running job, from 0 to 1 |
| `runintosh.job.memory.usage` | Memory used by a running job, in bytes |
| `runintosh.job.duration` | How long a finished job took, in seconds |
| `runintosh.job.cpu.time` | CPU time a finished job used, in seconds |
| `runintosh.job.memory.peak` | The most memory a finished job was seen to use, in bytes |

The `runintosh.runner.*` readings carry the runner's name and its repository. A stopped runner sends only `runner.up`.

The `runintosh.job.*` readings carry the runner, repository, workflow and job, and the last three also the job's result, such as `Succeeded` or `Failed`. They are sent once, when the job ends.

- **Short jobs have less.** A job that ran between two readings has only its duration and result.
- **Details can be missing.** They come from the runner's own logs, whose format GitHub doesn't document. Anything that can't be read, or can't be tied to one job for sure, is left out.
- **Jobs that were running when the reporter started** have no CPU time, and their peak memory covers only what was seen since.
- **Jobs that ended while the reporter wasn't running are never sent**, and neither are those in a request that fails.

**Job and runner CPU figures lean low.** They come from the CPU time each process used between two readings, so a process that starts and ends in between is missed, as are many short compiler runs. The Mac's own CPU figure counts them. Runner memory adds up each process's memory, so memory that processes share is counted more than once.

Each reading carries the Mac's local name, a random ID that tells two Macs with the same name apart, and the runintosh version. Readings of jobs also carry the names of workflows and jobs, and job results, but never branch or step names.

- **Jobs can read the key.** It is saved in a file only your user can read, and jobs run as you. Use a key that can only send data.
- **Use `https`** for anything that isn't on this Mac. With `http`, the key and readings aren't encrypted.
- **Nothing is stored.** Readings that can't be sent after a few tries are dropped.
- **Add a "no data" alert** in your service: a Mac that is off or asleep can't tell you so.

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
