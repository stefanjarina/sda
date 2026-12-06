package cmd

import (
	"fmt"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"

	"github.com/stefanjarina/sda/internal/utils"
)

// readBuildInfo is a test seam for debug.ReadBuildInfo.
var readBuildInfo = debug.ReadBuildInfo

// Version is the sda version: the GitTag injected at build time (task build,
// release builds), else the module version the Go toolchain stamped into the
// binary (`go install ...@v1.2.3`, or a VCS-derived pseudo-version for a local
// `go build` / `go install`), else "dev".
func Version() string {
	if GitTag != "" {
		return GitTag
	}
	if bi, ok := readBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

type versionResult struct {
	Version string `json:"version"`
	Go      string `json:"go"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the sda version",
		Long: `Print the sda version, with the Go version it was built with and the platform.
Same as sda --version, plus build details.`,
		Args: cobra.NoArgs,
		// Replaces the root hook: needs no configuration.
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			commandStarted = true
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			res := versionResult{Version: Version(), Go: runtime.Version(), OS: runtime.GOOS, Arch: runtime.GOARCH}
			if utils.JSONMode() {
				utils.JSON(res)
				return nil
			}
			fmt.Printf("sda %s (%s, %s/%s)\n", res.Version, res.Go, res.OS, res.Arch)
			return nil
		},
		ValidArgsFunction: cobra.NoFileCompletions,
	}
}
