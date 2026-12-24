package cli

import (
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/dockerrunner"
	"github.com/LeonBerner/jidoka/internal/kuberunner"
	"github.com/LeonBerner/jidoka/internal/runner"
	"github.com/spf13/cobra"
)

func newKubernetesCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "kubernetes", Short: "Manage the operator's Kubernetes runner"}
	root.AddCommand(&cobra.Command{Use: "install", Short: "Install the private gVisor runner namespace and restricted egress proxy", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		cfg, err := config.LoadRunner(options.configPath)
		if err != nil {
			return err
		}
		if cfg.Kubernetes == nil {
			return cmd.Help()
		}
		return (kuberunner.Connector{Config: *cfg.Kubernetes, Env: cfg.Env, Credentials: cfg.Credentials}).Install(cmd.Context())
	}})
	var allowed, credentials []string
	proxy := &cobra.Command{Use: "proxy", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return kuberunner.ServeProxy(cmd.Context(), allowed, credentials, options.stderr)
	}}
	proxy.Flags().StringSliceVar(&allowed, "allow", nil, "exact HTTPS destinations that the operator allows")
	proxy.Flags().StringArrayVar(&credentials, "credential", nil, "the name of a key of the Secret that the proxy fills in")
	root.AddCommand(proxy)
	root.AddCommand(&cobra.Command{Use: "register", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return kuberunner.Register(cmd.Context(), options.stdin, options.stdout)
	}})
	root.AddCommand(&cobra.Command{Use: "unregister", Hidden: true, Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return kuberunner.Unregister(cmd.Context(), options.stdin)
	}})
	return root
}

func newInsideCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "inside", Hidden: true}
	root.AddCommand(&cobra.Command{Use: "receive", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error { return kuberunner.Receive(options.stdin, "/exchange") }})
	root.AddCommand(&cobra.Command{Use: "prepare", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		return kuberunner.Prepare(cmd.Context(), "/exchange", kuberunner.SourceDirectory)
	}})
	root.AddCommand(&cobra.Command{Use: "run", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := runAboveSteps(); err != nil {
			return err
		}
		return kuberunner.Inside(cmd.Context(), "/exchange", kuberunner.SourceDirectory, kuberunner.HomeDirectory)
	}})
	root.AddCommand(&cobra.Command{Use: "docker", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, _ []string) error {
		if err := runAboveSteps(); err != nil {
			return err
		}
		return dockerrunner.Inside(cmd.Context(), dockerrunner.ExchangeDirectory, dockerrunner.WorkDirectory, dockerrunner.HomeDirectory)
	}})
	return root
}

// In a container the steps run as the same user as the runner. So the runner
// hides from them before it reads the run's result key.
func runAboveSteps() error {
	if err := runner.FirstProcess(); err != nil {
		return err
	}
	return runner.HideFromSteps()
}
