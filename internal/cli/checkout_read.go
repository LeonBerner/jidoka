package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/forge"
)

const (
	// defaultMaxReadClones is how many repositories jidoka checkout --read --all
	// clones before it refuses, so a very large home does not fill a runner's disk.
	defaultMaxReadClones = 50
	// readClonesAtOnce is how many of them it clones at a time.
	readClonesAtOnce = 4
)

// readRepos are the projects a run in their home repository may read, and those
// left out of them, as the runner tells the step.
func readRepos() (may, unreadable []string) {
	return strings.Fields(os.Getenv(runnerv1.ReadReposEnv)), strings.Fields(os.Getenv(runnerv1.UnreadableReposEnv))
}

// checkoutRead clones the named repositories the run may read, or every one of
// them when all is set, each to its ReadDirectory at the tip of its default
// branch without history, and prints the path of each. One that is there
// already is left as it is.
//
// A named repository that cannot be cloned fails the command. With all, the
// others are still cloned, the missing ones are printed and kept for jidoka
// agent to tell its agent, and the command fails only when none could be cloned.
func checkoutRead(ctx context.Context, stdout, stderr io.Writer, names []string, all bool, limit int) error {
	control := os.Getenv("JIDOKA_DIR")
	if control == "" {
		return errors.New("jidoka checkout --read runs inside a step, where JIDOKA_DIR is set")
	}
	may, unreadable := readRepos()
	var repos []string
	switch {
	case all && len(may) > limit:
		return fmt.Errorf("this run may read %d repositories, more than --max %d. Clone the ones the job needs by name with jidoka checkout --read <repository>, or raise --max", len(may), limit)
	case all:
		repos = may
	default:
		for _, name := range names {
			repo, err := readableNamed(name, may, unreadable)
			if err != nil {
				return err
			}
			if !slices.Contains(repos, repo) {
				repos = append(repos, repo)
			}
		}
	}
	if len(repos) == 0 {
		fmt.Fprintln(stderr, "jidoka: this run may read no other repository, so there is nothing to clone")
		return nil
	}
	failed := make([]error, len(repos))
	var wait sync.WaitGroup
	places := make(chan struct{}, readClonesAtOnce)
	for index, name := range repos {
		places <- struct{}{}
		wait.Go(func() {
			defer func() { <-places }()
			repo, err := forge.ParseRepo(name)
			if err == nil {
				err = cloneAt(ctx, repo, "", runnerv1.ReadDirectory(control, name))
			}
			failed[index] = err
		})
	}
	wait.Wait()
	reasons, err := readFailures(control)
	if err != nil {
		return err
	}
	var missing []string
	for index, name := range repos {
		if failed[index] != nil {
			reasons[name] = failed[index].Error()
			missing = append(missing, name)
			fmt.Fprintf(stderr, "jidoka: could not clone %s: %v\n", name, failed[index])
			continue
		}
		delete(reasons, name)
		fmt.Fprintln(stdout, runnerv1.ReadDirectory(control, name))
	}
	if err := writeReadFailures(control, reasons); err != nil {
		return err
	}
	switch {
	case len(missing) == 0:
		return nil
	case !all || len(missing) == len(repos):
		return fmt.Errorf("could not clone %s", strings.Join(missing, ", "))
	}
	fmt.Fprintf(stderr, "jidoka: cloned %d of %d repositories. Missing: %s\n", len(repos)-len(missing), len(repos), strings.Join(missing, ", "))
	return nil
}

// readableNamed is name as the run's list of repositories it may read has it,
// or why it is not one of them.
func readableNamed(name string, may, unreadable []string) (string, error) {
	repo, err := forge.ParseRepo(name)
	if err != nil {
		return "", err
	}
	same := func(listed string) bool { return strings.EqualFold(listed, repo.String()) }
	if index := slices.IndexFunc(may, same); index >= 0 {
		return may[index], nil
	}
	if slices.ContainsFunc(unreadable, same) {
		return "", fmt.Errorf("%s was left out of what this run may read: whoever the job acts for may not read it on the forge, or Jidoka got no token for it", repo)
	}
	if len(may) == 0 {
		return "", fmt.Errorf("%s is not a repository this run may read. It may read no other repository: only a run in a home repository reads the projects that name it", repo)
	}
	return "", fmt.Errorf("%s is not a repository this run may read. It may read: %s", repo, strings.Join(may, ", "))
}

// readFailures is why jidoka checkout --read could not clone each repository it
// has not cloned since, by name. No file, or one that is no such list, is none.
func readFailures(control string) (map[string]string, error) {
	reasons := map[string]string{}
	body, err := os.ReadFile(filepath.Join(control, runnerv1.ReadFailuresFile))
	if errors.Is(err, os.ErrNotExist) {
		return reasons, nil
	}
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(body, &reasons) != nil || reasons == nil {
		return map[string]string{}, nil
	}
	return reasons, nil
}

func writeReadFailures(control string, reasons map[string]string) error {
	path := filepath.Join(control, runnerv1.ReadFailuresFile)
	if len(reasons) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	body, err := json.Marshal(reasons)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o600)
}

// readReposPrompt tells an agent in a home repository of the projects it may
// read: where each clone is, how to get the others, which could not be cloned
// and which were left out, so its work can say what it could not see. It is
// empty for a run with none.
func readReposPrompt(control string) string {
	may, unreadable := readRepos()
	if len(may) == 0 && len(unreadable) == 0 {
		return ""
	}
	reasons, err := readFailures(control)
	if err != nil {
		reasons = map[string]string{}
	}
	var cloned, failed, rest []string
	for _, name := range may {
		directory := runnerv1.ReadDirectory(control, name)
		if _, err := os.Stat(filepath.Join(directory, ".git")); err == nil {
			cloned = append(cloned, fmt.Sprintf("- %s: %s", name, directory))
		} else if reason, ok := reasons[name]; ok {
			failed = append(failed, fmt.Sprintf("- %s: %s", name, firstLine(reason)))
		} else {
			rest = append(rest, name)
		}
	}
	lines := []string{"This repository is the home repository of other projects. You can read them and cannot change them."}
	if len(cloned) > 0 {
		lines = append(lines, "Cloned, each at the tip of its default branch without history:")
		lines = append(lines, cloned...)
	}
	if len(rest) > 0 {
		lines = append(lines, "Not cloned: "+strings.Join(rest, ", ")+". `jidoka checkout --read <repository>` clones one and prints its path.")
	}
	if len(failed) > 0 {
		lines = append(lines, "Could not be cloned. `jidoka checkout --read <repository>` tries again:")
		lines = append(lines, failed...)
	}
	if len(unreadable) > 0 {
		lines = append(lines, "Left out, because whoever the job acts for may not read them or Jidoka could not reach them: "+strings.Join(unreadable, ", ")+".")
	}
	if len(failed) > 0 || len(unreadable) > 0 {
		lines = append(lines, "Where your work depends on a project you could not read, say which it is.")
	}
	return strings.Join(lines, "\n")
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}
