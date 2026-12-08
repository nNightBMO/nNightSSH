# nNightSSH (`nssh`)

A cross-platform (Linux / macOS / Windows) SSH connection manager: a fast CLI
plus a terminal UI for your hosts, keys, history and prepared commands — with
several live SSH sessions in one window (split panes).

`nssh` does **not** implement the SSH protocol. It wraps the OpenSSH client
already installed on your machine (`ssh`, `scp`, `ssh-keygen`, `ssh-keyscan`),
so agent handling, keys, proxies and ciphers behave exactly the way you are
used to.

## Features

- **Host inventory** — names, `user@host:port`, identity, proxy jump, tags,
  descriptions, per-host port forwards; search by name/hostname/user/tag.
- **Quick connect** — `nssh user@host:port` without touching the inventory;
  in the TUI the network scan lives in the same screen (`tab` opens the
  scan panel).
- **Multiple sessions in one terminal** — split panes (vertical/horizontal),
  focus cycling, per-pane scrollback, passphrase prompt for encrypted keys.
- **Keys & agent** — generate, list, show, delete keys; **import a key that
  already exists** somewhere under your home directory (an encrypted key
  asks for its passphrase); load into `ssh-agent` (again with a passphrase
  prompt for encrypted keys); fetch and trust host keys (`ssh-keyscan`),
  pin a fingerprint per host.
- **Network scan** — find SSH servers on your LAN (`nssh scan`) or on every
  subnet of every interface (`nssh scan --all`); only ports that really answer
  with an SSH banner are reported, one click from the result to quick connect.
  The probe speaks first (some embedded servers wait for the client) and waits
  500 ms, so a sleeping device has time to wake up; the panel always shows
  which network and which ports were swept.
- **Full mouse support** — click menus, list rows, form fields and session
  panes; the wheel scrolls lists and pane scrollback.
- **Prepared commands (snippets)** — run one command on many hosts
  (`nssh do <snippet> <host...>`).
- **Connection history** — every connect/exec/scp/fwd run is journaled and can
  be re-run from the TUI or `nssh history`.
- **File copy** — `nssh cp` local→host, host→local and host→host (via `scp -3`).
- **Tunnels** — `nssh fwd` starts/stops background local/remote/dynamic forwards
  and lists them.
- **`~/.ssh/config` bridge** — `nssh config init` writes all inventory hosts as
  a marked, idempotent block, so plain `ssh nssh-<name>` works too.

## Requirements

- **OpenSSH** (`ssh`, `scp`, `ssh-keygen`, `ssh-keyscan`) — the only runtime
  dependency. Linux, macOS and Windows (built-in since Windows 10) are
  supported.
- Go ≥ 1.22 is needed only to build from source.

## Install

### From source

```sh
git clone https://github.com/nNightBMO/nNightSSH.git && cd nNightSSH
make build          # → bin/nssh
make install        # → $(go env GOPATH)/bin/nssh
```

### Release binaries

Cross-compiled binaries for six targets are produced by:

```sh
make release        # → dist/nssh-{linux,darwin,windows}-{amd64,arm64}[.exe]
```

## Quick start

```sh
nssh                                # open the TUI
nssh add                            # add a host (interactive or --flags)
nssh add --name web --hostname 1.2.3.4 --user deploy --identity ~/.ssh/id_ed25519
nssh list                           # search the inventory
nssh web                            # connect (system ssh passthrough)
nssh status                         # reachability of all hosts (● / ○)
nssh exec web -- systemctl status nginx
nssh cp ./build.tgz web:/tmp/       # copy files
nssh do uptime web db               # run a snippet on several hosts
nssh key scan github.com            # fetch host keys
nssh key import ~/keys/deploy       # register an existing key
nssh scan                           # find SSH servers on the local network
```

## CLI

```
nssh                              open the TUI
nssh <host>                       quick connect (alias or user@host[:port])
nssh add                          add a host (interactive or --flags)
nssh edit <host>                  edit a host
nssh rm <host>                    remove a host
nssh list [--search s] [--tag t]  list hosts (search: name, hostname, tag)
nssh status [host]                check reachability (all hosts without args)
nssh exec <host> -- <cmd...>      run a command (streamed output)
nssh do <snippet> <host...>       run a prepared command on hosts
nssh snippets list|add|rm|edit    manage snippets
nssh cp <src> <dst>               copy local→host / host→local / host→host
nssh fwd <host> [--spec] start|stop|list   port-forward tunnels
nssh key gen|list|import|find|add|rm|show|scan|known   keys and known_hosts
nssh scan [--all] [--target R] [--ports P] [--timeout T]   find SSH servers on the network
nssh history [--limit n] [--search s]      connection history
nssh config init|export           write ~/.ssh/config block / export JSON
nssh version                      version (injected via ldflags)
```

