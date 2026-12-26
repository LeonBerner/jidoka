package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

const (
	// maxBlameCommits is how many commits FindJobsByCommit takes in one call.
	maxBlameCommits = 100
	// maxPrintedRequest is how many lines of a request the text output shows.
	maxPrintedRequest = 8
)

// blameCallTimeout is long, because Forgejo can need many reads to find the pull
// request of an old commit.
var blameCallTimeout = 2 * time.Minute

func newBlameCommand(options *commandOptions) *cobra.Command {
	var server serverFlags
	var repository string
	var ranges []string
	var asJSON bool
	command := &cobra.Command{
		Use:   "blame FILE",
		Short: "Find the job that brought in each line of a file",
		Long: "Say which job each line of a file came from, and why that job ran. The command runs git blame in the clone " +
			"that holds the file. It then asks the control plane which jobs' pull requests brought those commits in. For " +
			"each job it prints the request, who started the job, the pull request, the agents that ran, the route and the " +
			"cost.\n\n" +
			"The answer names the job whose pull request brought the line in. People can push to that pull request too, so " +
			"the answer does not say that an agent wrote the line. \"No job found\" does not say that a person wrote it.\n\n" +
			"The command needs the full history of the clone, and it needs the commits to be on the forge. The repository " +
			"is the one that origin names, or --repo. In the clone of a fork, name the repository that has the jobs.",
		Example: "  tsune blame internal/upload/retry.go\n" +
			"  tsune blame -L 40,60 internal/upload/retry.go\n" +
			"  tsune blame --json -L 40,60 internal/upload/retry.go",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			clone := blameClone{directory: filepath.Dir(args[0]), file: filepath.Base(args[0])}
			lines, err := clone.blame(command.Context(), ranges)
			if err != nil {
				return err
			}
			repo, err := clone.repository(command.Context(), repository)
			if err != nil {
				return err
			}
			answer, err := findBlamedJobs(command.Context(), options, server, repo, lines)
			if err != nil {
				return err
			}
			return printAnswer(options.stdout, asJSON, blameAsJSON(repo, args[0], lines, answer), func(out io.Writer) { printBlame(out, lines, answer) })
		},
	}
	command.Flags().StringArrayVarP(&ranges, "lines", "L", nil, "only these lines, in a form that git blame -L takes, such as 40,60. Can be repeated")
	addJSONFlag(command, &asJSON)
	command.Flags().StringVar(&repository, "repo", "", "the repository as owner/name, or host/owner/name (default: the one that origin names)")
	server.add(command, "API token that can read")
	return command
}

type blameClone struct{ directory, file string }

func (c blameClone) git(ctx context.Context, args ...string) (string, error) {
	var out bytes.Buffer
	stderr, err := runGit(ctx, &out, append([]string{"-C", c.directory}, args...)...)
	if err != nil && ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		kind := failed
		if _, ran := errors.AsType[*exec.ExitError](err); ran {
			kind = usage
		}
		return "", &failure{kind: kind, err: errors.New(strings.TrimSpace(stderr + " " + err.Error()))}
	}
	return out.String(), nil
}

// blamedLines are lines in a row that one commit wrote last. The commit is
// empty for lines that nobody committed yet.
type blamedLines struct {
	start, end int
	commit     string
}

func (c blameClone) blame(ctx context.Context, ranges []string) ([]blamedLines, error) {
	// In a shallow clone, git blames the oldest commit that it has for every
	// older line.
	shallow, err := c.git(ctx, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return nil, fmt.Errorf("find the clone that holds %s: %w", c.file, err)
	}
	if strings.TrimSpace(shallow) == "true" {
		return nil, wrongUse(errors.New("this clone is shallow, so git cannot tell which commit wrote a line; run git fetch --unshallow first"))
	}
	args := []string{"blame", "--porcelain"}
	for _, lines := range ranges {
		args = append(args, "-L"+lines)
	}
	out, err := c.git(ctx, append(args, "--", c.file)...)
	if err != nil {
		return nil, fmt.Errorf("git blame: %w", err)
	}
	return parseBlame(out), nil
}

