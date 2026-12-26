package cli

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

const (
	promptName      = "prompt"
	shownTitleWidth = 100
)

type jobStartFlags struct {
	repository, pipeline, base, title, key string
	issue                                  int32
	inputs, runsOn                         []string
}

func newJobStartCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var flags jobStartFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "start [prompt | -]",
		Short: "Start a job",
		Long: "Start a job in a connected repository. Give the prompt in one of these ways:\n\n" +
			"  tsune job start \"Fix the toast\"      the prompt is one argument, in quotes\n" +
			"  tsune job start --file prompt.md     the prompt is in a file\n" +
			"  tsune job start - < prompt.md        the prompt comes from stdin\n" +
			"  tsune job start --issue 12           the job works on an issue of the repository\n\n" +
			"Without --repo, the job works on the repository that origin names in this directory.\n\n" +
			"Tsune stores the prompt, and each person who can read the repository can read it. Do not put a secret in it. " +
			"To give a secret to a step, use credentials in runner.yaml.\n\n" +
			"Each call starts a job of its own. A script that can run twice must give --key: " +
			"a second call with the same key starts no second job, also with another prompt. " +
			"But a key counts apart for a prompt and for an issue. " +
			"An issue that has an active job starts no second one, with or without a key.",
		RunE: func(command *cobra.Command, args []string) error {
			given := command.Flags().Changed
			prompt, err := textSourceOf(promptName, args, command.Flags())
			if err != nil {
				return err
			}
			request, err := flags.request(given)
			if err != nil {
				return err
			}
			switch {
			case prompt.given() && given("issue"):
				return wrongUse(errors.New("give a prompt or --issue, not both"))
			case !prompt.given() && !given("issue"):
				return wrongUse(errors.New("say what the job must do: a prompt in quotes, --file <file>, - for stdin, or --issue <number>"))
			}
			repository, err := repositoryOfJob(command.Context(), flags.repository, given("repo"))
			if err != nil {
				return err
			}
			request.Repository = repository.String()
			return startJob(command.Context(), options, server, prompt, request, given("key"), asJSON)
		},
	}
	command.Flags().String(fileFlag, "", "read the prompt from this file")
	command.Flags().Int32Var(&flags.issue, "issue", 0, "the number of an issue of the repository to work on, in place of a prompt")
	command.Flags().StringVar(&flags.repository, "repo", "", "the repository to work on, as owner/name or host/owner/name (default: the one that origin names)")
	command.Flags().StringVar(&flags.pipeline, "pipeline", "", "the pipeline to run (default: the default pipeline of the repository)")
	command.Flags().StringVar(&flags.base, "base", "", "the branch that the pull request goes to (default: the default branch of the repository)")
	command.Flags().StringVar(&flags.title, "title", "", "the title of the job (default: the first line of the prompt, or the title of the issue)")
	command.Flags().StringArrayVar(&flags.inputs, "input", nil, "a value for an input of the pipeline, as name=value. Can be repeated")
	command.Flags().StringArrayVar(&flags.runsOn, "runs-on", nil, "a label that the runner must have. Can be repeated")
	command.Flags().StringVar(&flags.key, "key", "", "a name for this start, so that a second call with it starts no second job (default: a random one)")
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can start jobs")
	return command
}

func (f jobStartFlags) request(given func(flag string) bool) (*tsunev1.CreateJobRequest, error) {
	key, err := keyOrRandom(f.key, given("key"))
	if err != nil {
		return nil, err
	}
	request := &tsunev1.CreateJobRequest{Key: key, Pipeline: f.pipeline, BaseBranch: f.base, Title: f.title, RunsOn: f.runsOn}
	for _, flag := range []struct{ name, value string }{{"pipeline", f.pipeline}, {"base", f.base}, {"title", f.title}} {
		if given(flag.name) && strings.TrimSpace(flag.value) == "" {
			return nil, wrongUse(fmt.Errorf("--%s is empty. Leave it out to get the default", flag.name))
		}
	}
	if given("issue") {
		if f.issue < 1 {
			return nil, wrongUse(errors.New("--issue must be the number of an issue, such as 12"))
		}
		request.Work = &tsunev1.CreateJobRequest_IssueNumber{IssueNumber: f.issue}
	}
	for _, input := range f.inputs {
		name, value, found := strings.Cut(input, "=")
		if !found || name == "" {
			return nil, wrongUse(errors.New("--input must be name=value, such as --input level=high"))
		}
		if _, twice := request.Inputs[name]; twice {
			return nil, wrongUse(fmt.Errorf("--input gives %q two times", name))
		}
		if request.Inputs == nil {
			request.Inputs = map[string]string{}
		}
		request.Inputs[name] = value
	}
	return request, nil
}