Errors are printed as `nssh: <message>` with exit code 1, and every message
says what to do next (e.g. `nssh: host "web" not found — run: nssh list`).

## The TUI

Running `nssh` with no arguments opens the TUI (bubbletea). Every window
lives in the same frame, so the functions never leave the screen — the
windows are in the tab bar on top, the actions of the open window are in
the button row at the bottom:

```
Hosts                                       nNightSSH v0.1.0   ← header
1 Home │ 2 Hosts │ 3 Quick │ … │ 7 History                    ← windows
──────────────────────────────────────────────────────────────
│                                                             │
│   the active window opens in this free area                │
│                                                             │
──────────────────────────────────────────────────────────────
[filter (/)] [details (enter)] [new host (n)] [edit (e)] …    ← actions
imported host "web"                                           ← status
1-7 / alt+1-7 switch window  esc  q quit  ^c quit  ? help    ← keys
```

Every connection opens **inside** the application: `enter` (quick connect,
host detail, a history entry) becomes a pane of the Sessions window, so the
TUI never hands its terminal to `ssh` and never closes. A host the built-in
client cannot authenticate keeps the escape hatch — `enter` on the failed
pane runs the system `ssh` for it.

| Screen        | What it does                                                     |
|---------------|------------------------------------------------------------------|
| **Home**      | menu, ssh-agent status, recent hosts                             |
| **Hosts**     | inventory with filter (`/`), lazy `●`/`○` status, `n` new host   |
| **Detail**    | all fields; enter=connect (in Sessions), `e` edit, `d` delete, `c` copy URL |
| **Quick**     | free-form `user@host[:port] [-i key] [-p port]` connect + embedded network scan (`tab`; `ctrl+r` sweeps again, `ctrl+t` toggles the scope) |
| **Form**      create/edit host (validation, auto-name from hostname)   |
| **Sessions**  | split-pane live SSH sessions (see below)                         |
| **Keys**      | keys + agent: gen, `i` import an existing key (passphrase prompt), add/remove agent, rm |
| **Snippets**  | prepared commands; enter → pick hosts → run in log               |
| **History**   | journal; enter = reconnect, `d` delete entry, `x` clear          |
| **Log**       | live output of any operation; `enter`/`esc` back                  |
| **Help**      | `?` — key table for the current screen                           |

### Global keys

The same scheme works on every screen. Text fields and live session panes
are the exception: there your keystrokes belong to the field / remote shell.

| Key       | Action                                                             |
|-----------|--------------------------------------------------------------------|
| `1`-`7`   | switch window (tab bar on top: Home, Hosts, Quick, Sessions, …)    |
| `alt+1`-`alt+7` | the same, **while an input field has the focus** — the plain digit would be typed into the field. `ctrl+4`…`ctrl+7` do it too where the terminal sends those control bytes (`ctrl+1` sends nothing and `ctrl+3` is plain `esc` in most terminals) |
| `esc`     | close help → cancel input/filter → go back; on Home it quits       |
| `q`       | quit (press twice while an operation or a session is still running)|
| `ctrl+c`  | force quit (forwarded to the remote while a session pane is focused)|
| `?`       | show/hide the full key table of the current screen                 |
| `enter`   | select / confirm                                                   |

Per-screen keys are the button row at the bottom and the `?` table:
`h c x s y k` jump straight from Home, list screens use `n` new / `e` edit /
`d` delete / `r` refresh / `/` filter, `enter` opens the selection. An input
(filter, form field, quick connect) captures its digits and `q`/`?` as text —
`esc` leaves it, `alt+1-7` still switches windows.

### Mouse

The TUI is fully mouse-operable (clicks and wheel; no motion tracking):

| Action                      | Effect                                            |
|-----------------------------|---------------------------------------------------|
| click a window tab          | switch to that window (from anywhere)             |
| click a Home menu row       | open that screen                                  |
| click a list row            | select it; a second click on the same row = `enter` |
| click a form field / input  | focus it and place the caret at the click         |
| click a scan result row     | select it; a double click puts it into the input  |
| click a session pane        | focus that pane (focus follows the mouse)         |
| wheel                       | lists move like `↑`/`↓`; a live pane scrolls its scrollback |

### Sessions (split panes)

`x` on the Home screen (or `ctrl+n` anywhere in Sessions) opens a pane for any
inventory host. Multiple panes live in one terminal window:

