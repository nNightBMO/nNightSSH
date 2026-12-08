#!/usr/bin/env bash
# TUI smoke tests: real pty, scripted keys, isolated HOME/config.
set -uo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
PTY="$ROOT/scripts/pty_run.py"
OUTDIR="${TMPDIR:-/tmp}/nssh-tui-smoke"
mkdir -p "$OUTDIR"

export HOME="$OUTDIR/home"
export XDG_CONFIG_HOME="$OUTDIR/config"
rm -rf "$HOME" "$XDG_CONFIG_HOME"
mkdir -p "$HOME"

# fixture: the developer environment runs a throwaway sshd for E2E checks
SSHD_PIDF=/tmp/opencode/sshd-test/sshd.pid
sshd_up() {
    [ -f "$SSHD_PIDF" ] && kill -0 "$(cat "$SSHD_PIDF" 2>/dev/null)" 2>/dev/null
}

# --- fixture: hosts, snippets, keys, trusted host key -----------------------
NSSH="$ROOT/bin/nssh"
"$NSSH" add --name e2e --hostname 127.0.0.1 --user nnight --port 2222 \
    --identity "$OUTDIR/clientkey" --tags test >/dev/null
"$NSSH" add --name prod-web --hostname 10.0.0.5 --user deploy --tags prod,web \
    --description "Main web server" >/dev/null
"$NSSH" snippets add --name uptime --cmd "uptime" --description "show load" >/dev/null
"$NSSH" key gen --name smoke -C smoke@test >/dev/null
# An existing key outside ~/.ssh: the "import" scenario must find it.
mkdir -p "$HOME/work"
ssh-keygen -q -t ed25519 -f "$HOME/work/id_extra" -N '' -C extra@smoke
# An encrypted key outside ~/.ssh: the TUI passphrase prompt scenario
# imports it (wrong passphrase first, then the right one). The name sorts
# after id_extra so the plain-key import case still hits its own key.
ssh-keygen -q -t ed25519 -f "$HOME/work/id_zzenckey" -N secretpass -C encimport@smoke
mkdir -p "$HOME/.ssh"
if sshd_up; then
    ssh-keyscan -T 3 -p 2222 127.0.0.1 >> "$HOME/.ssh/known_hosts" 2>/dev/null
    # OpenSSH reads the passwd home (ignores $HOME): refresh the fixture
    # entry in the real known_hosts so system-ssh paths (quick, snippet)
    # trust the current throwaway host key.
    REAL_HOME=$(getent passwd "$(id -u)" | cut -d: -f6)
    mkdir -p "$REAL_HOME/.ssh"
    ssh-keygen -R "[127.0.0.1]:2222" -f "$REAL_HOME/.ssh/known_hosts" >/dev/null 2>&1 || true
    ssh-keyscan -T 3 -p 2222 127.0.0.1 >> "$REAL_HOME/.ssh/known_hosts" 2>/dev/null
    # Use the E2E client key prepared by the developer environment.
    cp /tmp/opencode/sshd-test/clientkey "$OUTDIR/clientkey" 2>/dev/null || true
    cp /tmp/opencode/sshd-test/clientkey.pub "$OUTDIR/clientkey.pub" 2>/dev/null || true
    chmod 600 "$OUTDIR/clientkey" 2>/dev/null || true
    # Encrypted identity for the Sessions passphrase prompt scenario.
    # The key is regenerated every run, so the matching authorized_keys line
    # must be replaced too (checking by comment alone would keep the stale
    # key of a previous run and authentication would fail).
    rm -f "$OUTDIR/enckey" "$OUTDIR/enckey.pub"
    ssh-keygen -q -t ed25519 -f "$OUTDIR/enckey" -N secretpass -C enc@smoke
    AK=/tmp/opencode/sshd-test/authorized_keys
    grep -v "enc@smoke" "$AK" > "$AK.tmp" 2>/dev/null || true
    cat "$OUTDIR/enckey.pub" >> "$AK.tmp"
    chmod 600 "$AK.tmp"
    mv "$AK.tmp" "$AK"
    "$NSSH" add --name enc-e2e --hostname 127.0.0.1 --user nnight --port 2222 \
        --identity "$OUTDIR/enckey" --tags test >/dev/null
