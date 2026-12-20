package cli

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/lessons"
	"github.com/LeonBerner/jidoka/internal/ship"
)

// lessonsBrief is the control file jidoka lessons plan writes for the
// lessons-write agent, only when the pass proposes a change.
const lessonsBrief = "lessons-plan.md"

// newLessonsCommand holds the commands of a lessons pass's steps. Both plan
// from the pass's input and from the groups that the lessons-group agent wrote.
// The control plane put the input among the run's read-only prompts. So what
// they say of the evidence comes from the input, never from a file that a step
// could change.
func newLessonsCommand(options *commandOptions) *cobra.Command {
	command := &cobra.Command{
		Use:   "lessons",
		Short: "Plan and propose a lessons pass's changes, inside a step",
	}
	command.AddCommand(&cobra.Command{
		Use:   "plan",
		Short: "Decide which lessons this pass proposes, and brief the agent that writes them",
		Long: "Read the pass's input, $JIDOKA_DIR/" + runnerv1.LessonsInputFile + ", and the groups the lessons-group agent wrote to " +
			"$JIDOKA_DIR/" + runnerv1.LessonGroupsFile + ", and decide which lessons qualify. When any does, write " +
			"$JIDOKA_DIR/" + lessonsBrief + " for the lessons-write agent: each change, the folder it goes in, and its evidence. " +
			"When none does, say so in result.md. The control plane reads the same groups when the run ends.",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			control := os.Getenv("JIDOKA_DIR")
			plan, err := planPass(control)
			if err != nil {
				return err
			}
			brief := filepath.Join(control, lessonsBrief)
			text := lessons.Brief(plan)
			if text == "" {
				if err := os.Remove(brief); err != nil && !errors.Is(err, os.ErrNotExist) {
					return err
				}
				fmt.Fprintln(options.stdout, "No lesson qualified in this pass.")
				return os.WriteFile(filepath.Join(control, "result.md"), []byte("No lesson qualified in this pass.\n"), 0o600)
			}
			fmt.Fprintf(options.stdout, "%s.\n", lessons.Title(plan))
			return os.WriteFile(brief, []byte(text), 0o600)
		},
	})
	command.AddCommand(&cobra.Command{
		Use:   "pr",
		Short: "Open the pass's pull request, with a body that cites every piece of evidence",
		Long: "Plan the pass again from its input and groups. Then open a ready-for-review pull request from the current branch. " +
			"Jidoka writes its title and body: each lesson's statement and every piece of its evidence, linked and quoted. " +
			"It refuses a branch that changes anything outside factory/. When the pass proposes nothing, it opens nothing.",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			control := os.Getenv("JIDOKA_DIR")
			plan, err := planPass(control)
			if err != nil || (len(plan.Proposed) == 0 && len(plan.Removals) == 0) {
				return err
			}
			if err := factoryOnly(command, cmp.Or(os.Getenv("JIDOKA_BASE_REF"), "origin/HEAD")); err != nil {
				return err
			}
			host, repo, err := stepForge("lessons pr")
			if err != nil {
				return err
			}
			branch, err := currentBranch(command)
			if err != nil {
				return err
			}
			starter := jobStarter()
			url, err := ship.OpenPR(command.Context(), host, repo, forge.PRChange{
				Head: branch, Base: os.Getenv("JIDOKA_BASE_BRANCH"), Title: lessons.Title(plan),
				Body: ship.AddStarter(lessons.Body(plan), starter, os.Getenv("JIDOKA_JOB_ID")),
			}, starter, options.stderr)
			if err != nil {
				return fmt.Errorf("open the pull request: %w", err)
			}
			fmt.Fprintln(options.stdout, url)
			return os.WriteFile(filepath.Join(control, "result.md"), []byte("Opened: "+url+"\n"), 0o600)
		},
	})
	return command
}

// Groups the agent did not write are none.
func planPass(control string) (lessons.PassPlan, error) {
	var input lessons.Input
	body, err := os.ReadFile(filepath.Join(control, runnerv1.LessonsInputFile))
	if err != nil {
		return lessons.PassPlan{}, fmt.Errorf("read the pass's input: %w", err)
	}
	if err := json.Unmarshal(body, &input); err != nil {
		return lessons.PassPlan{}, fmt.Errorf("read the pass's input: %w", err)
	}
	var groups []lessons.Group
	body, err = os.ReadFile(filepath.Join(control, runnerv1.LessonGroupsFile))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return lessons.PassPlan{}, err
	default:
		if err := json.Unmarshal(body, &groups); err != nil {
			return lessons.PassPlan{}, fmt.Errorf("read %s: %w", runnerv1.LessonGroupsFile, err)
		}
	}
	return lessons.Plan(input, groups, os.Getenv("JIDOKA_JOB_ID"), time.Now()), nil
}

// factoryOnly refuses a branch that changes a file outside factory/ since
// base, so a lessons pass proposes changes to the factory and nothing else.
func factoryOnly(command *cobra.Command, base string) error {
	var stdout strings.Builder
	stderr, err := runGit(command.Context(), &stdout, "diff", "--name-only", base+"...HEAD")
	if err != nil {
		return fmt.Errorf("list the files the branch changes: %s", strings.TrimSpace(stderr+" "+err.Error()))
	}
	for path := range strings.Lines(stdout.String()) {
		if path = strings.TrimRight(path, "\n"); path != "" && !strings.HasPrefix(path, "factory/") {
			return fmt.Errorf("the branch changes %s, outside factory/, and a lessons pass changes only the factory", path)
		}
	}
	return nil
}
