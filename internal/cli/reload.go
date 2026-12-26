package cli

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"connectrpc.com/connect"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/spf13/cobra"
)

const controlPlaneStateFile = "control-plane.json"

type controlPlaneState struct {
	URL string `json:"url"`
}

func statePath(configPath, name string) (string, error) {
	path, err := filepath.Abs(cmp.Or(configPath, "config.yaml"))
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(path), config.StateDir, name), nil
}

func controlPlaneURL(listen string, tls bool) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		scheme := "http"
		if tls {
			scheme = "https"
		}
		return scheme + "://" + listen
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	scheme := "http"
	if tls {
		scheme = "https"
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

// Local commands such as tsune reload read this state, so they still reach the control plane after
// an edit to server.listen.
func writeControlPlaneState(tsuneConfig config.Config, addr net.Addr) (release func(), err error) {
	path, err := statePath(tsuneConfig.Path(), controlPlaneStateFile)
	if err != nil {
		return func() {}, nil
	}
	encoded, err := json.Marshal(controlPlaneState{URL: controlPlaneURL(addr.String(), tsuneConfig.Server.TLSCert != "")})
	if err != nil {
		return func() {}, nil
	}
	encoded = append(encoded, '\n')
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil || os.WriteFile(path, encoded, 0o600) != nil {
		return func() {}, nil
	}
	return func() {
		if body, err := os.ReadFile(path); err == nil && bytes.Equal(body, encoded) {
			_ = os.Remove(path)
		}
	}, nil
}

func readControlPlaneURL(configPath string) (string, error) {
	path, err := statePath(configPath, controlPlaneStateFile)
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// server.listen is no fallback: another program can hold the port of a stopped control plane, and would get the token.
		return "", fmt.Errorf("no control plane runs from %s; run tsune start there, name another configuration with --config, or pass --url and --token (or set TSUNE_URL and TSUNE_TOKEN)", filepath.Dir(filepath.Dir(path)))
	}
	if err != nil {
		return "", err
	}
	var state controlPlaneState
	if err := json.Unmarshal(body, &state); err != nil {
		return "", fmt.Errorf("read %s: %w", path, err)
	}
	return state.URL, nil
}

func newReloadCommand(options *commandOptions) *cobra.Command {
	var serverURL string
	var token string
	command := &cobra.Command{
		Use:   "reload",
		Short: "Reload config.yaml and the factory on a running control plane",
		Long: "Ask a running Tsune control plane to read config.yaml and the factory directory again, without a restart. " +
			"By default the command reaches the control plane that runs from the current configuration directory (or --config). " +
			"It uses the token in .tsune/commands.token there, which tsune start makes when the database is SQLite. To reload " +
			"another control plane, pass --url and --token (or set TSUNE_URL and TSUNE_TOKEN).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runReload(cmd.Context(), options, serverURL, token)
		},
	}
	command.Flags().StringVar(&serverURL, "url", "", "control plane URL (default $TSUNE_URL or the control plane that runs from the configuration directory)")
	command.Flags().StringVar(&token, "token", "", "operator API token (default $TSUNE_TOKEN or the token in .tsune/commands.token)")
	return command
}

func runReload(ctx context.Context, options *commandOptions, flagURL, flagToken string) error {
	plane, err := dialControlPlane(ctx, options, flagURL, flagToken)
	if err != nil {
		return err
	}
	result, err := postReload(ctx, plane)
	if err != nil {
		return err
	}
	printReloadResult(options.stdout, result)
	return nil
}

func postReload(ctx context.Context, plane controlPlane) (*tsunev1.ReloadResponse, error) {
	client := tsunev1connect.NewPipelineServiceClient(&http.Client{Timeout: operatorCallTimeout}, plane.url+"/api")
	request := connect.NewRequest(&tsunev1.ReloadRequest{})
	plane.authorize(request)
	response, err := client.Reload(ctx, request)
	if err != nil {
		return nil, plane.failed(err)
	}
	return response.Msg, nil
}

func printReloadResult(out io.Writer, result *tsunev1.ReloadResponse) {
	switch {
	case len(result.Changed) > 0:
		fmt.Fprintln(out, "Reloaded:")
		for _, item := range result.Changed {
			fmt.Fprintf(out, "  %s\n", item)
		}
	case len(result.RestartNeeded) > 0:
		fmt.Fprintln(out, "No reloadable changes applied.")
	default:
		fmt.Fprintln(out, "No changes.")
	}
	if len(result.RestartNeeded) > 0 {
		fmt.Fprintln(out, "Restart required to apply:")
		for _, setting := range result.RestartNeeded {
			fmt.Fprintf(out, "  %s\n", setting)
		}
	}
	if result.FactoryWarning != "" {
		fmt.Fprintf(out, "Warning: %s\n", result.FactoryWarning)
	}
	for _, warning := range result.Warnings {
		fmt.Fprintf(out, "Warning: %s\n", warning)
	}
}
