package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arustagi101/mcplexor/internal/config"
)

const (
	tableNameWidth    = 20
	tableTypeWidth    = 10
	tableEnabledWidth = 10
	detailsMaxLength  = 35
	detailsTruncateTo = 32
)

// MCPCommand handles all mcp subcommands
type MCPCommand struct {
	configPath string
}

// NewMCPCommand creates a new MCP command handler
func NewMCPCommand() *MCPCommand {
	homeDir, _ := os.UserHomeDir()
	return &MCPCommand{
		configPath: filepath.Join(homeDir, ".mcplexor", "config.json"),
	}
}

// Run executes the mcp subcommand
func (c *MCPCommand) Run(args []string) error {
	if len(args) == 0 {
		return c.printUsage()
	}

	subcommand := args[0]
	subargs := args[1:]

	switch subcommand {
	case "add":
		return c.add(subargs)
	case "remove", "rm":
		return c.remove(subargs)
	case "list", "ls":
		return c.list()
	case "enable":
		return c.enable(subargs)
	case "disable":
		return c.disable(subargs)
	case "help", "-h", "--help":
		return c.printUsage()
	default:
		return fmt.Errorf("unknown subcommand: %s", subcommand)
	}
}

func (c *MCPCommand) printUsage() error {
	fmt.Println(`Usage: mcplexor mcp <command> [options]

Commands:
  add       Add an MCP server
  remove    Remove an MCP server (alias: rm)
  list      List configured MCP servers (alias: ls)
  enable    Enable an MCP server
  disable   Disable an MCP server

Add server examples:
  # GitHub - repos, issues, PRs, code search
  mcplexor mcp add github -d "GitHub API for managing repositories, issues, pull requests, and code search" -- npx -y @modelcontextprotocol/server-github

  # PostgreSQL - database queries
  mcplexor mcp add postgres -d "PostgreSQL database for running SQL queries and managing tables" -- npx -y @modelcontextprotocol/server-postgres

  # Slack - messaging and channels
  mcplexor mcp add slack -d "Slack workspace for sending messages and searching conversations" -e SLACK_TOKEN=xoxb-xxx -- npx -y @anthropic/mcp-server-slack

  # Linear - project management (HTTP)
  mcplexor mcp add linear -d "Linear for creating issues, managing sprints, and tracking projects" -t http https://mcp.linear.app

Remove server:
  mcplexor mcp remove github

Enable/Disable:
  mcplexor mcp enable github
  mcplexor mcp disable github`)
	return nil
}

