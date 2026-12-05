package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/docker"
	"github.com/stefanjarina/sda/internal/utils"
)

func cleanStatus(rawStatus string) string {
	if rawStatus == "" {
		return "available"
	}
	if len(rawStatus) >= 2 && (rawStatus[:2] == "Up" || rawStatus[:2] == "up") {
		return "running"
	}
	if len(rawStatus) >= 6 && rawStatus[:6] == "Exited" {
		return "stopped"
	}
	return rawStatus
}

// statusColor returns the ANSI color used for a cleaned status in list output.
func statusColor(status string) string {
	switch status {
	case "running":
		return "[32m"
	case "stopped":
		return "[31m"
	default:
		return "[33m"
	}
}

var listCmd = &cobra.Command{
	Use:   "list",
	Short: "List services (defaults to running)",
	Long:  `List services (defaults to running)`,
	Run: func(cmd *cobra.Command, args []string) {
		applyFormatFlag(cmd)
		available, _ := cmd.Flags().GetBool("available")
		created, _ := cmd.Flags().GetBool("created")
		running, _ := cmd.Flags().GetBool("running")
		stopped, _ := cmd.Flags().GetBool("stopped")
		compose, _ := cmd.Flags().GetBool("compose")
		noColor, _ := cmd.Flags().GetBool("no-color")
		if !noColor {
			if _, noColorEnv := os.LookupEnv("NO_COLOR"); noColorEnv || (!isatty.IsTerminal(os.Stdout.Fd()) && !isatty.IsCygwinTerminal(os.Stdout.Fd())) {
				noColor = true
			}
		}

		mode, err := selectListMode(available, created, running, stopped, compose)
		if err != nil {
			utils.ErrorAndExit(err.Error())
		}

		client := mustDockerClient()
		var services []docker.ServiceInfo

		switch mode {
		case listCompose:
			var listErr error
			services, listErr = client.ListCompose()
			if listErr != nil {
				utils.ErrorAndExit(fmt.Sprintf("Failed to list compose services: %v", listErr))
			}
		case listAvailable:
			services = client.ListAvailable()
		default:
			var listErr error
			switch mode {
			case listCreated:
				services, listErr = client.ListCreated()
			case listStopped:
				services, listErr = client.ListStopped()
			default:
				services, listErr = client.ListRunning()
			}
			if listErr != nil {
				utils.ErrorAndExit(fmt.Sprintf("Failed to list services: %v", listErr))
			}
		}

		if services == nil {
			// Marshal an empty result as [] rather than null.
			services = []docker.ServiceInfo{}
		}

		if wantsJSON(cmd) {
			utils.JSON(services)
			return
		}

		if len(services) == 0 {
			fmt.Println("No services found.")
			return
		}

		var rows [][]tableCell
		if available {
			rows = append(rows, []tableCell{{Text: "NAME"}, {Text: "VERSION"}, {Text: "IMAGE"}})
		} else {
			rows = append(rows, []tableCell{{Text: "NAME"}, {Text: "STATUS"}, {Text: "VERSION"}, {Text: "CONTAINER"}, {Text: "PORTS"}})
		}

		for _, s := range services {
			if available {
				rows = append(rows, []tableCell{{Text: s.Name}, {Text: s.Version}, {Text: s.Image}})
				continue
			}

			statusText := cleanStatus(s.Status)
			statusCell := tableCell{Text: s.StatusIcon + " " + statusText}
			if !noColor {
				statusCell.Color = statusColor(statusText)
			}

			containerCell := s.ContainerName
			if s.Compose {
				containerCell = "(compose)"
			}

			rows = append(rows, []tableCell{
				{Text: s.Name},
				statusCell,
				{Text: s.Version},
				{Text: containerCell},
				{Text: strings.Join(s.Ports, ", ")},
			})
		}

		if err := renderTable(os.Stdout, rows); err != nil {
			utils.ErrorAndExit(fmt.Sprintf("Failed to write output: %v", err))
		}
	},
}

func init() {
	rootCmd.AddCommand(listCmd)

	listCmd.Flags().BoolP("available", "a", false, "List available apps")
	listCmd.Flags().BoolP("created", "c", false, "List created apps")
	listCmd.Flags().BoolP("running", "r", false, "List running apps (default)")
	listCmd.Flags().BoolP("stopped", "s", false, "List stopped apps")
	listCmd.Flags().Bool("compose", false, "List only compose services")
	listCmd.Flags().Bool("no-color", false, "Disable color output")
	addFormatFlag(listCmd)
}
