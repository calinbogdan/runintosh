# runintosh

Turn a fresh Mac into a GitHub Actions self-hosted runner, a [Sandcastle](https://github.com/mattpocock/sandcastle) host for sandboxed coding agents, or both.

> **Early preview:** `runintosh init` asks what you want and saves your answers. It doesn't set up the runner or Sandcastle yet.

## Install

Paste this into Terminal:

```sh
curl -fsSL https://raw.githubusercontent.com/calinbogdan/runintosh/main/install.sh | bash
```

It installs `runintosh` in `~/.local/bin`, adds that folder to your `PATH` if needed, and starts `runintosh init`. You don't need an administrator password, Homebrew or developer tools.

Run the same command again to update. Your saved answers are kept.

**Requirements:** macOS 13 or later, on Apple silicon or Intel. Setting core and memory limits needs Apple silicon and macOS 26 or later.

## Change your answers

```sh
runintosh init
```

## Start again

```sh
runintosh reset
```

This deletes your saved answers, so the next `runintosh init` starts from scratch. `runintosh` stays installed.

## Uninstall

```sh
rm -rf ~/.local/bin/runintosh ~/.config/runintosh
```

If the installer added a line ending in `# added by runintosh` to `~/.zshrc` or `~/.bash_profile`, you can delete that too.

## Licence

[Apache 2.0](LICENSE)
