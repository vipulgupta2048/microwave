# Competitor survey: local Windows 11 ARM64 sandboxes for agents on Apple Silicon (as of 2026-11-26)

Caveat: web search only; many pages were summarised by a fast model, some fetches failed (Aliyun, tech2geek 403, cua Windows doc 404). Items marked (unverified) need a manual check. No start-time numbers for local Windows-on-Apple-Silicon were found for any tool except what is cited.

## Per-tool notes

### dockur/windows (and dockur/windows-arm)
- Windows in a Docker container over QEMU, web viewer on 8006, RDP 3389. ARM64 images are a separate repo (windows-arm); Win11 Pro/LTSC/Enterprise, ~3.4-4.9 GB.
- Host: needs /dev/kvm (Linux). README says KVM acceleration is not available on macOS. Docker Desktop on a Mac has no KVM, so Windows runs emulated (TCG) = very slow. Not a real option on Apple Silicon.
- Snapshots/agent API: none (it is a container; no CLI JSON/MCP). Free/OSS (MIT).
- Sources: https://github.com/dockur/windows , https://www.github.com/dockur/windows-arm , https://hub.docker.com/r/dockurr/windows-arm

### UTM (utmctl)
- QEMU+HVF or Virtualization.framework front-end, Apache-2.0 (App Store build is paid). Runs Win11 ARM on Apple Silicon fine.
- utmctl: list, status, start, suspend, stop, clone, exec, file, ip-address. exec/file/ip-address need the QEMU guest agent (Windows guest tools) and do not work on the Apple-VZ backend; `start --disposable` exists. Suspend saves state (this is the closest thing to warm resume). Per a third-party plugin page, UTM has no real snapshot feature exposed to CLI (plugin falls back to qemu-img). No JSON output, no MCP, no screenshots/key injection in CLI (third-party mcp-utm exists on glama).
- Gaps: no agent API, no locking, no terminal screenshot/keys, no cmd/pwsh/WSL routing, GUI-centric.
- Sources: https://himmallright.gitlab.io/post/utmctl-nearly-headless-vms , https://naveenrajm7.github.io/vagrant_utm/commands.html , https://skillselion.com/skills/ljagiello/agent-skills/utmapp

### Parallels Desktop (prlctl)
- Commercial hypervisor; best-in-class Win11 ARM on Apple Silicon. prlctl covers start/stop/suspend/resume, snapshots (snapshot, snapshot-switch), exec in guest (with Parallels Tools), capture, send keys. 
- Licensing: CLI is Pro/Business only (Standard excludes it). Pro $119.99/yr, Business $149.99/yr, subscription only (US list per press, check parallels.com). Business keys must be tied to a business account; license install via prlsrvctl. Per-seat subscription is awkward for CI/ephemeral fleets and for an OSS tool to depend on.
- Agent API: CLI only, no JSON-first, no MCP, no locking. Closed source.
- Warm start: suspend/resume is fast (no number found).
- Sources: https://docs.parallels.com/parallels-desktop-developers-guide/command-line-interface-utility , https://parallels.com/products/desktop/buy/ , https://kb.parallels.com/br/123511 , https://tidbits.com/watchlist/parallels-desktop-26/

