// Package guest embeds the files that provision and drive the Windows guest.
// They are product-neutral on purpose (C:\box, user "agent"): renaming the
// CLI never forces an image rebuild.
package guest

import "embed"

// Files holds autounattend.xml, setup.ps1, quiet.ps1, desktop-agent.ps1 and
// SetupComplete.cmd.
//
//go:embed autounattend.xml setup.ps1 quiet.ps1 desktop-agent.ps1 SetupComplete.cmd
var Files embed.FS
