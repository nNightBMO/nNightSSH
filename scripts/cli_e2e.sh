#!/usr/bin/env bash
# CLI E2E against the throwaway sshd (§8): add → status → exec → cp → fwd
# → key scan, plus history journal checks. Isolated HOME/config.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
NSSH="$ROOT/bin/nssh"
OUTDIR="${TMPDIR:-/tmp}/nssh-cli-e2e"
SSHD_PIDF=/tmp/opencode/sshd-test/sshd.pid

if ! [ -f "$SSHD_PIDF" ] || ! kill -0 "$(cat "$SSHD_PIDF" 2>/dev/null)" 2>/dev/null; then
    echo "SKIP: test sshd not running on 127.0.0.1:2222"
    exit 0
fi

rm -rf "$OUTDIR"
mkdir -p "$OUTDIR"
export HOME="$OUTDIR/home"
export XDG_CONFIG_HOME="$OUTDIR/config"
mkdir -p "$HOME/.ssh"

# fixture: trusted host key + the E2E client key
# NOTE: OpenSSH resolves the home directory from passwd and ignores $HOME,
# so the fixture host key must be trusted in the real ~/.ssh/known_hosts
# (system-ssh operations: status/exec/cp/fwd).
REAL_HOME=$(getent passwd "$(id -u)" | cut -d: -f6)
mkdir -p "$REAL_HOME/.ssh"
ssh-keygen -R "[127.0.0.1]:2222" -f "$REAL_HOME/.ssh/known_hosts" >/dev/null 2>&1 || true
ssh-keyscan -T 3 -p 2222 127.0.0.1 >> "$REAL_HOME/.ssh/known_hosts" 2>/dev/null
ssh-keyscan -T 3 -p 2222 127.0.0.1 >> "$HOME/.ssh/known_hosts" 2>/dev/null
CLIENTKEY=/tmp/opencode/sshd-test/clientkey

pass=0
fail=0
ok()   { echo "PASS $1"; pass=$((pass+1)); }
bad()  { echo "FAIL $1"; shift; sed 's/^/    /' <<<"$*"; fail=$((fail+1)); }

echo "== CLI E2E (isolated HOME=$HOME) =="

# --- add + list ------------------------------------------------------------
if "$NSSH" add --name e2e --hostname 127.0.0.1 --user nnight --port 2222 \
        --identity "$CLIENTKEY" --tags test >"$OUTDIR/add.log" 2>&1 &&
        "$NSSH" list | grep -q e2e; then
    ok add-list
else
    bad add-list "$(cat "$OUTDIR/add.log")"
fi

# --- status ----------------------------------------------------------------
if "$NSSH" status e2e >"$OUTDIR/status.log" 2>&1 && grep -q '●' "$OUTDIR/status.log"; then
    ok status
else
    bad status "$(cat "$OUTDIR/status.log")"
fi

# --- exec ------------------------------------------------------------------
if "$NSSH" exec e2e -- echo E2E_EXEC_OK >"$OUTDIR/exec.log" 2>&1 &&
        grep -q E2E_EXEC_OK "$OUTDIR/exec.log"; then
    ok exec
else
    bad exec "$(cat "$OUTDIR/exec.log")"
fi

# --- cp: local → host → local ---------------------------------------------
echo "payload-$RANDOM-$RANDOM" > "$OUTDIR/up.txt"
if "$NSSH" cp "$OUTDIR/up.txt" "e2e:/tmp/nssh-e2e-up.txt" >"$OUTDIR/cp1.log" 2>&1 &&
        "$NSSH" cp "e2e:/tmp/nssh-e2e-up.txt" "$OUTDIR/down.txt" >"$OUTDIR/cp2.log" 2>&1 &&
        cmp -s "$OUTDIR/up.txt" "$OUTDIR/down.txt"; then
    ok cp-roundtrip
else
    bad cp-roundtrip "$(cat "$OUTDIR/cp1.log" "$OUTDIR/cp2.log")"
fi

# --- fwd: start → port open → list → stop → port closed --------------------
FWD_PORT=15999
port_open() { (exec 3<>"/dev/tcp/127.0.0.1/$FWD_PORT") 2>/dev/null && exec 3>&- && return 0; return 1; }

"$NSSH" fwd e2e --spec "local:127.0.0.1:${FWD_PORT}:127.0.0.1:2222" start \
    >"$OUTDIR/fwd-start.log" 2>&1
fwd_started=0
if port_open; then fwd_started=1; fi

if [ "$fwd_started" = 1 ] &&
        "$NSSH" fwd list >"$OUTDIR/fwd-list.log" 2>&1 &&
        grep -q e2e "$OUTDIR/fwd-list.log" &&
        grep -q -- "-L127.0.0.1:${FWD_PORT}" "$OUTDIR/fwd-list.log"; then
    ok fwd-start-list
else
    bad fwd-start-list "$(cat "$OUTDIR/fwd-start.log" "$OUTDIR/fwd-list.log" 2>/dev/null)"
fi

