// Command microwave spins up sandboxed Windows 11 ARM VMs on Apple Silicon.
package main

import (
	"os"

	"github.com/vipulgupta2048/microwave/internal/cli"
)

func main() { os.Exit(cli.Execute()) }
