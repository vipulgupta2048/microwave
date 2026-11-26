package shell

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/vipulgupta2048/microwave/internal/sshx"
)

var torture = []string{
	`echo "two  spaces" & echo 100% ; echo 'single'`,
	`echo Zoë O'Brien 测试`,
	`echo %PATH% ^& | > < "q" $HOME $(x) ` + "`tick`",
	"line one\nline two\r\nline three",
	`echo ‘curly’ ’ ‚ ‛`,
}

func TestScriptForKeepsCommandVerbatim(t *testing.T) {
	for _, shell := range []string{"cmd", "powershell", "pwsh", "gitbash", "wsl"} {
		for _, command := range torture {
			ext, body, launch, err := ScriptFor(shell, command)
			if err != nil {
				t.Fatalf("%s: %v", shell, err)
			}
			want := strings.ReplaceAll(command, "\r\n", "\n")
			body = strings.ReplaceAll(body, "\r\n", "\n")
			if !strings.Contains(body, want) {
				t.Errorf("%s: body does not contain the command verbatim:\n%q\nin\n%q", shell, command, body)
			}
			if ext == "" || !strings.Contains(launch, IDPlaceholder+"."+ext) {
				t.Errorf("%s: ext %q launch %q", shell, ext, launch)
			}
			if strings.ContainsAny(launch, "&|<>^%'") {
				t.Errorf("%s: launch has cmd metacharacters: %s", shell, launch)
			}
		}
	}
}

func TestScriptForShapes(t *testing.T) {
	_, cmdBody, cmdLaunch, _ := ScriptFor("cmd", "dir")
	if cmdBody != "@echo off\r\n@chcp 65001 >nul\r\ndir\r\n@exit /b %ERRORLEVEL%\r\n" {
		t.Errorf("cmd body = %q", cmdBody)
	}
	if !strings.Contains(cmdLaunch, `C:\Windows\System32\cmd.exe /d /c C:\box\exec\@ID@.cmd`) {
		t.Errorf("cmd launch = %s", cmdLaunch)
	}
	_, psBody, psLaunch, _ := ScriptFor("powershell", "Get-Date")
	if !strings.HasPrefix(psBody, "\uFEFF") || !strings.Contains(psBody, "$LASTEXITCODE") {
		t.Errorf("ps body = %q", psBody)
	}
	if !strings.Contains(psLaunch, "-NoProfile -ExecutionPolicy Bypass -File C:\\box\\exec\\@ID@.ps1") || !strings.Contains(psLaunch, `WindowsPowerShell\v1.0\powershell.exe`) {
		t.Errorf("ps launch = %s", psLaunch)
	}
	_, _, pwshLaunch, _ := ScriptFor("pwsh", "1")
	if !strings.Contains(pwshLaunch, `PowerShell\7\pwsh.exe`) {
		t.Errorf("pwsh launch = %s", pwshLaunch)
	}
	_, _, gitLaunch, _ := ScriptFor("gitbash", "ls")
	if !strings.Contains(gitLaunch, `"C:\Program Files\Git\bin\bash.exe" /c/box/exec/@ID@.sh`) {
		t.Errorf("gitbash launch = %s", gitLaunch)
	}
	_, shBody, wslLaunch, _ := ScriptFor("wsl", "ls")
	if shBody != "ls\n" || !strings.Contains(wslLaunch, `wsl.exe -d Ubuntu -u root -- bash /mnt/c/box/exec/@ID@.sh`) {
		t.Errorf("wsl body %q launch %s", shBody, wslLaunch)
	}
}

func TestScriptForCwdAndEnv(t *testing.T) {
	env := map[string]string{"NAME": "Zoë O'Brien 测试", "PCT": "50%", "B": "a b"}
	cwd := `C:\box\work dir\Zoë`
	_, cmdBody, _, err := scriptFor("cmd", "x", cwd, env, "id")
	if err != nil || !strings.Contains(cmdBody, `set "PCT=50%%"`) || !strings.Contains(cmdBody, `cd /d "C:\box\work dir\Zoë" || exit /b 1`) {
		t.Errorf("cmd: %v %q", err, cmdBody)
	}
	_, psBody, _, _ := scriptFor("pwsh", "x", cwd, env, "id")
	if !strings.Contains(psBody, `$env:NAME = 'Zoë O''Brien 测试'`) || !strings.Contains(psBody, `Set-Location -LiteralPath 'C:\box\work dir\Zoë' -ErrorAction Stop`) {
		t.Errorf("ps body = %q", psBody)
	}
	_, shBody, _, _ := scriptFor("gitbash", "x", cwd, env, "id")
	if !strings.Contains(shBody, `export NAME='Zoë O'\''Brien 测试'`) || !strings.Contains(shBody, `cd '/c/box/work dir/Zoë' || exit 1`) {
		t.Errorf("sh body = %q", shBody)
	}
	_, wslBody, _, _ := scriptFor("wsl", "x", `C:\box\work`, nil, "id")
	if !strings.Contains(wslBody, `cd '/mnt/c/box/work' || exit 1`) {
		t.Errorf("wsl body = %q", wslBody)
	}
}

func TestScriptForErrors(t *testing.T) {
	if _, _, _, err := ScriptFor("zsh", "x"); err == nil {
		t.Error("unknown shell should fail")
	}
	if _, _, _, err := scriptFor("cmd", "x", "", map[string]string{"A B": "1"}, "id"); err == nil {
		t.Error("bad env name should fail")
	}
	if _, _, _, err := scriptFor("cmd", "x", "", map[string]string{"A": "1\n2"}, "id"); err == nil {
		t.Error("newline env value should fail for cmd")
	}
	if _, _, _, err := scriptFor("wsl", "x", `\\server\share`, nil, "id"); err == nil {
		t.Error("UNC cwd should fail for wsl")
	}
}

