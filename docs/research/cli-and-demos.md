# Research: CLI polish, launch demos, language choice (2026-11-26)

Evidence caveat: web search returned thin results for part 2 (no X view counts, no OrbStack/Browserbase/Morph launch-video data) and no direct Bun-vs-Go-vs-Rust benchmark. Items marked [verified] come from a fetched page; [inference] is my judgement, not a sourced fact.

## 1. Beautiful agent-era CLIs

Sourced baseline (clig.dev, fetched) [verified] https://clig.dev
- Print something in <100ms; show progress for long ops; no animation when stdout is not a TTY; check each stream's TTY separately.
- Disable color when: not a TTY, NO_COLOR non-empty, TERM=dumb, --no-color, MYAPP_NO_COLOR.
- --json for structured, --plain for one-record-per-line; keep success output brief; -q to silence.
- Hide logs on success, show on failure; errors rewritten for humans with the fix; most important info last; red sparingly.
- Idempotent, resumable, crash-only design; configurable network timeouts.
Other summaries: https://dev.to/chengyixu/the-12-rules-of-great-cli-ux-lessons-from-building-30-developer-tools-39o6 , https://www.atlassian.com/blog/it-teams/10-design-principles-for-delightful-clis , https://no-color.org
Charm v2 (Bubble Tea/Lip Gloss/Bubbles went v2 on 2026-02-23: new renderer, synchronized rendering, richer input) [verified] https://charm.land/blog/v2/

10 rules (rules 1-6 grounded in clig.dev; the style specifics are [inference] from patterns in uv/Bun/Fly/Vercel/Claude Code output, which I could not fetch):
1. First byte in <100 ms. Print the plan line immediately ("Booting win11-arm64 ...") before slow work.
2. Spinner on stderr, result on stdout. Spinner only when stderr is a TTY; in pipes/CI print plain line-per-step.
3. Elapsed time, not ETA, for unknowable steps (boot, SSH ready). ETA/bars only for byte-countable work (image download, with MB/s). A wrong ETA is worse than none. Warm start is the product: always show the elapsed timer.
4. One-line receipt on success with timing and the next command: `✔ ready in 12.4s  vm-3f2a  ssh :2222  → microwave exec vm-3f2a -- ...`.
5. Tiny palette: one accent (e.g. cyan/blue), green=ok, yellow=warn, red=error, dim gray for metadata. Use ANSI-16 so themes adapt; no truecolor required. Bold sparingly.
6. Errors = what / why / fix. Last line is the actionable fix command; log path for details; exit codes documented (0 ok, 1 fail, 2 usage, 3 not found, 4 timeout).
7. --json everywhere, stable schema, versioned (`"schema":1`), stdout = one JSON doc (or NDJSON for streams), nothing else; errors as `{ok:false,error:{code,message,hint}}`. Auto-plain when not a TTY (agents are the primary user).
8. Honour NO_COLOR, FORCE_COLOR, TERM=dumb, --no-color, CI=true, and width from the terminal (fallback 80). Never emit cursor control to non-TTYs.
9. Alignment over boxes: `status` as a clean aligned table with dim headers and a status dot; use a rounded box only for one hero summary (e.g. endpoints). Unicode glyphs with ASCII fallback (`[ok]`).
10. Streaming exec: pass-through child stdout/stderr unmodified and propagate the exit code; put the timing footer on stderr and only when TTY. Screenshots: print path (and optionally inline image via kitty/iTerm protocol when supported).

Sample mockups ($ = prompt; colors noted in brackets):
```
$ microwave up
  Windows 11 ARM64 · 4 cpu · 8 GB · snapshot "warm"
  ⠋ restoring snapshot            3.1s
  ✔ restored                      3.4s
  ⠋ waiting for SSH               ...
  ✔ ssh ready                     9.8s
  ✔ agent shell ready            12.4s

  ✔ vm-3f2a ready in 12.4s
    ssh    127.0.0.1:2222   user agent
    mcp    microwave mcp --vm vm-3f2a
    next   microwave exec vm-3f2a -- powershell -c "Get-Date"
```
```
$ microwave status
  VM        STATE     UP      CPU   MEM      SSH
  vm-3f2a   ● ready   2m14s   3%    1.9/8G   :2222
  vm-91c0   ○ stopped  -       -     -        -
  2 VMs · 1 running · disk 14.2 GB
```
```
$ microwave exec vm-3f2a -- ver
Microsoft Windows [Version 10.0.26100.1]
  (stderr, dim) ✔ exit 0 · 0.21s

$ microwave exec vm-3f2a --json -- ver
{"schema":1,"ok":true,"vm":"vm-3f2a","exit":0,"stdout":"Microsoft Windows ...","stderr":"","ms":210}

$ microwave exec vm-dead -- ver
✖ vm-dead is not running (stopped 3h ago)
  fix: microwave up vm-dead        (exit 3)
```

## 2. Viral dev-tool demos 2025-26

