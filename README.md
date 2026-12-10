# microwave

**Real Windows for your agents. Reheated in seconds, gone when they're done.**

`microwave` runs a real Windows 11 ARM machine on your Apple Silicon Mac.
It doesn't boot when you ask for it: it *reheats*. `setup` cooks Windows
once and freezes it mid-run; `microwave up` restores that running,
logged-in Windows in about 2-3 seconds. Your agent (or you) can run
commands in cmd, PowerShell, pwsh, Git Bash and WSL, copy files both ways,
open a real Windows Terminal window, type into it, read the clipboard and
take screenshots. `microwave down` throws the whole thing away.

```console
$ microwave up
  ✓ prepare              166ms   throwaway overlay
  ✓ restore              1.8s    warm state loaded
  ✓ ssh                  479ms   ssh ready, shared connection
  ✓ clock                272ms   synced
⊞ Windows ready in 2.7s
  ssh  127.0.0.1:42122  user agent
  mcp  microwave mcp

  next: microwave exec -- ver

$ microwave exec --shell gitbash -- 'uname -s; echo "it works"'
MINGW64_NT-10.0-26300-ARM64
it works
```


It's local, free and offline-capable, and it has an agent-first interface:
`--json` on every command, an MCP server, and a drop-in agent skill.

## Measured on a 16 GB M-series Mac in Low Power Mode (macOS 26, QEMU 11.1.3)

| | |
|---|---|
| `microwave up` (restore → SSH → clock) | **median 1.7 s**, p95 1.9 s (bench, 10 rounds) |
| full round: `up` → `exec` → `down` | **median 2.1 s**, p95 2.3 s, 10/10 passed, 0 QEMU left |
| `exec`, VM up | ~0.3-0.5 s (cmd, Git Bash, WSL); ~1.5-2.2 s (PowerShell, its own startup) |
| `down` | ~0.14 s |
| 8 agents in parallel, 5 shells, one VM | 2.75 s for all |
| `microwave setup`, from the ISO | 30 min (install 24 m 51 s, warm state 5 m 05 s); cold boot to SSH 17.6 s |
| image on disk | ~12 GB base + ~6 GB warm overlay + 2.6 GB saved state |
| `status` | 29 ms · binary 19 MB, no runtime |

The bench re-reads the 2.6 GB saved state from the macOS file cache. The
first `up` after a Mac reboot reads it from disk, so it's slower.

## Install

Requirements: an Apple Silicon Mac, macOS 15+, `brew install qemu` (11.1 or
newer), ~40 GB free disk for the first build, 16 GB RAM recommended.

```bash
go install github.com/vipulgupta2048/microwave/cmd/microwave@latest
```

```bash
microwave doctor
```

```bash
microwave setup
```

`setup` checks your Mac and asks for a Windows 11 ARM64 ISO link from
<https://www.microsoft.com/software-download/windows11arm64>; the link is
per-session, so you paste it, or pass `--iso-file` for an ISO you already
have. It then verifies and downloads everything else and builds the image
unattended (about 30 min, live progress, elapsed time only). It only runs
once.

## Use

```bash
microwave up                                        # start (others start it on demand too)
microwave exec -- ver                               # cmd by default
microwave exec --shell pwsh -- '$PSVersionTable'
microwave exec --shell wsl --cwd C:/box/work -- 'ls -la'
microwave cp ./app.zip win:C:/box/work/             # host -> guest
microwave cp -r win:C:/box/work/out ./out           # guest -> host
microwave screenshot -o screen.png
microwave term open --host wt --shell powershell -- 'Get-Date'   # real Windows Terminal
microwave term type 'echo hi' && microwave term key enter
microwave term clipboard                            # the desktop clipboard, as text
microwave term shot -o term.png
microwave shell --shell gitbash                     # interactive
microwave vnc                                       # watch it in Screen Sharing
microwave status
microwave down
```

`exec` streams output and exits with the guest command's exit code. Every
command takes `--json` and then prints exactly one JSON object on stdout.

