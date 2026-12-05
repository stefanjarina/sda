package cmd

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/catalog"
	"github.com/stefanjarina/sda/internal/compose"
	"github.com/stefanjarina/sda/internal/utils"
)

// errCancelled is returned when the user declines a confirmation prompt.
// Text mode exits 0 silently; JSON mode emits a cancelled document and exits
// 1 so a consumer does not mistake silence for success.
var errCancelled = errors.New("cancelled")

// errReported is returned when the command has already written its own
// failure output (e.g. a bulk JSON document listing the failures), so
// Execute only needs to set the exit code.
var errReported = errors.New("failure already reported")

// exitCodeError makes sda exit with code without printing anything, for
// commands that pass through the exit status of a process whose output the
// user already saw (sda exec).
type exitCodeError struct{ code int }

func (e exitCodeError) Error() string { return fmt.Sprintf("exit status %d", e.code) }

// newEngine builds the compose engine used by commands. Tests replace it
// with one backed by a dockertest.FakeRunner.
var newEngine = compose.New

// shippedCatalog is the catalog the binary ships. Tests replace it with a
// fixed set of services, so adding a catalog service changes no cmd test.
var shippedCatalog = catalog.Embedded

// openURL opens a URL in the browser. Tests replace it.
var openURL = utils.OpenURL

// confirm asks a yes/no question. Tests replace it to script answers.
var confirm = utils.Confirm

// confirmOrCancel asks question and returns errCancelled when declined.
func confirmOrCancel(question string) error {
	ok, err := confirm(question)
	if err != nil {
		return err
	}
	if !ok {
		return errCancelled
	}
	return nil
}

// handleError reports err (if any) as text or JSON and returns the process
// exit code. cmd is the command that failed; started tells whether its
// PersistentPreRunE ran, i.e. whether flags and arguments were valid. Usage
// errors get a pointer to --help in text mode.
func handleError(cmd *cobra.Command, err error, started bool) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, errCancelled):
		if utils.JSONMode() {
			utils.JSON(map[string]any{"ok": false, "message": "cancelled"})
			return 1
		}
		return 0
	case errors.Is(err, errReported):
		return 1
	}
	var exitErr exitCodeError
	if errors.As(err, &exitErr) {
		return exitErr.code
	}

	utils.Error(err.Error())
	if !started && cmd != nil && !utils.JSONMode() {
		_, _ = fmt.Fprintf(os.Stderr, "Run '%s --help' for usage.\n", cmd.CommandPath())
	}
	return 1
}
