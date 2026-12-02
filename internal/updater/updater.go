package updater

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/creativeprojects/go-selfupdate"
)

const (
	repoOwner       = "arustagi101"
	repoName        = "mcplexor"
	checkTimeout    = 10 * time.Second
	downloadTimeout = 60 * time.Second
)

// Update checks GitHub Releases for a newer version and updates the current binary in place.
func Update(currentVersion string) error {
	if currentVersion == "" || currentVersion == "dev" || currentVersion == "(devel)" || strings.Contains(currentVersion, "+dirty") {
		return fmt.Errorf("cannot self-update a development build (%q); install a release binary or rebuild from source", currentVersion)
	}

	source, err := selfupdate.NewGitHubSource(selfupdate.GitHubConfig{})
	if err != nil {
		return fmt.Errorf("failed to initialize GitHub release source: %w", err)
	}

	upd, err := selfupdate.NewUpdater(selfupdate.Config{
		Source:    source,
		Validator: &selfupdate.ChecksumValidator{UniqueFilename: "mcplexor_checksums.txt"},
	})
	if err != nil {
		return fmt.Errorf("failed to initialize updater: %w", err)
	}

	checkCtx, checkCancel := context.WithTimeout(context.Background(), checkTimeout)
	defer checkCancel()

	latest, found, err := upd.DetectLatest(checkCtx, selfupdate.ParseSlug(repoOwner+"/"+repoName))
	if err != nil {
		return fmt.Errorf("failed to check latest release: %w", err)
	}
	if !found {
		return fmt.Errorf("no release binary found for your platform")
	}

	if latest.LessOrEqual(currentVersion) {
		fmt.Printf("mcplexor is already up to date (v%s)\n", currentVersion)
		return nil
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to locate current executable: %w", err)
	}

	fmt.Printf("Updating mcplexor from v%s to v%s...\n", currentVersion, latest.Version())

	downloadCtx, downloadCancel := context.WithTimeout(context.Background(), downloadTimeout)
	defer downloadCancel()

	if err := upd.UpdateTo(downloadCtx, latest, exe); err != nil {
		return fmt.Errorf("failed to install update: %w", err)
	}

	fmt.Printf("Successfully updated mcplexor to v%s\n", latest.Version())
	return nil
}