Exit codes: `0` ok · `1` failed (or the guest's own code for `exec`) · `2`
setup or usage problem, with the fix in the message · `124` hard deadline
hit (VM torn down if this command started it) · `130` interrupted.

## For agents

**One command.** `microwave agents add` adds the MCP server to every coding
agent it finds on this Mac, and installs the skill where the agent has a skills
folder. `microwave agents` shows what it found and what is connected;
`--dry-run` prints the exact change first; `microwave agents remove` undoes it.
Existing config is kept, and a `.bak` copy is made before the first edit. A file
that changes while microwave edits it is left alone (run the command again), so
quit an agent that rewrites its own config while running, such as Claude Code,
before `agents add`.

| Agent | MCP config | Skill folder |
| --- | --- | --- |
| Claude Code (`claude`) | `~/.claude.json` | `~/.claude/skills` |
| Codex (`codex`) | `~/.codex/config.toml` | `~/.agents/skills` |
| Cursor (`cursor`) | `~/.cursor/mcp.json` | `~/.cursor/skills` |
| VS Code, Copilot (`vscode`) | `~/.copilot/mcp-config.json` | `~/.copilot/skills` |
| Gemini CLI (`gemini`) | `~/.gemini/settings.json` | `~/.gemini/skills` |
| Antigravity (`antigravity`) | `~/.gemini/config/mcp_config.json` | `~/.gemini/config/skills` |
| Zed (`zed`) | `~/.config/zed/settings.json` | `~/.agents/skills` |
| Kiro (`kiro`) | `~/.kiro/settings/mcp.json` | `~/.kiro/skills` |
| Command Code (`commandcode`) | `~/.commandcode/mcp.json` | `~/.commandcode/skills` |
| Devin CLI (`devin`) | `~/.config/devin/mcp_config.json` | `~/.config/devin/skills` |

**MCP, by hand.** Any other agent: add a stdio server named `microwave` that
runs `microwave mcp`, e.g. `{ "mcpServers": { "microwave": { "command": "/path/to/microwave", "args": ["mcp"] } } }`.

Tools: `windows_up`, `windows_down`, `windows_status`, `windows_exec`,
`windows_copy_in`, `windows_copy_out`, `windows_screenshot` (returns the
image), `windows_terminal_open`, `windows_type`, `windows_key`,
`windows_click`, `windows_clipboard`, `windows_terminal_close`.

**Skill, by hand.** `microwave skill` prints SKILL.md. Save it as
`microwave/SKILL.md` in your agent's skills folder, or paste it into AGENTS.md.

**Many agents, one VM.** Agents share the VM through file leases in the
cache dir. Text work (`exec`, `cp`) runs in parallel. Desktop work (`term`)
is one agent at a time, and the rest wait their turn. Admin work (`setup`,
`bench`, `reset`) runs alone. `down` refuses while someone is mid-call
(`--force` overrides).

## How it's fast

1. **Restore, don't boot.** `setup` cold-boots Windows once, waits until it
   goes idle, and saves the *running* machine (RAM + devices) with QEMU's
   `migrate` to a file. Every `up` starts QEMU with `-incoming` from that
   file on a thin copy-on-write overlay. The guest is already logged in,
   sshd is listening, the desktop agent is running. This works under HVF on
   QEMU 11.1+, which added HVF vGIC support.
2. **cmd as sshd's DefaultShell.** Every SSH command runs through it.
   PowerShell costs ~1.7 s to start in the guest and cmd ~0.1 s: per `exec`,
   cmd went 6.9 s → 0.2 s, Git Bash 9.4 s → 0.2 s and WSL 20.9 s → 0.3 s.
3. **One SSH connection, one call per exec.** A multiplexed master skips
   Windows sshd's 2-4 s handshake. The command travels base64 on the cmd line,
   `certutil` decodes it into a script file, and the shell runs that file.
   It's never re-quoted by any layer.
4. **Clock sync in cmd.** The restored clock is frozen at snapshot time;
   `date`/`time` set it from the host in ~0.1 s.

## Security model

- **Network:** QEMU user-mode networking only, no bridge. The only inbound
  path is SSH forwarded on **127.0.0.1**. `up --offline` cuts guest
  outbound traffic entirely.
- **SSH:** a dedicated ed25519 key per install, generated into the cache
  dir (0700). The guest's sshd is key-only. Your `~/.ssh` keys, agent and
  config are never used: every call passes `-F /dev/null`,
  `IdentitiesOnly`, `IdentityAgent=none`, `ForwardAgent=no`, and pins the
  guest host key in its own known_hosts.
- **VNC:** off by default. With `--vnc` it listens on 127.0.0.1 only, with a
  random password set over QMP (never in argv), stored 0600.
- **No host credentials in the guest,** no shared folders, no clipboard
  bridge. Nothing from the guest is executed on the host.
- **Downloads:** official publishers only (Microsoft, GitHub releases of
  Git for Windows/PowerShell/WSL, Canonical, Fedora virtio-win), each with
  a pinned sha256 checked before use. See `internal/config/config.go`.
- **Disposable:** base images are chmod 444 after the build; every `up`
  writes only to a throwaway overlay that `down` deletes.
- **No strays, ever:** a detached supervisor owns QEMU and kills it if it
  dies. Every command has a hard deadline. An idle watchdog stops the VM
  after 10 min with no SSH session or activity, with a 4 h lifetime cap.
  `down` prints any leftover QEMU and exits 1. While in use, the Mac is
  kept awake (`caffeinate -i`), since a sleeping Mac freezes the guest.

## Edge cases it handles

- **Low Power Mode:** timeouts scale ×3 automatically (restores took 80 s
  instead of ~10 s there).
- **Low host memory:** refuses to start below 15% free instead of swapping
  the Mac to a halt.
- **Stale SSH mux master after a guest reboot:** dropped before reconnecting.
- **Windows' inbox `wsl.exe` stub:** the WSL MSI is installed. It's WSL1,
  because HVF guests get no nested virtualization.
- **Desktop agent task restart race:** the scheduled task is stopped, not
  just its process.
- **`wt.exe` and `cmd /k` quote mangling:** windows launch from a `.cmd`
  file.
- **Windows sshd that never sends EOF:** uploads end with a marker.
- **Long paths:** `LongPathsEnabled=1` in the image.
- **sftp drive paths:** `/C:/` is used, so directory copies don't merge.
- **The restored guest clock:** synced on every `up`.
- **Windows Update, toasts, Edge background, widgets:** off, so nothing
  steals focus or CPU during a run. Defender stays on, excluding only
  `C:\box`.

## Why Go

We weighed Go, Rust and TypeScript-on-Bun ([research](docs/FINDINGS.md#language-go)).
Bun would have reused the original Node engine verbatim. We picked Go
anyway, for four reasons:

- A ~19 MB static binary with ~10 ms startup, against 55-110 MB and
  80-500 ms for compiled JS. The supervisor stays resident for the VM's
  whole life.
- Charm v2 (Bubble Tea, Lip Gloss) is the best terminal UI stack there is.
- Processes, signals, sockets and atomic file operations are first-class.
- A trivial Homebrew/`curl` install story.

The engine's value was in its lessons, not its syntax. We ported every one,
with its comment, and re-verified on a real VM.

## Layout

```
cmd/microwave         entry point
internal/config    paths, sizes, ports, pinned downloads, host checks
internal/qemu      the QEMU command line
internal/qmp       QMP client: keys, clicks, screendumps, migration
internal/sshx      dedicated-key SSH transport
internal/vm        up/down/status, the supervisor, leases
internal/lock      shared-VM leases and the mutex
internal/shell     one-call exec in five shells
internal/desktop   real terminal windows, clipboard, screenshots
internal/image     doctor, downloads, unattended build, warm state
internal/guest     autounattend.xml and the guest PowerShell scripts
internal/ui        styles, steps, receipts, the setup TUI, JSON
internal/mcp       the MCP server
docs/              findings, pitch, architecture
```

## Uninstall

```bash
microwave down
```

```bash
rm -rf ~/.cache/microwave
```

## Status

Early. macOS on Apple Silicon only. The speed trick is HVF-specific; a
Linux/KVM host is a plausible later target, but it isn't built.
