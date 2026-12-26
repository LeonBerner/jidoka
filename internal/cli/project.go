package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobwords"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

const (
	repositoryForms  = "Name a repository as owner/name, or as host/owner/name if it is not on GitHub."
	promptToWrite    = `"<what the agent must do>"`
	adminToken       = "API token of an admin"
	repositoryToName = "<owner/name>"
)

func newProjectCommand(options *commandOptions) *cobra.Command {
	group := newGroup("project", "Connect the repositories that jobs work on",
		"Connect the repositories that jobs work on. A connected repository is a project. Only an admin can use these commands.")
	group.AddCommand(newProjectListCommand(options), newProjectAddCommand(options), newProjectRemoveCommand(options))
	return group
}

func newProjectListCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "list",
		Short: "List the connected repositories",
		Long: "List the connected repositories. SOURCE is config for a repository of config.yaml, and app for one that an admin added. " +
			"PROBLEM says why Tsune cannot reach a repository.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			client, err := dialSetup(command.Context(), options, server)
			if err != nil {
				return err
			}
			response, err := client.GetSetup(command.Context(), connect.NewRequest(&tsunev1.GetSetupRequest{}))
			if err != nil {
				return err
			}
			projects := response.Msg.GetSetup().GetProjects()
			if err := printAnswer(options.stdout, asJSON, response.Msg, func(out io.Writer) {
				if len(projects) > 0 {
					printProjects(out, projects, terminalColumns(options.stdout, 0))
				}
			}); err != nil || asJSON || len(projects) > 0 {
				return err
			}
			fmt.Fprintf(options.stderr, "No repository is connected. To connect one, use tsune project add %s%s\n", repositoryToName, hintFlags(options, server))
			return nil
		},
	}
	addJSONFlag(command, &asJSON)
	server.add(command, adminToken)
	return command
}

func newProjectAddCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "add <repository>",
		Short: "Connect a repository",
		Long: "Connect a repository, so that jobs can work on it. " + repositoryForms + " A URL works too. " +
			"A second call for the same repository changes nothing.",
		Args: oneRepository,
		RunE: func(command *cobra.Command, args []string) error {
			repository, err := repositoryNamed(args[0])
			if err != nil {
				return err
			}
			client, err := dialSetup(command.Context(), options, server)
			if err != nil {
				return err
			}
			response, err := client.AddProject(command.Context(), connect.NewRequest(&tsunev1.AddProjectRequest{Repository: repository.String()}))
			if err != nil {
				return err
			}
			return printAnswer(options.stdout, asJSON, response.Msg, func(out io.Writer) {
				fmt.Fprintf(out, "%s is connected.\n", repository)
				printMissing(out, response.Msg.GetSetup().GetChecks(), runnerFlag(options))
				fmt.Fprintf(out, "\nStart a job:\n  tsune job start --repo %s%s %s\n", shellWord(repository.String()), hintFlags(options, server), promptToWrite)
			})
		},
	}
	addJSONFlag(command, &asJSON)
	server.add(command, adminToken)
	return command
}

func newProjectRemoveCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	var sure confirmation
	command := &cobra.Command{
		Use:   "remove <repository>",
		Short: "Disconnect a repository",
		Long: "Disconnect a repository that an admin added, and delete its settings. Its jobs stay and go on, but no new job starts in it. " +
			"The command asks first. It cannot disconnect a repository of config.yaml, so remove that one from the file. " + repositoryForms,
		Args: oneRepository,
		RunE: func(command *cobra.Command, args []string) error {
			repository, err := repositoryNamed(args[0])
			if err != nil {
				return err
			}
			if err := sure.check(options, asJSON); err != nil {
				return err
			}
			client, err := dialSetup(command.Context(), options, server)
			if err != nil {
				return err
			}
			if !sure.yes {
				if err := checkRemovable(command.Context(), client, repository); err != nil {
					return err
				}
			}
			if err := sure.ask(command.Context(), options, fmt.Sprintf("Disconnect %s and delete its settings? Its jobs stay and go on.", repository)); err != nil {
				return err
			}
			response, err := client.RemoveProject(command.Context(), connect.NewRequest(&tsunev1.RemoveProjectRequest{Repository: repository.String()}))
			if err != nil {
				return err
			}
			return printAnswer(options.stdout, asJSON, response.Msg, func(out io.Writer) {
				fmt.Fprintf(out, "%s is not connected any more, and its settings are gone.\n", repository)
				fmt.Fprintln(out, "No new job can start in it, but its jobs stay and go on.")
			})
		},
	}
	sure.add(command)
	addJSONFlag(command, &asJSON)
	server.add(command, adminToken)
	return command
}

