package qmp

import (
	"fmt"
	"strings"
)

// shifted maps US-layout shifted symbols to the qcode of their base key.
var shifted = map[rune]string{
	'!': "1", '@': "2", '#': "3", '$': "4", '%': "5", '^': "6", '&': "7",
	'*': "8", '(': "9", ')': "0", '_': "minus", '+': "equal",
	'{': "bracket_left", '}': "bracket_right", '|': "backslash",
	':': "semicolon", '"': "apostrophe", '<': "comma", '>': "dot",
	'?': "slash", '~': "grave_accent",
}

// plain maps unshifted symbols and whitespace to their qcode.
var plain = map[rune]string{
	' ': "spc", '-': "minus", '=': "equal", '[': "bracket_left",
	']': "bracket_right", '\\': "backslash", ';': "semicolon",
	'\'': "apostrophe", ',': "comma", '.': "dot", '/': "slash",
	'`': "grave_accent", '\n': "ret", '\r': "ret", '\t': "tab",
}

// CharToKeys maps one character to a send-key qcode list on a US layout.
func CharToKeys(r rune) ([]string, error) {
	switch {
	case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
		return []string{string(r)}, nil
	case r >= 'A' && r <= 'Z':
		return []string{"shift", strings.ToLower(string(r))}, nil
	}
	if code, ok := plain[r]; ok {
		return []string{code}, nil
	}
	if code, ok := shifted[r]; ok {
		return []string{"shift", code}, nil
	}
	return nil, fmt.Errorf("no qcode for %q", r)
}

func qcodes(codes []string) []map[string]string {
	keys := make([]map[string]string, len(codes))
	for i, code := range codes {
		keys[i] = map[string]string{"type": "qcode", "data": code}
	}
	return keys
}
