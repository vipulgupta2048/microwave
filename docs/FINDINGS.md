# Findings (Nov 2026)

Full reports with sources: [research/competitors.md](research/competitors.md),
[research/cli-and-demos.md](research/cli-and-demos.md).

## The gap

No tool we found gives an agent **real Windows, locally, on an Apple Silicon
Mac, warm in seconds, through an agent-first interface, for free**.

| | Local | Windows on Apple Silicon | Warm start < 60 s | Agent API (JSON/MCP) | Free / OSS |
|---|---|---|---|---|---|
| Parallels `prlctl` | ✓ | ✓ | ✓ | CLI only, no JSON/MCP | ✗ ($120+/yr Pro tier for the CLI) |
| UTM `utmctl` | ✓ | ✓ | suspend only | no JSON; exec needs guest agent | ✓ |
| Lima 2.2 | ✓ | x64 only, ARM64 "future" | ✗ | CLI | ✓ |
| Tart | ✓ | community fork, private Apple flags | ? | CLI | Fair Source |
| dockur/windows | ✓ | ✗ (needs KVM; TCG on Mac) | ✗ | ✗ | ✓ |
| cua / trycua | ✓ | QEMU TCG on Mac (slow), no snapshots | ✗ | ✓ CLI/SDK/MCP | ✓ MIT |
| Windows Sandbox | ✓ | Windows hosts only | ✓ | `wsb exec` | bundled |
| Daytona (Windows) | ✗ cloud | n/a | ✓ | ✓ | partial |
| E2B / Modal / Morph / Vercel / Fly / microsandbox | ✗ or Linux-only | ✗ | ✓ (Linux) | ✓ | mixed |
| Windows 365 for Agents | ✗ cloud | n/a | always-on | enterprise | ✗ (~$0.40/h) |
| **microwave** | ✓ | ✓ native HVF | **✓ restore a running VM, ~2-3 s** | ✓ `--json`, MCP, skill | ✓ |

Closest threats: **Lima** (added experimental Windows guests in 2.2; ARM64
listed as future work) and **cua** (great agent API, but slow on Mac and no
snapshots). Parallels is the only mature Win11 ARM path on a Mac and it is
paid, GUI-first, and has no agent interface.

## Why we can be fast

QEMU 11.1 added HVF vGIC support, and we verified that a *running* Windows 11
ARM guest saved with `migrate` to a file restores under HVF. One cold boot at
build time, then every `up` is: thin qcow2 overlay + `-incoming file:` → SSH
in ~3-5 s on a host with free RAM. Nobody else we found ships this on a Mac.

## What makes CLIs and demos land (applied)

- Print within 100 ms; spinners only on a TTY, on stderr; results on stdout.
- One big, honest number on screen ("ready in 6.2s"), labelled warm vs cold.
- Elapsed time, never ETAs. Errors say what, why, and the fix.
- `--json` emits one object; NO_COLOR and non-TTY are respected.
- Demo: big timer from frame 0, real terminal and real Windows desktop, one
  falsifiable comparison, captions that work muted, one music track.

## Language: Go

The research agent recommended Bun to reuse the Node engine verbatim. We
chose Go anyway, deliberately:

- **Install and startup.** ~10 MB static binary, ~10 ms start, vs 55-110 MB
  and 80-500 ms for a compiled Bun/Node CLI. The supervisor process runs for
  the VM's whole life, so a small, runtime-free resident matters.
- **Beautiful by default.** Charm v2 (Bubble Tea, Lip Gloss, Bubbles; Feb
  2026) is the best terminal UI stack available.
- **Process control.** Process groups, signals, sockets and atomic file ops
  are first-class in Go, which is most of what this engine does.
- **Port risk is real but bounded.** The engine is ~3.7k lines whose value
  is in its *lessons* (comments, numbers, edge cases), not its syntax. We
  ported the lessons line by line and re-verified on a real VM.
- **Distribution.** `go install` builds it from source in one command, with no release tooling.
