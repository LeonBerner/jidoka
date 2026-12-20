package ship

import (
	"bytes"
	"context"
	"encoding/json"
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

// ScreenshotsDir is a folder in the control directory.
const ScreenshotsDir = "screenshots"

const (
	maxScreens          = 10
	maxScreenNameRunes  = 80
	maxScreenshotBytes  = 5 << 20
	screenshotsStageRef = "refs/heads/screenshots"
	// screensFile is the screens a screenshots ref shows, beside their
	// pictures, so a later run of the job can keep their "before".
	screensFile = "screens.json"
)

var (
	// A screenshot's name goes into a branch's tree and a URL as it is.
	screenshotFile = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,95}\.png$`)
	pngSignature   = []byte("\x89PNG\r\n\x1a\n")
)

// Screen is one screen a change touched. Light and Dark are file names in
// ScreenshotsDir, taken after the change. BeforeLight and BeforeDark, both or
// neither, are the screen at the commit the change starts from: a screen
// without them is new.
type Screen struct {
	Name        string `json:"name"`
	Light       string `json:"light"`
	Dark        string `json:"dark"`
	BeforeLight string `json:"before_light,omitempty"`
	BeforeDark  string `json:"before_dark,omitempty"`
}

func (screen Screen) files() []string {
	if screen.BeforeLight == "" {
		return []string{screen.Light, screen.Dark}
	}
	return []string{screen.Light, screen.Dark, screen.BeforeLight, screen.BeforeDark}
}

// shownScreen is a screen as the pull request shows it. NoBefore says why a
// screen that had a "before" shows without it.
type shownScreen struct {
	Screen
	NoBefore string
}

// ScreenshotsRef is the ref that holds a job's screenshots. It is not the
// job's branch, so a pull request shows the screenshots without carrying them
// in its diff. It is not a branch at all, so it stays out of branch lists and
// default clones. It is never deleted. It keeps the commit that a pull
// request's images link to from being collected after the pull request merged.
func ScreenshotsRef(jobID string) string {
	return "refs/jidoka/screenshots/" + jobID
}

type ScreenshotOptions struct {
	// Git runs git in the workspace, whose origin is the job's repository.
	Git Git
	// Log gets what git said when it failed. It can name the remote, so only
	// the step log gets it, never the pull request.
	Log     io.Writer
	Control string
	JobID   string
	// URL is where a reader of the repository sees a file in a commit.
	URL func(commit, file string) string
}

// AddScreenshots replaces what the job's screenshots ref held, but keeps its
// "before" of a screen that the route lists by the same name without one. So a
// later run of the job need not take it again. With no route.json, one that is
// not valid or one that lists no screens, the body stays as it is. AddRoute
// says what is wrong with the route.
//
// Screenshots never stop a pull request from opening. When they cannot be
// pushed, the section says why instead. A "before" that cannot be shown leaves
// its screen with the "after" alone.
func AddScreenshots(ctx context.Context, body string, options ScreenshotOptions) string {
	if options.Control == "" {
		return body
	}
	route, err := ReadRoute(options.Control)
	if err != nil || len(route.Screens) == 0 {
		return body
	}
	section := "## Screenshots\n\n"
	commit, shown, err := pushScreenshots(ctx, options, route.Screens)
	if err != nil {
		section += "The screenshots cannot be shown: " + clip(err.Error(), maxRouteNoteRunes) + "\n"
	} else {
		section += screenshotTable(shown, func(file string) string { return options.URL(commit, file) })
	}
	return appendSection(body, section)
}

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
		if (screen.BeforeLight == "") != (screen.BeforeDark == "") {
			return fmt.Errorf("route.json screen %d has a before_light or a before_dark without the other", i+1)
		}
		for _, file := range screen.files() {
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

// pushScreenshots force-pushes one commit with no parent. It builds the commit
// in a repository of its own, so the workspace's index and worktree stay as
// they are. Then it fetches the commit into the workspace to push it with the
// workspace's own credentials.
func pushScreenshots(ctx context.Context, options ScreenshotOptions, screens []Screen) (string, []shownScreen, error) {
	if options.JobID == "" {
		return "", nil, errors.New("the step has no job ID to name their ref after")
	}
	stage, err := os.MkdirTemp("", "jidoka-screenshots-")
	if err != nil {
		return "", nil, errors.New("there is no room to stage them")
	}
	defer os.RemoveAll(stage)
	listed := map[string]bool{}
	for _, screen := range screens {
		for _, file := range screen.files() {
			listed[file] = true
		}
	}
	earlier := earlierScreenshots(ctx, options)
	var shown []shownScreen
	var files []string
	for _, screen := range screens {
		for _, file := range []string{screen.Light, screen.Dark} {
			if err := stageScreenshot(filepath.Join(options.Control, ScreenshotsDir, file), filepath.Join(stage, file)); err != nil {
				return "", nil, fmt.Errorf("the screenshot %s %w", file, err)
			}
		}
		files = append(files, screen.Light, screen.Dark)
		show := shownScreen{Screen: screen}
		if screen.BeforeLight != "" {
			show = stageBefore(screen, stage, func(file, to string) error {
				return stageScreenshot(filepath.Join(options.Control, ScreenshotsDir, file), to)
			})
		} else if kept, ok := earlier.before(screen, listed); ok {
			show = stageBefore(kept, stage, earlier.stage)
		}
		if show.BeforeLight != "" {
			files = append(files, show.BeforeLight, show.BeforeDark)
		}
		shown = append(shown, show)
	}
	if err := writeScreens(filepath.Join(stage, screensFile), shown); err != nil {
		return "", nil, errors.New("there is no room to stage them")
	}
	git := loggedGit(options)
	ref := ScreenshotsRef(options.JobID)
	commit, err := screenshotsCommit(ctx, git, stage, append(files, screensFile), options.JobID)
	if err != nil {
		return "", nil, errors.New("git could not commit them")
	}
	if _, err := git(ctx, io.Discard, "push", "--quiet", "--force", "origin", commit+":"+ref); err != nil {
		return "", nil, fmt.Errorf("they could not be pushed to %s", ref)
	}
	return commit, shown, nil
}

// stageBefore stages a screen's "before", or leaves the screen without it and
// says why.
func stageBefore(screen Screen, stage string, take func(file, to string) error) shownScreen {
	for _, file := range []string{screen.BeforeLight, screen.BeforeDark} {
		if err := take(file, filepath.Join(stage, file)); err != nil {
			screen.BeforeLight, screen.BeforeDark = "", ""
			return shownScreen{Screen: screen, NoBefore: fmt.Sprintf("The screenshot %s %s.", file, err)}
		}
	}
	return shownScreen{Screen: screen}
}

func writeScreens(path string, shown []shownScreen) error {
	screens := make([]Screen, len(shown))
	for i, screen := range shown {
		screens[i] = screen.Screen
	}
	body, err := json.Marshal(screens)
	if err != nil {
		return err
	}
	return os.WriteFile(path, body, 0o644)
}

// earlier is what the job's screenshots ref held before this run, if anything.
type earlier struct {
	ctx     context.Context
	git     Git
	commit  string
	screens []Screen
}

// earlierScreenshots fetches what the job's screenshots ref holds. A ref that
// is not there, or holds what this code did not write, is no earlier run's.
func earlierScreenshots(ctx context.Context, options ScreenshotOptions) earlier {
	none := earlier{}
	if _, err := options.Git(ctx, io.Discard, "fetch", "--quiet", "--no-tags", "origin", ScreenshotsRef(options.JobID)); err != nil {
		return none
	}
	commit, err := gitOutput(ctx, options.Git, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if err != nil {
		return none
	}
	var body bytes.Buffer
	if _, err := options.Git(ctx, &body, "cat-file", "blob", commit+":"+screensFile); err != nil {
		return none
	}
	var screens []Screen
	decoder := json.NewDecoder(&body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&screens) != nil || checkScreens(screens) != nil {
		return none
	}
	return earlier{ctx: ctx, git: options.Git, commit: commit, screens: screens}
}

// before is the earlier "before" of a screen by the same name, unless this
// run's route lists one of its files for something else.
func (e earlier) before(screen Screen, listed map[string]bool) (Screen, bool) {
	for _, old := range e.screens {
		if old.Name != screen.Name || old.BeforeLight == "" || listed[old.BeforeLight] || listed[old.BeforeDark] {
			continue
		}
		screen.BeforeLight, screen.BeforeDark = old.BeforeLight, old.BeforeDark
		return screen, true
	}
	return screen, false
}

// stage copies a file of the earlier commit and checks it as it would one of
// this run's.
func (e earlier) stage(file, to string) error {
	var body bytes.Buffer
	if _, err := e.git(e.ctx, &body, "cat-file", "blob", e.commit+":"+file); err != nil {
		return errors.New("from an earlier run cannot be read")
	}
	if err := os.WriteFile(to, body.Bytes(), 0o600); err != nil {
		return errors.New("cannot be staged")
	}
	return stageScreenshot(to, to)
}

// screenshotsCommit commits files in stage, a folder that holds only them, as
// HEAD's author. Its message skips CI, since the commit holds no code to check.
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

func loggedGit(options ScreenshotOptions) Git {
	return func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
		stderr, err := options.Git(ctx, stdout, args...)
		if err != nil && options.Log != nil {
			fmt.Fprintf(options.Log, "jidoka: git %s: %s\n", args[0], firstLine(stderr, err))
		}
		return stderr, err
	}
}

// stageScreenshot copies the bytes it checked.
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

// screenshotTable pairs each screen's "before" and "after", one row for each
// color scheme.
func screenshotTable(screens []shownScreen, url func(file string) string) string {
	var table strings.Builder
	table.WriteString("| Screen | Before | After |\n| --- | --- | --- |\n")
	for _, screen := range screens {
		name := escapeMarkdown(screen.Name)
		for _, scheme := range []struct{ name, before, after string }{
			{"light", screen.BeforeLight, screen.Light},
			{"dark", screen.BeforeDark, screen.Dark},
		} {
			before := "New screen"
			switch {
			case scheme.before != "":
				before = fmt.Sprintf("![%s before, in %s](%s)", name, scheme.name, url(scheme.before))
			case screen.NoBefore != "":
				before = escapeMarkdown(screen.NoBefore)
			}
			fmt.Fprintf(&table, "| %s, %s | %s | ![%s after, in %s](%s) |\n",
				name, scheme.name, before, name, scheme.name, url(scheme.after))
		}
	}
	return table.String()
}

// escapeMarkdown escapes all ASCII punctuation, so Markdown reads all of text
// as text, in a table cell too.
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