func keyOrRandom(key string, given bool) (string, error) {
	if !given {
		return rand.Text(), nil
	}
	if strings.TrimSpace(key) == "" {
		return "", wrongUse(errors.New("--key is empty, so it cannot protect from a second job"))
	}
	return key, nil
}

func sameCallWith(key string) string {
	return "To get this job and not a second one, use the same command again with --key " + shellWord(key)
}

func checkCall(request proto.Message, text string) error {
	if _, err := proto.Marshal(request); err != nil {
		return wrongUse(errors.New("a flag is not UTF-8 text"))
	}
	if proto.Size(request) > maxCallBytes {
		return tooLong(text)
	}
	return nil
}

func printHowToFollow(out io.Writer, id, flags string) {
	fmt.Fprintf(out, "\nSee how it stands:\n  tsune job show %s%s\nRead its output:\n  tsune job log %s%s\n", shellWord(id), flags, shellWord(id), flags)
}

func printNewJob(options *commandOptions, asJSON bool, answer proto.Message, job foundJob, say func(out io.Writer)) error {
	return printChange(options, asJSON, answer, job.fact("exists"), func(out io.Writer) {
		say(out)
		printHowToFollow(out, termtext.OneLine(job.id), job.flags)
	})
}

func printChange(options *commandOptions, asJSON bool, answer proto.Message, fact string, say func(out io.Writer)) error {
	if err := printAnswer(options.stdout, asJSON, answer, say); err != nil {
		return &leftBehind{err, fact}
	}
	return nil
}

func repositoryOfJob(ctx context.Context, name string, given bool) (forge.RepoRef, error) {
	if !given {
		return originRepository(ctx, ".")
	}
	repository, err := repositoryNamed(name)
	if err != nil {
		return forge.RepoRef{}, wrongUse(fmt.Errorf("--repo: %w", err))
	}
	return repository, nil
}

func startJob(ctx context.Context, options *commandOptions, server serverFlags, prompt textSource, request *tsunev1.CreateJobRequest, hasKey, asJSON bool) error {
	plane, err := dialControlPlane(ctx, options, server, anyRevision)
	if err != nil {
		return err
	}
	if prompt.given() {
		text, err := prompt.read(ctx, options)
		if err != nil {
			return err
		}
		request.Work = &tsunev1.CreateJobRequest_Prompt{Prompt: text}
	}
	if err := checkCall(request, promptName); err != nil {
		return err
	}
	flags := hintFlags(options, server)
	response, err := newClient(plane, operatorCallTimeout, tsunev1connect.NewJobServiceClient).CreateJob(ctx, connect.NewRequest(request))
	if err != nil {
		if isNotConnected(ctx, plane, request.Repository, err) {
			err = fmt.Errorf("%s is not connected, or you cannot read it: %w. To connect it, an admin uses tsune project add %s%s", request.Repository, err, shellWord(request.Repository), flags)
			return &failure{kind: usage, err: err, fromServer: true}
		}
		return lostAnswer(ctx, err, "The job may exist. "+sameCallWith(request.Key))
	}
	job := foundJob{id: response.Msg.GetJob().GetId(), flags: flags, page: &tsunev1.GetJobResponse{Job: response.Msg.GetJob()}}
	return printNewJob(options, asJSON, response.Msg, job, func(out io.Writer) {
		named := job.named() + " in " + cmp.Or(termtext.OneLine(response.Msg.GetJob().GetRepository()), request.Repository)
		// Nobody else has a random key, so a job of this key is from this call.
		if response.Msg.GetCreated() || !hasKey && request.GetIssueNumber() == 0 {
			fmt.Fprintf(out, "Started %s\n", named)
		} else {
			fmt.Fprintf(out, "There is already %s, so this call started none:\n  %s\n", whatHasTheJob(request, hasKey), named)
		}
	})
}

func whatHasTheJob(request *tsunev1.CreateJobRequest, hasKey bool) string {
	issue := fmt.Sprintf("an active job for issue %d", request.GetIssueNumber())
	switch {
	case request.GetIssueNumber() == 0:
		return "a job for this key"
	case hasKey:
		return "a job for this key, or " + issue
	}
	return issue
}

func isNotConnected(ctx context.Context, plane controlPlane, repository string, refusal error) bool {
	if known, ok := errors.AsType[*failure](refusal); !ok || known.kind != usage {
		return false
	}
	connected, err := newClient(plane, operatorCallTimeout, tsunev1connect.NewSetupServiceClient).ListRepositories(ctx, connect.NewRequest(&tsunev1.ListRepositoriesRequest{}))
	return err == nil && !slices.ContainsFunc(connected.Msg.GetRepositories(), func(name string) bool { return strings.EqualFold(name, repository) })
}