### VMPal (checked on vmpal.com, 2026-12-10) -- the closest direct competitor
- Mac VM app for Apple Silicon from the TablePlus team, first release 2026-10-06, version 0.132 now. Needs macOS 26+. Guests: macOS, Windows 11 (its own engine), Ubuntu, Fedora; GPU acceleration in all of them (Windows: Direct3D 11/12, OpenGL 4.6, up to 5K, 120 Hz, TPM 2.0, USB).
- Price: free for individuals, students, teachers and non-profits, including commercial work; Fleet $6/device/month for teams; "we'll make it open source" later. (Launch coverage quoted $69 once; the pricing page no longer does.)
- Installs Windows for you in one click (no ISO needed). Persistent VMs with snapshots (running or stopped, "roll back in seconds", no number published), instant copy-on-write clones, shared folders, clipboard with files, drag and drop, port forwarding, import from Parallels.
- Agents: built-in MCP with one-click setup for several agent CLIs and editors; per-VM "allow agent control" switch; agents get vmpal's full help and guides through MCP. `vmpal ui` reads the screen as a tree of windows, buttons and text (including UAC prompts), clicks, types, screenshots; auto sign-in; `exec --admin` runs elevated.
- CLI `vmpal` (docker-like): create, clone, exec, cp, run (a fresh clone per command, deleted after, `--isolated`, `--copy-in/--copy-out`), snapshots, Hub scripts, `--json`, documented exit codes, GitHub Actions and GitLab CI guides.
- Beyond VMs: Docker containers without Docker Desktop, remote control of Macs over SSH, iPhone/iPad/Android/simulator control with MCP, fleet management and MDM.
- Where microwave still differs (their side unverified): a measured 2.0 s start from a saved running state on every `up`; disposable by default; 8 agents sharing one VM with leases; per-shell exec (cmd, PowerShell, pwsh, Git Bash, WSL); MIT open source today; no shared folders or clipboard bridge by default; macOS 15+.
- Distribution seen: launch post on X from the TablePlus account, a Hacker News post, Laravel News, iThinkDiff, WindowsForum, AI tool directories (everydev.ai, vibeleaderboard.ai, aipromonow.com, scaleninja comparisons), AlternativeTo as a Parallels alternative, site in 5 languages. Not found on Product Hunt, Reddit or MCP registries.
- Sources: https://vmpal.com/ , https://vmpal.com/pricing , https://vmpal.com/docs/command-line , https://vmpal.com/docs/command-line/commands , https://vmpal.com/docs/command-line/ci , https://news.ycombinator.com/item?id=49977434 , https://laravel-news.com/vmpal-ai-agent-virtual-machine , https://x.com/TablePlus/status/2107323861205491790

### Tart / Cirrus Labs
- Virtualization.framework; macOS and Linux guests only. Fast OCI-style image push/pull, clone, run. Fair Source license 0.9 (limit 100 "users" = CPU cores) per LICENSE; check terms.
- Windows: stock Tart does not support it. An experimental community fork (Mustafa Akin) boots Win11 ARM64 via two private/undocumented Apple VZ settings; needs macOS 26.6/27; no audio; fragile. 
- Sources: https://github.com/cirruslabs/tart/blob/main/LICENSE , https://www.tech2geek.net/how-to-run-windows-11-on-an-apple-silicon-mac-with-tart/ , https://korben.info/en/tart-a-disposable-windows-11-vm-on-your-mac.html

### OrbStack
- Linux containers/VMs on macOS (Rosetta, VZ). No Windows guest support found. Closed source, free personal/paid commercial. Not a competitor except as the "fast like this" bar.
- Source: https://docs.orbstack.dev/architecture

### Lima
- CNCF; Lima v2.2 (Jul 2026) added EXPERIMENTAL Windows guests: Windows 11 and Server 2025, QEMU driver only, swtpm TPM, user supplies ISO, exec via SSH (OpenSSH installed on first logon), plain mode only (no mounts, no port forward), flaky Win11 boot ("delete and retry"). v2.3 (Nov 2026) adds limited provisioning scripts. 
- Windows 11 ARM64 is listed under future work, i.e. NOT supported yet per the v2.2 announcement. No snapshot/warm-start story, no screenshots/keys, no JSON agent API/MCP beyond limactl; Lima 2.1 added "AI agent safety" for Linux/macOS guests. Apache-2.0.
- Sources: https://lima-vm.io/docs/usage/guests/windows/ , https://www.cncf.io/blog/2026/07/28/lima-v2-2-windows-guests-and-tpm-2-0-emulation/ , https://cncf.io/blog/2026/11/08/lima-v2-3-native-on-windows-vmnet-on-linux-and-menu-tui , https://www.cncf.io/blog/2026/03/25/lima-v2-1-macos-guests-and-enhanced-ai-agent-safety/

