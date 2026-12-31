#!/bin/bash
# Checks an installed runintosh on a real Mac. Usage: test/smoke.sh [path to runintosh]
set -euo pipefail

bin=${1:-$(command -v runintosh)} || { echo "runintosh is not on PATH" >&2; exit 1; }
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export XDG_CONFIG_HOME="$tmp/xdg" XDG_DATA_HOME="$tmp/data"
config="$XDG_CONFIG_HOME/runintosh/config.json"

fail() { echo "FAIL: $*" >&2; exit 1; }
pass() { echo "ok: $*"; }
saved() { plutil -extract "$1" raw -o - "$config"; }
equals() { [ "$2" = "$3" ] || fail "$1: expected '$3', got '$2'"; }
# refused <expected message> <args...>: init must fail, say why, and save nothing.
refused() {
  local want=$1 out; shift
  rm -f "$config"
  if out=$("$bin" init "$@" 2>&1 </dev/null); then fail "accepted: init $*"; fi
  [[ $out == *"$want"* ]] || fail "init $*: expected '$want', got: $out"
  [ ! -e "$config" ] || fail "init $*: saved a config after refusing"
}
mac_state() { pmset -g custom; ls "$HOME/Library/LaunchAgents" 2>/dev/null || true; }

major=$(sw_vers -productVersion | cut -d. -f1)
vm=no
if [ "$major" -ge 26 ] && [ "$(sysctl -n kern.hv_support)" = 1 ]; then vm=yes; fi
echo "macOS $major, $(uname -m), Linux VM supported: $vm"
before=$(mac_state)

"$bin" --help | grep -q "runintosh init" || fail "help does not mention init"
pass "help"

# --allow-public-repo skips the GitHub lookup, so this does not depend on the network.
OTEL_EXPORTER_OTLP_METRICS_HEADERS="dd-api-key=smoke-secret" "$bin" init --yes --use runner,sandcastle --device dedicated --repo example/app \
  --allow-public-repo --start boot --jobs 2 --keep-awake --metrics-endpoint https://example.com/v1/metrics >/dev/null
equals uses.0 "$(saved uses.0)" runner
equals uses.1 "$(saved uses.1)" sandcastle
equals repo "$(saved runner.repo)" example/app
equals start "$(saved runner.start)" boot
equals jobs "$(saved runner.jobs)" 2
equals run_in "$(saved run_in)" direct
equals keep_awake "$(saved keep_awake)" true
equals metrics "$(saved metrics.endpoint)" https://example.com/v1/metrics
key="$XDG_CONFIG_HOME/runintosh/metrics-headers"
equals headers "$(cat "$key")" dd-api-key=smoke-secret
equals "key file permissions" "$(stat -f %Lp "$key")" 600
if grep -q smoke-secret "$config"; then fail "the key is in the config"; fi
pass "choices are saved to the default location"

vm_args=(--yes --use sandcastle --device personal --run-in linux-vm)
if [ "$vm" = yes ]; then
  rm -f "$config"
  "$bin" init "${vm_args[@]}" --cpus 2 --memory 2 >/dev/null
  equals cpus "$(saved vm.cpus)" 2
  equals memory "$(saved vm.memory_gb)" 2
  refused "cores must be between" "${vm_args[@]}" --cpus $(($(sysctl -n hw.ncpu) + 1))
  refused "memory must be between" "${vm_args[@]}" --memory $(($(sysctl -n hw.memsize) >> 30))
  pass "VM limits are saved, and impossible ones refused"
else
  refused "a Linux VM needs" "${vm_args[@]}"
  pass "the Linux VM is refused"
fi

refused "jobs at once must be" --yes --use runner --device personal --repo example/app --allow-public-repo --jobs 0
refused "needs a terminal" --use sandcastle --device personal
refused "need --run-in linux-vm" --yes --use sandcastle --device personal --cpus 2
pass "invalid use is refused"

rm -f "$config"
# As screen, because prompts otherwise wait seconds for colours expect can't report.
TERM=screen-256color expect -f - "$bin" "$vm" <<'EXPECT' || fail "interactive prompts"
log_user 0
set timeout 20
# Resize from inside: doing it from here can close the terminal before init opens it.
spawn sh -c {stty rows 40 columns 120; exec "$0" init} [lindex $argv 0]
proc answer {question args} {
  expect {
    $question {}
    timeout { puts "timed out waiting for: $question"; exit 1 }
    eof { puts "exited before: $question"; exit 1 }
  }
  foreach key $args { after 300; send -- $key }
}
set down "\033\[B"
answer "want to use this Mac" $down " " "\r"
answer "kind of Mac" $down "\r"
if {[lindex $argv 1] eq "yes"} { answer "Where should jobs" "\r" }
answer "Save these choices" "\r"
expect eof
exit [lindex [wait] 3]
EXPECT
equals uses.0 "$(saved uses.0)" sandcastle
equals device "$(saved device)" personal
pass "interactive prompts"

if "$bin" reset >/dev/null 2>&1 </dev/null; then fail "reset did not ask first"; fi
[ -e "$config" ] || fail "reset deleted the config without confirmation"
"$bin" reset --yes >/dev/null
[ ! -e "$config" ] || fail "reset kept the config"
[ ! -e "$key" ] || fail "reset kept the metrics key"
"$bin" reset --yes | grep -q "Nothing to reset" || fail "a second reset should find nothing"
pass "reset"

# refuses <expected message> <command...>: any other command must fail and say why.
refuses() {
  local want=$1 out; shift
  if out=$("$bin" "$@" 2>&1 </dev/null); then fail "accepted: $*"; fi
  [[ $out == *"$want"* ]] || fail "$*: expected '$want', got: $out"
}
refuses "runintosh init" setup --yes
refuses "no runner yet" start
refuses "needs a terminal" telemetry
refuses "no runner yet" workflows
refuses "no runner yet" status
"$bin" init --yes --use sandcastle --device personal >/dev/null
refuses "needs a terminal" setup
refuses "nothing to set up" setup --yes
[ ! -e "$XDG_DATA_HOME" ] || fail "a refused setup left files behind"
pass "setup, start, telemetry, workflows and status are refused until they can work"

# Only on throwaway Macs: elsewhere this could replace your own login item.
if [ "${CI:-}" = true ]; then
  "$bin" init --yes --use sandcastle --device dedicated --keep-awake >/dev/null
  "$bin" setup --yes >/dev/null
  launchctl list | grep -q com.runintosh.keepawake || fail "setup did not keep the Mac awake"
  "$bin" reset --yes >/dev/null
  if launchctl list | grep -q com.runintosh.keepawake; then fail "reset left the keep-awake login item running"; fi
  [ ! -e "$XDG_DATA_HOME/runintosh" ] || fail "reset left files behind"
  pass "setup keeps the Mac awake, and reset undoes it"
fi
rm -f "$config"

[ "$before" = "$(mac_state)" ] || fail "sleep settings or launch agents were changed"
pass "the Mac's settings are unchanged"