| Key                    | Action                                        |
|------------------------|-----------------------------------------------|
| `ctrl+n`               | open a pane (host picker)                     |
| `ctrl+arrows`          | split left/right/up/down                      |
| `shift+tab` / `ctrl+arrows` | cycle focus                             |
| `ctrl+w`               | close the focused pane                        |
| `ctrl+q`               | confirm: close all sessions and leave         |
| `shift+up` / `shift+dn`| scroll the pane's scrollback                  |
| `enter` (error pane)   | open the host with system `ssh` instead       |

Encrypted identity files prompt for a passphrase before dialing. The Go
session client resolves the host the same way `ssh -G` does, authenticates via
`ssh-agent` or your identity files, and follows the same known_hosts policy
as the CLI (TOFU-append for new hosts; an optional pinned fingerprint per
host refuses changed keys with a possible-MITM warning).

## How hosts work

- **Inventory** — `hosts.json` in your config directory (see below). Each host
  has a `name` (the alias you type), `hostname`, `user`, `port`, `identity`,
  `proxy_jump`, `tags`, `description`, optional `forwards` and `on_connect`
  commands, and an optional `known_hosts_fp` fingerprint pin.
- **Connecting** — `nssh <host>` and all `nssh exec/cp/fwd/status` calls wrap
  the system `ssh`/`scp` with the host's parameters; nothing is re-implemented.
  Non-interactive calls run with `BatchMode` + `StrictHostKeyChecking=accept-new`
  so they never hang on a prompt.
- **Proxy jump** — `proxy_jump` maps to `ssh -J`; the jump host must exist in
  the inventory (`nssh config init` writes it as `ProxyJump nssh-<name>`).
- **Tunnels** — `nssh fwd <host> --spec local:127.0.0.1:5432:db:5432 start`
  runs `ssh -N -L/-R/-D` in the background, records a state file
  (`fwd/*.json`), and `stop` terminates it (ControlMaster socket on Unix,
  pid-kill on Windows). `nssh fwd list` shows running tunnels.
- **known_hosts policy** — system-ssh operations trust `accept-new` (TOFU);
  `nssh key scan` fetches keys, `nssh key known` appends one and **refuses a
  changed key**; a per-host `known_hosts_fp` pin makes the session client
  refuse mismatches.
- **History** — `history.json` journals every operation (kind, target,
  status, duration, command); re-run entries from the TUI or `history`.
- **Snippets** — `snippets.json` stores named commands with tags;
  `nssh do <snippet> <host...>` streams output per host.

## Configuration

All state lives in `os.UserConfigDir()/nssh` (e.g. `~/.config/nssh` on Linux,
`~/Library/Application Support/nssh` on macOS, `%AppData%\nssh` on Windows).
Files are JSON with a `version` field and are written atomically (temp file +
rename); CRLF input is tolerated.

| File            | Contents                                                     |
|-----------------|--------------------------------------------------------------|
| `config.json`   | `version`, `defaults` (`user`, `port`, `identity`), `recent`, `last_host` |
| `hosts.json`    | `version`, `hosts[]` (see «How hosts work»)                   |
| `snippets.json` | `version`, `snippets[]` (`name`, `command`, `description`, `tags`) |
| `history.json`  | connection journal entries                                   |
| `fwd/*.json`    | running tunnel state (label, spec, pid/socket)                |

`nssh config export` prints the inventory as JSON; `nssh config init` writes a
marked block (`# >>> nssh >>>` … `# <<< nssh <<<`) into `~/.ssh/config`,
rewriting only that block on every run.

## Development

```sh
make build      # bin/nssh with version via ldflags
make test       # go test ./...
make vet        # go vet for linux + windows + darwin
make fmt        # gofmt -w
make release    # 6 cross-built binaries in dist/
```

Tests use an isolated config dir (no touching your real `~/.config/nssh`);
`scripts/tui_smoke.sh` drives the TUI over a PTY (23 scenarios — including
mouse clicks and the passphrase prompt), and `scripts/cli_e2e.sh` runs the
full CLI chain (add → status → exec → cp → fwd → key scan → key import)
against a throwaway sshd.

Project layout: `cmd/nssh` (entry), `internal/cli` (cobra commands),
`internal/tui` (bubbletea screens), `internal/session` (Go SSH client +
vt10x for split panes), `internal/ops` (all long-running logic with a single
`emit(string)` output path shared by CLI and TUI), `internal/ssh` (thin
wrappers over system OpenSSH), `internal/{config,host,snippet,history}` (JSON
stores).

## License

MIT — see [LICENSE](LICENSE).
