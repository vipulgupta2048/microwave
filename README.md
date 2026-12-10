<div align="center">

# microwave

**Real Windows for your agents. Reheated in seconds, gone when they're done.**

A real Windows 11 machine on your Apple Silicon Mac that is ready in about 2 seconds, because it doesn't boot: it *reheats*. Your agent runs commands in five shells, drives a real Windows Terminal, and throws the whole machine away when it's done. Local, free, and it works offline.

</div>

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

## Install

You need an Apple Silicon Mac on macOS 15+, [Go](https://go.dev/dl/), and QEMU 11.1 or newer (`brew install qemu`). The first build takes about 40 GB of free disk; 16 GB of RAM is recommended.

```bash
go install github.com/vipulgupta2048/microwave/cmd/microwave@latest
```

```bash
microwave doctor
```

```bash
microwave setup
```

`setup` checks your Mac, then asks for a Windows 11 ARM64 ISO link from [Microsoft's download page](https://www.microsoft.com/software-download/windows11arm64). The link is per-session, so you paste it, or pass `--iso-file` for an ISO you already have. It verifies and downloads everything else and builds the image unattended, in about 30 minutes with live progress. It only runs once.

## What your agent gets

<table>
<tr>
<td align="center" valign="top" width="33%"><b>Every Windows shell</b><br>cmd, PowerShell, pwsh, Git Bash and WSL, each one call away, with the guest's real exit code.<br><code>microwave exec --shell wsl</code></td>
<td align="center" valign="top" width="33%"><b>A real desktop</b><br>Open Windows Terminal, type into it, press keys, read the clipboard, take screenshots.<br><code>microwave term open</code></td>
<td align="center" valign="top" width="33%"><b>A clean slate, every time</b><br>Every <code>up</code> is a fresh copy of the same machine. <code>down</code> deletes it in about 0.14 s.<br><code>microwave down</code></td>
</tr>
</table>

## Commands

| Command | What it does |
| --- | --- |
| `microwave up` · `down` · `status` | Start, throw away, or inspect the VM. Other commands start it on demand. |
| `microwave exec -- ver` | Run a command in cmd, the default shell |
| `microwave exec --shell pwsh -- '$PSVersionTable'` | Pick the shell: `cmd`, `powershell`, `pwsh`, `gitbash`, `wsl` |
| `microwave exec --shell wsl --cwd C:/box/work -- 'ls -la'` | Run in a working directory |
| `microwave cp ./app.zip win:C:/box/work/` | Copy from the Mac into Windows |
| `microwave cp -r win:C:/box/work/out ./out` | Copy from Windows back to the Mac |
| `microwave term open --host wt --shell powershell -- 'Get-Date'` | Open a real Windows Terminal window |
| `microwave term type 'echo hi'` · `term key enter` | Type into it, press keys |
| `microwave term clipboard` | Read the desktop clipboard as text |
| `microwave term shot -o term.png` · `screenshot -o screen.png` | Screenshot the terminal, or the whole screen |
| `microwave shell --shell gitbash` | An interactive shell |
| `microwave vnc` | Watch the desktop in Screen Sharing |

`exec` streams output and exits with the guest command's exit code. Every command takes `--json` and then prints exactly one JSON object on stdout.

Exit codes: `0` ok · `1` failed (or the guest's own code for `exec`) · `2` setup or usage problem, with the fix in the message · `124` hard deadline hit (VM torn down if this command started it) · `130` interrupted.

## For agents

**MCP.** Add to your agent's MCP config:

```json
{ "mcpServers": { "windows": { "command": "microwave", "args": ["mcp"] } } }
```

Tools: `windows_up`, `windows_down`, `windows_status`, `windows_exec`, `windows_copy_in`, `windows_copy_out`, `windows_screenshot` (returns the image), `windows_terminal_open`, `windows_type`, `windows_key`, `windows_click`, `windows_clipboard`, `windows_terminal_close`.

**Skill.** `microwave skill` prints a standard `SKILL.md` that teaches any agent when and how to use it. Save it as `microwave/SKILL.md` in your agent's skills folder, or append it to your project's `AGENTS.md`.

**Many agents, one VM.** Agents share the VM through file leases in the cache dir. Text work (`exec`, `cp`) runs in parallel. Desktop work (`term`) is one agent at a time, and the rest wait their turn. Admin work (`setup`, `bench`, `reset`) runs alone. `down` refuses while someone is mid-call (`--force` overrides).

## How fast

Measured on a 16 GB M-series Mac in Low Power Mode (macOS 26, QEMU 11.1.3).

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

## Questions

**How is it ready in 2 seconds?**
It never boots. `setup` boots Windows once, waits until it goes idle, and saves the running machine to a file. Every `up` restores that file onto a throwaway copy-on-write disk, so Windows is already logged in with SSH listening. The details are under "How it's fast" below.

**Is it safe to let an agent loose in it?**
The guest has no bridge to your network, no shared folders, no clipboard bridge and none of your credentials. The only way in is SSH on 127.0.0.1 with a key made for this install, and `up --offline` cuts the guest's outbound traffic entirely. Nothing from the guest runs on your Mac.

**What if an agent crashes and leaves it running?**
A supervisor owns QEMU and kills it if the supervisor dies. Every command has a hard deadline, and an idle watchdog stops the VM after 10 minutes with no SSH session or activity, with a 4 hour lifetime cap. `down` prints any leftover QEMU and exits 1.

**Can several agents use it at once?**
Yes. Eight agents across five shells finish on one VM in 2.75 s. Shell and file work runs in parallel; desktop work takes turns.

**Which Windows is it?**
Windows 11 ARM64, built from Microsoft's ISO. WSL is WSL1, because guests under Apple's hypervisor get no nested virtualization. Windows Update, toasts, widgets and Edge's background processes are off so nothing steals focus or CPU. Defender stays on, excluding only `C:\box`.

**Does it work on Intel Macs, Linux or Windows hosts?**
No. It is early and Apple Silicon only. The speed trick is specific to Apple's hypervisor (HVF); a Linux/KVM host is a plausible later target, but it isn't built.

<details>
<summary><b>How it's fast</b> (for the curious)</summary>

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

</details>

<details>
<summary><b>Security model</b></summary>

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

</details>

<details>
<summary><b>Edge cases it handles</b></summary>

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

</details>

<details>
<summary><b>Why Go</b></summary>

We weighed Go, Rust and TypeScript-on-Bun ([research](docs/FINDINGS.md#language-go)).
Bun would have reused the original Node engine verbatim. We picked Go
anyway, for four reasons:

- A ~19 MB static binary with ~10 ms startup, against 55-110 MB and
  80-500 ms for compiled JS. The supervisor stays resident for the VM's
  whole life.
- Charm v2 (Bubble Tea, Lip Gloss) is the best terminal UI stack there is.
- Processes, signals, sockets and atomic file operations are first-class.
- `go install` is the whole install story.

The engine's value was in its lessons, not its syntax. We ported every one,
with its comment, and re-verified on a real VM.

</details>

<details>
<summary><b>Layout</b></summary>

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

</details>

## Roadmap

- GPU acceleration in the guest (Direct3D and OpenGL) and a sharper, larger screen.

## Uninstall

```bash
microwave down
```

```bash
rm -rf ~/.cache/microwave
```

## License

[MIT](LICENSE)
