package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"

	"connectrpc.com/connect"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/spf13/cobra"
)

const controlPlaneStateFile = "control-plane.json"

type controlPlaneState struct {
	URL      string `json:"url"`
	Database string `json:"database"`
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
// an edit to server.listen or server.database.
func writeControlPlaneState(tsuneConfig config.Config, addr net.Addr) func() {
	dbPath := tsuneConfig.Server.Database
	if dsn.IsPostgres(dbPath) {
		dbPath = ""
	}
	state := controlPlaneState{
		URL:      controlPlaneURL(addr.String(), tsuneConfig.Server.TLSCert != ""),
		Database: dbPath,
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return func() {}
	}
	encoded = append(encoded, '\n')

	var candidates []string
	if tsuneConfig.Path() != "" {
		candidates = append(candidates, filepath.Join(filepath.Dir(tsuneConfig.Path()), config.StateDir, controlPlaneStateFile))
	}
	if dbPath != "" {
		dbState := filepath.Join(filepath.Dir(dbPath), controlPlaneStateFile)
		if len(candidates) == 0 || dbState != candidates[0] {
			candidates = append(candidates, dbState)
		}
	}

	var written []string
	for _, path := range candidates {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			continue
		}
		if err := os.WriteFile(path, encoded, 0o600); err != nil {
			continue
		}
		written = append(written, path)
	}
	return func() {
		for _, path := range written {
			if body, err := os.ReadFile(path); err == nil && bytes.Equal(body, encoded) {
				_ = os.Remove(path)
			}
		}
	}
}

func readControlPlaneStateFile(path string) (controlPlaneState, bool) {
	body, err := os.ReadFile(path)
	if err != nil {
		return controlPlaneState{}, false
	}
	var state controlPlaneState
	if err := json.Unmarshal(body, &state); err != nil || state.URL == "" {
		return controlPlaneState{}, false
	}
	return state, true
}

func findControlPlaneState(configPath string) (controlPlaneState, bool) {
	path := configPath
	if path == "" {
		path = "config.yaml"
	}
	if abs, err := filepath.Abs(path); err == nil {
		if state, ok := readControlPlaneStateFile(filepath.Join(filepath.Dir(abs), config.StateDir, controlPlaneStateFile)); ok {
			return state, true
		}
	}
	if cfg, err := config.LoadConfig(path); err == nil && cfg.Server.Database != "" && !dsn.IsPostgres(cfg.Server.Database) {
		if state, ok := readControlPlaneStateFile(filepath.Join(filepath.Dir(cfg.Server.Database), controlPlaneStateFile)); ok {
			return state, true
		}
	}
	return controlPlaneState{}, false
}

func newReloadCommand(options *commandOptions) *cobra.Command {
	var serverURL string
	var token string
	command := &cobra.Command{
		Use:   "reload",
		Short: "Reload config.yaml and the factory on a running control plane",
		Long: "Ask a running Tsune control plane to read config.yaml and the factory directory again, without a restart. " +
			"By default the command finds the control plane from the current configuration directory (or --config). It " +
			"authenticates with the local database. To reload a remote control plane, pass --url and --token (or set " +
			"TSUNE_URL and TSUNE_TOKEN).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runReload(cmd.Context(), options, serverURL, token)
		},
	}
	command.Flags().StringVar(&serverURL, "url", "", "control plane URL (default $TSUNE_URL or from config.yaml)")
	command.Flags().StringVar(&token, "token", "", "operator API token (default $TSUNE_TOKEN or local database)")
	return command
}

func runReload(ctx context.Context, options *commandOptions, flagURL, flagToken string) error {
	plane, err := dialControlPlane(ctx, options, flagURL, flagToken, "reload")
	if err != nil {
		return err
	}
	defer plane.close()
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
