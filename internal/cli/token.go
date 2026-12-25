package cli

import (
	"context"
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
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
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
	return identity.New(db, fleet.New(db, jobstore.New(db)))
}

func createForgeToken(ctx context.Context, store *identity.Store, name string, read []string, owner string) (string, error) {
	user, err := store.FindUserByIDOrLogin(ctx, owner)
	if errors.Is(err, identity.ErrNotFound) || err == nil && user.DisabledAt != nil {
		return "", fmt.Errorf("no active team member matches %q; jidoka user list shows them", owner)
	}
	if err != nil {
		return "", err
	}
	return store.CreateForgeToken(ctx, name, read, user.ID)
}

func newTokenCommand(options *commandOptions) *cobra.Command {
	root := &cobra.Command{Use: "token", Short: "Manage tokens for developers and runners"}
	var runner bool
	var scope string
	var forgeRead []string
	var owner string
	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a token and print it once",
		Long: "Create a token and print it once. By default a token has full operator access, to sign in and use the API " +
			"and MCP. Use --scope read or --scope run to limit it to reading or running jobs. Use --runner for a runner's " +
			"token, which can only take runs and report on them. Use --forge-read and --for for a coding agent outside Jidoka. " +
			"Its token can only read the repositories that you name, and only while the team member in --for may read them " +
			"on their forge.",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			scope = strings.TrimSpace(scope)
			if runner && scope != "" {
				return errors.New("--runner and --scope cannot be used together")
			}
			if len(forgeRead) > 0 && (runner || scope != "") {
				return errors.New("--forge-read cannot be used with --runner or --scope")
			}
			if owner = strings.TrimSpace(owner); (len(forgeRead) > 0) != (owner != "") {
				return errors.New("--forge-read and --for go together: name the team member whose access the token has")
			}
			for i, repository := range forgeRead {
				repo, err := forge.ParseRepo(repository)
				if err != nil {
					return fmt.Errorf("--forge-read: %w", err)
				}
				forgeRead[i] = repo.String()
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
				token, err = createForgeToken(command.Context(), store, args[0], forgeRead, owner)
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
	create.Flags().StringArrayVar(&forgeRead, "forge-read", nil, "make a token that can only read this repository, as owner/name or host/owner/name. Can be repeated")
	create.Flags().StringVar(&owner, "for", "", "the team member whose access a --forge-read token has, by GitHub login or ID")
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
			users, err := store.ListUsers(command.Context())
			if err != nil {
				return err
			}
			logins := map[string]string{}
			for _, user := range users {
				logins[user.ID] = user.GitHubLogin()
			}
			table := tabwriter.NewWriter(options.stdout, 0, 4, 2, ' ', 0)
			fmt.Fprintln(table, "NAME\tROLE\tOWNER\tPREFIX\tSCOPE\tCREATED\tLAST USED\tREVOKED")
			for _, token := range tokens {
				fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", token.Name, displayRole(token.Role), dashIfEmpty(logins[token.OwnerID]), displayPrefix(token.Prefix), displayScope(token), token.CreatedAt.Format(time.RFC3339), displayTime(token.LastUsedAt), displayTime(token.RevokedAt))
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
