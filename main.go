package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/arustagi101/mcplexor/internal/app"
	"github.com/arustagi101/mcplexor/internal/cli"
	"github.com/arustagi101/mcplexor/internal/config"
	"github.com/arustagi101/mcplexor/internal/search"
	mcpserver "github.com/arustagi101/mcplexor/internal/server"
	"github.com/arustagi101/mcplexor/internal/tui"
	"github.com/arustagi101/mcplexor/internal/updater"
)

func main() {
	if len(os.Args) < 2 {
		// No subcommand - run TUI by default
		runTUI()
		return
	}

	subcommand := os.Args[1]
	subargs := os.Args[2:]

	switch subcommand {
	case "serve", "server":
		runServe(subargs)
	case "mcp":
		runMCP(subargs)
	case "update":
		runUpdate()
	case "version", "-v", "--version":
		fmt.Printf("mcplexor %s\n", app.Version)
	case "help", "-h", "--help":
		printUsage()
	default:
		fmt.Fprintf(os.Stderr, "Unknown command: %s\n", subcommand)
		fmt.Fprintln(os.Stderr, "Run 'mcplexor help' for usage.")
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Println(`mcplexor - MCP Server Manager

Usage:
  mcplexor                Start the interactive TUI (default)
  mcplexor serve          Start MCP server mode
  mcplexor mcp <command>  Manage MCP servers
  mcplexor update         Check for and install the latest release
  mcplexor version        Show version information

MCP Commands:
  mcplexor mcp add <name> -d "<desc>" -- <command>   Add a stdio server
  mcplexor mcp add <name> -d "<desc>" -t http <url>  Add an HTTP server
  mcplexor mcp remove <name>                         Remove a server
  mcplexor mcp list                                  List configured servers
  mcplexor mcp enable <name>                         Enable a server
  mcplexor mcp disable <name>                        Disable a server

Server Options:
  mcplexor serve                Start as stdio MCP server (for VS Code/Claude Desktop)
  mcplexor serve --http         Start as HTTP MCP server (default: 127.0.0.1:8080)
  mcplexor serve --http :8080   Start HTTP server on port 8080

Examples:
  # GitHub - repos, issues, PRs, code search
  mcplexor mcp add github -d "GitHub API integration for managing repositories, issues, pull requests, and code search" -e GITHUB_PAT=token -- npx -y @modelcontextprotocol/server-github

  # PostgreSQL - database queries
  mcplexor mcp add postgres -d "PostgreSQL database integration for running SQL queries, inspecting schemas, and managing tables" -- npx -y @modelcontextprotocol/server-postgres postgresql://localhost/mydb

  # Linear - project management (HTTP)
  mcplexor mcp add linear -d "Official Linear integration for creating issues, managing sprints, and tracking team projects" -t http https://mcp.linear.app/mcp --header "Authorization: Bearer token"

  # List servers
  mcplexor mcp list

  # Remove a server
  mcplexor mcp remove github`)
}

func printServeUsage() {
	fmt.Println(`Usage: mcplexor serve [options]

Options:
  (no flags)          Start as stdio MCP server (default, for Claude Desktop / Cursor / VS Code)
  --http [addr]       Start as Streamable HTTP MCP server (default addr: 127.0.0.1:8080)
  -h, --help          Show this help message`)
}

func runUpdate() {
	if err := updater.Update(app.Version); err != nil {
		fmt.Fprintf(os.Stderr, "Update failed: %v\n", err)
		os.Exit(1)
	}
}

func runMCP(args []string) {
	mcpCmd := cli.NewMCPCommand()
	if err := mcpCmd.Run(args); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func runServe(args []string) {
	useHTTP := false
	addr := "127.0.0.1:8080" // Default to localhost-only for security

	if len(args) > 0 {
		switch args[0] {
		case "-h", "--help", "help":
			printServeUsage()
			return
		case "--http":
			useHTTP = true
			if len(args) > 1 {
				addr = strings.TrimSpace(args[1])
				if addr == "" {
					fmt.Fprintln(os.Stderr, "Error: --http address cannot be empty")
					os.Exit(1)
				}
			}
		default:
			if strings.HasPrefix(args[0], ":") {
				// Legacy: port specification implies HTTP
				useHTTP = true
				addr = args[0]
			} else {
				fmt.Fprintf(os.Stderr, "Unknown serve option: %s\n", args[0])
				printServeUsage()
				os.Exit(1)
			}
		}
	}

	// Initialize app context
	a, err := app.New()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing application: %v\n", err)
		os.Exit(1)
	}
	defer a.Shutdown()

	a.Logger.Info("mcplexor server starting")

	// Start servers (fetches initial tool lists concurrently across servers)
	if err := a.StartServers(); err != nil {
		a.Logger.Warn("Some servers failed to start", "error", err)
	}

	// Create search backend
	cfg := a.GetConfig()
	searchBackend, err := search.NewBackendFromConfig(cfg, a.Logger)
	if err != nil {
		a.Logger.Warn("Failed to initialize search backend", "error", err)
	}

	// Create MCPlexor server
	srv := mcpserver.NewMCPlexorServer(cfg, a.Manager, searchBackend, a.Version, a.Logger)

	// Keep the 'find' tool description and search backend in sync on hot-reload or server state changes
	a.SetOnServerStateChange(srv.RefreshFindTool)
	a.SetOnConfigReload(func(newCfg *config.Config) {
		newBackend, err := search.NewBackendFromConfig(newCfg, a.Logger)
		if err != nil {
			a.Logger.Warn("Failed to reload search backend", "error", err)
		} else {
			srv.SetSearchBackend(newBackend)
		}
		srv.RefreshFindTool()
	})

	if useHTTP {
		if !mcpserver.IsLoopbackAddr(addr) {
			a.Logger.Warn("HTTP server binding to non-localhost interface - ensure this is intended", "address", addr)
		}
		a.Logger.Info("Starting MCPlexor HTTP server", "address", addr)
		if err := srv.ServeHTTP(addr); err != nil {
			a.Logger.Error("Server error", "error", err)
			os.Exit(1)
		}
	} else {
		if err := srv.ServeStdio(context.Background()); err != nil {
			a.Logger.Error("Server error", "error", err)
			os.Exit(1)
		}
	}
}

func runTUI() {
	a, err := app.New()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing application: %v\n", err)
		os.Exit(1)
	}
	defer a.Shutdown()

	a.Logger.Info("mcplexor cli started")

	model := tui.NewModel(a)
	p := tea.NewProgram(model, tea.WithAltScreen())

	if _, err := p.Run(); err != nil {
		a.Logger.Error("Error running application", "error", err)
		fmt.Fprintf(os.Stderr, "Error running application: %v\n", err)
		os.Exit(1)
	}

	a.Logger.Info("mcplexor cli shutdown complete")
}
