#!/bin/bash
# Installs or updates runintosh, then starts `runintosh init`.
#
#   curl -fsSL https://raw.githubusercontent.com/calinbogdan/runintosh/main/install.sh | bash
#
# Optional environment variables:
#   RUNINTOSH_VERSION       version to install, such as v0.1.0 (default: newest)
#   RUNINTOSH_INSTALL_DIR   where to put the program (default: ~/.local/bin)
#   RUNINTOSH_NO_INIT=1     install only
#   RUNINTOSH_DOWNLOAD_URL  folder URL holding the release files, for testing
set -euo pipefail

repo_url=https://github.com/calinbogdan/runintosh
tmp=

fail() { echo "Error: $*" >&2; exit 1; }
fetch() { curl -fsSL --retry 3 --proto '=https,file' "$1" -o "$2"; }

newest_version() {
  local url tag
  # GitHub's "latest" skips pre-releases; until there is a stable release, use the feed.
  url=$(curl -fsSL --retry 3 -o /dev/null -w '%{url_effective}' "$repo_url/releases/latest" || true)
  case $url in
    */releases/tag/v*) tag=${url##*/} ;;
    *) tag=$(curl -fsSL --retry 3 "$repo_url/releases.atom" | sed -n 's|.*/releases/tag/\(v[0-9A-Za-z.+-]*\)".*|\1|p' | sed -n 1p) ;;
  esac
  [ -n "$tag" ] || fail "couldn't find a release at $repo_url/releases"
  echo "$tag"
}

add_to_path() {
  local dir=$1 profile line
  case ":$PATH:" in *":$dir:"*) return ;; esac
  line="export PATH=\"$dir:\$PATH\" # added by runintosh"
  case ${SHELL:-} in
    */zsh) profile="${ZDOTDIR:-$HOME}/.zshrc" ;;
    */bash) profile="$HOME/.bash_profile" ;;
    *) echo "Add $dir to your PATH to run runintosh by name."; return ;;
  esac
  if ! grep -qsF "$line" "$profile"; then
    printf '\n%s\n' "$line" >> "$profile"
    echo "Added $dir to your PATH in $profile."
  fi
  echo "Open a new terminal window to run runintosh by name."
}

# Everything runs from main, so a download cut short does nothing.
main() {
  local macos dir url archive expected config
  [ "$(uname -s)" = Darwin ] || fail "runintosh only runs on macOS"
  [ "$(id -u)" -ne 0 ] || fail "run this as your normal user, without sudo"
  macos=$(sw_vers -productVersion)
  [ "${macos%%.*}" -ge 13 ] || fail "runintosh needs macOS 13 or later; this Mac has $macos"
  # Ask the hardware: uname reports Intel when Terminal runs under Rosetta.
  [ "$(sysctl -n hw.optional.arm64 2>/dev/null || true)" = 1 ] || fail "runintosh needs a Mac with Apple silicon; this one has an Intel processor"

  dir=${RUNINTOSH_INSTALL_DIR:-$HOME/.local/bin}
  url=${RUNINTOSH_DOWNLOAD_URL:-}
  if [ -z "$url" ]; then
    RUNINTOSH_VERSION=${RUNINTOSH_VERSION:-$(newest_version)}
    url="$repo_url/releases/download/$RUNINTOSH_VERSION"
  fi
  archive="runintosh_darwin_arm64.tar.gz"

  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  echo "Downloading runintosh${RUNINTOSH_VERSION:+ $RUNINTOSH_VERSION}..."
  fetch "$url/$archive" "$tmp/$archive" || fail "couldn't download $url/$archive"
  fetch "$url/checksums.txt" "$tmp/checksums.txt" || fail "couldn't download $url/checksums.txt"
  expected=$(awk -v f="$archive" '$2 == f { print $1 }' "$tmp/checksums.txt")
  [ -n "$expected" ] && [ "$(shasum -a 256 "$tmp/$archive" | cut -d' ' -f1)" = "$expected" ] ||
    fail "the download doesn't match its checksum; nothing was installed"
  tar -xzf "$tmp/$archive" -C "$tmp" runintosh
  "$tmp/runintosh" --version >/dev/null || fail "the downloaded program doesn't run on this Mac"

  mkdir -p "$dir"
  # Copy then rename, so an update never leaves a half-written program.
  cp "$tmp/runintosh" "$dir/.runintosh.new"
  mv -f "$dir/.runintosh.new" "$dir/runintosh"
  echo "Installed $("$dir/runintosh" --version) to $dir/runintosh"
  add_to_path "$dir"

  config="${XDG_CONFIG_HOME:-$HOME/.config}/runintosh/config.json"
  if [ -n "${RUNINTOSH_NO_INIT:-}" ]; then
    return
  elif [ -e "$config" ]; then
    echo "Your saved choices are unchanged. To change them, run: runintosh init"
  elif [ -t 1 ]; then
    # This script may be arriving on stdin, so read answers from the terminal on stdout.
    "$dir/runintosh" init <&1 || echo "To continue later, run: $dir/runintosh init"
  else
    echo "Next, run: $dir/runintosh init"
  fi
}

main "$@"