// add handles the "mcp add" subcommand
func (c *MCPCommand) add(args []string) error {
	// Name is always the first argument
	if len(args) < 1 {
		return fmt.Errorf("server name is required\n\nUsage: mcplexor mcp add <name> [options] -- <command> [args...]\n       mcplexor mcp add <name> -t http <url> [options]")
	}

	name := args[0]
	args = args[1:]

	fs := flag.NewFlagSet("mcp add", flag.ContinueOnError)
	description := fs.String("d", "", "Description of what this server provides (required)")
	fs.StringVar(description, "desc", "", "Description of what this server provides (required)")

	transport := fs.String("t", "stdio", "Transport type: stdio or http")
	fs.StringVar(transport, "transport", "stdio", "Transport type: stdio or http")

	var envVars arrayFlags
	fs.Var(&envVars, "e", "Environment variable (KEY=VALUE), can be repeated")
	fs.Var(&envVars, "env", "Environment variable (KEY=VALUE), can be repeated")

	var headers arrayFlags
	fs.Var(&headers, "header", "HTTP header (Key: Value), can be repeated")

	cwd := fs.String("cwd", "", "Working directory for stdio servers")
	disabled := fs.Bool("disabled", false, "Add server as disabled")

	// Custom usage
	fs.Usage = func() {
		fmt.Println(`Usage: mcplexor mcp add <name> -d "<description>" [options] -- <command> [args...]
       mcplexor mcp add <name> -d "<description>" -t http <url> [options]

Options:
  -d, --desc string        Description of server capabilities (required, min 80 chars)
  -t, --transport string   Transport type: stdio (default) or http
  -e, --env KEY=VALUE      Environment variable (can be repeated)
  --header "Key: Value"    HTTP header (can be repeated, for http transport)
  --cwd path               Working directory (for stdio transport)
  --disabled               Add server as disabled

Examples:
  # GitHub - repos, issues, PRs, code search
  mcplexor mcp add github -d "GitHub API for managing repositories, issues, pull requests, and code search" -- npx -y @modelcontextprotocol/server-github

  # PostgreSQL - database queries
  mcplexor mcp add postgres -d "PostgreSQL database for running SQL queries and managing tables" -e DATABASE_URL=postgres://localhost/mydb -- npx -y @modelcontextprotocol/server-postgres

  # Slack - messaging and channels
  mcplexor mcp add slack -d "Slack workspace for sending messages, managing channels, and searching conversations" -e SLACK_TOKEN=xoxb-xxx -- npx -y @anthropic/mcp-server-slack

  # HTTP server with auth
  mcplexor mcp add linear -d "Linear project management for creating issues, managing sprints, and tracking projects" -t http https://mcp.linear.app --header "Authorization: Bearer token"`)
	}

	// Find -- separator
	dashIdx := -1
	for i, arg := range args {
		if arg == "--" {
			dashIdx = i
			break
		}
	}

	var flagArgs, cmdArgs []string
	if dashIdx >= 0 {
		flagArgs = args[:dashIdx]
		cmdArgs = args[dashIdx+1:]
	} else {
		flagArgs = args
	}

	if err := fs.Parse(flagArgs); err != nil {
		return err
	}

	// Description is required and must be at least 80 characters
	if *description == "" {
		return fmt.Errorf("description is required. Use -d \"description of server capabilities\"")
	}
	if len(*description) < 80 {
		return fmt.Errorf("description too short (%d chars). Minimum 80 characters required to properly describe the server's capabilities", len(*description))
	}

	remaining := fs.Args()

	// For HTTP transport, URL is a positional arg
	var url string
	if *transport == "http" {
		if len(remaining) < 1 {
			return fmt.Errorf("URL is required for HTTP transport")
		}
		url = remaining[0]
	}

	// For stdio, command is required after --
	var command string
	var commandArgs []string
	if *transport == "stdio" {
		if len(cmdArgs) == 0 {
			return fmt.Errorf("command is required for stdio transport (use -- <command> [args...])")
		}
		command = cmdArgs[0]
		commandArgs = cmdArgs[1:]
	}

	// Build server config
	serverCfg := &config.ServerConfig{
		Description: *description,
	}

	if *transport == "http" {
		serverCfg.URL = url
		serverCfg.Transport = "http"

		// Parse headers
		if len(headers) > 0 {
			serverCfg.Headers = make(map[string]string)
			for _, h := range headers {
				parts := strings.SplitN(h, ":", 2)
				if len(parts) == 2 {
					key := strings.TrimSpace(parts[0])
					value := strings.TrimSpace(parts[1])
					serverCfg.Headers[key] = value
				}
			}
		}
	} else {
		serverCfg.Command = command
		serverCfg.Args = commandArgs
		if *cwd != "" {
			serverCfg.CWD = *cwd
		}
	}

	// Parse env vars
	if len(envVars) > 0 {
		serverCfg.Env = make(map[string]string)
		for _, e := range envVars {
			parts := strings.SplitN(e, "=", 2)
			if len(parts) == 2 {
				serverCfg.Env[parts[0]] = parts[1]
			}
		}
	}

	// Set enabled status
	if *disabled {
		serverCfg.Enabled = config.BoolPtr(false)
	}

	// Load existing config
	cfg, err := config.Load(c.configPath)
	if err != nil {
		cfg = config.Default()
	}

	// Check if server already exists
	if _, exists := cfg.McpServers[name]; exists {
		return fmt.Errorf("server '%s' already exists. Use 'mcplexor mcp remove %s' first", name, name)
	}

	// Add server
	cfg.McpServers[name] = serverCfg

	// Save config
	if err := config.Save(c.configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Printf("Added server '%s'\n", name)
	return nil
}

// remove handles the "mcp remove" subcommand
func (c *MCPCommand) remove(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("server name is required")
	}

	name := args[0]

	// Load config
	cfg, err := config.Load(c.configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Check if server exists
	if _, exists := cfg.McpServers[name]; !exists {
		return fmt.Errorf("server '%s' not found", name)
	}

	// Remove server
	delete(cfg.McpServers, name)

	// Save config
	if err := config.Save(c.configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Printf("Removed server '%s'\n", name)
	return nil
}

// list handles the "mcp list" subcommand
func (c *MCPCommand) list() error {
	// Load config
	cfg, err := config.Load(c.configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	if len(cfg.McpServers) == 0 {
		fmt.Println("No MCP servers configured")
		return nil
	}

	fmt.Printf("%-*s %-*s %-*s %s\n", tableNameWidth, "NAME", tableTypeWidth, "TYPE", tableEnabledWidth, "ENABLED", "DETAILS")
	fmt.Println(strings.Repeat("-", tableNameWidth+tableTypeWidth+tableEnabledWidth+35))

	for name, server := range cfg.McpServers {
		serverType := string(server.GetType())
		enabled := "yes"
		if !server.IsEnabled() {
			enabled = "no"
		}

		var details string
		if server.GetType() == config.ServerTypeHTTP {
			details = server.URL
		} else {
			details = server.Command
			if len(server.Args) > 0 {
				details = server.Command + " " + strings.Join(server.Args, " ")
			}
		}

		// Truncate details if too long
		if len(details) > detailsMaxLength {
			details = details[:detailsTruncateTo] + "..."
		}

		fmt.Printf("%-*s %-*s %-*s %s\n", tableNameWidth, name, tableTypeWidth, serverType, tableEnabledWidth, enabled, details)
	}

	return nil
}

// enable handles the "mcp enable" subcommand
func (c *MCPCommand) enable(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("server name is required")
	}

	name := args[0]

	// Load config
	cfg, err := config.Load(c.configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Check if server exists
	server, exists := cfg.McpServers[name]
	if !exists {
		return fmt.Errorf("server '%s' not found", name)
	}

	// Enable server
	server.Enabled = nil // nil means enabled (default)

	// Save config
	if err := config.Save(c.configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Printf("Enabled server '%s'\n", name)
	return nil
}

// disable handles the "mcp disable" subcommand
func (c *MCPCommand) disable(args []string) error {
	if len(args) < 1 {
		return fmt.Errorf("server name is required")
	}

	name := args[0]

	// Load config
	cfg, err := config.Load(c.configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Check if server exists
	server, exists := cfg.McpServers[name]
	if !exists {
		return fmt.Errorf("server '%s' not found", name)
	}

	// Disable server
	server.Enabled = config.BoolPtr(false)

	// Save config
	if err := config.Save(c.configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Printf("Disabled server '%s'\n", name)
	return nil
}

// arrayFlags is a custom flag type for repeated flags
type arrayFlags []string

func (a *arrayFlags) String() string {
	return strings.Join(*a, ", ")
}

func (a *arrayFlags) Set(value string) error {
	*a = append(*a, value)
	return nil
}

// GetJSON returns the config as formatted JSON (for debugging)
func (c *MCPCommand) GetJSON() error {
	cfg, err := config.Load(c.configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	fmt.Println(string(data))
	return nil
}
