package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

const (
	runsJobs    = "API token that can run jobs"
	messageName = "message"

	deletedWithJob = "runs, saved patches, logs and history"
)

func addJobChangeCommands(group *cobra.Command, options *commandOptions) {
	group.AddCommand(newJobCancelCommand(options), newJobRerunCommand(options), newJobReplyCommand(options), newJobForkCommand(options), newJobDeleteCommand(options))
}

func newJobCancelCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "cancel <job>",
		Short: "Cancel a job",
		Long:  "Cancel a job that did not end. Its runner stops the work. The command does not ask first, because you can run the job again. " + jobNameHelp,
		Args:  oneJob,
		RunE: func(command *cobra.Command, args []string) error {
			ctx := command.Context()
			found, err := findJob(ctx, options, server, args[0])
			if err != nil {
				return err
			}
			response, err := found.client().CancelJob(ctx, connect.NewRequest(&tsunev1.CancelJobRequest{JobId: found.id}))
			if err != nil {
				return found.notChanged(ctx, err, "The control plane may have cancelled the job")
			}
			return printChange(options, asJSON, response.Msg, found.fact("is cancelled"), func(out io.Writer) {
				fmt.Fprintf(out, "%s is cancelled.\n\nRun it again:\n  tsune job rerun %s%s\n", found.named(), found.id, found.flags)
			})
		},
	}
	addJSONFlag(command, &asJSON)
	server.add(command, runsJobs)
	return command
}

func newJobRerunCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	var from string
	var tokens int64
	var usd float64
	command := &cobra.Command{
		Use:   "rerun <job>",
		Short: "Run a job again",
		Long: "Run a job that ended again, on the same branch, from its first step or from the step in --from. " + jobNameHelp + "\n\n" +
			"With --budget-tokens or --budget-usd, the job gets a new budget for this run and its later ones. It takes the place of the one " +
			"that the job has. With only one of the two flags, the limit of the pipeline holds for the other unit, if it has one.\n\n" +
			"If the push guard held the push of the job, this command does not allow that push. Allow it in the web app.",
		Args: oneJob,
		RunE: func(command *cobra.Command, args []string) error {
			ctx, given := command.Context(), command.Flags().Changed
			if given("from") && strings.TrimSpace(from) == "" {
				return wrongUse(errors.New("--from is empty. Leave it out to run the job from its first step"))
			}
			var budget runnerv1.Budget
			if given("budget-tokens") {
				budget.Tokens = &tokens
			}
			if given("budget-usd") {
				budget.USD = &usd
			}
			if err := budget.Validate(); err != nil {
				return wrongUse(fmt.Errorf("the budget is wrong: %w", err))
			}
			found, err := findJob(ctx, options, server, args[0])
			if err != nil {
				return err
			}
			request := &tsunev1.RerunJobRequest{JobId: found.id, FromStep: from}
			if !budget.IsZero() {
				request.Budget = &tsunev1.Budget{Tokens: budget.Tokens, Usd: budget.USD}
			}
			response, err := found.client().RerunJob(ctx, connect.NewRequest(request))
			if err != nil {
				return found.notChanged(ctx, err, "The job may have started again")
			}
			return printChange(options, asJSON, response.Msg, found.fact("runs again"), func(out io.Writer) {
				fmt.Fprintf(out, "%s runs again from %s.\n", found.named(), cmp.Or(termtext.OneLine(from), "its first step"))
				if !budget.IsZero() {
					fmt.Fprintf(out, "Its budget is now %s.%s\n", &budget, otherLimit(budget))
				}
				printHowToFollow(out, found.id, found.flags)
			})
		},
	}
	command.Flags().StringVar(&from, "from", "", "the step to go on from, in the workspace of the run that failed (default: the first step)")
	command.Flags().Int64Var(&tokens, "budget-tokens", 0, "the most tokens that the job may use from now on")
	command.Flags().Float64Var(&usd, "budget-usd", 0, "the most US dollars that the job may cost from now on")
	addJSONFlag(command, &asJSON)
	server.add(command, runsJobs)
	return command
}

func otherLimit(budget runnerv1.Budget) string {
	const ofPipeline = " For %s, the limit of the pipeline holds, if it has one."
	switch {
	case budget.USD == nil:
		return fmt.Sprintf(ofPipeline, "dollars")
	case budget.Tokens == nil:
		return fmt.Sprintf(ofPipeline, "tokens")
	}
	return ""
}

func newJobReplyCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	command := &cobra.Command{
		Use:   "reply <job> <message | ->",
		Short: "Send a message to a job",
		Long: "Send a message to a job. Its next run reads the message. A job that ended runs again now, on the same branch. " +
			"A reply does not stop a run, and it does not answer a gate. " + jobNameHelp + "\n\n" +
			"Give the message as one argument in quotes, or - to read it from stdin. It has at most 4096 bytes. " +
			"Tsune stores it, and each person who can read the repository can read it. Do not put a secret in it.\n\n" +
			"A second call sends the message a second time.",
		RunE: func(command *cobra.Command, args []string) error {
			ctx := command.Context()
			if err := oneJob(command, args[:min(len(args), 1)]); err != nil {
				return err
			}
			message, err := textSourceOf(messageName, args[1:], command.Flags())
			if err != nil {
				return err
			}
			if !message.given() {
				return wrongUse(errors.New("say what the job must know: a message in quotes, or - for stdin"))
			}
			found, err := findJob(ctx, options, server, args[0])
			if err != nil {
				return err
			}
			text, err := message.read(ctx, options)
			if err != nil {
				return err
			}
			request := &tsunev1.ReplyJobRequest{JobId: found.id, Message: text}
			if err := checkCall(request, messageName); err != nil {
				return err
			}
			response, err := found.client().ReplyJob(ctx, connect.NewRequest(request))
			if err != nil {
				return found.notChanged(ctx, err, "The job may have the message, and a second call sends it again")
			}
			return printChange(options, asJSON, response.Msg, found.fact("has the message, so do not send it again"), func(out io.Writer) {
				fmt.Fprintf(out, "%s has the message. %s\n", found.named(), whenItReads(found.page.GetJob().GetState(), response.Msg.GetJob().GetState()))
				printHowToFollow(out, found.id, found.flags)
			})
		},
	}
	addJSONFlag(command, &asJSON)
	server.add(command, runsJobs)
	return command
}

func whenItReads(before, after tsunev1.JobState) string {
	switch {
	case after == tsunev1.JobState_JOB_STATE_WAITING:
		return "It still waits at the gate, and its next run reads the message."
	case after == tsunev1.JobState_JOB_STATE_QUEUED && !inTurn(before):
		return "It runs again now, and this run reads the message."
	}
	return "Its next run reads the message."
}

func inTurn(state tsunev1.JobState) bool {
	switch state {
	case tsunev1.JobState_JOB_STATE_QUEUED, tsunev1.JobState_JOB_STATE_RUNNING, tsunev1.JobState_JOB_STATE_WAITING:
		return true
	}
	return false
}

func newJobForkCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	var key string
	command := &cobra.Command{
		Use:   "fork <job> [prompt | -]",
		Short: "Start a job that tries the work of another job again",
		Long: "Start a new job that tries the work of another job another way. The new job has a branch of its own, " +
			"from the commit that the first job started from. The first job does not change. " + jobNameHelp + "\n\n" +
			"Give another prompt as one argument in quotes, with --file, or - to read it from stdin. With no prompt, the new job has the prompt of the first job. " +
			"It also keeps the pipeline, the inputs, the budget and the agent options, such as the model. To change the agent options, use the web app.\n\n" +
			"Tsune stores the prompt, and each person who can read the repository can read it. Do not put a secret in it.\n\n" +
			"Each call starts a job of its own. A script that can run twice must give --key: a second fork of the same job with the same key starts no second job.",
		RunE: func(command *cobra.Command, args []string) error {
			ctx, given := command.Context(), command.Flags().Changed
			if err := oneJob(command, args[:min(len(args), 1)]); err != nil {
				return err
			}
			prompt, err := textSourceOf(promptName, args[1:], command.Flags())
			if err != nil {
				return err
			}
			request := &tsunev1.ForkJobRequest{}
			if request.Key, err = keyOrRandom(key, given("key")); err != nil {
				return err
			}
			found, err := findJob(ctx, options, server, args[0])
			if err != nil {
				return err
			}
			request.JobId = found.id
			if prompt.given() {
				if request.Prompt, err = prompt.read(ctx, options); err != nil {
					return err
				}
			}
			if err := checkCall(request, promptName); err != nil {
				return err
			}
			response, err := found.client().ForkJob(ctx, connect.NewRequest(request))
			if err != nil {
				return found.refused(lostAnswer(ctx, err, "The control plane may have started the fork of "+found.id+". "+sameCallWith(request.Key)))
			}
			fork := foundJob{id: response.Msg.GetJob().GetId(), flags: found.flags, page: &tsunev1.GetJobResponse{Job: response.Msg.GetJob()}}
			return printNewJob(options, asJSON, response.Msg, fork, func(out io.Writer) {
				// Nobody else has a random key, so a job of this key is from this call.
				if response.Msg.GetCreated() || !given("key") {
					fmt.Fprintf(out, "Started %s, a fork of %s\n", fork.named(), found.id)
				} else {
					fmt.Fprintf(out, "There is already a fork of %s for this key, so this call started none:\n  %s\n", found.id, fork.named())
				}
			})
		},
	}
	command.Flags().String(fileFlag, "", "read the prompt from this file")
	command.Flags().StringVar(&key, "key", "", "a name for this fork, so that a second call with it starts no second job (default: a random one)")
	addJSONFlag(command, &asJSON)
	server.add(command, "API token that can start jobs")
	return command
}

func newJobDeleteCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var asJSON bool
	var sure confirmation
	command := &cobra.Command{
		Use:   "delete <job>",
		Short: "Delete a job, with its logs and history",
		Long: "Delete a job that ended or whose pull request waits for a person. You cannot get back its " + deletedWithJob + ". " +
			"If a push failed or the push guard held it, the saved patch can be the only copy of the change.\n\n" +
			"The branch and the pull request stay as they are, but Tsune does not look at them any more. The command asks first. Only an admin can delete a job. " + jobNameHelp + "\n\n" +
			"What the job spent goes too: from Insights, and from what counts for a daily budget.",
		Args: oneJob,
		RunE: func(command *cobra.Command, args []string) error {
			ctx := command.Context()
			if err := sure.check(options, asJSON); err != nil {
				return err
			}
			found, err := findJob(ctx, options, server, args[0])
			if err != nil {
				return err
			}
			if err := sure.ask(ctx, options, "Delete "+found.named()+"? You cannot get back its "+deletedWithJob+"."+openPullRequest(found.page.GetJob())); err != nil {
				return err
			}
			response, err := found.client().DeleteJob(ctx, connect.NewRequest(&tsunev1.DeleteJobRequest{JobId: found.id}))
			if known, ok := errors.AsType[*failure](err); ok && known.kind == refused {
				return found.refused(&leftBehind{err, found.beforeDelete()})
			}
			if err != nil {
				return found.notChanged(ctx, err, "The control plane may have deleted the job")
			}
			return printChange(options, asJSON, response.Msg, "The job "+found.id+" is deleted", func(out io.Writer) {
				fmt.Fprintf(out, "%s is deleted, with its %s.\n", found.named(), deletedWithJob)
			})
		},
	}
	sure.add(command)
	addJSONFlag(command, &asJSON)
	server.add(command, adminToken)
	return command
}

func openPullRequest(job *tsunev1.Job) string {
	pull := job.GetPullRequest()
	if pull == nil {
		return ""
	}
	open := "is still open"
	switch pull.GetState() {
	case tsunev1.PullRequestState_PULL_REQUEST_STATE_MERGED, tsunev1.PullRequestState_PULL_REQUEST_STATE_CLOSED:
		return ""
	case tsunev1.PullRequestState_PULL_REQUEST_STATE_UNSPECIFIED:
		open = "may still be open"
	}
	return fmt.Sprintf(" Its pull request #%d %s, and Tsune will not look at it any more.", pull.GetNumber(), open)
}

func (f foundJob) beforeDelete() string {
	switch f.page.GetJob().GetState() {
	case tsunev1.JobState_JOB_STATE_CANCELLED:
		return "Its state is cancelled, but its runner still stops the work. Try again soon"
	case tsunev1.JobState_JOB_STATE_FAILED, tsunev1.JobState_JOB_STATE_DONE:
		return "The job may run again. To see how it stands, use " + f.show()
	}
	return "To cancel the job first, use tsune job cancel " + f.id + f.flags
}

func (f foundJob) fact(what string) string {
	return fmt.Sprintf("The job %s %s. To see it, use %s", termtext.OneLine(f.id), what, f.show())
}

func (f foundJob) show() string {
	return "tsune job show " + shellWord(termtext.OneLine(f.id)) + f.flags
}

func (f foundJob) client() tsunev1connect.JobServiceClient {
	return newClient(f.plane, operatorCallTimeout, tsunev1connect.NewJobServiceClient)
}

func (f foundJob) named() string {
	return fmt.Sprintf("%s %q", termtext.OneLine(f.id), termtext.Cut(shownTitleWidth, termtext.OneLine(f.page.GetJob().GetTitle())))
}

func (f foundJob) refused(err error) error { return fmt.Errorf("%s: %w", f.named(), err) }

func (f foundJob) notChanged(ctx context.Context, err error, note string) error {
	return f.refused(lostAnswer(ctx, err, fmt.Sprintf("%s. To see how %s stands, use %s", note, f.id, f.show())))
}