Search found no verifiable X metrics. Sourced context only:
- E2B markets instant sandbox start for spiky viral workloads: https://e2b.dev/blog/anything
- Daytona claims ~60 ms sandbox creation (company claim): https://www.latent.space/p/daytona?open=false
- Morph presented Infinibranch/Liquid Metal as "all mistakes become reversible" for agents: https://www.startuphub.ai/ai-news/ai-video/2025/morph-labs-unveils-liquid-metal-powering-the-agentic-future.md
- uv launch claims 8-10x cold, 80-115x warm-cache vs pip; later independent test ~8x: https://www.infoworld.com/article/3712790/astral-unveils-extremely-fast-python-package-installer.html , https://tech-insider.org/uv-vs-pip-2026/
Patterns that follow from these [inference, general craft, not verified per-video]: the winning demos show one quantified, falsifiable number on screen (ms/seconds), a real terminal not a mockup, a single before/after comparison, and a cold-open hook. Be honest about warm vs cold (uv's warm-cache number drew scrutiny).

Recommended 30-45 s beat sheet "Windows VM ready in N seconds" (square/16:9, captions burned in, works muted; per user prefs: use real desktop footage, one music track, 720p30 previews):
- 0-2 s HOOK: full-screen big timer 00.0 starts as the command is typed `microwave up`; caption "Windows 11. On a Mac. For your agent."
- 2-8 s: timer runs; terminal shows the receipt lines landing; stops at e.g. 00:12.4. Hard cut, tick sound.
- 8-16 s: agent runs `exec` and an MCP call; a real Windows desktop screenshot appears (taskbar, Notepad) in split screen: left terminal, right VM screen.
- 16-26 s: the payoff task agents can't do on macOS (run a .exe, drive a Windows-only app, take screenshot); on-screen super "no cloud, no license server, 100% local".
- 26-33 s: RACE split screen: left `microwave up` finishes at 12s; right a stock Windows VM install/boot with a running clock still going (be fair and labeled: cold vs warm).
- 33-38 s: `status` and `--json` one-liner; "open source".
- 38-45 s: end card: install command (`brew install ...`), repo URL, repeat the big number.
Sound: one music bed, soft keyclick/tick for timer, a single "ding" at ready; no VO needed with captions (or VO reading the supers). Pin the best 6-8 s loop as autoplay GIF for X.

## 3. Language choice

Data points:
- Bun --compile hello-world: 96 MB, ~10 ms; pkg SEA 119 MB/60 ms; Deno 93 MB/50 ms (Linux x64, single machine, best of 5). Real CLI (claude-code 1.0.100): Bun 108 MB / 510 ms first --version; with --bytecode 190 MB / 530 ms [verified] https://yao-pkg.github.io/pkg/guide/vs-bun-deno (vendor-adjacent, n=1)
- Real Bun CLI (gg2) with hyperfine: 58 MB, 87 ms baseline; --bytecode --production 60 MB, ~80 ms [verified] https://www.peterbe.com/plog/optimizing-bun-compiled-binary-for-gg2
- Bun vs Node on a CLI: 104 ms vs 64 ms wall [reported] https://tigrisdata.com/blog/using-bun-and-benchmark/
- Node SEA: stable 1.1 "active development", `node --build-sea` since v25.5; macOS arm64 supported, must ad-hoc codesign; single-file bundle required; code cache helps startup; cross-target builds must disable code cache/snapshot; native addons awkward [verified] https://nodejs.org/api/single-executable-applications.html
- Go/Rust: no trustworthy 2025-26 benchmark found. Small hobby comparison: Rust ~0.5 MB/10-40 ms, Go ~3 MB/30-50 ms https://www.github.com/gutenye/gnote . Typical real-world [inference from general knowledge]: Go CLI 5-15 MB, ~5-20 ms; Rust 2-10 MB, ~2-10 ms. Treat DEV.to benchmark posts as unreliable (internally inconsistent).
- Bubble Tea/Lip Gloss/Bubbles v2 shipped 2026-02-23 https://charm.land/blog/v2/ ; Ratatui + indicatif are mature but lower-level/less "styled" out of the box [inference].

| | Go | Rust | Bun compile | Node SEA |
|---|---|---|---|---|
| Binary | ~5-15 MB | ~2-10 MB | 55-110 MB | 60-120 MB |
| Cold start | ~10-20 ms | ~5-10 ms | 80-500 ms real CLI | 60-500 ms |
| TUI/pretty | Best (Charm v2: Lip Gloss, Gum, Huh) | Strong (Ratatui, indicatif, owo-colors) | Good (clack, Ink, picocolors) | same JS libs |
| Install | brew tap via GoReleaser, curl|sh, easy | brew via cargo-dist, curl|sh | brew/curl, npm too | brew/curl; npm natural |
| Cross-compile | trivial | needs targets/linkers | built-in targets | per-platform node binary |
| Port risk (3.7k LOC Node engine) | high: rewrite spawn/qmp/locks/ssh | high | ~none | ~none (needs single-file bundle, ESM->CJS or mainFormat module) |

Recommendation [inference, reasoned]: ship v1 as TypeScript/ESM on Bun (`bun build --compile --production`, test `--bytecode` with hyperfine), reusing the proven engine nearly unchanged. Rationale: (a) the product's value is VM start in 10-20 s; a 80-100 ms CLI start is noise against that; (b) the engine is mostly process spawning, sockets and file locks that Node/Bun APIs handle and are already battle-tested; a rewrite adds regression risk on timing-sensitive QEMU/QMP/SSH code for zero user-visible gain; (c) 3.7k lines is ~weeks of Go/Rust rework plus re-validation; (d) the team already knows TS. Mitigations: 55-110 MB binary is acceptable for brew/curl install; use Homebrew tap + curl|sh + `npm i -g` (the npm path also covers agents); verify ad-hoc/Developer-ID codesign + notarization of the compiled binary on macOS arm64; keep fallback to Node SEA if Bun compile misbehaves (e.g. subprocess/socket edge cases) since the engine is plain Node ESM. Keep the engine behind a thin JSON-RPC/CLI boundary so a later Go/Rust front end (or full port) stays possible if Charm-level TUI polish or tiny binary size becomes a priority. If the result must look like Gum/Bubble Tea (rich interactive TUI), choose Go; for this non-interactive, receipt-style CLI, clack/picocolors-level output is sufficient.
Verify before committing: run `hyperfine` on the real CLI (`--version`, `status`) on an M-series Mac for Bun vs Node SEA; none of these numbers are for macOS arm64.
