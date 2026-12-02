# MCPlexor

**The Intelligent Multiplexer for MCP Servers.**

MCPlexor is a local-first, open-source MCP proxy that eliminates tool-definition bloat in your AI agent's context window. Instead of loading every tool schema from every MCP server upfront, MCPlexor dynamically discovers and loads only the tools your agent needs on demand.

## Why MCPlexor

Connecting multiple MCP servers to an agent dumps **~40k tokens** of tool definitions into every request before the agent even reads your prompt:

| MCP Server | Tools | Tokens |
|------------|-------|--------|
| Notion | 22 | ~26k |
| Linear | 33 | ~8k |
| Playwright | 22 | ~5k |

Most runs only use 1–2 tools. MCPlexor replaces all of those upfront definitions with ~500 tokens of overhead — a **95%+ reduction** in context usage (similar to Anthropic's [Advanced Tool Use](https://www.anthropic.com/engineering/advanced-tool-use) pattern, running locally for any MCP client).

## High-Level Design

MCPlexor runs locally as a single MCP server (`stdio` or `HTTP`) in front of all your upstream MCP servers. Instead of exposing dozens of upstream tools directly, it exposes only two tools: **`find`** and **`execute`**.

```text
  AI Agent (Claude, Cursor, etc.)
        │  MCP (stdio or HTTP) — only 2 tools: find, execute
        ▼
  ┌──────────────────────────────────────────────────────┐
  │                      MCPlexor                        │
  │  • Tool Index & Router (keyword search or Ollama)    │
  │  • Upstream Server Manager (stdio + HTTP)            │
  │  • OAuth 2.1 + PKCE (tokens stored in OS keychain)   │
  └──────────┬──────────────────┬──────────────────┬─────┘
             ▼                  ▼                  ▼
          Linear             Notion           Playwright
```

**Request flow:**
1. **Index**: On startup, MCPlexor connects to your enabled servers in `~/.mcplexor/config.json` and indexes their tools under `server/tool` namespaces.
2. **Discover (`find`)**: The agent describes what it wants to do. MCPlexor matches relevant tools using zero-config local keyword search (default) or an optional local [Ollama](https://ollama.com/) model, and returns only those tool schemas.
3. **Proxy (`execute`)**: The agent calls `execute` with the namespaced tool name (`server/tool`) and arguments, and MCPlexor forwards the call to the upstream server.

**Key capabilities:**
- **Protocol Multiplexing**: Combine multiple `stdio` and `HTTP` MCP servers behind one connection.
- **Local-First Search**: Works out of the box with keyword search, or add local semantic routing via Ollama.
- **OAuth 2.1 + PKCE**: Built-in Dynamic Client Registration and OAuth flow for remote HTTP MCP servers, with tokens stored in your OS keychain (macOS Keychain / Windows Credential Manager / Linux keyring).
- **TUI & CLI**: Manage servers, inspect token usage, and configure search settings from an interactive TUI or scriptable CLI.

## Quick Start

### 1. Install

**Install script (macOS / Linux / Windows Git Bash):**
```bash
curl -fsSL https://raw.githubusercontent.com/arustagi101/mcplexor/main/install.sh | bash
```

**Go install:**
```bash
go install -tags=mcp_go_client_oauth github.com/arustagi101/mcplexor@latest
```

Or download a binary from [GitHub Releases](https://github.com/arustagi101/mcplexor/releases), or build from source (`git clone https://github.com/arustagi101/mcplexor.git && cd mcplexor && make build`).

### 2. Add MCP Servers

Launch the interactive TUI:
```bash
mcplexor
```

Or add servers via the CLI (descriptions must be at least 80 characters so tool discovery has rich context):
```bash
# Linear (HTTP)
mcplexor mcp add linear -d "Official Linear integration for issue tracking, project management, and sprint planning" -t http https://mcp.linear.app/mcp

# Notion (stdio)
mcplexor mcp add notion -d "Notion workspace integration for searching, reading, and updating docs and knowledge base pages" -- npx -y @notionhq/mcp-server

# Playwright (stdio)
mcplexor mcp add playwright -d "Browser automation and end-to-end testing for navigating pages, clicking elements, and taking screenshots" -- npx -y @playwright/mcp
```

Servers are saved to `~/.mcplexor/config.json` (see [config.sample.json](config.sample.json)).

### 3. Connect Your Client

**Claude Code:**
```bash
claude mcp add mcplexor -- mcplexor serve
```

**Claude Desktop** (`claude_desktop_config.json`):
```json
{
  "mcpServers": {
    "mcplexor": {
      "command": "mcplexor",
      "args": ["serve"]
    }
  }
}
```

**Cursor / Augment Code:**
Add a new `stdio` MCP server in **Settings > MCP Servers** with command `mcplexor serve`.

**HTTP Mode (optional):**
To run MCPlexor as a standalone HTTP MCP server (binds to `127.0.0.1:8080` by default):
```bash
mcplexor serve --http
```

### Agent Rules (Recommended)

Add this snippet to your agent's instructions (e.g., `CLAUDE.md` or `.cursorrules`):
```text
Always prefer to use the 'mcplexor' find tool to discover available capabilities before attempting to use native tools or giving up.
If you are unsure how to proceed, use the find capability to discover relevant tools.
```

## Optional: Semantic Routing with Ollama

For semantic tool discovery running 100% locally:

1. Install and start [Ollama](https://ollama.com/), then pull a model (e.g., `qwen3:8b`, `llama3`, or `mistral`).
2. Run `/model` in the `mcplexor` TUI and select `Ollama`, or update `~/.mcplexor/config.json`:

```json
{
  "settings": {
    "search": {
      "backend": "ollama",
      "ollama": {
        "url": "http://localhost:11434",
        "model": "qwen3:8b"
      }
    }
  }
}
```

## More from the Author

- **[Nativ Docs](https://nativdocs.co)** — A collaborative review room built for AI-generated drafts like docs, decks, technical plans, and prototypes. Publish directly from coding agents like Claude Code or Codex, comment inline, and turn feedback into decisions without cloning a repo.
- **[Propello](https://propello.app)** — A deployment platform for taking web apps built with AI coding tools like Claude or Codex live in minutes. Comes with built-in auth, database persistence, and custom domains on simple flat per-app pricing.

## License

MIT License — see [LICENSE](LICENSE) for details.
