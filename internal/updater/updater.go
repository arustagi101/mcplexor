package updater

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/creativeprojects/go-selfupdate"
)

const (
	repoOwner     = "arustagi101"
	repoName      = "mcplexor"
	checkInterval = 7 * 24 * time.Hour // 7 days
	networkTimeout = 3 * time.Second
	timestampFile = "last_update_check"
)

// CheckAndUpdate checks for a newer release on GitHub and self-updates the binary.
// It skips the check for dev builds or if less than 7 days have passed since the last check.
// All output goes to stderr; errors are non-fatal.
func CheckAndUpdate(currentVersion string) {
	if currentVersion == "" || currentVersion == "dev" || currentVersion == "(devel)" || strings.Contains(currentVersion, "+dirty") {
		return
	}

	homeDir, err := os.UserHomeDir()
	if err != nil {
		return
	}

	configDir := filepath.Join(homeDir, ".mcplexor")
	tsPath := filepath.Join(configDir, timestampFile)

	// Check if we should skip (less than 7 days since last check)
	if shouldSkip(tsPath) {
		return
	}

	// Ensure config dir exists
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return
	}

	// Perform the update check with a timeout
	ctx, cancel := context.WithTimeout(context.Background(), networkTimeout)
	defer cancel()

	source, err := selfupdate.NewGitHubSource(selfupdate.GitHubConfig{})
	if err != nil {
		return
	}

	updater, err := selfupdate.NewUpdater(selfupdate.Config{
		Source:    source,
		Validator: &selfupdate.ChecksumValidator{UniqueFilename: "mcplexor_checksums.txt"},
	})
	if err != nil {
		return
	}

	latest, found, err := updater.DetectLatest(ctx, selfupdate.ParseSlug(repoOwner+"/"+repoName))
	if err != nil || !found {
		// Still update timestamp so we don't retry on every invocation
		writeTimestamp(tsPath)
		return
	}

	if latest.LessOrEqual(currentVersion) {
		writeTimestamp(tsPath)
		return
	}

	exe, err := os.Executable()
	if err != nil {
		writeTimestamp(tsPath)
		return
	}

	if err := updater.UpdateTo(ctx, latest, exe); err != nil {
		writeTimestamp(tsPath)
		return
	}

	fmt.Fprintf(os.Stderr, "Updated mcplexor to v%s (restart to use new version)\n", latest.Version())
	writeTimestamp(tsPath)
}

// shouldSkip returns true if the last check was less than checkInterval ago.
func shouldSkip(tsPath string) bool {
	data, err := os.ReadFile(tsPath)
	if err != nil {
		return false // file doesn't exist or can't be read — do the check
	}

	unix, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil {
		return false
	}

	lastCheck := time.Unix(unix, 0)
	return time.Since(lastCheck) < checkInterval
}

// writeTimestamp writes the current unix timestamp to the given path.
func writeTimestamp(tsPath string) {
	data := []byte(strconv.FormatInt(time.Now().Unix(), 10))
	_ = os.WriteFile(tsPath, data, 0644)
}
