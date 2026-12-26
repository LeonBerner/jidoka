package cli

import (
	"context"
	"fmt"
	"io"

	"connectrpc.com/connect"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
	"github.com/spf13/cobra"
)

func newReloadCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "reload",
		Short: "Reload config.yaml and the factory on a running control plane",
		Long: "Ask a running Tsune control plane to read config.yaml and the factory directory again, without a restart. " +
			"By default the command reaches the control plane that runs from ~/.tsune, or from the directory of the file in --config. " +
			"It uses the token in state/commands.token there, which tsune start makes when the database is SQLite. To reload " +
			"another control plane, pass --url and --token (or set TSUNE_URL and TSUNE_TOKEN).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runReload(cmd.Context(), options, server, asJSON)
		},
	}
	server.add(command, "operator API token")
	addJSONFlag(command, &asJSON)
	return command
}

func runReload(ctx context.Context, options *commandOptions, server serverFlags, asJSON bool) error {
	plane, err := dialControlPlane(ctx, options, server, anyRevision)
	if err != nil {
		return err
	}
	result, err := postReload(ctx, plane)
	if err != nil {
		return err
	}
	return printAnswer(options.stdout, asJSON, result, func(out io.Writer) { printReloadResult(out, result) })
}

func postReload(ctx context.Context, plane controlPlane) (*tsunev1.ReloadResponse, error) {
	client := newClient(plane, operatorCallTimeout, tsunev1connect.NewPipelineServiceClient)
	response, err := client.Reload(ctx, connect.NewRequest(&tsunev1.ReloadRequest{}))
	if err != nil {
		return nil, err
	}
	return response.Msg, nil
}

func printReloadResult(out io.Writer, result *tsunev1.ReloadResponse) {
	switch {
	case len(result.Changed) > 0:
		fmt.Fprintln(out, "Reloaded:")
		for _, item := range result.Changed {
			fmt.Fprintf(out, "  %s\n", termtext.OneLine(item))
		}
	case len(result.RestartNeeded) > 0:
		fmt.Fprintln(out, "No reloadable changes applied.")
	default:
		fmt.Fprintln(out, "No changes.")
	}
	if len(result.RestartNeeded) > 0 {
		fmt.Fprintln(out, "Restart required to apply:")
		for _, setting := range result.RestartNeeded {
			fmt.Fprintf(out, "  %s\n", termtext.OneLine(setting))
		}
	}
	for _, warning := range result.Warnings {
		fmt.Fprintf(out, "Warning: %s\n", termtext.OneLine(warning))
	}
}
