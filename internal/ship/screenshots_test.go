package ship

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const jobsRoute = `{"playbook":"frontend","reason":"The board needs a retry count.","screens":[{"name":"Jobs board","light":"jobs-light.png","dark":"jobs-dark.png"}]}`

// workspaceGit runs real git in dir, as jidoka pr open does in the workspace.
func workspaceGit(dir string) Git {
	return func(ctx context.Context, stdout io.Writer, args ...string) (string, error) {
		var stderr bytes.Buffer
		command := exec.CommandContext(ctx, "git", args...)
		command.Dir = dir
		command.Stdout, command.Stderr = stdout, &stderr
		err := command.Run()
		return stderr.String(), err
	}
}

// screenshotJob makes an origin, a workspace cloned from it on the job's
// branch with one commit, and a control directory with route and a PNG for
// each of files.
func screenshotJob(t *testing.T, route string, files ...string) (origin, workspace, control string) {
	t.Helper()
	root := t.TempDir()
	origin, workspace, control = filepath.Join(root, "origin.git"), filepath.Join(root, "workspace"), filepath.Join(root, "control")
	run(t, root, "init", "--quiet", "--bare", origin)
	run(t, root, "clone", "--quiet", origin, workspace)
	run(t, workspace, "checkout", "--quiet", "-b", "jidoka/j_1")
	write(t, filepath.Join(workspace, "app.css"), "body {}\n")
	run(t, workspace, "add", ".")
	run(t, workspace, "commit", "--quiet", "-m", "Show retry counts")
	if err := os.MkdirAll(filepath.Join(control, ScreenshotsDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if route != "" {
		write(t, filepath.Join(control, RouteFile), route)
	}
	for _, file := range files {
		write(t, filepath.Join(control, ScreenshotsDir, file), string(pngSignature)+file)
	}
	return origin, workspace, control
}

func addScreenshots(t *testing.T, workspace, control string, log io.Writer) string {
	t.Helper()
	return AddScreenshots(t.Context(), "## Summary\n\nShows retry counts.\n", ScreenshotOptions{
		Git:     workspaceGit(workspace),
		Log:     log,
		Control: control,
		JobID:   "j_1",
		URL:     func(commit, file string) string { return "https://forge.test/raw/" + commit + "/" + file },
	})
}

// The pull request shows each screen in light and dark from a ref of the
// job's own, which holds the screenshots and nothing else and is no branch,
// and the workspace's change stays as it was.
func TestAPullRequestShowsTheScreenshotsTheRouteLists(t *testing.T) {
	origin, workspace, control := screenshotJob(t, jobsRoute, "jobs-light.png", "jobs-dark.png")
	body := addScreenshots(t, workspace, control, io.Discard)

	commit := run(t, origin, "rev-parse", "refs/jidoka/screenshots/j_1")
	want := "## Summary\n\nShows retry counts.\n\n## Screenshots\n\n| Screen | Light | Dark |\n| --- | --- | --- |\n" +
		"| Jobs board | ![Jobs board in light](https://forge.test/raw/" + commit + "/jobs-light.png) | ![Jobs board in dark](https://forge.test/raw/" + commit + "/jobs-dark.png) |\n"
	if body != want {
		t.Fatalf("body =\n%s\nwant\n%s", body, want)
	}
	if files := run(t, origin, "ls-tree", "--name-only", commit); files != "jobs-dark.png\njobs-light.png" {
		t.Fatalf("the ref holds %q", files)
	}
	if branches := run(t, origin, "branch", "--contains", commit); branches != "" {
		t.Fatalf("the screenshots are on the branches %q", branches)
	}
	if light := run(t, origin, "cat-file", "blob", commit+":jobs-light.png"); light != string(pngSignature)+"jobs-light.png" {
		t.Fatalf("jobs-light.png holds %q", light)
	}
	if parents := run(t, origin, "rev-list", "--parents", "-n1", commit); parents != commit {
		t.Fatalf("the screenshots commit has parents: %s", parents)
	}
	if message := run(t, origin, "log", "-1", "--format=%s", commit); !strings.Contains(message, "[skip ci]") {
		t.Fatalf("message = %q, want it to skip CI", message)
	}
	if status := run(t, workspace, "status", "--porcelain"); status != "" {
		t.Fatalf("the workspace changed:\n%s", status)
	}
	if files := run(t, workspace, "ls-files"); files != "app.css" {
		t.Fatalf("the workspace's index holds %q", files)
	}
}

// A later run replaces what the ref held, so its pull request shows the
// screenshots it took.
func TestScreenshotsReplaceTheOnesAnEarlierRunPushed(t *testing.T) {
	origin, workspace, control := screenshotJob(t, jobsRoute, "jobs-light.png", "jobs-dark.png")
	addScreenshots(t, workspace, control, io.Discard)
	first := run(t, origin, "rev-parse", "refs/jidoka/screenshots/j_1")
	write(t, filepath.Join(control, ScreenshotsDir, "jobs-dark.png"), string(pngSignature)+"darker")

	body := addScreenshots(t, workspace, control, io.Discard)
	second := run(t, origin, "rev-parse", "refs/jidoka/screenshots/j_1")
	if second == first || !strings.Contains(body, second+"/jobs-dark.png") {
		t.Fatalf("first = %s, second = %s, body:\n%s", first, second, body)
	}
	if dark := run(t, origin, "cat-file", "blob", second+":jobs-dark.png"); dark != string(pngSignature)+"darker" {
		t.Fatalf("jobs-dark.png holds %q", dark)
	}
}

// Screenshots that cannot be shown leave the pull request to open with the
// reason in their place, and push nothing. The reason never names the
// control directory or the remote, which only the step log sees.
func TestScreenshotsThatCannotBeShownSayWhy(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup func(t *testing.T, origin, control string)
		jobID string
		want  string
	}{
		{name: "missing", setup: func(t *testing.T, _, control string) {
			os.Remove(filepath.Join(control, ScreenshotsDir, "jobs-dark.png"))
		}, want: "the screenshot jobs-dark.png is missing"},
		{name: "not a PNG", setup: func(t *testing.T, _, control string) {
			write(t, filepath.Join(control, ScreenshotsDir, "jobs-dark.png"), "<svg/>")
		}, want: "the screenshot jobs-dark.png is not a PNG"},
		{name: "a link", setup: func(t *testing.T, _, control string) {
			path := filepath.Join(control, ScreenshotsDir, "jobs-dark.png")
			os.Remove(path)
			if err := os.Symlink(filepath.Join(control, RouteFile), path); err != nil {
				t.Fatal(err)
			}
		}, want: "the screenshot jobs-dark.png is not a regular file"},
		{name: "too large", setup: func(t *testing.T, _, control string) {
			write(t, filepath.Join(control, ScreenshotsDir, "jobs-dark.png"), string(pngSignature)+strings.Repeat("x", maxScreenshotBytes))
		}, want: "the screenshot jobs-dark.png is larger than 5 MiB"},
		{name: "no job", jobID: "-", want: "the step has no job ID to name their ref after"},
		{name: "rejected", setup: func(t *testing.T, origin, _ string) {
			hook := filepath.Join(origin, "hooks", "pre-receive")
			if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'no screenshots here' >&2\nexit 1\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, want: "they could not be pushed to refs/jidoka/screenshots/j_1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			origin, workspace, control := screenshotJob(t, jobsRoute, "jobs-light.png", "jobs-dark.png")
			if test.setup != nil {
				test.setup(t, origin, control)
			}
			jobID := "j_1"
			if test.jobID == "-" {
				jobID = ""
			}
			var log bytes.Buffer
			body := AddScreenshots(t.Context(), "Shows retry counts.", ScreenshotOptions{
				Git: workspaceGit(workspace), Log: &log, Control: control, JobID: jobID,
				URL: func(commit, file string) string { return commit + "/" + file },
			})
			want := "Shows retry counts.\n\n## Screenshots\n\nThe screenshots cannot be shown: " + test.want + "\n"
			if body != want {
				t.Fatalf("body =\n%s\nwant\n%s", body, want)
			}
			if refs := run(t, origin, "for-each-ref", "refs/jidoka"); refs != "" {
				t.Fatalf("pushed %q", refs)
			}
			if test.name == "rejected" && !strings.Contains(log.String(), "no screenshots here") {
				t.Fatalf("log = %q, want what the remote said", log.String())
			}
		})
	}
}

// A route with no screens, an invalid route or none at all leaves the body
// as it is and calls no git.
func TestABodyWithoutScreensStaysAsItIs(t *testing.T) {
	for name, route := range map[string]string{
		"no route":   "",
		"no screens": `{"playbook":"bug-fix","reason":"The export dropped its last row."}`,
		"invalid":    `{"playbook":"frontend","reason":"r","screens":[{"name":"Jobs","light":"../jobs.png","dark":"jobs-dark.png"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			control := t.TempDir()
			if route != "" {
				write(t, filepath.Join(control, RouteFile), route)
			}
			var calls []string
			body := AddScreenshots(t.Context(), "Body", ScreenshotOptions{Git: fakeGit("", nil, &calls), Control: control, JobID: "j_1"})
			if body != "Body" || len(calls) != 0 {
				t.Fatalf("body = %q, calls = %v", body, calls)
			}
		})
	}
}

func TestRouteScreensMustBeScreenshotsAPullRequestCanShow(t *testing.T) {
	screen := func(name, light, dark string) string {
		return `{"name":"` + name + `","light":"` + light + `","dark":"` + dark + `"}`
	}
	many := strings.Repeat(screen("S", "a-light.png", "a-dark.png")+",", maxScreens) + screen("S", "b-light.png", "b-dark.png")
	for _, test := range []struct{ screens, want string }{
		{screen("", "a-light.png", "a-dark.png"), "route.json screen 1 has no name"},
		{screen(strings.Repeat("n", maxScreenNameRunes+1), "a-light.png", "a-dark.png"), "route.json screen 1 has a name longer than 80 characters"},
		{screen("Jobs", "../jobs.png", "a-dark.png"), `route.json screen 1 names the screenshot "../jobs.png", which is not a PNG file name such as jobs-light.png`},
		{screen("Jobs", "shots/jobs.png", "a-dark.png"), `route.json screen 1 names the screenshot "shots/jobs.png", which is not a PNG file name such as jobs-light.png`},
		{screen("Jobs", "jobs.jpg", "a-dark.png"), `route.json screen 1 names the screenshot "jobs.jpg", which is not a PNG file name such as jobs-light.png`},
		{screen("Jobs", "a-light.png", ""), `route.json screen 1 names the screenshot "", which is not a PNG file name such as jobs-light.png`},
		{screen("Jobs", "a.png", "b.png") + "," + screen("Runs", "c.png", "a.png"), `route.json names the screenshot "a.png" twice`},
		{many, "route.json lists more than 10 screens"},
	} {
		control := t.TempDir()
		write(t, filepath.Join(control, RouteFile), `{"playbook":"frontend","reason":"r","screens":[`+test.screens+`]}`)
		if _, err := ReadRoute(control); err == nil || err.Error() != test.want {
			t.Errorf("screens %s: err = %v, want %s", test.screens, err, test.want)
		}
	}
}

// A screen's name is text in the table, whatever Markdown it holds.
func TestAScreensNameIsOnlyText(t *testing.T) {
	table := screenshotTable([]Screen{{Name: "Runs | [admin] *new*", Light: "a.png", Dark: "b.png"}}, func(file string) string { return "u/" + file })
	want := "| Screen | Light | Dark |\n| --- | --- | --- |\n" +
		`| Runs \| \[admin\] \*new\* | ![Runs \| \[admin\] \*new\* in light](u/a.png) | ![Runs \| \[admin\] \*new\* in dark](u/b.png) |` + "\n"
	if table != want {
		t.Fatalf("table =\n%s\nwant\n%s", table, want)
	}
}
