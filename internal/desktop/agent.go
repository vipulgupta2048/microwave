package desktop

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/guest"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// agentFile is where the image keeps the desktop agent script.
var agentFile = brand.GuestDir + `\desktop-agent.ps1`

// agentScript is the desktop agent this binary ships.
func agentScript() []byte {
	data, err := guest.Files.ReadFile("desktop-agent.ps1")
	if err != nil {
		panic("embedded desktop agent missing: " + err.Error())
	}
	return data
}

// agentHash is the sha256 (lowercase hex) of the shipped agent. The running
// agent writes its own file's hash to agent.ver.
func agentHash() string {
	sum := sha256.Sum256(agentScript())
	return hex.EncodeToString(sum[:])
}

// fastCheck reads agent.ver and the running PowerShell pids in one cmd call
// (~0.2 s, against ~1.7 s for a PowerShell start).
var fastCheck = fmt.Sprintf(`type %s\agent.ver 2>nul & %%SystemRoot%%\System32\tasklist.exe /nh /fo csv /fi "imagename eq powershell.exe"`, agentDir)

// agentCurrent reports whether fastCheck's output shows the agent with hash
// want running: agent.ver is "<hash> <pid>" and that pid is a live
// powershell.exe. Pure.
func agentCurrent(out, want string) bool {
	lines := strings.Split(strings.ReplaceAll(out, "\r", ""), "\n")
	fields := strings.Fields(lines[0])
	if len(fields) != 2 || fields[0] != want {
		return false
	}
	pid := `"` + fields[1] + `"`
	for _, line := range lines[1:] {
		columns := strings.Split(line, ",")
		if len(columns) > 1 && columns[0] == `"powershell.exe"` && columns[1] == pid {
			return true
		}
	}
	return false
}

// ensureAgentScript makes the agent with hash %[3]s run. It prints STALE
// when the script on disk is another version (the host then uploads the
// shipped one and runs this again), OK when the right agent already runs,
// RESTARTED after starting it. It stops the TASK, not just the process: a
// half-dead task instance otherwise makes Start-ScheduledTask a no-op
// (restart race).
var ensureAgentScript = fmt.Sprintf(`
$want = '%[3]s'
$have = if (Test-Path '%[2]s') { (Get-FileHash -Algorithm SHA256 '%[2]s').Hash.ToLower() } else { '' }
if ($have -ne $want) { 'STALE'; exit 0 }
$ver = @((Get-Content -ErrorAction SilentlyContinue '%[4]s\agent.ver') -split ' ')
if ($ver.Count -eq 2 -and $ver[0] -eq $want -and (Get-Process -Id $ver[1] -ErrorAction SilentlyContinue)) { 'OK'; exit 0 }
Stop-ScheduledTask -TaskName '%[1]s' -ErrorAction SilentlyContinue
Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" |
	Where-Object { $_.CommandLine -like '*desktop-agent.ps1*' } |
	ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
Remove-Item -Force -ErrorAction SilentlyContinue '%[4]s\agent.ver'
Start-ScheduledTask -TaskName '%[1]s'
$deadline = (Get-Date).AddSeconds(%[5]d)
while ((Get-Date) -lt $deadline) {
	Start-Sleep -Milliseconds 250
	$ver = @((Get-Content -ErrorAction SilentlyContinue '%[4]s\agent.ver') -split ' ')
	if ($ver.Count -eq 2 -and $ver[0] -eq $want) { 'RESTARTED'; exit 0 }
}
throw 'desktop agent did not start'
`, brand.DesktopTask, agentFile, agentHash(), agentDir, int(config.Scaled(20*time.Second)/time.Second))

// EnsureAgent makes sure the desktop agent this binary ships is running in
// the guest. Usually one cheap cmd call. An image built by an older version
// has an older agent baked into its saved state: it is replaced (uploaded
// and restarted, a few seconds) the first time after each `up`, until the
// image is rebuilt.
func EnsureAgent(ctx context.Context) error {
	want := agentHash()
	if res := sshx.Run(ctx, fastCheck, sshx.Opts{}); agentCurrent(res.Stdout, want) {
		return nil
	}
	out, err := sshx.PowerShellOK(ctx, ensureAgentScript, sshx.Opts{Timeout: time.Minute})
	if err != nil {
		return fmt.Errorf("ensure desktop agent: %w", err)
	}
	if strings.TrimSpace(out) != "STALE" {
		return nil
	}
	if err := sshx.UploadText(ctx, agentFile, agentScript()); err != nil {
		return fmt.Errorf("update desktop agent: %w", err)
	}
	if _, err := sshx.PowerShellOK(ctx, ensureAgentScript, sshx.Opts{Timeout: time.Minute}); err != nil {
		return fmt.Errorf("restart desktop agent: %w", err)
	}
	return nil
}

// maxEchoRequest is the largest base64 request written with cmd's echo;
// cmd's command line tops out at 8191 characters. Larger requests (a long
// clipboard text) are uploaded instead.
const maxEchoRequest = 7000

