package sshx

import (
	"encoding/base64"
	"strings"

	"github.com/vipulgupta2048/microwave/internal/brand"
)

const (
	// uploadMarker ends an UploadText payload.
	uploadMarker = "__BOX_EOF__"
	// readyToken is what WaitReady's probe echoes.
	readyToken = "box-ready"
	lineWidth  = 76
)

var keyComment = brand.Name + "-vm"

func uploadPayload(data []byte) string {
	encoded := base64.StdEncoding.EncodeToString(data)
	var b strings.Builder
	for len(encoded) > 0 {
		n := min(lineWidth, len(encoded))
		b.WriteString(encoded[:n] + "\n")
		encoded = encoded[n:]
	}
	b.WriteString(uploadMarker + "\n")
	return b.String()
}

func uploadScript(guestPath string) string {
	return strings.Join([]string{
		"$lines = New-Object System.Collections.Generic.List[string]",
		"while ($true) { $line = [Console]::In.ReadLine(); if ($line -eq $null -or $line -eq '" + uploadMarker + "') { break }; $lines.Add($line) }",
		"$path = '" + strings.ReplaceAll(guestPath, "'", "''") + "'",
		"New-Item -ItemType Directory -Force -Path (Split-Path $path) | Out-Null",
		`[IO.File]::WriteAllBytes($path, [Convert]::FromBase64String(($lines -join "")))`,
	}, "\n")
}
