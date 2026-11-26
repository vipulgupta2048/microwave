// Package skill embeds the agent skill so `microwave skill` can print it.
package skill

import _ "embed"

// Markdown is skill/SKILL.md.
//
//go:embed SKILL.md
var Markdown string
