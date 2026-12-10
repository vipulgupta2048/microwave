# Architecture and package contract

Go 1.27, module `github.com/vipulgupta2048/microwave`. Product-name strings live
only in `internal/brand`. Guest-side names are product-neutral and fixed:
`C:\box` (workspace root), user `agent`, task `box-desktop-agent`.

The engine is a port of a proven Node implementation. Every comment that
explains *why* (an edge case, a measured number) is carried over, because
those comments are the hard-won part.

## Lifecycle model (product semantics)

- `setup` builds `base.qcow2` (unattended install) and the warm state
  (`warm.qcow2` + `warm.state`, saved with QMP `migrate` to `file:`). All
  image files are chmod 444 afterwards.
- `up` restores the warm state onto a throwaway `run/overlay.qcow2` and
  returns once SSH works (~2-3 s). The VM stays up until `down`, the idle
  watchdog (`IDLE_MINUTES`, default 10, no SSH session and no activity), or
  the 4 h lifetime cap. Every `up` starts clean: nothing persists.
- `exec`, `cp`, `screenshot`, `term ...` auto-start the VM when it is not
  running (and print a dim hint that it stays up until idle or `down`).
  Each call registers a lease (`lock`) for its duration, so `down` refuses
  while another agent is mid-call (`down --force` overrides).
- Exactly one VM per `Home` (fixed run dir, fixed 127.0.0.1 port). Many
  agents share it: text work runs in parallel, desktop work (`term`) is one
  at a time, admin work (`setup`, `bench`, `reset`) runs alone.
- A detached supervisor (`<bin> __supervise <json>`) owns QEMU, the pidfile
  and the watchdog. If the supervisor dies, QEMU dies with it. `down`
  prints leftover QEMU pids and exits 1 if any exist.

## Exit codes

0 ok · 1 the guest command failed / check failed (`exec` passes the guest
exit code through) · 2 setup or usage problem (message says how to fix) ·
124 hard deadline hit (VM torn down if this call started it) or `exec --timeout`
expired (the VM is left up; partial output is kept) · 125 ssh/transport failure
in `exec` · 130 interrupted.

## Packages and exact signatures

Everything takes a `context.Context` first where it does I/O. Durations are
`time.Duration`. Built-in timeouts are multiplied by `config.Scaled` inside the
package that waits, never by callers; a user-given `--timeout` is final.

### internal/config (done)
See `config.go`: `Paths()`, `VM()`, `Env`, `EnvName`, `TimeScale`, `Scaled`,
`LowPower`, `FirmwareCode`, `FirmwareVarsTemplate`, `WindowsISO`, `Downloads`,
`VCRedist`, `Shells`, `WSLDistro`, `AssertHostMemory`, `AssertPortFree`,
`HostFreePercent`.

### internal/qemu
```go
type Mode string // ModeInstall, ModeBoot, ModeRestore
type Options struct {
    Mode                              Mode
    Disk, Vars, QMPSocket, SerialLog  string
    MemMB, SSHPort                    int
    ISOs                              []string // install media, read-only usb-storage cdroms
    Incoming                          string   // warm.state path (ModeRestore)
    VNC                               bool     // 127.0.0.1:<5900+VNCDisplay>, password=on (set over QMP)
    Offline                           bool     // SLIRP restrict=on
}
func Args(o Options) ([]string, error) // the full qemu-system-aarch64 argv (without the binary)
const Binary = "qemu-system-aarch64"
```

### internal/qmp
```go
type Client struct{ /* one unix-socket connection, sequential commands */ }
func Dial(ctx context.Context, socket string, retry time.Duration) (*Client, error) // negotiates qmp_capabilities
func (c *Client) Execute(ctx context.Context, command string, args any) (json.RawMessage, error)
func (c *Client) Close() error
func Once(ctx context.Context, socket, command string, args any) (json.RawMessage, error)
func WaitForMigration(ctx context.Context, c *Client, timeout time.Duration) error
func WaitRunning(ctx context.Context, c *Client, timeout time.Duration) error // cont on postmigrate/paused
func CharToKeys(r rune) ([]string, error) // qcodes, US layout
func TypeText(ctx context.Context, c *Client, text string, gap time.Duration) error
func SendChord(ctx context.Context, c *Client, chord string) error // "ctrl-c", "meta_l-up", "ret"
func MoveTo(ctx context.Context, c *Client, x, y, width, height int) error // usb-tablet abs 0..0x7fff
func ClickAt(ctx context.Context, c *Client, x, y, width, height int, button string, count int) error
func ScrollAt(ctx context.Context, c *Client, x, y, width, height int, direction string, amount int) error // wheel-up/down
func DragFrom(ctx context.Context, c *Client, x1, y1, x2, y2, width, height int) error // left button, stepped moves
func Screendump(ctx context.Context, c *Client, path string) error // PNG, absolute host path
```