if "$NSSH" fwd e2e stop >"$OUTDIR/fwd-stop.log" 2>&1; then
    # give the listener a moment to disappear
    for _ in 1 2 3 4 5; do port_open || break; sleep 0.3; done
    if ! port_open; then ok fwd-stop; else bad fwd-stop "port $FWD_PORT still open"; fi
else
    bad fwd-stop "$(cat "$OUTDIR/fwd-stop.log")"
fi

# --- key scan --------------------------------------------------------------
if "$NSSH" key scan 127.0.0.1 -p 2222 >"$OUTDIR/scan.log" 2>&1 &&
        grep -qE 'ssh-(ed25519|rsa|ecdsa)' "$OUTDIR/scan.log"; then
    ok key-scan
else
    bad key-scan "$(cat "$OUTDIR/scan.log")"
fi

# --- key import: an existing key joins the inventory ------------------------
mkdir -p "$OUTDIR/keys"
ssh-keygen -q -t ed25519 -f "$OUTDIR/keys/legacy" -N '' -C legacy@e2e
if "$NSSH" key import "$OUTDIR/keys/legacy" --name legacy >"$OUTDIR/import.log" 2>&1 &&
        "$NSSH" key list 2>&1 | grep -q legacy &&
        [ -f "$HOME/.ssh/legacy" ] && [ -f "$HOME/.ssh/legacy.pub" ]; then
    ok key-import
else
    bad key-import "$(cat "$OUTDIR/import.log")"
fi
# a duplicate import must be refused with an actionable message
if "$NSSH" key import "$OUTDIR/keys/legacy" --name legacy >"$OUTDIR/import2.log" 2>&1; then
    bad key-import-dup "second import unexpectedly succeeded"
elif grep -q -- '--force' "$OUTDIR/import2.log"; then
    ok key-import-dup
else
    bad key-import-dup "$(cat "$OUTDIR/import2.log")"
fi

# --- key import/add: an encrypted key without a terminal must not hang ------
# stdin is /dev/null here, so the hidden prompt cannot ask: the error has
# to explain how to unlock the key non-interactively instead.
ssh-keygen -q -t ed25519 -f "$OUTDIR/keys/enckey" -N secretpass -C enc@e2e
if "$NSSH" key import "$OUTDIR/keys/enckey" </dev/null >"$OUTDIR/import-enc.log" 2>&1; then
    bad key-import-enc "encrypted import without a terminal unexpectedly succeeded"
elif grep -q 'encrypted' "$OUTDIR/import-enc.log" && grep -q 'ssh-keygen -p' "$OUTDIR/import-enc.log"; then
    ok key-import-enc
else
    bad key-import-enc "$(cat "$OUTDIR/import-enc.log")"
fi
if command -v ssh-add >/dev/null 2>&1; then
    if "$NSSH" key add "$OUTDIR/keys/enckey" </dev/null >"$OUTDIR/keyadd-enc.log" 2>&1; then
        bad key-add-enc "encrypted agent load without a terminal unexpectedly succeeded"
    elif grep -q 'encrypted' "$OUTDIR/keyadd-enc.log" && grep -q 'ssh-keygen -p' "$OUTDIR/keyadd-enc.log"; then
        ok key-add-enc
    else
        bad key-add-enc "$(cat "$OUTDIR/keyadd-enc.log")"
    fi
fi

# --- network scan: the fixture sshd answers on 127.0.0.1:2222 ---------------

if "$NSSH" scan --target 127.0.0.1 --ports 2222 --timeout 500ms >"$OUTDIR/netscan.log" 2>&1 &&
        grep -q '127.0.0.1:2222' "$OUTDIR/netscan.log" &&
        grep -q 'SSH service(s) found' "$OUTDIR/netscan.log"; then
    ok net-scan
else
    bad net-scan "$(cat "$OUTDIR/netscan.log")"
fi
# an invalid port list must fail with an actionable message
if "$NSSH" scan --target 127.0.0.1 --ports nope >"$OUTDIR/netscan2.log" 2>&1; then
    bad net-scan-badports "invalid --ports unexpectedly accepted"
elif grep -q 'invalid port' "$OUTDIR/netscan2.log"; then
    ok net-scan-badports
else
    bad net-scan-badports "$(cat "$OUTDIR/netscan2.log")"
fi

# --- history journal (scp + fwd kinds recorded) ----------------------------
if "$NSSH" history >"$OUTDIR/history.log" 2>&1 &&
        grep -q 'scp' "$OUTDIR/history.log" &&
        grep -q 'fwd' "$OUTDIR/history.log"; then
    ok history-kinds
else
    bad history-kinds "$(cat "$OUTDIR/history.log")"
fi

# --- cleanup ---------------------------------------------------------------
"$NSSH" exec e2e -- rm -f /tmp/nssh-e2e-up.txt >/dev/null 2>&1 || true
"$NSSH" fwd e2e stop >/dev/null 2>&1 || true

echo
echo "passed=$pass failed=$fail"
[ "$fail" -eq 0 ]
