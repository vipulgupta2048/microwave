package desktop

import (
	"fmt"
	"strings"

	"github.com/vipulgupta2048/microwave/internal/config"
	"github.com/vipulgupta2048/microwave/internal/sshx"
)

// Guest executables for the terminal's shell.
const (
	pwshExe    = `"C:\Program Files\PowerShell\7\pwsh.exe"`
	gitBashExe = `"C:\Program Files\Git\bin\bash.exe"`
)

// plainSafe reports whether a command can sit inside a double-quoted
// argument of the launch line as written. The line lives in a .cmd file:
// cmd toggles its quote state at every `"`, so a quote inside the command
// would expose `& | < >` to cmd, a trailing backslash would escape the
// closing quote, and a newline would end the line. (`%` is not a concern
// here: Launch doubles it for batch.)
func plainSafe(command string) bool {
	return !strings.ContainsAny(command, "\"\r\n") && !strings.HasSuffix(command, `\`)
}

// TerminalCommand wraps an arbitrary user command for what the terminal
// window runs (the agent hosts it in `cmd /k`):
//
//	cmd                  the command itself (a batch line)
//	powershell, pwsh     <exe> -NoLogo -NoExit -Command "<command>"
//	gitbash              bash.exe --login -i -c "<command>"
//	wsl                  wsl.exe -d Ubuntu -u root -- bash -lc "<command>"
//
// A command that is not plainSafe is passed base64-encoded instead
// (-EncodedCommand for PowerShell, `. <(echo ... | base64 -d)` for bash),
// which survives any quoting. Pure; Launch writes the result to a .cmd file.
func TerminalCommand(shell, command string) (string, error) {
	switch shell {
	case "cmd":
		return command, nil
	case "powershell", "pwsh":
		exe := "powershell.exe"
		if shell == "pwsh" {
			exe = pwshExe
		}
		return fmt.Sprintf("%s -NoLogo -NoExit %s", exe, powerShellArg(command)), nil
	case "gitbash":
		return fmt.Sprintf("%s --login -i -c %s", gitBashExe, bashArg(command)), nil
	case "wsl":
		return fmt.Sprintf("wsl.exe -d %s -u root -- bash -lc %s", config.WSLDistro, bashArg(command)), nil
	}
	return "", fmt.Errorf("unknown shell %q (%s)", shell, strings.Join(config.Shells, "|"))
}

func powerShellArg(command string) string {
	if plainSafe(command) {
		return fmt.Sprintf(`-Command "%s"`, command)
	}
	return "-EncodedCommand " + sshx.EncodePowerShell(command)
}

func bashArg(command string) string {
	if plainSafe(command) {
		return fmt.Sprintf(`"%s"`, command)
	}
	return fmt.Sprintf(`"%s"`, sourceEncoded(command))
}

// sourceEncoded runs the command in the current (interactive) shell without
// any quote characters: process substitution keeps stdin on the terminal.
func sourceEncoded(command string) string {
	return fmt.Sprintf(". <(echo %s | base64 -d)", base64Std(command))
}