func TestQuoting(t *testing.T) {
	if got := psQuote("O'Brien ‘x’"); got != "'O''Brien ‘‘x’’'" {
		t.Errorf("psQuote = %s", got)
	}
	if got := shQuote("it's"); got != `'it'\''s'` {
		t.Errorf("shQuote = %s", got)
	}
}

func TestUnixPath(t *testing.T) {
	tests := []struct{ root, in, want string }{
		{"", `C:\box\work`, "/c/box/work"},
		{"/mnt", `D:\x\y`, "/mnt/d/x/y"},
		{"/mnt", `C:\`, "/mnt/c"},
		{"/mnt", "/already/posix", "/already/posix"},
		{"/mnt", "", ""},
	}
	for _, tc := range tests {
		if got, err := unixPath(tc.root, tc.in); err != nil || got != tc.want {
			t.Errorf("unixPath(%q,%q) = %q, %v; want %q", tc.root, tc.in, got, err, tc.want)
		}
	}
}

func TestCommandLine(t *testing.T) {
	command := "echo \"Zoë O'Brien 测试\" & del C:\\ | more"
	line := commandLine(`C:\box\exec\a.cmd`, []byte(command), "launch")
	if strings.Contains(line, command) {
		t.Error("the command must travel base64-encoded, not raw")
	}
	match := regexp.MustCompile(`>"[^"]+" echo ([A-Za-z0-9+/=]+)&&`).FindStringSubmatch(line)
	if match == nil {
		t.Fatalf("no payload in %s", line)
	}
	if raw, _ := base64.StdEncoding.DecodeString(match[1]); string(raw) != command {
		t.Errorf("payload = %q", raw)
	}
	for _, want := range []string{`mkdir "C:\box\exec" 2>nul & `, `certutil -f -decode "C:\box\exec\a.cmd.b64" "C:\box\exec\a.cmd" >nul&& launch`} {
		if !strings.Contains(line, want) {
			t.Errorf("line lacks %q: %s", want, line)
		}
	}
	if uploaded := commandLine(`C:\box\exec\a.cmd`, nil, "launch"); strings.Contains(uploaded, "certutil") {
		t.Errorf("uploaded scripts must not be rewritten: %s", uploaded)
	}
	if long := commandLine(`C:\box\exec\a.cmd`, make([]byte, inlineLimit), "launch"); len(long) > 8191 {
		t.Errorf("an inline payload at the limit makes a %d-char cmd line (max 8191)", len(long))
	}
}

// A payload whose base64 ends in a digit used to be followed directly by
// `>`, which cmd reads as a handle redirect (`7>file`).
func TestCommandLineNeverPutsADigitBeforeRedirect(t *testing.T) {
	payload := []byte("ab4") // base64 "YWI0": no padding, ends in a digit
	if got := base64.StdEncoding.EncodeToString(payload); got != "YWI0" {
		t.Fatalf("test payload encodes to %q", got)
	}
	line := commandLine(`C:\box\exec\a.cmd`, payload, "launch")
	if !strings.Contains(line, `>"C:\box\exec\a.cmd.b64" echo YWI0&& certutil`) {
		t.Errorf("redirect must come first: %s", line)
	}
	if regexp.MustCompile(`[0-9]>"`).MatchString(line) {
		t.Errorf("a digit directly before a redirect to a file is a handle redirect: %s", line)
	}
}

func TestExecRejectsUnknownShell(t *testing.T) {
	if _, err := Exec(context.Background(), "fish", "ls", ExecOpts{}); err == nil {
		t.Error("expected an error")
	}
}

func TestOutcome(t *testing.T) {
	expired, cancel := context.WithTimeout(context.Background(), 0)
	defer cancel()
	live := context.Background()
	tests := []struct {
		name     string
		ctx      context.Context
		result   sshx.Result
		wantCode int
		wantErr  error
	}{
		{"guest exit passes through", live, sshx.Result{Code: 3}, 3, nil},
		{"guest 255 with its own stderr", live, sshx.Result{Code: 255, StderrTail: "boom"}, 255, nil},
		{"exec timeout", live, sshx.Result{Code: -1, TimedOut: true}, timedOutCode, ErrTimeout},
		{"parent deadline is not the exec timeout", expired, sshx.Result{Code: -1}, wrapperFailed, context.DeadlineExceeded},
		{"transport failure", live, sshx.Result{Code: 255, Transport: true}, wrapperFailed, nil},
	}
	for _, tc := range tests {
		code, err := outcome(tc.ctx, tc.result, time.Second)
		if code != tc.wantCode {
			t.Errorf("%s: code = %d, want %d", tc.name, code, tc.wantCode)
		}
		if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.wantErr)
		}
		if tc.wantErr == nil && tc.wantCode != wrapperFailed && err != nil {
			t.Errorf("%s: unexpected error %v", tc.name, err)
		}
	}
	if _, err := outcome(expired, sshx.Result{Code: -1}, time.Second); errors.Is(err, ErrTimeout) {
		t.Error("a parent deadline must not read as the exec timeout")
	}
	if _, err := outcome(live, sshx.Result{Code: 255, Transport: true}, time.Second); err == nil {
		t.Error("transport failure must be an error")
	}
}