### Vagrant (+ Windows arm64)
- No official arm64 Windows 11 box for QEMU. vagrant-qemu plugin tested only with Linux aarch64 guests; Windows 11 ARM64 box found targets VMware (apter-tech, based on pipegz/Windows11ARM). vagrant-utm plugin maps suspend to utmctl and notes UTM has no real snapshots. HashiCorp BSL licence. Heavy, slow (cold boot + WinRM), no agent API.
- Sources: https://github.com/ppggff/vagrant-qemu , https://awesome.ecosyste.ms/projects/github.com%2Fapter-tech%2Fvagrant-windows-11-arm64-box , https://learn.arm.com/learning-paths/laptops-and-desktops/win11-vm-automation/vm-creation-3/

### Windows Sandbox (Microsoft)
- Built into Win10/11 Pro/Enterprise, Windows hosts only. Docs list ARM64 (22H2+) as supported, but a March 2026 community thread reports provisioning failures on Win11 ARM (disputed). `wsb.exe` CLI since 24H2: start/list/exec/stop/share/connect/ip. Boots in seconds; disposable (no persistent state, one instance at a time). Free. Not available on a Mac.
- Microsoft's 2026 direction: Microsoft Execution Containers (MXC) for agents (early preview) and Windows 365 for Agents.
- Sources: https://learn.microsoft.com/en-us/windows/security/application-security/application-isolation/windows-sandbox/windows-sandbox-cli , https://learn.microsoft.com/windows/security/application-security/application-isolation/windows-sandbox/windows-sandbox-install , https://blogs.windows.com/windowsdeveloper/2026/06/02/windows-platform-security-for-ai-agents/ , https://venturebeat.com/security/microsoft-launches-mxc-an-os-level-sandbox-for-ai-agents-with-openai-and-nvidia-already-on-board

### Daytona
- Cloud (also self-hostable OSS, AGPL-3.0 per repo, check) sandboxes. Windows sandboxes available to all orgs: full Windows VMs, "provision in seconds", default snapshots windows-small/medium/large (1/2/4 vCPU, 4/8/16 GiB), Python SDK, computer-use API and an MCP server. Windows Server 2025 snapshot, Office-in-sandbox post. Cloud only, x86 server hosts; no local Apple Silicon story. Pricing not in sources.
- Sources: https://www.daytona.io/dotfiles/windows-sandboxes , https://www.daytona.io/dotfiles/microsoft-office-in-daytona-windows-sandboxes , https://github.com/daytonaio/daytona

### E2B
- Firecracker cloud sandboxes; Desktop Sandbox (Dec 2024) is a Linux desktop (Xfce). No official Windows image found. Alibaba Cloud's Agent Sandbox offers a Windows computer-use sandbox driven by the e2b-desktop SDK (invite-only preview, no custom images) - partner, not E2B-native. Apache-2.0 SDKs, paid cloud.
- Sources: https://pypi.org/project/e2b-desktop/ , https://help.aliyun.com/en/agent-sandbox/use-the-windows-computer-use-sandbox , https://e2b.dev/changelog

### Modal sandboxes
- gVisor/VM sandboxes for Linux containers; no Windows guest found. Used to host Anthropic's computer-use demo (Linux). Proprietary cloud. Source: https://modal.com/docs/examples/anthropic_computer_use

### Morph Cloud / Infinibranch
- Cloud VMs with snapshot/branch/restore of whole running state "in under 250 ms" (vendor claim, no independent benchmark); CLI `morphcloud instance snapshot|branch`, Python SDK. Linux; no Windows found. Closest conceptual match to the "restore running state" idea, but cloud-only. 
- Sources: https://cloud.morph.so/docs/documentation/instances/branch , https://www.morphllm.com/fork-vm-for-ai-agents , https://ai.engineer/talks/the-infrastructure-for-the-singularity

### Firecracker / libkrun agent sandboxes (microsandbox, Fly, Blaxel, Vercel Sandbox)
- microsandbox (superradcompany): libkrun microVMs; hosts Linux, macOS Apple Silicon (HVF), Windows 11 x64/ARM64 hosts; guests are Linux. Early stage. Apache-2.0. smolvm (smol-machines) similar; DEV article shows smolvm running Windows 11 guest on Linux QEMU/KVM hosts, "V1".
- Vercel Sandbox: Linux microVMs (Node/Python). Blaxel: snapshots (memory+disk+process, fork); a garbled comparison table hints at Windows/macOS machines (unverified). Fly Machines: Linux Firecracker; no Windows found.
- Sources: https://github.com/superradcompany/microsandbox , https://dev.to/aniketmaurya/open-source-windows-sandbox-in-python-run-windows-11-on-linux-with-smolvm-4aig , https://upstash.com/blog/ai-agent-sandbox-providers-compared-2026 , https://www.superagent.sh/blog/ai-code-sandbox-benchmark-2026

