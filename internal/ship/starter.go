package ship

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/LeonBerner/jidoka/internal/forge"
)

// The zero Starter is nobody, whom nothing names.
type Starter struct {
	Login string
	// Email is the forge's no-reply address for the account.
	Email string
	// From is how they started the job, as it reads after their login, such as
	// "from the web app".
	From string
}

func (s Starter) Known() bool {
	return forge.ValidLogin(s.Login) && s.Email != "" && !strings.ContainsAny(s.Email, "<> \t\r\n\x00")
}

// AddJob ends the body with the job, and with who started it when that is known.
// The job is a link when Jidoka has a public URL.
func AddJob(body string, starter Starter, jobID, link string) string {
	if jobID == "" {
		return body
	}
	line := "Job " + jobID
	if linkable(jobID, link) {
		line = "Job [" + jobID + "](" + link + ")"
	}
	if starter.Known() {
		by := "Started by @" + starter.Login
		if starter.From != "" {
			by += " " + starter.From
		}
		line = by + " · " + line
	}
	return appendSection(body, line+"\n")
}

// creditStarter adds the starter as a co-author to the commits that the push
// would send. That changes nothing in them but their messages and so their IDs. It
// leaves out merges, commits committer did not make, such as someone else's that
// the branch took in, and those that name the starter already. A commit the
// forge has is never changed, so the push stays a fast-forward.
func creditStarter(ctx context.Context, options PushOptions, log io.Writer) error {
	git := options.Git
	listed, err := gitOutput(ctx, git, "rev-list", "--reverse", "--topo-order", "HEAD", "--not", "--remotes=origin")
	if err != nil {
		return err
	}
	commits := strings.Fields(listed)
	if len(commits) == 0 {
		return nil
	}
	head, err := gitOutput(ctx, git, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return err
	}
	stage, err := os.MkdirTemp("", "jidoka-credit-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	trailer := fmt.Sprintf("Co-authored-by: %s <%s>", options.Starter.Login, options.Starter.Email)
	rewritten := map[string]string{}
	for _, sha := range commits {
		var object strings.Builder
		if stderr, err := git(ctx, &object, "cat-file", "commit", sha); err != nil {
			return errors.New(firstLine(stderr, err))
		}
		credited, err := creditCommit(object.String(), trailer, options.Committer, rewritten)
		if err != nil {
			return fmt.Errorf("commit %s: %w", shortSHA(sha), err)
		}
		if credited == object.String() {
			continue
		}
		file := filepath.Join(stage, sha)
		if err := os.WriteFile(file, []byte(credited), 0o600); err != nil {
			return err
		}
		if rewritten[sha], err = gitOutput(ctx, git, "hash-object", "-t", "commit", "-w", "--no-filters", file); err != nil {
			return err
		}
	}
	if rewritten[head] == "" {
		return nil
	}
	if _, err := gitOutput(ctx, git, "update-ref", "-m", "jidoka push: credit "+options.Starter.Login, "HEAD", rewritten[head], head); err != nil {
		return err
	}
	fmt.Fprintf(log, "Credited %s on %s.\n", options.Starter.Login, plural(len(rewritten), "commit"))
	return nil
}

var errSigned = errors.New("it is signed, and a changed commit would lose its signature")

type commitFacts struct {
	parents      int
	ours, signed bool
}

// readCommit says what decides whether Push can change a commit. A commit is
// ours when committer made it.
func readCommit(headers, committer string) commitFacts {
	var facts commitFacts
	for line := range strings.SplitSeq(headers, "\n") {
		name, value, _ := strings.Cut(line, " ")
		switch name {
		case "parent":
			facts.parents++
		case "committer":
			facts.ours = committer != "" && strings.Contains(value, " <"+committer+"> ")
		case "gpgsig", "gpgsig-sha256":
			facts.signed = true
		}
	}
	return facts
}

func creditCommit(object, trailer, committer string, rewritten map[string]string) (string, error) {
	headers, message, _ := strings.Cut(object, "\n\n")
	facts := readCommit(headers, committer)
	lines := strings.Split(headers, "\n")
	moved := false
	for i, line := range lines {
		if parent, found := strings.CutPrefix(line, "parent "); found && rewritten[parent] != "" {
			lines[i], moved = "parent "+rewritten[parent], true
		}
	}
	if facts.ours && facts.parents < 2 {
		message = addTrailer(message, trailer)
	}
	credited := strings.Join(lines, "\n") + "\n\n" + message
	if !moved && credited == object {
		return object, nil
	}
	if facts.signed {
		return "", errSigned
	}
	return credited, nil
}

var trailerLine = regexp.MustCompile(`^[A-Za-z0-9-]+: \S`)

// addTrailer ends message with the trailer, in the trailers it ends with
// already when there are some. A message that has it stays as it is.
func addTrailer(message, trailer string) string {
	for line := range strings.Lines(message) {
		if strings.EqualFold(strings.TrimSpace(line), trailer) {
			return message
		}
	}
	text := strings.TrimRight(message, "\n")
	separator := "\n\n"
	if i := strings.LastIndex(text, "\n\n"); i >= 0 {
		separator = "\n"
		for line := range strings.Lines(text[i+2:]) {
			// A line that starts with a space goes on from the trailer before it.
			if !trailerLine.MatchString(line) && !strings.HasPrefix(line, " ") {
				separator = "\n\n"
			}
		}
	}
	return text + separator + trailer + "\n"
}

func plural(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", count, noun)
}
