// Package shell runs one command in one of the guest's shells with a single
// SSH call. The command is never put on a command line: it travels base64
// (an alphabet no layer re-parses), is decoded to a script file under
// C:\box\exec, and the real shell is started on that file.
//
// The SSH command itself runs in sshd's DefaultShell, which the image sets
// to cmd.exe: cmd starts in ~0.1 s, PowerShell in ~1.7 s. Measured per
// exec, PowerShell-wrapped vs cmd-wrapped: cmd 6.9 s -> 0.2 s, Git Bash
// 9.4 s -> 0.2 s, WSL 20.9 s -> 0.3 s (Low Power Mode host).
package shell

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/vipulgupta2048/microwave/internal/brand"
	"github.com/vipulgupta2048/microwave/internal/config"
)

// IDPlaceholder stands for the per-call file id in ScriptFor's launch
// string; Exec replaces it. Ids are alphanumeric, so no quoting issues.
const IDPlaceholder = "@ID@"

// execDir is where script files live in the guest.
var execDir = brand.GuestDir + `\exec`

// Guest executables.
const (
	cmdExe        = `C:\Windows\System32\cmd.exe`
	powershellExe = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
	pwshExe       = `C:\Program Files\PowerShell\7\pwsh.exe`
	gitBashExe    = `C:\Program Files\Git\bin\bash.exe`
	wslExe        = "wsl.exe"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ScriptFor builds the script file for a command, with no cwd or env: the
// file extension, the file body, and the cmd line that runs the shell on
// the file (the file path carries IDPlaceholder). Pure.
func ScriptFor(shellName, command string) (ext string, body string, launch string, err error) {
	return scriptFor(shellName, command, "", nil, IDPlaceholder)
}

func scriptFor(shellName, command, cwd string, env map[string]string, id string) (ext, body, launch string, err error) {
	for _, name := range sortedKeys(env) {
		if !envName.MatchString(name) {
			return "", "", "", fmt.Errorf("invalid environment variable name %q", name)
		}
	}
	switch shellName {
	case "cmd":
		body, err = cmdScript(command, cwd, env)
		return "cmd", body, launchLine(cmdExe, "/d", "/c", execDir+`\`+id+".cmd"), err
	case "powershell", "pwsh":
		exe := powershellExe
		if shellName == "pwsh" {
			exe = pwshExe
		}
		args := []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", execDir + `\` + id + ".ps1"}
		return "ps1", psScript(command, cwd, env), launchLine(exe, args...), nil
	case "gitbash":
		dir, err := unixPath("", cwd)
		return "sh", shScript(command, dir, env), launchLine(gitBashExe, gitBashDir()+"/exec/"+id+".sh"), err
	case "wsl":
		dir, err := unixPath("/mnt", cwd)
		args := []string{"-d", config.WSLDistro, "-u", "root", "--", "bash", brand.GuestWSLDir() + "/exec/" + id + ".sh"}
		return "sh", shScript(command, dir, env), launchLine(wslExe, args...), err
	}
	return "", "", "", fmt.Errorf("unknown shell %q (%s)", shellName, strings.Join(config.Shells, "|"))
}

// launchLine is the cmd line that runs the shell on the script; its exit
// code is the shell's. Only the exe is quoted: our arguments never contain
// spaces or cmd metacharacters (ids are alphanumeric).
//
// Git Bash runs as a non-login shell: --login costs ~0.45 s (profile
// scripts) and Git's bin\bash.exe launcher already puts git and the MSYS
// tools on PATH.
func launchLine(exe string, args ...string) string {
	if strings.ContainsRune(exe, ' ') {
		exe = `"` + exe + `"`
	}
	return strings.Join(append([]string{exe}, args...), " ")
}

// gitBashDir is GuestDir as Git Bash sees it (/c/box).
func gitBashDir() string {
	return "/c/" + strings.ToLower(strings.ReplaceAll(brand.GuestDir[3:], `\`, "/"))
}

func sortedKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// psQuote is a PowerShell single-quoted string. PowerShell also treats the
// typographic single quotes as quote characters, so each is doubled too.
func psQuote(s string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for _, r := range s {
		b.WriteRune(r)
		if strings.ContainsRune("'\u2018\u2019\u201A\u201B", r) {
			b.WriteRune(r)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// shQuote is a POSIX single-quoted string.
func shQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// cmdScript is a batch file. `chcp 65001` makes cmd read the UTF-8 body and
// print UTF-8, so the SSH stream is UTF-8 end to end. The command is kept
// verbatim, so it has batch semantics (%%i in for loops, %VAR% expands).
// The last line returns the errorlevel as the file's exit code; written as
// `exit /b %ERRORLEVEL%` it cannot be mistaken for a redirect the way
// `echo %ERRORLEVEL%> file` is (`echo 1> file` redirects stdout).
func cmdScript(command, cwd string, env map[string]string) (string, error) {
	lines := []string{"@echo off", "@chcp 65001 >nul"}
	for _, name := range sortedKeys(env) {
		value := env[name]
		if strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("environment variable %s: newlines are not supported in cmd", name)
		}
		lines = append(lines, fmt.Sprintf(`set "%s=%s"`, name, batchEscape(value)))
	}
	if cwd != "" {
		// A failed cd must stop the script: running the command in the wrong
		// directory (the SSH default) is worse than failing.
		lines = append(lines, fmt.Sprintf(`cd /d "%s" || exit /b 1`, batchEscape(cwd)))
	}
	command = strings.ReplaceAll(command, "\r\n", "\n")
	lines = append(lines, strings.Split(command, "\n")...)
	lines = append(lines, "@exit /b %ERRORLEVEL%")
	return strings.Join(lines, "\r\n") + "\r\n", nil
}

func batchEscape(s string) string { return strings.ReplaceAll(s, "%", "%%") }

// psScript starts with a UTF-8 BOM: Windows PowerShell 5.1 reads a BOM-less
// .ps1 as the ANSI code page and would mangle non-ASCII text (pwsh 7 reads
// either). The last statement turns a failed last command into the exit
// code, as `-Command` would: the native code if there is one, else 1.
func psScript(command, cwd string, env map[string]string) string {
	var lines []string
	for _, name := range sortedKeys(env) {
		lines = append(lines, fmt.Sprintf("$env:%s = %s", name, psQuote(env[name])))
	}
	if cwd != "" {
		// -ErrorAction Stop: the error is non-terminating by default, so the
		// command would run in the wrong directory.
		lines = append(lines, "Set-Location -LiteralPath "+psQuote(cwd)+" -ErrorAction Stop")
	}
	// Output goes to a pipe, not a console: without this, PowerShell
	// encodes it in the OEM code page and "Zoë 测试" arrives as "Zo? ??".
	lines = append([]string{"[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)", "$OutputEncoding = [Console]::OutputEncoding"}, lines...)
	lines = append(lines, command, "if (-not $?) { if ($LASTEXITCODE) { exit $LASTEXITCODE } else { exit 1 } }")
	return "\uFEFF" + strings.Join(lines, "\n") + "\n"
}

// shScript is a bash script with LF endings. Env goes in as exports rather
// than `env K=V` arguments (WSLENV did not carry values into bash under
// ConPTY): an export needs no argv quoting through Start-Process, which
// joins arguments unquoted.
func shScript(command, cwd string, env map[string]string) string {
	var lines []string
	for _, name := range sortedKeys(env) {
		lines = append(lines, fmt.Sprintf("export %s=%s", name, shQuote(env[name])))
	}
	if cwd != "" {
		lines = append(lines, "cd "+shQuote(cwd)+" || exit 1")
	}
	command = strings.ReplaceAll(command, "\r\n", "\n")
	return strings.Join(append(lines, command), "\n") + "\n"
}

// unixPath maps C:\a\b to <root>/c/a/b (Git Bash: root "", WSL: root
// "/mnt"); a path that is already POSIX is kept.
func unixPath(root, winPath string) (string, error) {
	if winPath == "" || strings.HasPrefix(winPath, "/") {
		return winPath, nil
	}
	if len(winPath) < 2 || winPath[1] != ':' {
		return "", fmt.Errorf("cwd %q must be a drive path like C:\\box\\work or a POSIX path", winPath)
	}
	drive := strings.ToLower(winPath[:1])
	rest := strings.ReplaceAll(winPath[2:], `\`, "/")
	return strings.TrimSuffix(root+"/"+drive+rest, "/"), nil
}