// agentReply is the agent's answer to a .req file.
type agentReply struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  string          `json:"error"`
}

// call sends request to the desktop agent and returns its result. The
// request is written as base64 (cmd-safe) to <id>.tmp and renamed to
// <id>.req so the agent never reads half a file; the reply is polled with
// cmd's type, each poll one cheap SSH call.
func call(ctx context.Context, request any, limit time.Duration) (json.RawMessage, error) {
	return callWith(ctx, request, limit, false)
}

// callWith is call; private forces the request through stdin (never a
// command line, where a process list or audit log would show it).
func callWith(ctx context.Context, request any, limit time.Duration, private bool) (json.RawMessage, error) {
	data, err := json.Marshal(request)
	if err != nil {
		return nil, fmt.Errorf("encode request: %w", err)
	}
	id, err := requestID()
	if err != nil {
		return nil, err
	}
	if err := sendRequest(ctx, id, base64.StdEncoding.EncodeToString(data), private); err != nil {
		return nil, err
	}
	raw, err := waitReply(ctx, id, limit)
	if err != nil {
		withdraw(id)
		return nil, err
	}
	return parseReply(raw)
}

func requestID() (string, error) {
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return fmt.Sprintf("ui-%d-%x", time.Now().UnixMilli(), raw), nil
}

// withdraw takes back a request the caller has given up on, so a click or
// clipboard write still queued behind a slow walk does not run after the
// caller has been told it failed (and released its lease). A request the
// agent already started cannot be taken back. Best effort, on its own
// context because the caller's is probably spent.
func withdraw(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), config.Scaled(10*time.Second))
	defer cancel()
	sshx.Run(ctx, fmt.Sprintf(`del /q %[1]s\%[2]s.req %[1]s\%[2]s.tmp 2>nul`, agentDir, id), sshx.Opts{})
}

func sendRequest(ctx context.Context, id, encoded string, private bool) error {
	tmp := agentDir + `\` + id + ".tmp"
	rename := fmt.Sprintf(`move /y %s %s\%s.req >nul`, tmp, agentDir, id)
	if private || len(encoded) > maxEchoRequest {
		if err := sshx.UploadText(ctx, tmp, []byte(encoded)); err != nil {
			return fmt.Errorf("upload request: %w", err)
		}
		return runCmd(ctx, rename, "submit request")
	}
	return runCmd(ctx, fmt.Sprintf("echo %s>%s&&%s", encoded, tmp, rename), "submit request")
}

// runCmd runs a cmd line and fails unless it exits 0.
func runCmd(ctx context.Context, line, what string) error {
	res := sshx.Run(ctx, line, sshx.Opts{})
	if res.Code == 0 && !res.TimedOut {
		return nil
	}
	detail := strings.TrimSpace(res.Stderr + " " + res.Stdout)
	if res.TimedOut {
		detail = "timed out"
	}
	return fmt.Errorf("%s: exit %d: %s", what, res.Code, detail)
}

// replyPoll is the pause between reply polls.
const replyPoll = 150 * time.Millisecond

// waitReply polls for <id>.reply and deletes it once read.
func waitReply(ctx context.Context, id string, limit time.Duration) (string, error) {
	file := fmt.Sprintf(`%s\%s.reply`, agentDir, id)
	read := fmt.Sprintf(`type %s 2>nul && del %s`, file, file)
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		res := sshx.Run(ctx, read, sshx.Opts{})
		if res.Transport {
			return "", fmt.Errorf("read desktop agent reply: ssh failed: %s", strings.TrimSpace(res.StderrTail))
		}
		if out := strings.TrimSpace(res.Stdout); res.Code == 0 && out != "" {
			return out, nil
		}
		if err := sleepCtx(ctx, replyPoll); err != nil {
			return "", err
		}
	}
	return "", fmt.Errorf("desktop agent did not answer in %s (restart it: schtasks /run /tn %s)", limit, brand.DesktopTask)
}

// parseReply unwraps the agent's {"ok":...} envelope. Pure.
func parseReply(raw string) (json.RawMessage, error) {
	var reply agentReply
	if err := json.Unmarshal([]byte(raw), &reply); err != nil {
		return nil, fmt.Errorf("desktop agent sent an unreadable reply: %w", err)
	}
	if !reply.OK {
		return nil, errors.New(strings.TrimSpace(reply.Error))
	}
	return reply.Result, nil
}

// agentLimit is how long a request may take beyond its own work budget.
func agentLimit(work time.Duration) time.Duration {
	return work + config.Scaled(15*time.Second)
}

// ClipboardSet puts text on the guest desktop's clipboard.
func ClipboardSet(ctx context.Context, text string) error {
	_, err := callWith(ctx, map[string]string{"op": "clipboard-set", "text": text}, agentLimit(0), true)
	return err
}
