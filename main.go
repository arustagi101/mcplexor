package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/arustagi101/mcplexor/internal/app"
	"github.com/arustagi101/mcplexor/internal/cli"
	"github.com/arustagi101/mcplexor/internal/search"
	mcpserver "github.com/arustagi101/mcplexor/internal/server"
	"github.com/arustagi101/mcplexor/internal/tui"
	"github.com/arustagi101/mcplexor/internal/updater"
)

func main() {
	updater.CheckAndUpdate(app.Version)

	if len(os.Args) < 2 {
		// No subcommand - run TUI by default
		runTUI()
		return
	}

	subcommand := os.Args[1]
	subargs := os.Args[2:]

	switch subcommand {
	case "serve", "server":
		runServe()
	case "mcp":
		runMCP(subargs)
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

MCP Commands:
  mcplexor mcp add <name> -d "<desc>" -- <command>   Add a stdio server
  mcplexor mcp add <name> -d "<desc>" -t http <url>  Add an HTTP server
  mcplexor mcp remove <name>                         Remove a server
  mcplexor mcp list                                  List configured servers
  mcplexor mcp enable <name>                         Enable a server
  mcplexor mcp disable <name>                        Disable a server

Server Options:
  mcplexor serve              Start as stdio MCP server (for VS Code/Claude Desktop)
  mcplexor serve --http       Start as HTTP MCP server
  mcplexor serve --http :8080 Start HTTP server on port 8080

Examples:
  # GitHub - repos, issues, PRs, code search
  mcplexor mcp add github -d "GitHub API for managing repositories, issues, pull requests, and code search" -e GITHUB_PAT=token -- npx -y @modelcontextprotocol/server-github

  # PostgreSQL - database queries
  mcplexor mcp add postgres -d "PostgreSQL database for running SQL queries and managing tables" -- npx -y @modelcontextprotocol/server-postgres postgresql://localhost/mydb

  # Linear - project management (HTTP)
  mcplexor mcp add linear -d "Linear for creating issues, managing sprints, and tracking projects" -t http https://mcp.linear.app --header "Authorization: Bearer token"

  # List servers
  mcplexor mcp list

  # Remove a server
  mcplexor mcp remove github`)
}

func runMCP(args []string) {
	mcpCmd := cli.NewMCPCommand()
	if err := mcpCmd.Run(args); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func runServe() {
	// Initialize app context
	a, err := app.New()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing application: %v\n", err)
		os.Exit(1)
	}
	defer a.Shutdown()

	a.Logger.Info("mcplexor server starting")

	// Start servers
	if err := a.StartServers(); err != nil {
		a.Logger.Warn("Some servers failed to start", "error", err)
	}

	// Create search backend
	searchBackend, err := search.NewBackendFromConfig(a.Config, a.Logger)
	if err != nil {
		a.Logger.Warn("Failed to initialize search backend", "error", err)
	}

	// Create MCPlexor server
	srv := mcpserver.NewMCPlexorServer(a.Config, a.Manager, searchBackend, a.Logger)

	// Check if HTTP mode is requested
	useHTTP := false
	addr := "127.0.0.1:8080" // Default to localhost-only for security
	if len(os.Args) > 2 {
		if os.Args[2] == "--http" || os.Args[2] == "-h" {
			useHTTP = true
			if len(os.Args) > 3 {
				addr = os.Args[3]
			}
		} else if os.Args[2][0] == ':' {
			// Legacy: port specification implies HTTP
			useHTTP = true
			addr = os.Args[2]
		}
	}

	if useHTTP {
		// Warn if binding to non-localhost address (security consideration)
		if !strings.HasPrefix(addr, "127.0.0.1") && !strings.HasPrefix(addr, "localhost") && addr[0] == ':' {
			a.Logger.Warn("HTTP server binding to all interfaces - ensure this is intended", "address", addr)
		}
		// Start HTTP server
		a.Logger.Info("Starting MCPlexor HTTP server", "address", addr)
		if err := srv.ServeHTTP(addr); err != nil {
			a.Logger.Error("Server error", "error", err)
			os.Exit(1)
		}
	} else {
		// Start stdio server (default for VS Code/Claude Desktop)
		if err := srv.ServeStdio(context.Background()); err != nil {
			a.Logger.Error("Server error", "error", err)
			os.Exit(1)
		}
	}
}

func runTUI() {
	// Initialize app context
	a, err := app.New()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error initializing application: %v\n", err)
		os.Exit(1)
	}
	defer a.Shutdown()

	a.Logger.Info("mcplexor cli started")

	// Create TUI model
	model := tui.NewModel(a)

	// Start the program
	// Note: Server startup is triggered in the TUI's Init function
	// so we can show a loading message with spinner
	p := tea.NewProgram(model, tea.WithAltScreen())

	if _, err := p.Run(); err != nil {
		// Log error to file
		a.Logger.Error("Error running application", "error", err)
		// And maybe print to stderr if we can
		fmt.Fprintf(os.Stderr, "Error running application: %v\n", err)
		os.Exit(1)
	}

	a.Logger.Info("mcplexor cli shutdown complete")
}
