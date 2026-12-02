# MCPlexor

**An open-source, local-first multiplexer for MCP servers.**

MCPlexor sits between your AI agent (Claude, Cursor, Augment Code, etc.) and your MCP servers (Linear, Notion, Playwright, GitHub, etc.). Instead of dumping every tool definition into your agent's context window on every turn, MCPlexor exposes tools dynamically on demand.

## Why MCPlexor?

Connecting several MCP servers can burn **~40k tokens** on tool schemas before your agent even reads the first prompt:

| MCP Server | Tools | Tokens |
|------------|-------|--------|
| Notion | 22 | ~26k |
| Linear | 33 | ~8k |
| Playwright | 22 | ~5k |

Most runs only use 1–2 tools. MCPlexor replaces all of those upfront definitions with two lightweight tools (`find` and `execute`), bringing overhead down to **~500 tokens** — a **95%+ reduction**.

## High-Level Design

MCPlexor runs locally as a single MCP server (`stdio` or `HTTP`) in front of all your upstream MCP servers.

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
1. **Index**: On startup, MCPlexor connects to your enabled servers from `~/.mcplexor/config.json` and indexes their tools under `server/tool` namespaces.
2. **Discover (`find`)**: The agent describes what it needs. MCPlexor matches relevant tools using local keyword search (default, zero dependencies) or an optional local [Ollama](https://ollama.com/) model, returning only the matching tool schemas.
3. **Proxy (`execute`)**: The agent calls `execute` with the namespaced tool name (`server/tool`) and arguments, and MCPlexor forwards the request to the upstream server.

**Other built-in capabilities:**
- **Interactive TUI & CLI**: Manage servers, inspect token counts, and configure search models with `mcplexor` (TUI) or `mcplexor mcp ...` (CLI).
- **OAuth 2.1 + PKCE**: Dynamic Client Registration for remote HTTP MCP servers with OS keychain token storage (macOS Keychain, Windows Credential Manager, Linux keyring).
- **Cross-Platform**: Runs on macOS, Linux, and Windows.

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

**Pre-built binaries / source:**
Download from [GitHub Releases](https://github.com/arustagi101/mcplexor/releases), or build locally:
```bash
git clone https://github.com/arustagi101/mcplexor.git
cd mcplexor
make build
```

### 2. Add MCP Servers

Launch the interactive TUI:
```bash
mcplexor
```

Or add servers via CLI (descriptions must be at least 80 characters so tool discovery has enough context):
```bash
# Linear (HTTP)
mcplexor mcp add linear -d "Official Linear integration for issue tracking, project management, and sprint planning" -t http https://mcp.linear.app/mcp

# Notion (stdio)
mcplexor mcp add notion -d "Notion workspace integration for searching, reading, and updating docs and knowledge base pages" -- npx -y @notionhq/mcp-server

# Playwright (stdio)
mcplexor mcp add playwright -d "Browser automation and end-to-end testing for navigating pages, clicking elements, and taking screenshots" -- npx -y @playwright/mcp
```

### 3. Connect Your Client

Configure your AI client to run `mcplexor serve` over stdio (your client starts it automatically):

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

**Claude Code:**
```bash
claude mcp add mcplexor -- mcplexor serve
```

**Cursor / Augment Code:**
Go to **Settings > General > MCP Servers** and add:
- **Name**: `mcplexor`
- **Type**: `command` (stdio)
- **Command**: `mcplexor serve`

**HTTP Mode (optional):**
To run MCPlexor as a local HTTP server (binds to `127.0.0.1:8080` by default):
```bash
mcplexor serve --http
```

### 4. Agent Rules (Recommended)

Add this to your agent instructions (e.g., `CLAUDE.md` or `.cursorrules`):
```text
Always prefer to use the 'mcplexor' find tool to discover available capabilities before attempting to use native tools or giving up.
If you are unsure how to proceed, use the find capability to discover relevant tools.
```

## Optional: Semantic Routing with Ollama

By default, MCPlexor uses zero-dependency local keyword search. For semantic tool routing with a local LLM (100% private, zero API cost):

1. Install and run [Ollama](https://ollama.com/), then pull a model (e.g., `qwen3:8b`, `llama3`, or `mistral`).
2. Run `mcplexor`, type `/model`, choose `Ollama`, and enter your URL and model name — or edit `~/.mcplexor/config.json`:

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
  },
  "mcpServers": {}
}
```

## More from the Author

- **[Nativ Docs](https://nativdocs.co)** — A collaborative review room built for AI-generated drafts like docs, decks, technical plans, and prototypes. Publish directly from coding agents like Claude Code or Codex, comment inline, and turn feedback into decisions without cloning a repo.
- **[Propello](https://propello.app)** — A deployment platform for taking web apps built with AI coding tools like Claude or Codex live in minutes. Comes with built-in auth, database persistence, and custom domains on simple flat per-app pricing.

## License

MIT License — see [LICENSE](LICENSE) for details.
