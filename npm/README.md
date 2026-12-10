# microwave

Real Windows for your agents. Reheated in seconds, gone when they're done.

A real Windows 11 machine on your Apple Silicon Mac, ready in about 2 seconds.
This package is the prebuilt `microwave` binary for macOS on Apple Silicon.
QEMU 11.1+ comes from `brew install qemu`.

```bash
npx -y @vipulgupta2048/microwave doctor
npx -y @vipulgupta2048/microwave setup
```

MCP config for your agent:

```json
{ "mcpServers": { "windows": { "command": "npx", "args": ["-y", "@vipulgupta2048/microwave", "mcp"] } } }
```

Docs: https://github.com/vipulgupta2048/microwave