else
    echo "WARN: test sshd not running on 127.0.0.1:2222 — skipping connect scenarios"
fi

pass=0
fail=0

run_case() {
    local name="$1" script="$2"
    shift 2
    local log="$OUTDIR/${name}.log"
    if python3 "$PTY" --script "$script" --out "$log" "$@" > "$OUTDIR/${name}.result" 2>&1; then
        echo "PASS $name"
        pass=$((pass+1))
    else
        echo "FAIL $name"
        sed 's/^/    /' "$OUTDIR/${name}.result"
        fail=$((fail+1))
    fi
}

# --- scenario scripts -------------------------------------------------------

cat > "$OUTDIR/s_home.keys" <<'EOF'
--- 1.5
key:ctrl-c
EOF

cat > "$OUTDIR/s_hosts.keys" <<'EOF'
key:h
--- 1.5
key:enter
--- 1.5
key:esc
--- 0.5
key:esc
--- 0.5
key:ctrl-c
EOF

cat > "$OUTDIR/s_help.keys" <<'EOF'
--- 1
raw:?
--- 1
key:ctrl-c
EOF

cat > "$OUTDIR/s_form.keys" <<'EOF'
key:h
--- 1.5
key:n
--- 1
type:formtest
--- 0.4
type:form-host.example.com
--- 0.4
type:deploy
--- 0.4
key:ctrl-s
--- 2
key:esc
--- 0.5
key:ctrl-c
EOF

cat > "$OUTDIR/s_snippet.keys" <<'EOF'
key:s
--- 1.5
key:enter
--- 1
type:e2e
--- 0.5
key:enter
--- 3
key:esc
--- 0.5
key:ctrl-c
EOF

cat > "$OUTDIR/s_keys.keys" <<'EOF'
key:k
--- 1.5
key:ctrl-c
EOF

cat > "$OUTDIR/s_history.keys" <<'EOF'
key:y
--- 1.5
key:esc
--- 0.5
key:ctrl-c
EOF

# network scan inside quick connect: tab moves from the input line into
# the embedded scan panel and starts a LAN sweep; ctrl+r sweeps again
# from the input line, where r itself would be typed into the field
cat > "$OUTDIR/s_scan.keys" <<'EOF'
key:c
--- 1
key:tab
--- 2.5
key:tab
--- 0.5
key:ctrl+r
--- 2.5
key:esc
--- 0.5
key:ctrl-c
EOF

# hidden whole-network scan: Ctrl+ё (byte 0x00) pressed three times —
# must land on the Quick connect scan panel with the "every interface"
# scope
cat > "$OUTDIR/s_scanall.keys" <<'EOF'
--- 1.5
raw:\x00
--- 0.2
raw:\x00
--- 0.2
raw:\x00
--- 2.5
key:esc
--- 0.5
key:ctrl-c
EOF

# import a key that already exists under $HOME but is not in ~/.ssh
cat > "$OUTDIR/s_keyimport.keys" <<'EOF'
key:k
--- 1.5
key:i
--- 1.5
key:enter
--- 1.5
key:esc
--- 0.5
key:esc
--- 0.5
key:ctrl-c
EOF

# import an encrypted key: the passphrase prompt opens, a wrong passphrase
# is refused (the field clears), the right one imports the key
cat > "$OUTDIR/s_keypass.keys" <<'EOF'
key:k
--- 1.5
key:i
--- 1.5
key:enter
--- 1
type:wrongpass
--- 1
type:secretpass
--- 1.5
key:esc
--- 0.5
key:esc
--- 0.5
key:ctrl-c
EOF

