package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/forge"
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
	var serverURL, token, repository string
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
			answer, err := findBlamedJobs(command.Context(), options, serverURL, token, repo, lines)
			if err != nil {
				return err
			}
			if asJSON {
				return printBlameJSON(options.stdout, repo, args[0], lines, answer)
			}
			printBlame(options.stdout, lines, answer)
			return nil
		},
	}
	command.Flags().StringArrayVarP(&ranges, "lines", "L", nil, "only these lines, in a form that git blame -L takes, such as 40,60. Can be repeated")
	command.Flags().BoolVar(&asJSON, "json", false, "print the answer as JSON")
	command.Flags().StringVar(&repository, "repo", "", "the repository as owner/name, or host/owner/name (default: the one that origin names)")
	command.Flags().StringVar(&serverURL, "url", "", "control plane URL (default $TSUNE_URL or the control plane that runs from ~/.tsune or from the directory of --config)")
	command.Flags().StringVar(&token, "token", "", "API token that can read (default $TSUNE_TOKEN or the token in state/commands.token)")
	return command
}

type blameClone struct{ directory, file string }

func (c blameClone) git(ctx context.Context, args ...string) (string, error) {
	var out bytes.Buffer
	stderr, err := runGit(ctx, &out, append([]string{"-C", c.directory}, args...)...)
	if err != nil {
		return "", errors.New(strings.TrimSpace(stderr + " " + err.Error()))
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
		return nil, errors.New("this clone is shallow, so git cannot tell which commit wrote a line; run git fetch --unshallow first")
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
		return forge.ParseRepo(named)
	}
	origin, err := c.git(ctx, "remote", "get-url", "origin")
	if err != nil {
		return forge.RepoRef{}, errors.New("the clone has no remote named origin; name the repository with --repo")
	}
	repo, err := remoteRepo(strings.TrimSpace(origin))
	if err != nil {
		// The URL can hold a password, so the error does not show it.
		return forge.RepoRef{}, errors.New("origin does not name a repository on a forge; name the repository with --repo")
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

func findBlamedJobs(ctx context.Context, options *commandOptions, serverURL, token string, repo forge.RepoRef, lines []blamedLines) (blameAnswer, error) {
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
	plane, err := dialControlPlane(ctx, options, serverURL, token)
	if err != nil {
		return blameAnswer{}, err
	}
	client := tsunev1connect.NewJobServiceClient(&http.Client{Timeout: blameCallTimeout}, plane.url+"/api")
	for batch := range slices.Chunk(commits, maxBlameCommits) {
		request := connect.NewRequest(&tsunev1.FindJobsByCommitRequest{Repository: repo.String(), Commits: batch})
		plane.authorize(request)
		response, err := client.FindJobsByCommit(ctx, request)
		if err != nil {
			return blameAnswer{}, fmt.Errorf("find the jobs of %s: %w", repo, plane.failed(err))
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
		jobs = append(jobs, fmt.Sprintf("%s  #%d  %s", pull.JobId, pull.Number, oneLine(a.jobs[pull.JobId].GetJob().GetTitle())))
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
	fmt.Fprintf(out, "\n%s\n", job.GetId())
	field := func(name, value string) {
		if value != "" {
			fmt.Fprintf(out, "  %-14s%s\n", name+":", value)
		}
	}
	field("Link", oneLine(found.Url))
	field("Pull request", oneLine(pull.Url))
	started := oneLine(job.GetCreatedBy())
	if at := job.GetCreatedAt(); at != nil {
		started = strings.TrimSpace(started + " on " + at.AsTime().Format(time.DateOnly))
	}
	field("Started by", started)
	field("Pipeline", oneLine(job.GetPipeline()))
	var agents []string
	for _, agent := range found.Agents {
		if ran := oneLine(strings.TrimSpace(agent.Options.GetHarness() + " " + agent.Options.GetModel())); !slices.Contains(agents, ran) {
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
		field("Route", oneLine(title))
	}
	if found.CostUsd != nil {
		field("Cost", fmt.Sprintf("$%.2f", *found.CostUsd))
	}
	request := strings.Split(strings.TrimSpace(found.Request), "\n")
	more := len(request) > maxPrintedRequest
	fmt.Fprintln(out, "  Request:")
	for _, line := range request[:min(len(request), maxPrintedRequest)] {
		fmt.Fprintln(out, strings.TrimRight("    "+oneLine(line), " "))
	}
	if more {
		fmt.Fprintln(out, "    … (--json prints more)")
	}
}

// oneLine keeps text of an issue or an agent from moving the cursor of the
// terminal.
func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, text)
}

type blameJSON struct {
	Repository string            `json:"repository"`
	File       string            `json:"file"`
	Lines      []blameLinesJSON  `json:"lines"`
	Jobs       []json.RawMessage `json:"jobs"`
}

type blameLinesJSON struct {
	Start int `json:"start"`
	End   int `json:"end"`
	// Commit is null for lines that nobody committed yet.
	Commit       *string           `json:"commit"`
	PullRequests []json.RawMessage `json:"pullRequests"`
}

// printBlameJSON prints a job and a pull request as the API sends them.
func printBlameJSON(out io.Writer, repo forge.RepoRef, file string, lines []blamedLines, answer blameAnswer) error {
	printed := blameJSON{Repository: repo.String(), File: file, Lines: []blameLinesJSON{}, Jobs: []json.RawMessage{}}
	seen := map[string]bool{}
	for _, each := range lines {
		line := blameLinesJSON{Start: each.start, End: each.end, PullRequests: []json.RawMessage{}}
		if each.commit != "" {
			line.Commit = &each.commit
		}
		for _, pull := range answer.pulls[each.commit] {
			body, err := protojson.Marshal(pull)
			if err != nil {
				return err
			}
			line.PullRequests = append(line.PullRequests, body)
			if job := answer.jobs[pull.JobId]; job != nil && !seen[pull.JobId] {
				seen[pull.JobId] = true
				if body, err = protojson.Marshal(job); err != nil {
					return err
				}
				printed.Jobs = append(printed.Jobs, body)
			}
		}
		printed.Lines = append(printed.Lines, line)
	}
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	return encoder.Encode(printed)
}