### internal/sshx
System `ssh`/`scp` binaries, our own key, never the user's: every call
passes `-F /dev/null`, `IdentitiesOnly`, `IdentityAgent=none`,
`ForwardAgent=no`, `HostKeyAlias=brand.HostKeyAlias`, our known_hosts.
```go
type Opts struct {
    Timeout        time.Duration // default 30s, scaled unless NoScale
    NoScale        bool          // Timeout is final (a user-given --timeout)
    ConnectTimeout time.Duration // default 5s
    Input          string        // stdin payload (Windows sshd may never send EOF: use end markers)
    Stdout, Stderr io.Writer     // when set, stream instead of buffering
    NoMux          bool          // never use the multiplexing master
    TTY            bool          // ssh -t (interactive)
}
type Result struct { Code int; Stdout, Stderr string; TimedOut bool }
func EnsureKey() (pubKeyPath string, err error)
func BaseArgs(connectTimeout time.Duration, mux bool) []string
func Run(ctx context.Context, command string, o Opts) Result
func PowerShell(ctx context.Context, script string, o Opts) Result // -EncodedCommand, CLIXML stderr decoded
func PowerShellOK(ctx context.Context, script string, o Opts) (string, error)
func EncodePowerShell(script string) string
func DecodeCLIXML(text string) string
func StartMaster(ctx context.Context) bool
func StopMasters()                       // pkill by ControlPath (also after a guest reboot: stale master hangs)
func WaitReady(ctx context.Context, timeout time.Duration, alive func() bool, poll time.Duration) (time.Duration, error)
func CopyTo(ctx context.Context, localPaths []string, guestDir string, timeout time.Duration) error
func CopyFrom(ctx context.Context, guestPath, localPath string, recursive bool, timeout time.Duration) error
func UploadText(ctx context.Context, guestPath string, data []byte) error // base64 + end marker
func TouchActivity()
func Interactive(ctx context.Context, command string) (exitCode int, err error) // ssh -t, inherits stdio
```

### internal/lock
```go
type Mode string // ModeText, ModeDesktop, ModeAdmin
type Holder struct { PID int `json:"pid"`; Seq uint64 `json:"seq"`; Purpose string `json:"purpose"`; Mode Mode `json:"mode"`; At int64 `json:"at"`; Waiting bool `json:"waiting"` }
type AcquireOpts struct { Purpose string; Mode Mode; Keep bool; Wait time.Duration; Log func(string) }
type Release func(onLast func() error) error
func Acquire(ctx context.Context, o AcquireOpts) (Release, error) // also holds `caffeinate -i -w <pid>` while held
func List() []Holder        // prunes dead pids
func WithMutex(ctx context.Context, wait time.Duration, fn func() error) error // flock(2) on <home>/vm.lock; the kernel drops it when the holder dies
func Conflict(me Holder, others []Holder) *Holder
func Keep() bool; func SetKeep(on bool) error
```

### internal/vm
```go
type Phase string // "prepare","restore","ssh","clock","ready"
type UpOptions struct { VNC, Offline, Cold bool; OnPhase func(Phase, time.Duration) }
type Ready struct {
    PrepareMs, QMPMs, RestoreMs, SSHReadyMs, TotalMs int64
    SSHMaster, ClockSynced bool
    SSHPort int; VNCPort int; VNCPassword string `json:"-"`
    StaleKilled []int
}
type DownResult struct { TeardownMs int64; Leftover []int }
type StatusInfo struct { Running bool; Ready *Ready; QEMUPid, SupervisorPid int; StartedAt int64; StrayQEMU []int; Users []lock.Holder; Keep bool; Image *ImageMeta }
type ImageMeta struct { MemMB, CPUs int; QEMU string; ColdBootMs, SaveMs, StateBytes int64; BuiltAt string; Version string }
func Up(ctx context.Context, o UpOptions) (Ready, error)
func Down(ctx context.Context) (DownResult, error)
func Status() StatusInfo
func Running() bool // QEMU alive and the ready file written; check it under lock.WithMutex (up, vnc, reset, down, Ensure all do)
func CleanupStale(ctx context.Context) ([]int, error)
func FindOurQEMUPids() []int
func ReadImageMeta() (*ImageMeta, error)
func Supervise(planJSON string) int // body of the hidden `__supervise` subcommand
// Ensure: take a lease of mode m, start the VM if not running, return a release func.
func Ensure(ctx context.Context, purpose string, m lock.Mode, o UpOptions) (release func() error, started *Ready, err error)
```

### internal/shell
Runs a command in one of `config.Shells` with one SSH call: a PowerShell
`-EncodedCommand` wrapper writes the command to a script file under
`C:\box\exec\<id>.<ext>` and starts the real shell on it, streaming
stdout/stderr and returning the shell's exit code.
```go
type ExecOpts struct { Cwd string; Env map[string]string; Stdout, Stderr io.Writer; Timeout time.Duration }
func Exec(ctx context.Context, shellName, command string, o ExecOpts) (exitCode int, err error)
func ScriptFor(shellName, command string) (ext string, body string, launch string, err error) // pure, unit-tested
```