### cua / trycua (Lume, cua-sandbox)  -- the closest neighbour
- Lume: macOS and Linux VMs on Apple Silicon (Virtualization.framework). Not Windows.
- cua-sandbox SDK + `cua sb create|exec|screenshot|rm` CLI, MIT (except Spaces/Driver Bench FSL, cua-som AGPL). Image.windows() = Windows Server 2022; Image.windows('11') = local ISO install. Windows locally uses Hyper-V on Windows hosts, otherwise QEMU (Docker-wrapped "qemu-container" on Linux). Docs state QEMU on Apple Silicon runs via TCG (slow) in one how-to and cua-bench says Windows QEMU needs an x86_64 Linux host with KVM. `Sandbox.snapshot()` "Not implemented". Golden image prep on first use. Earlier (Jun 2025) Windows Sandbox provider on Windows hosts (~35 s start in sample). Cloud Windows via cua.ai (cloud: Windows column marked supported). Also cua-driver: background computer-use across macOS/Windows/Linux (CLI, MCP, SDK). Windows Arena benchmarks.
- Verdict: has agent API+MCP+CLI, but no documented HVF-accelerated Win11 ARM64 on Mac, and no snapshots.
- Sources: https://github.com/trycua/cua , https://cua.ai/docs/reference/sandbox-sdk/runtime-support , https://cua.ai/docs/cua/guide/get-started/self-hosted-sandboxes , https://cua.ai/blog/windows-sandbox , https://cua.ai/docs/how-to-guides/sandbox/minecraft , https://github.com/trycua/lume

### Anthropic computer-use reference container / OpenAI
- Anthropic: Docker container, Ubuntu 22.04, Xvfb + Mutter + Tint2 + VNC, web UI on :8080. Linux only; reference implementation, not a product. 
- OpenAI: Codex "Computer Use on Windows" shipped May 29, 2026, runs in the foreground on the user's own Windows host (not a VM sandbox); OpenAI published its own Codex Windows sandbox write-up because Windows Sandbox did not fit. No OpenAI-hosted Windows VM env found.
- Sources: https://docs.anthropic.com/en/docs/agents-and-tools/computer-use , https://simonwillison.net/2024/Oct/22/computer-use , https://openai.com/index/building-codex-windows-sandbox/ , https://windowsforum.com/news/openai-codex-computer-use-brings-agent-control-to-windows-desktop.421107/

### Windows 365 for Agents / Azure Dev Box
- Windows 365 for Agents: public preview (2026), Cloud PCs for agents, Intune/Entra/Agent 365 managed; PAYG ~$0.40/hr add-on on top of other usage (US), optional "always available" add-on; preview US-only. Cloud, enterprise. Dev Box is similar cloud (no agent-first API found).
- Sources: https://learn.microsoft.com/en-za/windows-365/agents/pricing-paygo-always-available , https://blogs.windows.com/windowsexperience/2026/01/22/windows-365-for-agents-the-cloud-pcs-next-chapter/ , https://techcommunity.microsoft.com/t5/windows-it-pro-blog/windows-365-for-agents-now-in-public-preview-run-ai-agents/ba-p/4513479

### Scrapybara
- Cloud desktops for agents; Windows 11 instances in early access (Discord invite), slow start, ~2x price of standard instance, 1024x768 default; interactive streaming + computer actions. Source: https://docs.scrapybara.com/windows

### Others
- Microsoft MXC (agent containment layer, Windows hosts), NVIDIA OpenShell on Windows. Hyperbeam-style streaming browsers not Windows. No other Windows-for-agents startups with a 2026 launch found (Orgo/Kernel/HUD searches returned nothing).

## QEMU/HVF technical note
No authoritative source found on `savevm`/migration with HVF for Win11 ARM64. QEMU issues exist for Win11 ARM64 install/boot on M4 and large-address HVF. Verify the ~10 s warm-restore path empirically (this is your main technical risk and differentiator).