func checkRemovable(ctx context.Context, client tsunev1connect.SetupServiceClient, repository forge.RepoRef) error {
	response, err := client.GetSetup(ctx, connect.NewRequest(&tsunev1.GetSetupRequest{}))
	if err != nil {
		return err
	}
	for _, project := range response.Msg.GetSetup().GetProjects() {
		if !strings.EqualFold(project.GetRepository(), repository.String()) {
			continue
		}
		if project.GetSource() == tsunev1.ProjectSource_PROJECT_SOURCE_CONFIG {
			return &failure{kind: refused, err: fmt.Errorf("config.yaml lists %s, so remove it from that file", repository)}
		}
		return nil
	}
	return &failure{kind: notFound, err: fmt.Errorf("%s is not connected", repository)}
}

func dialSetup(ctx context.Context, options *commandOptions, server serverFlags) (tsunev1connect.SetupServiceClient, error) {
	plane, err := dialControlPlane(ctx, options, server, anyRevision)
	if err != nil {
		return nil, err
	}
	return newClient(plane, operatorCallTimeout, tsunev1connect.NewSetupServiceClient), nil
}

func oneRepository(command *cobra.Command, args []string) error {
	if len(args) != 1 {
		return wrongUse(fmt.Errorf("name one repository: tsune project %s %s", command.Name(), repositoryToName))
	}
	return nil
}

func repositoryNamed(name string) (forge.RepoRef, error) {
	repository, err := forge.ParseRepo(name)
	if err == nil {
		return repository, nil
	}
	// The name can be a URL with a password or a token in it.
	if strings.ContainsAny(name, "@?#") {
		return forge.RepoRef{}, wrongUse(errors.New("this is not the name of a repository. Give owner/name, or a URL with no user, password or question mark in it"))
	}
	return forge.RepoRef{}, wrongUse(fmt.Errorf("%q is not a repository like owner/name", termtext.Cut(100, name)))
}

func runnerFlag(options *commandOptions) string {
	if options.configPath == "" {
		return ""
	}
	return configFlag(filepath.Join(filepath.Dir(options.configPath), runnerFile))
}

func printMissing(out io.Writer, checks []*tsunev1.SetupCheck, runnerFlag string) {
	said := false
	for _, check := range checks {
		if !check.GetRequired() || check.GetOk() {
			continue
		}
		if !said {
			fmt.Fprintln(out, "\nNo job can run yet:")
			said = true
		}
		fmt.Fprintln(out, strings.TrimRight(fmt.Sprintf("  %s: %s %s", termtext.OneLine(check.GetName()), termtext.OneLine(check.GetDetail()), termtext.OneLine(check.GetFix())), " "))
		if runnerFlag != "" && strings.Contains(check.GetFix(), "tsune runner ") {
			fmt.Fprintf(out, "  Add this to each command of the runner:%s\n", runnerFlag)
		}
	}
}

func printProjects(out io.Writer, projects []*tsunev1.Project, terminal int) {
	const problemColumn = "PROBLEM"
	columns := []termtext.Column{{Name: "REPOSITORY"}, {Name: "SOURCE"}, {Name: problemColumn}}
	for i := range columns {
		columns[i].Cells = []string{columns[i].Name}
	}
	for _, project := range projects {
		for i, cell := range []string{project.GetRepository(), jobwords.Enum(project.GetSource(), "PROJECT_SOURCE_"), project.GetProblem()} {
			columns[i].Cells = append(columns[i].Cells, cmp.Or(termtext.OneLine(cell), "-"))
		}
	}
	for _, line := range (termtext.Table{Columns: columns, Cut: problemColumn, AtLeast: 20, LeftOut: []string{"SOURCE"}, Terminal: terminal}).Lines() {
		fmt.Fprintln(out, line)
	}
}