### internal/desktop
Real windows on the logged-in desktop through `guest/desktop-agent.ps1`.
```go
var Screen = struct{ Width, Height int }{800, 600}
type LaunchOpts struct { Host string /* wt|conhost */; Shell string; Command string; Cwd string }
func TerminalCommand(shell, command string) (string, error) // pure, unit-tested
func EnsureAgent(ctx context.Context) error
func Launch(ctx context.Context, o LaunchOpts) (pid int, err error) // .cmd file launch, click + Win+Up
func Key(ctx context.Context, name string) error   // "enter","ctrl+c","meta_l-up"
func Type(ctx context.Context, text string) error
func Move(ctx context.Context, x, y int) error
func Click(ctx context.Context, x, y int, button string, double bool) error
func Scroll(ctx context.Context, x, y int, direction string, amount int) error
func Drag(ctx context.Context, x1, y1, x2, y2 int) error
func CheckPoint(x, y int) error // pure; screenshot pixel space
func Screenshot(ctx context.Context, path string) error
func Clipboard(ctx context.Context) (string, error)
func ClipboardSet(ctx context.Context, text string) error
// UI Automation and OCR, through the desktop agent (it runs in the logged-in
// session; SSH sessions cannot see the desktop). Positions are screenshot pixels.
func Snapshot(ctx context.Context, s Scope) (*Tree, error)        // Scope{Window, Desktop, Depth, Max, All}
func Find(t *Tree, q Query) []*Element                            // pure; Query{Text, Name, Role, ID, Exact}
func ClickElement(ctx context.Context, ref string, o ClickOpts) (ClickResult, error) // pattern, else QMP mouse
func OCR(ctx context.Context) (OCRResult, error)                  // Windows.Media.Ocr on the QMP screendump
func FindText(r OCRResult, query string, exact bool) []OCRMatch   // pure
type Search struct{ Query Query; Scope Scope; OCR bool }          // Run, Click, Wait: shared by CLI and MCP
func Close(ctx context.Context) error
func KeyChord(name string) (string, error) // pure
```

### internal/image
```go
type Event struct { Step string; Detail string; Done, Total int64; Frame string; Err error }
type Progress func(Event)
type Check struct { Name string; OK bool; Detail, Fix string }
func Doctor() []Check // qemu >= 11.1, HVF (kern.hv_support), firmware files, disk free >= 40 GB, RAM, macOS version, hdiutil, Low Power Mode note
func VerifyDownloads(ctx context.Context, isoURL, isoFile string, p Progress) (isoPath string, err error)
func InstallBase(ctx context.Context, isoPath string, p Progress) error
func BuildWarm(ctx context.Context, p Progress) (*vm.ImageMeta, error)
func Built() bool
```
`guest/` files are embedded with `//go:embed` in `internal/guest` (`guest.Files embed.FS`).

### internal/ui
Lip Gloss v2 styles, TTY/NO_COLOR detection, spinners on stderr, results on
stdout, `--json` emits one JSON object per command on stdout (`{"ok":true,
"command":"up", ...}`), errors as what / why / fix.
```go
type Out struct{ JSON, Quiet, Color bool; W, Err io.Writer }
func New(json, quiet bool) *Out
func (o *Out) Step(label string) *Step   // live spinner + elapsed; Step.Done(detail), Step.Fail(err)
func (o *Out) Receipt(title string, rows [][2]string, next string)
func (o *Out) Table(headers []string, rows [][]string)
func (o *Out) Emit(command string, payload any) // JSON mode
func (o *Out) Error(err error, fix string)
func Duration(d time.Duration) string // "8.4s"
```

### internal/mcp
stdio MCP server (`github.com/modelcontextprotocol/go-sdk`), tools that wrap
the same functions the CLI uses: `windows_up`, `windows_down`,
`windows_status`, `windows_exec`, `windows_copy_in`, `windows_copy_out`,
`windows_screenshot` (returns the PNG as image content), `windows_terminal_open`,
`windows_type`, `windows_key`, `windows_click`, `windows_move`, `windows_scroll`, `windows_drag`, `windows_clipboard`,
`windows_clipboard_set`, `windows_terminal_close`, `windows_ui_tree`, `windows_ui_find`, `windows_ui_click`, `windows_ui_wait`, `windows_ocr`.

### internal/cli + cmd/microwave
Cobra. Commands: `setup`, `doctor`, `up`, `down`, `status`, `reset`,
`exec`, `shell` (interactive), `cp`, `screenshot`, `vnc`, `term open|type|key|move|click|scroll|drag|shot|clipboard [set]|close|ui tree|find|click|wait|ocr`,
`bench`, `mcp`, `skill`, `version`, hidden `__supervise`.
Global flags: `--json`, `--quiet`, `--no-color`.
