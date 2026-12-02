package styles

import (
	"fmt"

	"github.com/charmbracelet/lipgloss"
)

// Colors
var (
	ColorPrimary   = lipgloss.Color("#00D9FF") // Cyan
	ColorSecondary = lipgloss.Color("#BD93F9") // Purple
	ColorSuccess   = lipgloss.Color("#50FA7B") // Green
	ColorWarning   = lipgloss.Color("#FFB86C") // Orange
	ColorError     = lipgloss.Color("#FF5555") // Red
	ColorMuted     = lipgloss.Color("#6272A4") // Gray
	ColorText      = lipgloss.Color("#F8F8F2") // White
	ColorSubtle    = lipgloss.Color("#44475A") // Dark gray
)

// Box styles
var (
	// TitleBox is the main title box style
	TitleBox = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorPrimary).
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(ColorPrimary).
			Padding(0, 2).
			Align(lipgloss.Center)

	// SectionBox is a section container
	SectionBox = lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(ColorMuted).
			Padding(1, 2)

	// CommandBox is the command palette box
	CommandBox = lipgloss.NewStyle().
			BorderStyle(lipgloss.RoundedBorder()).
			BorderForeground(ColorPrimary).
			Padding(0, 1)
)

// Text styles
var (
	// Title is the main title style
	Title = lipgloss.NewStyle().
		Bold(true).
		Foreground(ColorPrimary)

	// SectionTitle for section headers
	SectionTitle = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorText)

	// Label for field labels
	Label = lipgloss.NewStyle().
		Foreground(ColorMuted)

	// Value for field values
	Value = lipgloss.NewStyle().
		Foreground(ColorText)

	// Muted for less important text
	Muted = lipgloss.NewStyle().
		Foreground(ColorMuted)

	// Success for success text
	Success = lipgloss.NewStyle().
		Foreground(ColorSuccess)

	// Warning for warning text
	Warning = lipgloss.NewStyle().
		Foreground(ColorWarning)

	// Error for error text
	Error = lipgloss.NewStyle().
		Foreground(ColorError)

	// Bold text
	Bold = lipgloss.NewStyle().
		Bold(true)
)

// Status indicators
var (
	// StatusRunning for running servers
	StatusRunning = lipgloss.NewStyle().
			Foreground(ColorSuccess).
			Bold(true)

	// StatusStopped for stopped servers
	StatusStopped = lipgloss.NewStyle().
			Foreground(ColorMuted)

	// StatusError for error state
	StatusError = lipgloss.NewStyle().
			Foreground(ColorError)

	// StatusStarting for starting state
	StatusStarting = lipgloss.NewStyle().
			Foreground(ColorWarning)
)

// Command palette styles
var (
	// CommandPrompt for the command prompt
	CommandPrompt = lipgloss.NewStyle().
			Foreground(ColorPrimary).
			Bold(true)

	// CommandSuggestion for command suggestions
	CommandSuggestion = lipgloss.NewStyle().
				Foreground(ColorMuted)

	// CommandSuggestionSelected for selected suggestion
	CommandSuggestionSelected = lipgloss.NewStyle().
					Foreground(ColorPrimary).
					Bold(true)

	// CommandDescription for command descriptions
	CommandDescription = lipgloss.NewStyle().
				Foreground(ColorMuted).
				Italic(true)
)

// Input styles
var (
	// InputLabel for input labels
	InputLabel = lipgloss.NewStyle().
			Foreground(ColorText).
			MarginBottom(1)

	// InputHint for input hints
	InputHint = lipgloss.NewStyle().
			Foreground(ColorMuted).
			Italic(true)
)

// Table styles
var (
	// TableHeader for table headers
	TableHeader = lipgloss.NewStyle().
			Bold(true).
			Foreground(ColorPrimary)

	// TableRow for table rows
	TableRow = lipgloss.NewStyle().
			Foreground(ColorText)

	// TableRowSelected for selected rows
	TableRowSelected = lipgloss.NewStyle().
				Foreground(ColorPrimary).
				Bold(true).
				Background(ColorSubtle)
)

// Helper functions

// StatusIndicator returns a styled status indicator
func StatusIndicator(running bool) string {
	if running {
		return StatusRunning.Render("● Running")
	}
	return StatusStopped.Render("○ Stopped")
}

// FormatUptime formats a duration for display
func FormatUptime(d int64) string {
	if d == 0 {
		return "-"
	}

	seconds := d
	minutes := seconds / 60
	hours := minutes / 60

	if hours > 0 {
		return Muted.Render(fmt.Sprintf("%dh %dm", hours, minutes%60))
	}
	if minutes > 0 {
		return Muted.Render(fmt.Sprintf("%dm", minutes))
	}
	return Muted.Render(fmt.Sprintf("%ds", seconds))
}
