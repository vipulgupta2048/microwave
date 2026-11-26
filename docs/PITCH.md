# Pitch

**Real Windows for your agents. Reheated in seconds, gone when they're done.**

Your agent writes code on a Mac. Your users run it on Windows. `microwave`
gives the agent a real Windows 11 machine on the same Mac, already booted
and logged in, restored from a saved running state in about five seconds.
It can run cmd, PowerShell, pwsh, Git Bash and WSL, open a real Windows
Terminal window, type into it, read the clipboard and take screenshots. When
it's done, the machine is thrown away. Nothing persists, nothing leaves the
laptop, and nothing costs per minute.

## Three lines

- **Instant.** It doesn't boot. It wakes: `microwave up` restores a running
  Windows from memory in ~5 s.
- **Disposable.** Every `up` starts from the same clean snapshot, and every
  `down` deletes the overlay. Agents can wreck it freely.
- **Agent-native.** Use `--json` on every command, plus an MCP server and a
  drop-in skill. Many agents share one VM safely.

## For

CLI and TUI authors who need Windows coverage. Agent builders who want a
Windows tool-use sandbox. Anyone who's been told "works on my Mac" isn't a
test plan.

## Security, in one breath

Everything stays local, with no bridge. Only SSH is forwarded, and only on
127.0.0.1. Each VM gets its own SSH key: your keys and agent never enter it.
VNC is password-protected and off by default. Installers come from official
sources with pinned checksums. Base images are read-only, each run gets a
throwaway overlay, and hard deadlines plus an idle watchdog guarantee that
no stray QEMU survives.

## The name

Micro(soft) + wave. `setup` cooks Windows once and freezes it mid-run;
every `up` just reheats the leftovers. Nobody waits for a cold boot.

## Taglines (pick one)

1. Real Windows for your agents. Reheated in seconds, gone when they're done.
2. Reheat Windows for your agents.
3. Your agent's Windows machine wakes in 5 seconds.