var blameHeader = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64}) [0-9]+ ([0-9]+)( [0-9]+)?$`)

// parseBlame reads the porcelain format. Each line has a header with the commit,
// then what git says about the commit. The text of the line follows a tab.
func parseBlame(porcelain string) []blamedLines {
	var found []blamedLines
	inHeader := true
	for line := range strings.SplitSeq(porcelain, "\n") {
		if strings.HasPrefix(line, "\t") {
			inHeader = true
			continue
		}
		header := blameHeader.FindStringSubmatch(line)
		if !inHeader || header == nil {
			continue
		}
		inHeader = false
		number, _ := strconv.Atoi(header[2])
		commit := header[1]
		if strings.Trim(commit, "0") == "" {
			commit = ""
		}
		if last := len(found) - 1; last >= 0 && found[last].commit == commit && found[last].end == number-1 {
			found[last].end = number
			continue
		}
		found = append(found, blamedLines{start: number, end: number, commit: commit})
	}
	return found
}

func (c blameClone) repository(ctx context.Context, named string) (forge.RepoRef, error) {
	if named != "" {
		repo, err := forge.ParseRepo(named)
		if err != nil {
			return forge.RepoRef{}, wrongUse(err)
		}
		return repo, nil
	}
	return originRepository(ctx, c.directory)
}

func originRepository(ctx context.Context, directory string) (forge.RepoRef, error) {
	origin, err := blameClone{directory: directory}.git(ctx, "remote", "get-url", "origin")
	if ctx.Err() != nil {
		return forge.RepoRef{}, ctx.Err()
	}
	if err != nil {
		return forge.RepoRef{}, wrongUse(errors.New("this directory is not a clone with a remote named origin; name the repository with --repo"))
	}
	repo, err := remoteRepo(strings.TrimSpace(origin))
	if err != nil {
		// The URL can hold a password, so the error does not show it.
		return forge.RepoRef{}, wrongUse(errors.New("origin does not name a repository on a forge; name the repository with --repo"))
	}
	return repo, nil
}

// remoteRepo reads the repository from a remote URL, in the forms that git
// takes: https, ssh and user@host:path.
func remoteRepo(remote string) (forge.RepoRef, error) {
	if !strings.Contains(remote, "://") {
		host, path, ok := strings.Cut(remote, ":")
		if !ok || strings.Contains(host, "/") {
			return forge.RepoRef{}, errors.New("not a remote URL")
		}
		return forge.ParseRepo("https://" + host[strings.LastIndex(host, "@")+1:] + "/" + strings.TrimPrefix(path, "/"))
	}
	parsed, err := url.Parse(remote)
	if err != nil {
		return forge.RepoRef{}, errors.New("not a remote URL")
	}
	switch parsed.Scheme {
	case "http", "https":
		return forge.ParseRepo("https://" + parsed.Host + parsed.Path)
	case "ssh", "git+ssh":
		// The port is the one of ssh, which says nothing about the forge.
		return forge.ParseRepo("https://" + parsed.Hostname() + parsed.Path)
	}
	return forge.RepoRef{}, errors.New("not a remote URL")
}

// blameAnswer has the jobs by ID and the pull requests by commit.
type blameAnswer struct {
	jobs  map[string]*tsunev1.FoundJob
	pulls map[string][]*tsunev1.JobPullRequest
}

func findBlamedJobs(ctx context.Context, options *commandOptions, server serverFlags, repo forge.RepoRef, lines []blamedLines) (blameAnswer, error) {
	answer := blameAnswer{jobs: map[string]*tsunev1.FoundJob{}, pulls: map[string][]*tsunev1.JobPullRequest{}}
	var commits []string
	for _, each := range lines {
		if each.commit != "" && !slices.Contains(commits, each.commit) {
			commits = append(commits, each.commit)
		}
	}
	if len(commits) == 0 {
		return answer, nil
	}
	plane, err := dialControlPlane(ctx, options, server, anyRevision)
	if err != nil {
		return blameAnswer{}, err
	}
	client := newClient(plane, blameCallTimeout, tsunev1connect.NewJobServiceClient)
	for batch := range slices.Chunk(commits, maxBlameCommits) {
		response, err := client.FindJobsByCommit(ctx, connect.NewRequest(&tsunev1.FindJobsByCommitRequest{Repository: repo.String(), Commits: batch}))
		if err != nil {
			return blameAnswer{}, fmt.Errorf("find the jobs of %s: %w", repo, err)
		}
		for _, found := range response.Msg.Commits {
			answer.pulls[found.Commit] = found.PullRequests
		}
		for _, job := range response.Msg.Jobs {
			answer.jobs[job.GetJob().GetId()] = job
		}
	}
	return answer, nil
}

func (a blameAnswer) says(lines blamedLines) string {
	if lines.commit == "" {
		return "not committed yet"
	}
	var jobs []string
	for _, pull := range a.pulls[lines.commit] {
		jobs = append(jobs, fmt.Sprintf("%s  #%d  %s", termtext.OneLine(pull.JobId), pull.Number, termtext.OneLine(a.jobs[pull.JobId].GetJob().GetTitle())))
	}
	if len(jobs) == 0 {
		return "no job found"
	}
	return strings.Join(jobs, ", ")
}

func printBlame(out io.Writer, lines []blamedLines, answer blameAnswer) {
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	var named []*tsunev1.JobPullRequest
	for i := 0; i < len(lines); {
		says, end := answer.says(lines[i]), i
		for end+1 < len(lines) && lines[end+1].start == lines[end].end+1 && answer.says(lines[end+1]) == says {
			end++
		}
		span := strconv.Itoa(lines[i].start)
		if last := lines[end].end; last > lines[i].start {
			span += "-" + strconv.Itoa(last)
		}
		fmt.Fprintf(table, "%s\t%s\n", span, says)
		for _, each := range lines[i : end+1] {
			for _, pull := range answer.pulls[each.commit] {
				if !slices.ContainsFunc(named, func(other *tsunev1.JobPullRequest) bool { return proto.Equal(other, pull) }) {
					named = append(named, pull)
				}
			}
		}
		i = end + 1
	}
	_ = table.Flush()
	for _, pull := range named {
		if job := answer.jobs[pull.JobId]; job != nil {
			printBlamedJob(out, job, pull)
		}
	}
}

func printBlamedJob(out io.Writer, found *tsunev1.FoundJob, pull *tsunev1.JobPullRequest) {
	job := found.Job
	fmt.Fprintf(out, "\n%s\n", termtext.OneLine(job.GetId()))
	field := func(name, value string) {
		if value != "" {
			fmt.Fprintf(out, "  %-14s%s\n", name+":", value)
		}
	}
	field("Link", termtext.OneLine(found.Url))
	field("Pull request", termtext.OneLine(pull.Url))
	started := termtext.OneLine(job.GetCreatedBy())
	if at := job.GetCreatedAt(); at != nil {
		started = strings.TrimSpace(started + " on " + at.AsTime().Format(time.DateOnly))
	}
	field("Started by", started)
	field("Pipeline", termtext.OneLine(job.GetPipeline()))
	var agents []string
	for _, agent := range found.Agents {
		if ran := termtext.OneLine(strings.TrimSpace(agent.Options.GetHarness() + " " + agent.Options.GetModel())); !slices.Contains(agents, ran) {
			agents = append(agents, ran)
		}
	}
	field("Agents", strings.Join(agents, ", "))
	if route := found.Route; route != nil {
		title := route.PlaybookTitle
		if title == "" {
			title = route.Playbook
		}
		if route.Reason != "" {
			title += ": " + route.Reason
		}
		field("Route", termtext.OneLine(title))
	}
	if found.CostUsd != nil {
		field("Cost", fmt.Sprintf("$%.2f", *found.CostUsd))
	}
	request := strings.Split(strings.TrimSpace(found.Request), "\n")
	more := len(request) > maxPrintedRequest
	fmt.Fprintln(out, "  Request:")
	for _, line := range request[:min(len(request), maxPrintedRequest)] {
		fmt.Fprintln(out, strings.TrimRight("    "+termtext.OneLine(line), " "))
	}
	if more {
		fmt.Fprintln(out, "    … (--json prints more)")
	}
}

type blameJSON struct {
	Repository string           `json:"repository"`
	File       string           `json:"file"`
	Lines      []blameLinesJSON `json:"lines"`
	Jobs       []apiMessage     `json:"jobs"`
}

type blameLinesJSON struct {
	Start int `json:"start"`
	End   int `json:"end"`
	// Commit is null for lines that nobody committed yet.
	Commit       *string      `json:"commit"`
	PullRequests []apiMessage `json:"pullRequests"`
}

func blameAsJSON(repo forge.RepoRef, file string, lines []blamedLines, answer blameAnswer) blameJSON {
	printed := blameJSON{Repository: repo.String(), File: file, Lines: []blameLinesJSON{}, Jobs: []apiMessage{}}
	seen := map[string]bool{}
	for _, each := range lines {
		line := blameLinesJSON{Start: each.start, End: each.end, PullRequests: []apiMessage{}}
		if each.commit != "" {
			line.Commit = &each.commit
		}
		for _, pull := range answer.pulls[each.commit] {
			line.PullRequests = append(line.PullRequests, apiMessage{pull})
			if job := answer.jobs[pull.JobId]; job != nil && !seen[pull.JobId] {
				seen[pull.JobId] = true
				printed.Jobs = append(printed.Jobs, apiMessage{job})
			}
		}
		printed.Lines = append(printed.Lines, line)
	}
	return printed
}