## Comparison table (Y = yes, ~ = partial/experimental, N = no, ? = unverified)

| Tool | Local | Windows guest | Apple Silicon host | Warm start <60 s | Snapshots | Agent API (JSON/SDK/MCP) | Free/OSS |
|---|---|---|---|---|---|---|---|
| dockur/windows | Y | Y | N (no KVM; TCG slow) | N | N | N | Y |
| UTM / utmctl | Y | Y | Y | ~ (suspend/resume) | ~ (suspend only) | ~ (CLI, no JSON; 3rd-party MCP) | Y (App Store paid) |
| Parallels prlctl | Y | Y | Y | Y | Y | ~ (CLI, no MCP) | N ($120+/yr, Pro) |
| Tart | Y | ~ (community fork) | Y | ? | ~ (clone/APFS) | ~ (CLI) | ~ (Fair Source) |
| OrbStack | Y | N | Y | n/a | n/a | N | N (free personal) |
| Lima 2.2/2.3 | Y | ~ (x64 Win11/Server, ARM64 future) | Host Y, ARM64 guest N | N | N | ~ (CLI) | Y |
| Vagrant | Y | ~ (no arm64 QEMU box) | ~ | N | ~ | N | ~ (BSL) |
| Windows Sandbox | Y | Y | N (Windows host only) | Y (seconds) | N (disposable) | ~ (wsb exec) | Y (bundled) |
| Daytona | N (cloud) | Y | N | Y (seconds) | Y | Y (SDK, MCP) | ~ |
| E2B | N | N (Alibaba preview) | N | Y (Linux) | Y | Y | ~ |
| Modal | N | N | N | Y (Linux) | ~ | Y | N |
| Morph Cloud | N | N | N | Y (<250 ms claim) | Y (branch) | Y | N |
| microsandbox / smolvm | Y | N (smolvm: x64 Linux host only) | Y (Linux guests) | Y | ~ | Y (SDK/MCP) | Y |
| cua / cua-sandbox | Y | ~ (Win11 ISO / Server 2022; QEMU) | ~ (TCG; macOS guests via Lume) | N/? | N ("not implemented") | Y (CLI, SDK, MCP) | Y (MIT) |
| Anthropic reference container | Y | N | Y | Y | N | ~ | Y |
| Windows 365 for Agents | N | Y | N | ~ (always-on add-on) | ? | Y (enterprise) | N (~$0.40/hr) |
| Scrapybara | N | ~ (early access) | N | N (slow) | ? | Y | N |

## White space
Nobody ships all of: local + Windows 11 ARM64 guest + HVF-accelerated on Apple Silicon + restore-from-running-state in ~10 s + agent-first interface (JSON, MCP, screenshots/key injection, parallel locking) + free/OSS. Parallels is the only mature tool on the hardware but is paid/Pro-gated and not agent-shaped. cua is the only agent-shaped OSS tool with Windows but not documented-working or fast on Apple Silicon and has no snapshots. Cloud Windows (Daytona, Windows 365, Scrapybara) is x86, remote, billed per hour, and cannot reproduce a dev's Mac environment. Lima validates demand (Windows guests landed in 2026) but is x64-only, SSH-only, slow, experimental. Also unfilled: real Windows Terminal/conhost screenshots + key injection (ConPTY, Git Bash, WSL) for testing CLI tools on Windows, which agent sandboxes ignore (they target GUI/browser computer-use).

## Positioning angles
1. "Windows for CLI makers": "Test your CLI on real Windows (conhost, Windows Terminal, PowerShell, Git Bash, WSL) from your Mac, with screenshots your agent can read." (Wedge: terminal fidelity, not generic desktop.)
2. "Save-state speed": "A Windows 11 machine that is already running when your agent asks: 10-second restore on an M-series Mac, free and offline." (Wedge: warm-restore + local + free vs Parallels licence and cloud billing.)
3. "Shared lab for agent swarms": "One Windows VM, many agents: lock it, snapshot it, hand it back clean - JSON and MCP out of the box." (Wedge: locking, parallelism, deterministic reset, agent-native I/O.)