# mouse: a click on a Home menu row opens that screen (SGR press event;
# rows are 1-based in the protocol: "Keys" is menu row 6 → body line 10 →
# screen line 13 → Y=14)
cat > "$OUTDIR/s_mouse.keys" <<'EOF'
--- 1.5
raw:\x1b[<0;6;14M
--- 1.5
key:ctrl-c
EOF

# mouse: a double click on a Hosts list row opens its detail (two presses
# on the same row inside the double-click window; item0 sits at body line
# 4 → screen line 7 → Y=8)
cat > "$OUTDIR/s_mousedetail.keys" <<'EOF'
--- 1.5
key:h
--- 1.5
raw:\x1b[<0;6;8M
--- 0.1
raw:\x1b[<0;6;8M
--- 1.5
key:ctrl-c
EOF

# the frame's window bar: click the Keys tab (tab bar is screen line 1,
# SGR row 2), jump to Hosts with its digit, then back to Keys with
# alt+5 while the quick input has the focus — there the plain digit
# would be typed into the field instead
cat > "$OUTDIR/s_windows.keys" <<'EOF'
--- 1.5
raw:\x1b[<0;47;2M
--- 1.5
key:2
--- 1.5
key:esc
--- 1
key:3
--- 1
type:10.0.0.5
--- 0.5
key:alt+5
--- 1.5
key:ctrl-c
EOF

# esc on the home screen must quit the program (not silently do nothing)
cat > "$OUTDIR/s_escquit.keys" <<'EOF'
--- 1.5
key:esc
EOF

# q on the home screen must quit too
cat > "$OUTDIR/s_qquit.keys" <<'EOF'
--- 1.5
key:q
EOF

# esc on a sub screen goes back (to home), the next key opens another
# screen — proves it neither quit the app nor stayed put
cat > "$OUTDIR/s_back.keys" <<'EOF'
key:h
--- 1.5
key:esc
--- 0.5
key:k
--- 1.5
key:ctrl-c
EOF

# esc in quick connect goes back instead of being swallowed by the input
cat > "$OUTDIR/s_quickback.keys" <<'EOF'
key:c
--- 1
key:esc
--- 0.5
key:h
--- 1.5
key:ctrl-c
EOF

cat > "$OUTDIR/s_quick.keys" <<'EOF'
key:c
--- 1
type:nnight@127.0.0.1:2222 -i OUTDIR/clientkey
--- 0.5
key:enter
--- 3
type:echo NSSH_QUICK
--- 2
type:exit
--- 2
key:ctrl-c
EOF
sed -i "s|OUTDIR/clientkey|$OUTDIR/clientkey|" "$OUTDIR/s_quick.keys"

cat > "$OUTDIR/s_sessions.keys" <<'EOF'
key:x
--- 1.5
key:ctrl-n
--- 0.5
type:e2e
--- 0.5
key:enter
--- 3
type:echo NSSH_PANE1
--- 2
key:ctrl-n
--- 0.5
type:e2e
--- 0.5
key:enter
--- 3
type:echo NSSH_PANE2
--- 2
key:ctrl-left
--- 0.5
type:echo NSSH_FOCUS
--- 2
key:ctrl-q
--- 0.5
key:ctrl-q
--- 1
key:ctrl-c
EOF

# while a pane is live, esc/q belong to the remote shell — the app must
# neither leave the screen nor quit (a quit would swallow the last echo)
cat > "$OUTDIR/s_panescope.keys" <<'EOF'
key:x
--- 1.5
key:ctrl-n
--- 0.5
type:e2e
--- 0.5
key:enter
--- 3
key:esc
--- 0.5
type:echo STILL_HERE
--- 2
key:q
--- 0.3
key:q
--- 0.5
type:echo AFTER_Q
--- 2
key:ctrl-q
--- 0.5
key:ctrl-q
--- 1
key:ctrl-c
EOF

cat > "$OUTDIR/s_pass.keys" <<'EOF'
key:x
--- 1.5
key:ctrl-n
--- 0.5
type:enc-e2e
--- 0.5
key:enter
--- 1.5
type:secretpass
--- 3
type:echo ENC_OK
--- 2
key:ctrl-q
--- 0.3
key:ctrl-q
--- 1
key:ctrl-c
EOF

# --- run --------------------------------------------------------------------

echo "== TUI smoke (isolated HOME=$HOME) =="
run_case home    "$OUTDIR/s_home.keys"    --expect 'nNightSSH' --expect '1 Home' --expect 'menu:' --expect 'ssh-agent' -- "$NSSH"
run_case hosts   "$OUTDIR/s_hosts.keys"   --expect 'Hosts' --expect 'prod-web' --expect 'Host · e2e' --expect 'address' -- "$NSSH"
run_case help    "$OUTDIR/s_help.keys"    --expect 'keys:' --expect 'navigate' -- "$NSSH"
run_case form    "$OUTDIR/s_form.keys"    --expect 'saved formtest' --expect 'form-host.example.com' -- "$NSSH"
run_case keys    "$OUTDIR/s_keys.keys"    --expect 'agent:' --expect 'id_ed25519_smoke' -- "$NSSH"
run_case history "$OUTDIR/s_history.keys" --expect 'History' -- "$NSSH"
run_case scan    "$OUTDIR/s_scan.keys"    --expect 'scope:' --expect 'probes' --expect 'menu:' -- "$NSSH"
run_case scanall "$OUTDIR/s_scanall.keys" --interval 0.2 \
    --expect 'Quick connect' --expect 'every interface' --expect 'probes' -- "$NSSH"
run_case keyimport "$OUTDIR/s_keyimport.keys" \
    --expect 'not in the inventory' --expect 'imported id_extra' -- "$NSSH"
run_case keypass "$OUTDIR/s_keypass.keys" \
    --expect 'Encrypted key' --expect 'wrong passphrase' --expect 'imported id_zzenckey' -- "$NSSH"
run_case mouse "$OUTDIR/s_mouse.keys" \
    --expect 'copy public key' --expect 'id_ed25519_smoke' -- "$NSSH"
run_case mousedetail "$OUTDIR/s_mousedetail.keys" --interval 0.2 \
    --expect 'Host · e2e' -- "$NSSH"
run_case windows "$OUTDIR/s_windows.keys" \
    --expect 'id_ed25519_smoke' --expect 'prod-web' -- "$NSSH"
# \x1b[?1049l is written by bubbletea only on a clean quit (not SIGKILL)
run_case escquit "$OUTDIR/s_escquit.keys" --expect 'nNightSSH' --expect '\x1b\[\?1049l' -- "$NSSH"
run_case qquit   "$OUTDIR/s_qquit.keys"   --expect 'nNightSSH' --expect '\x1b\[\?1049l' -- "$NSSH"
run_case back    "$OUTDIR/s_back.keys"    --expect 'recheck status' --expect 'id_ed25519_smoke' -- "$NSSH"
run_case quickback "$OUTDIR/s_quickback.keys" --expect 'Quick connect' --expect 'recheck status' -- "$NSSH"

if sshd_up; then
    run_case snippet "$OUTDIR/s_snippet.keys" --expect 'snippet uptime' --expect 'load average' -- "$NSSH"
    run_case quick   "$OUTDIR/s_quick.keys" --timeout 60 \
        --expect 'Sessions' --expect 'NSSH_QUICK' -- "$NSSH"
    run_case sessions "$OUTDIR/s_sessions.keys" --timeout 60 \
        --expect 'Sessions' --expect 'NSSH_PANE1' --expect 'NSSH_PANE2' \
        --expect 'NSSH_FOCUS' -- "$NSSH"
    run_case panescope "$OUTDIR/s_panescope.keys" --timeout 60 \
        --expect 'Sessions' --expect 'STILL_HERE' --expect 'AFTER_Q' -- "$NSSH"
    run_case passphrase "$OUTDIR/s_pass.keys" --timeout 60 \
        --expect 'Encrypted identity' --expect 'ENC_OK' -- "$NSSH"
fi

# inventory must contain the host created through the TUI form
if "$NSSH" list | grep -q formtest; then
    echo "PASS form-persist"
    pass=$((pass+1))
else
    echo "FAIL form-persist (host not in inventory)"
    fail=$((fail+1))
fi

echo
echo "passed=$pass failed=$fail"
[ "$fail" -eq 0 ]
