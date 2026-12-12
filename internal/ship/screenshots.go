package ship

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// ScreenshotsDir is the folder in the control directory that holds the
// screenshots route.json lists.
const ScreenshotsDir = "screenshots"

const (
	maxScreens          = 10
	maxScreenNameRunes  = 80
	maxScreenshotBytes  = 5 << 20
	screenshotsStageRef = "refs/heads/screenshots"
)

var (
	// screenshotFile is the name a screenshot may have: a PNG right in
	// ScreenshotsDir. The name goes into a branch's tree and a URL as it is.
	screenshotFile = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,95}\.png$`)
	pngSignature   = []byte("\x89PNG\r\n\x1a\n")
)

// Screen is one screen a change touched, as the agent saw it: its name, and
// the file names in ScreenshotsDir of its screenshot in a light and in a dark
// color scheme.
type Screen struct {
	Name  string `json:"name"`
	Light string `json:"light"`
	Dark  string `json:"dark"`
}

// ScreenshotsRef is the ref that holds a job's screenshots. It is not the
// job's branch, so a pull request shows the screenshots without carrying them
// in its diff, and not a branch at all, so it stays out of branch lists and
// default clones. It is never deleted: it keeps the commit a pull request's
// images link to from being collected once the pull request has merged.
func ScreenshotsRef(jobID string) string {
	return "refs/jidoka/screenshots/" + jobID
}

// ScreenshotOptions says where AddScreenshots finds a run's screenshots and
// where it pushes them.
type ScreenshotOptions struct {
	// Git runs git in the workspace, whose origin is the job's repository.
	Git Git
	// Log gets what git said when it failed. It can name the remote, so only
	// the step log gets it, never the pull request.
	Log io.Writer
	// Control is the control directory, which holds route.json and
	// ScreenshotsDir.
	Control string
	// JobID names the branch the screenshots go to.
	JobID string
	// URL is where a reader of the repository sees a file in a commit.
	URL func(commit, file string) string
}

// AddScreenshots pushes the screenshots route.json lists to the job's
// screenshots branch, replacing what it held, and ends body with a
// Screenshots section that shows each screen in light and dark. With no
// route.json, one that is not valid or one that lists no screens, the body
// stays as it is, and AddRoute says what is wrong with the route. Screenshots
// never stop a pull request from opening: when they cannot be pushed, the
// section says why instead.
func AddScreenshots(ctx context.Context, body string, options ScreenshotOptions) string {
	if options.Control == "" {
		return body
	}
	route, err := ReadRoute(options.Control)
	if err != nil || len(route.Screens) == 0 {
		return body
	}
	section := "## Screenshots\n\n"
	commit, err := pushScreenshots(ctx, options, route.Screens)
	if err != nil {
		section += "The screenshots cannot be shown: " + clip(err.Error(), maxRouteNoteRunes) + "\n"
	} else {
		section += screenshotTable(route.Screens, func(file string) string { return options.URL(commit, file) })
	}
	return appendSection(body, section)
}

// checkScreens reports the first screen in route.json that a pull request
// cannot show.
func checkScreens(screens []Screen) error {
	if len(screens) > maxScreens {
		return fmt.Errorf("route.json lists more than %d screens", maxScreens)
	}
	seen := map[string]bool{}
	for i, screen := range screens {
		if screen.Name == "" {
			return fmt.Errorf("route.json screen %d has no name", i+1)
		}
		if utf8.RuneCountInString(screen.Name) > maxScreenNameRunes {
			return fmt.Errorf("route.json screen %d has a name longer than %d characters", i+1, maxScreenNameRunes)
		}
		for _, file := range []string{screen.Light, screen.Dark} {
			if !screenshotFile.MatchString(file) {
				return fmt.Errorf("route.json screen %d names the screenshot %q, which is not a PNG file name such as jobs-light.png", i+1, file)
			}
			if seen[file] {
				return fmt.Errorf("route.json names the screenshot %q twice", file)
			}
			seen[file] = true
		}
	}
	return nil
}

// pushScreenshots makes one commit, with no parent, of the screenshots and
// nothing else, force-pushes it to the job's screenshots ref and returns
// it. It builds the commit in a repository of its own, so the workspace's
// index and worktree stay as they are, and fetches it into the workspace to
// push it with the workspace's own credentials.
func pushScreenshots(ctx context.Context, options ScreenshotOptions, screens []Screen) (string, error) {
	if options.JobID == "" {
		return "", errors.New("the step has no job ID to name their ref after")
	}
	stage, err := os.MkdirTemp("", "jidoka-screenshots-")
	if err != nil {
		return "", errors.New("there is no room to stage them")
	}
	defer os.RemoveAll(stage)
	var files []string
	for _, screen := range screens {
		files = append(files, screen.Light, screen.Dark)
	}
	for _, file := range files {
		if err := stageScreenshot(filepath.Join(options.Control, ScreenshotsDir, file), filepath.Join(stage, file)); err != nil {
			return "", fmt.Errorf("the screenshot %s %w", file, err)
		}
	}
	git := loggedGit(options)
	ref := ScreenshotsRef(options.JobID)
	commit, err := screenshotsCommit(ctx, git, stage, files, options.JobID)
	if err != nil {
		return "", errors.New("git could not commit them")
	}
	if _, err := git(ctx, io.Discard, "push", "--quiet", "--force", "origin", commit+":"+ref); err != nil {
		return "", fmt.Errorf("they could not be pushed to %s", ref)
	}
	return commit, nil
}

// screenshotsCommit commits files in stage, a folder that holds only them, as
// HEAD's author, and fetches the commit into the workspace. Its message skips
// CI, since the commit holds no code to check.
func screenshotsCommit(ctx context.Context, git Git, stage string, files []string, jobID string) (string, error) {
	if _, err := gitOutput(ctx, git, "init", "--quiet", stage); err != nil {
		return "", err
	}
	if _, err := gitOutput(ctx, git, append([]string{"-C", stage, "add", "--"}, files...)...); err != nil {
		return "", err
	}
	tree, err := gitOutput(ctx, git, "-C", stage, "write-tree")
	if err != nil {
		return "", err
	}
	author, err := gitOutput(ctx, git, "log", "-1", "--format=%an%x00%ae", "HEAD")
	if err != nil {
		return "", err
	}
	name, email, _ := strings.Cut(author, "\x00")
	commit, err := gitOutput(ctx, git, "-C", stage, "-c", "user.name="+name, "-c", "user.email="+email,
		"commit-tree", "--no-gpg-sign", tree, "-m", "Screenshots for job "+jobID+" [skip ci]")
	if err != nil {
		return "", err
	}
	if _, err := gitOutput(ctx, git, "-C", stage, "update-ref", screenshotsStageRef, commit); err != nil {
		return "", err
	}
	if _, err := gitOutput(ctx, git, "fetch", "--quiet", "--no-tags", stage, screenshotsStageRef); err != nil {
		return "", err
	}
	return commit, nil
}

// loggedGit is options.Git, writing what git said when it failed to
// options.Log.
func loggedGit(options ScreenshotOptions) Git {
	return func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
		stderr, err := options.Git(ctx, stdout, args...)
		if err != nil && options.Log != nil {
			fmt.Fprintf(options.Log, "jidoka: git %s: %s\n", args[0], firstLine(stderr, err))
		}
		return stderr, err
	}
}

// stageScreenshot copies the screenshot at from to to once it has checked
// that from is a regular file, no larger than maxScreenshotBytes, that holds
// a PNG. It copies the bytes it checked.
func stageScreenshot(from, to string) error {
	info, err := os.Lstat(from)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("is missing")
	case err != nil:
		return errors.New("cannot be read")
	case !info.Mode().IsRegular():
		return errors.New("is not a regular file")
	case info.Size() > maxScreenshotBytes:
		return fmt.Errorf("is larger than %d MiB", maxScreenshotBytes>>20)
	}
	body, err := os.ReadFile(from)
	if err != nil {
		return errors.New("cannot be read")
	}
	if !bytes.HasPrefix(body, pngSignature) {
		return errors.New("is not a PNG")
	}
	if err := os.WriteFile(to, body, 0o644); err != nil {
		return errors.New("cannot be staged")
	}
	return nil
}

// screenshotTable is a Markdown table with a row for each screen: its name,
// then its light and dark screenshots.
func screenshotTable(screens []Screen, url func(file string) string) string {
	var table strings.Builder
	table.WriteString("| Screen | Light | Dark |\n| --- | --- | --- |\n")
	for _, screen := range screens {
		name := escapeMarkdown(screen.Name)
		fmt.Fprintf(&table, "| %s | ![%s in light](%s) | ![%s in dark](%s) |\n",
			name, name, url(screen.Light), name, url(screen.Dark))
	}
	return table.String()
}

// escapeMarkdown is text with a backslash before each ASCII punctuation
// character, so Markdown reads all of it as text, in a table cell too.
func escapeMarkdown(text string) string {
	var escaped strings.Builder
	for _, r := range text {
		if r < utf8.RuneSelf && strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", r) {
			escaped.WriteByte('\\')
		}
		escaped.WriteRune(r)
	}
	return escaped.String()
}
