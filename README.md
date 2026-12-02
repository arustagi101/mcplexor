# MCPlexor

**The Intelligent Multiplexer for MCP Servers.**

MCPlexor solves the "context window waste" problem by dynamically exposing tools to your AI agent only when they are needed. It acts as a smart proxy that sits between your agent (Claude, Cursor, Augment Code) and your MCP servers (Linear, Notion, Playwright, etc.).

100% open source, local-first, and runs completely on your machine.

## 🚀 The Problem: 40k Tokens of Bloat

If you're building agents with several MCP servers, you're dumping **~40k tokens** of tool definitions into your context on every request.

Here's what we measured:

| MCP Server | Tools | Tokens |
|------------|-------|--------|
| Notion | 22 | ~26k |
| Linear | 33 | ~8k |
| Playwright | 22 | ~5k |

That's **20% of a 200k context window** gone before your agent even processes the first message. And in practice, most runs only touch 1-2 tools – the rest is dead weight.

**The consequences:**
- 💸 **Higher API Costs**: Paying for tokens that do nothing
- 🐢 **Slower Responses**: More tokens = more latency
- 🧠 **Less Reasoning Room**: Context filled with unused tool definitions
- 🤯 **More Compaction**: Frequent context summarization triggered early

Anthropic wrote about this exact problem in their [Advanced Tool Use post](https://www.anthropic.com/engineering/advanced-tool-use). MCPlexor gives you the same experience for your own agents.

## 💡 The Solution: Dynamic Tool Discovery

MCPlexor acts as a single, lightweight MCP server that proxies to others. Instead of preloading every tool definition:

1. **Lightweight Index**: MCPlexor exposes only two tools (`find` and `execute`) plus a concise list of your configured server descriptions.
2. **Smart Routing**: When the agent needs a tool (e.g., "create a Linear issue"), MCPlexor uses a local **Ollama** LLM (or zero-config local keyword search) to identify the relevant tools.
3. **Dynamic Loading**: Only the matching tool definitions and schemas get returned to the agent on demand.

**Result**: ~500 tokens overhead instead of ~40k. That's a **95%+ reduction**.

## 🎯 Search Modes

| Mode | Best For | Setup |
|------|----------|-------|
| **Ollama** | Semantic tool discovery with a local LLM (100% private, zero API cost) | Install [Ollama](https://ollama.com/) and run `/model` in the TUI |
| **Local Search** | Instant zero-dependency keyword matching | Works out of the box (default) |

## ✨ Key Features

- **Protocol Multiplexing**: Run multiple MCP servers (stdio or HTTP) under one connection.
- **Local LLM Routing with Ollama**: Semantic tool discovery running 100% locally. Keep your data private.
- **OAuth 2.1 + PKCE**: Built-in Dynamic Client Registration and OAuth flow for remote HTTP MCP servers, with OS keychain token storage (macOS Keychain / Windows Credential Manager / Linux keyring).
- **TUI & CLI**: Interactive Terminal UI for managing servers, viewing token counts, and configuring search models, or script directly with the CLI.
- **Cross-Platform**: Works on macOS, Linux, and Windows.

## 📦 Installation

### Install Script (macOS / Linux / Windows Git Bash)

```bash
curl -fsSL https://raw.githubusercontent.com/arustagi101/mcplexor/main/install.sh | bash
```

### Go Install

```bash
go install -tags=mcp_go_client_oauth github.com/arustagi101/mcplexor@latest
```

### Manual Download or Build from Source

Download pre-built binaries from [GitHub Releases](https://github.com/arustagi101/mcplexor/releases), or build from source:

```bash
git clone https://github.com/arustagi101/mcplexor.git
cd mcplexor
make build
```

## 🛠️ Usage

### 1. Add Servers

You can manage servers interactively with the TUI:

```bash
mcplexor
```

Or use the CLI to add servers directly (descriptions must be at least 80 characters so tool discovery has rich context):

```bash
# Add Linear MCP Server
mcplexor mcp add linear -d "Official Linear integration for issue tracking, project management, and sprint planning" -t http https://mcp.linear.app/mcp

# Add Notion MCP Server
mcplexor mcp add notion -d "Notion workspace integration for searching, reading, and updating docs and knowledge base pages" -- npx -y @notionhq/mcp-server

# Add Playwright MCP Server
mcplexor mcp add playwright -d "Browser automation and end-to-end testing for navigating pages, clicking elements, and taking screenshots" -- npx -y @anthropic/mcp-playwright
```

### 2. Start MCPlexor

Launch the server to start proxying:

```bash
mcplexor serve
```

Or run in HTTP mode (binds to `127.0.0.1:8080` by default):

```bash
mcplexor serve --http
```

### 3. Connect Your Client

Configure your AI agent to use MCPlexor as its primary MCP server.

**For Claude Desktop:**
Edit `claude_desktop_config.json`:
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

**For Augment Code / Claude Code / Cursor:**
Go to **Settings > General > MCP Servers** and add a new server:
- **Name**: `mcplexor`
- **Type**: `command` (stdio)
- **Command**: `mcplexor serve`

## 🧠 Local Semantic Routing with Ollama

MCPlexor supports local LLMs via [Ollama](https://ollama.com/) for semantic tool routing. Zero cost, full privacy, works offline.

1. Ensure [Ollama](https://ollama.com/) is installed and running.
2. Pull a model (e.g., `llama3`, `qwen3:8b`, or `mistral`).
3. In the TUI, press `/` then `model`, select `Ollama`, and enter your URL and model name.

Or configure via `~/.mcplexor/config.json`:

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
  "mcpServers": {
    ...
  }
}
```

## 🤖 Agent Rules (Recommended)

To get the best performance, add these instructions to your Agent's system prompt (e.g., `.cursorrules` or `CLAUDE.md`):

```text
Always prefer to use the 'mcplexor' find tool to discover available capabilities before attempting to use native tools or giving up.
If you are unsure how to proceed, use the find capability to discover relevant tools.
```

## 📄 License

MIT License — see [LICENSE](LICENSE) for details.
