package cli

import (
	"errors"
	"fmt"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/fleet"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/identity"
	runstore "github.com/LeonBerner/jidoka/internal/runs/store"
	"github.com/spf13/cobra"
)

// The first token is made by opening the database directly, because every API
// route needs one.
func openDatabase(options *commandOptions) (*database.DB, error) {
	jidokaConfig, err := config.LoadConfig(options.configPath)
	if err != nil {
		return nil, err
	}
	return database.Open(jidokaConfig.Server.Database)
}

func identityOn(db *database.DB) *identity.Store {
	return identity.New(db, fleet.New(db, runstore.New(db)))
}

func newTokenCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "token", Short: "Manage tokens for developers and runners"}
	var runner bool
	var scope string
	var forgeRead []string
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a token and print it once",
		Long: "Create a token and print it once. By default a token has full operator access, to sign in and use the API " +
			"and MCP. Use --scope read or --scope run to limit it to reading or running jobs. Use --runner for a runner's " +
			"token, which can only take runs and report on them. Use --forge-read for a coding agent outside Jidoka. Its " +
			"token can only get short-lived GitHub tokens that read the repositories that you name.",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			scope = strings.TrimSpace(scope)
			if runner && scope != "" {
				return errors.New("--runner and --scope cannot be used together")
			}
			if len(forgeRead) > 0 && (runner || scope != "") {
				return errors.New("--forge-read cannot be used with --runner or --scope")
			}
			for _, repository := range forgeRead {
				if _, err := forge.ParseGitHubRepo(repository); err != nil {
					return fmt.Errorf("--forge-read: %w", err)
				}
			}
			db, err := openDatabase(options)
			if err != nil {
				return err
			}
			defer db.Close()
			store := identityOn(db)
			var token string
			switch {
			case len(forgeRead) > 0:
				token, err = store.CreateForgeToken(command.Context(), args[0], forgeRead, identity.Maker{})
			case runner:
				token, err = store.CreateToken(command.Context(), args[0], identity.RoleRunner)
			default:
				token, err = store.CreateScopedToken(command.Context(), args[0], identity.RoleOperator, scope, identity.Maker{})
			}
			if err != nil {
				return err
			}
			fmt.Fprintln(options.stdout, token)
			return nil
		},
	}
	create.Flags().BoolVar(&runner, "runner", false, "make a runner's token, which can only take runs and report on them")
	create.Flags().StringVar(&scope, "scope", "", "limit an operator token's access: read or run")
	create.Flags().StringArrayVar(&forgeRead, "forge-read", nil, "make a token that can only get GitHub tokens that read this repository, as owner/name. Can be repeated")
	root.AddCommand(create)
	root.AddCommand(&cobra.Command{
		Use:   "list",
		Short: "List tokens",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			db, err := openDatabase(options)
			if err != nil {
				return err
			}
			defer db.Close()
			store := identityOn(db)
			tokens, err := store.ListTokens(command.Context())
			if err != nil {
				return err
			}
			table := tabwriter.NewWriter(options.stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(table, "NAME\tROLE\tPREFIX\tSCOPE\tCREATED\tLAST USED\tREVOKED")
			for _, token := range tokens {
				fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", token.Name, displayRole(token.Role), displayPrefix(token.Prefix), displayScope(token), token.CreatedAt.Format(time.RFC3339), displayTime(token.LastUsedAt), displayTime(token.RevokedAt))
			}
			return table.Flush()
		},
	})
	root.AddCommand(&cobra.Command{
		Use:   "revoke <name>",
		Short: "Revoke a token and end its sign-ins",
		Args:  cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			db, err := openDatabase(options)
			if err != nil {
				return err
			}
			defer db.Close()
			store := identityOn(db)
			err = store.RevokeToken(command.Context(), args[0])
			if errors.Is(err, identity.ErrNotFound) {
				return fmt.Errorf("no active token named %q", args[0])
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(options.stdout, "revoked %s\n", args[0])
			return nil
		},
	})
	return root
}

func displayRole(role string) string {
	if role == identity.RoleAll {
		return "any"
	}
	return role
}

// Runner tokens have no scope. Operator tokens without a scope have full access.
func displayScope(token identity.TokenInfo) string {
	switch {
	case token.Role == identity.RoleRunner:
		return "-"
	case token.Role == identity.RoleForge:
		return "read:" + strings.Join(token.ForgeRead, ",")
	case token.Scope == identity.ScopeAll:
		return "full"
	}
	return token.Scope
}

func displayPrefix(prefix string) string {
	if prefix == "" {
		return "No prefix"
	}
	return prefix + "…"
}

func displayTime(value *time.Time) string {
	if value == nil {
		return "-"
	}
	return value.Format(time.RFC3339)
}
