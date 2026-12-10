// Package mcp serves the same operations as the CLI to agents over MCP
// (stdio). Nothing but the protocol may touch stdout here.
package mcp

import (
	"context"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/vipulgupta2048/microwave/internal/brand"
)

// NewServer builds the server with every tool registered.
func NewServer() *sdk.Server {
	server := sdk.NewServer(&sdk.Implementation{
		Name: brand.Name, Title: brand.Title, Version: brand.Version,
		Description: brand.Tagline,
	}, &sdk.ServerOptions{Instructions: instructions})
	registerLifecycle(server)
	registerExec(server)
	registerDesktop(server)
	registerUI(server)
	return server
}

// Serve runs the server on stdin/stdout until the client disconnects.
func Serve(ctx context.Context) error {
	return NewServer().Run(ctx, &sdk.StdioTransport{})
}

const instructions = "Local Windows 11 ARM VM for running Windows-only work. Use windows_exec for " +
	"commands (it starts the VM when needed), windows_copy_in / windows_copy_out for files under " +
	"C:/box, windows_screenshot to see the screen, windows_ui_tree / windows_ui_find / windows_ui_click to read " +
	"and act on the UI by name (windows_ocr for text in apps without an accessibility tree). The VM is shared with other agents and stops " +
	"when idle; call windows_down only when you started it and nobody else needs it."
