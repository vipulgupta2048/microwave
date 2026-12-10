---
name: microwave
description: Run Windows-only work (cmd, PowerShell, Git Bash, WSL, .exe files, desktop apps) in a sandboxed local Windows 11 ARM VM on this Mac. Use when a task needs real Windows and the host is macOS.
---

# microwave: a Windows VM for agents

A throwaway Windows 11 ARM VM on this Mac. `up` restores a saved running state in about 2-3 s (slower right after a Mac reboot).
Nothing persists between starts. Work lives under `C:\box` in the guest (user `agent`).

## When to use it

- Build, run or test something that only works on Windows (an .exe, a PowerShell module, MSBuild).
- Reproduce a Windows-specific bug, or check how a CLI behaves in cmd, PowerShell, Git Bash or WSL.
- Look at a real Windows desktop (screenshots, a terminal window).

Do not use it for work that runs fine on macOS.

## Commands

Always pass `--json` when you parse the output. One JSON object per command on stdout, nothing else.

```
microwave status --json                        is it running? who is using it?
microwave up [--vnc] [--offline]               start (idempotent); other commands start it on demand
microwave exec [--shell cmd|powershell|pwsh|gitbash|wsl] [--cwd DIR] [--env K=V] [--timeout 5m] -- <command>
microwave cp ./app.zip win:C:/box/work/        host -> guest (guest paths start with win:)
microwave cp -r win:C:/box/work/out ./out      guest -> host
microwave screenshot -o shot.png               PNG of the screen (800x600)
microwave term open --host wt --shell cmd -- <command>   real terminal window (one agent at a time)
microwave term type "text" | key enter | shot -o t.png | clipboard | close
microwave term move 400 300 | click 400 300 [--button right|middle] [--double] | scroll 400 300 down [--amount 5] | drag 100 200 300 400
                                               mouse; x,y are pixels of the 800x600 screenshot (0,0 top-left), out of range is rejected
microwave term clipboard set "text"            put text on the Windows clipboard (no argument: read stdin)
microwave term ui tree [--desktop | --window T] [--depth 8] [--max 400] [--all]
                                               UI Automation tree as elements: role, name, automationId, value,
                                               state, actions, bounds and center in screenshot pixels, ref
microwave term ui find [text] [--role R] [--name N] [--id I] [--exact] [--foreground] [--ocr]
                                               best matches first, with their ancestor path; exit 1 when none
microwave term ui click [text] [same flags] [--index 0] [--ref 12.34] [--mouse] [--button right] [--double]
                                               UI Automation pattern when the element has one, else a real click
microwave term ui wait [text] [same flags] [--timeout 30s] [--gone]
                                               until it appears (or disappears); exit 1 on timeout
microwave term ui ocr                          text on screen: lines and words with boxes (Windows OCR)
microwave down [--force]                       stop and discard the VM
microwave reset                                down + up: a clean machine
```

`exec` streams output as it arrives and exits with the guest command's exit code.
With `--json` it returns `{"schema":1,"ok":false,"command":"exec","exitCode":3,"stdout":"...","stderr":"...","ms":210,"shell":"cmd"}`
(`ok` is true only when `exitCode` is 0).

Other shapes (`--json`):

- `up`: `{"ok":true,"command":"up","host":"127.0.0.1","sshPort":42122,"user":"agent","totalMs":6200,...}`
- `status`: `{"running":true,"imageBuilt":true,"uptimeMs":134000,"users":[{"pid":1,"purpose":"exec"}],...}`
- `screenshot`: `{"path":"/abs/windows-....png","width":800,"height":600}`
- errors: `{"ok":false,"error":{"message":"...","why":"...","hint":"the fix command"}}`

## Driving desktop apps

Prefer elements to pixels: `term ui find` / `term ui click` by name are exact and survive layout
changes; screenshots and `term click x y` are the fallback. Text matches are case-insensitive
substrings (`--exact` for whole). `ui click` picks the best match (exact name, enabled, on screen
first); check `find` first when several match, or click a `ref` it printed. After an action that
opens something, `term ui wait` for it instead of sleeping. Apps without an accessibility tree (some
games, remote viewers, canvas apps) and UAC prompts need `--ocr`: it reads the screenshot with
Windows OCR, and `click --ocr` clicks the text with the real mouse.

## Exit codes

0 ok. 1 the guest command or a check failed (for `exec`, the guest's own exit code). 2 setup or usage
problem, the message says how to fix it (for example run `microwave setup` once). 124 hard deadline hit.
130 interrupted.

## Sharing rules

- One VM, many agents. Text work (`exec`, `cp`, `screenshot`) runs in parallel.
  Desktop work (`term ...`) is one agent at a time; admin work (`setup`, `bench`, `reset`) runs alone.
- Every call holds a lease. `down` refuses while another agent is mid-call; use `--force` only when you
  are sure nobody else needs the VM.
- Do not `down` a VM you did not start. It stops by itself after 10 idle minutes (4 hours at most).
- State is not persistent: copy results out with `cp` before the VM stops.

## Gotchas

- Use forward slashes or quote backslashes: `win:C:/box/work/`. Guest paths in `cp` are directories.
- `cmd` is the default shell. Pipes and quoting follow that shell's rules; pass the whole command as one
  quoted string after `--` when it has special characters.
- Pick the shell for the tool: `powershell` for cmdlets, `gitbash` for Unix-style scripts, `wsl` for Linux
  binaries (WSL1, no systemd).
- `exec --timeout` kills the guest command; the CLI's own hard deadline is slightly longer.
- Output returned through MCP or `--json` is capped at 200 KB per stream with a truncation note.
- `--offline` removes guest internet access; the default VM can reach the internet.
- First run needs `microwave setup` (about half an hour, done once by a human; it needs a Windows ISO link).

## MCP

`microwave mcp` serves the same operations over stdio: `windows_up`, `windows_down`, `windows_status`,
`windows_exec`, `windows_copy_in`, `windows_copy_out`, `windows_screenshot` (PNG image),
`windows_terminal_open`, `windows_type`, `windows_key`, `windows_click`, `windows_move`, `windows_scroll`, `windows_drag`, `windows_clipboard`,
`windows_clipboard_set`, `windows_terminal_close`, `windows_ui_tree`, `windows_ui_find`, `windows_ui_click`, `windows_ui_wait`, `windows_ocr`.
