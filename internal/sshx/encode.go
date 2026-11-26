package sshx

import (
	"encoding/base64"
	"encoding/binary"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// EncodePowerShell is UTF-16LE base64, for powershell -EncodedCommand.
func EncodePowerShell(script string) string {
	units := utf16.Encode([]rune(script))
	raw := make([]byte, 2*len(units))
	for i, u := range units {
		binary.LittleEndian.PutUint16(raw[2*i:], u)
	}
	return base64.StdEncoding.EncodeToString(raw)
}

var (
	clixmlLine = regexp.MustCompile(`(?s)<S S="(?:Error|Warning)">(.*?)</S>`)
	clixmlHex  = regexp.MustCompile(`_x([0-9A-Fa-f]{4})_`)
	xmlEntity  = strings.NewReplacer("&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'", "&amp;", "&")
)

// DecodeCLIXML turns PowerShell's CLIXML stderr
// (`#< CLIXML <Objs>...<S S="Error">text_x000D__x000A_</S>`) into plain text.
// Anything else passes through unchanged.
func DecodeCLIXML(text string) string {
	if !strings.Contains(text, "#< CLIXML") {
		return text
	}
	var b strings.Builder
	for _, m := range clixmlLine.FindAllStringSubmatch(text, -1) {
		b.WriteString(m[1])
	}
	out := clixmlHex.ReplaceAllStringFunc(b.String(), func(s string) string {
		n, _ := strconv.ParseUint(s[2:6], 16, 32)
		return string(rune(n))
	})
	return xmlEntity.Replace(out)
}
