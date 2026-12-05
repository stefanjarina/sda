package cmd

import (
	"fmt"

	"github.com/spf13/cobra"
	"github.com/stefanjarina/sda/internal/utils"
)

func newURLCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "url [service]",
		Short: "Print a service's connection string",
		Long: `Print a service's connection string (DSN / URL), rendered from its
connectionString template with the password and the host ports the
container was created with. Only the string is printed, for scripts:

  export DATABASE_URL=$(sda url postgres)`,
		Args: cobra.ExactArgs(1),
		RunE: runURL,
	}
	addFormatFlag(cmd)
	cmd.Flags().StringP("password", "p", "", "Password for the connection string (default: customPassword, then defaultPassword)")
	return cmd
}

func runURL(cmd *cobra.Command, args []string) error {
	applyFormatFlag(cmd)
	name := args[0]

	service, err := lookupConfiguredService(name)
	if err != nil {
		return err
	}
	if service.ConnectionString == "" {
		return fmt.Errorf("Service '%s' has no connectionString configured. Add one with 'sda config edit'", name)
	}

	client, err := newDockerClient()
	if err != nil {
		return err
	}
	if !service.IsComposeService() {
		if err := requireContainer(client, name); err != nil {
			return err
		}
	}

	password, _ := cmd.Flags().GetString("password")
	connection, err := client.ServiceConnectionString(service, password)
	if err != nil {
		return fmt.Errorf("Failed to render connection string for service '%s': %v", name, err)
	}

	if wantsJSON(cmd) {
		utils.JSON(map[string]string{"name": name, "connectionString": connection})
		return nil
	}
	fmt.Println(connection)
	return nil
}
