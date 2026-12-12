package ship

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// RouteFile is the file an agent writes in the control directory to say how
// it did its step.
const RouteFile = "route.json"

const (
	maxRouteReasonRunes = 300
	maxRouteChecks      = 20
	maxRouteCheckRunes  = 200
	// maxRouteNoteRunes caps the error a pull request shows for an invalid
	// route.json, which can quote any name in it.
	maxRouteNoteRunes = 300
)

// Playbook names one of the core skill's playbooks: its file name in
// skills/core/playbooks, without .md.
type Playbook string

// Principle names one of the core skill's principles: its file name in
// skills/core/references/principles, without .md.
type Principle string

// playbooks and principles are the names a route may use, each with the title
// of its file. TestRouteNamesMatchTheCoreSkill holds them to the skill.
var (
	playbooks = map[Playbook]string{
		"authoring-a-skill":   "Authoring a skill",
		"bug-fix":             "Bug fix",
		"feature":             "Feature",
		"formal-verification": "Formal verification",
		"frontend":            "Frontend",
		"investigation":       "Investigation",
		"performance":         "Performance",
		"refactoring":         "Refactoring",
	}
	principles = map[Principle]string{
		"attack-the-premise":       "Attack the premise",
		"back-every-claim":         "Back every claim",
		"decide-and-record":        "Decide and record",
		"end-each-step-in-a-check": "End each step in a check",
		"fix-root-causes":          "Fix root causes",
		"model-the-domain":         "Model the domain",
		"prove-it-works":           "Prove it works",
		"show-the-check-fails":     "Show the check fails",
		"smallest-change":          "Smallest change",
	}
)

// Route is what an agent wrote about how it did its step.
type Route struct {
	// Playbook is the playbook it followed.
	Playbook Playbook `json:"playbook"`
	// Reason says why that playbook fit the job.
	Reason string `json:"reason"`
	// Principles are the principles that changed a decision.
	Principles []Principle `json:"principles"`
	// Checks are the commands it ran to check the work.
	Checks []string `json:"checks"`
	// Screens are the screens it changed, with the screenshots it took of
	// them, which the pull request shows.
	Screens []Screen `json:"screens"`
}

// ErrNoRoute means the control directory has no route.json.
var ErrNoRoute = errors.New("the agent wrote no route.json")

// ReadRoute reads and strictly validates route.json in the control directory,
// as ParseRoute does.
func ReadRoute(control string) (Route, error) {
	body, err := os.ReadFile(filepath.Join(control, RouteFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Route{}, ErrNoRoute
	}
	// The error can reach a pull request, so it leaves out where the
	// control directory is.
	if pathErr := (*fs.PathError)(nil); errors.As(err, &pathErr) {
		return Route{}, fmt.Errorf("route.json cannot be read: %w", pathErr.Err)
	}
	if err != nil {
		return Route{}, err
	}
	return ParseRoute(body)
}

// ParseRoute strictly validates the body of a route.json. Whitespace in the
// reason and in each check collapses to single spaces.
func ParseRoute(body []byte) (Route, error) {
	if len(body) > runnerv1.MaxControlFileBytes {
		return Route{}, fmt.Errorf("route.json is larger than %d KiB", runnerv1.MaxControlFileBytes>>10)
	}
	var route Route
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&route); err != nil {
		return Route{}, fmt.Errorf("route.json is not valid JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Route{}, errors.New("route.json must hold one JSON object")
	}
	route.Reason = oneLine(route.Reason)
	for i := range route.Checks {
		route.Checks[i] = oneLine(route.Checks[i])
	}
	for i := range route.Screens {
		route.Screens[i].Name = oneLine(route.Screens[i].Name)
	}
	if err := checkRoute(route); err != nil {
		return Route{}, err
	}
	return route, nil
}

func checkRoute(route Route) error {
	if route.Playbook == "" {
		return errors.New("route.json has no playbook")
	}
	if _, known := playbooks[route.Playbook]; !known {
		return fmt.Errorf("route.json has an unknown playbook %q", route.Playbook)
	}
	if route.Reason == "" {
		return errors.New("route.json has no reason")
	}
	if utf8.RuneCountInString(route.Reason) > maxRouteReasonRunes {
		return fmt.Errorf("route.json reason is longer than %d characters", maxRouteReasonRunes)
	}
	for i, principle := range route.Principles {
		if _, known := principles[principle]; !known {
			return fmt.Errorf("route.json has an unknown principle %q", principle)
		}
		if slices.Contains(route.Principles[:i], principle) {
			return fmt.Errorf("route.json names the principle %q twice", principle)
		}
	}
	if len(route.Checks) > maxRouteChecks {
		return fmt.Errorf("route.json has more than %d checks", maxRouteChecks)
	}
	for i, check := range route.Checks {
		if check == "" {
			return fmt.Errorf("route.json check %d is empty", i+1)
		}
		if utf8.RuneCountInString(check) > maxRouteCheckRunes {
			return fmt.Errorf("route.json check %d is longer than %d characters", i+1, maxRouteCheckRunes)
		}
	}
	return checkScreens(route.Screens)
}

// AddRoute ends a pull request's body with a Route section: the route in the
// control directory, or why its route.json is not valid. With no control
// directory or no route.json, the body stays as it is. The route never stops
// a pull request from opening.
func AddRoute(body, control string) string {
	if control == "" {
		return body
	}
	route, err := ReadRoute(control)
	if errors.Is(err, ErrNoRoute) {
		return body
	}
	section := "## Route\n\n"
	if err != nil {
		section += "route.json is not valid, so this pull request cannot say which playbook ran: " + clip(err.Error(), maxRouteNoteRunes) + "\n"
	} else {
		section += formatRoute(route)
	}
	return appendSection(body, section)
}

// ReportRoute is what a run reports of the route.json body its agent left:
// the route, with the title of its playbook and of each principle, or why the
// file is not valid. The screens stay in the pull request.
func ReportRoute(body []byte) runnerv1.Route {
	route, err := ParseRoute(body)
	if err != nil {
		return runnerv1.Route{Invalid: clip(err.Error(), maxRouteNoteRunes)}
	}
	report := runnerv1.Route{
		Playbook:      string(route.Playbook),
		PlaybookTitle: playbooks[route.Playbook],
		Reason:        route.Reason,
		Checks:        route.Checks,
	}
	for _, principle := range route.Principles {
		report.Principles = append(report.Principles, runnerv1.RoutePrinciple{Name: string(principle), Title: principles[principle]})
	}
	return report
}

// appendSection ends body with section, after a blank line when body holds
// anything.
func appendSection(body, section string) string {
	if body = strings.TrimRightFunc(body, unicode.IsSpace); body != "" {
		body += "\n\n"
	}
	return body + section
}

func formatRoute(route Route) string {
	titles := make([]string, len(route.Principles))
	for i, principle := range route.Principles {
		titles[i] = principles[principle]
	}
	checks := make([]string, len(route.Checks))
	for i, check := range route.Checks {
		checks[i] = codeSpan(check)
	}
	return fmt.Sprintf("Followed the **%s** playbook: %s\n\n- **Principles:** %s\n- **Checks:** %s\n",
		playbooks[route.Playbook], route.Reason, listOrNone(titles), listOrNone(checks))
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

// codeSpan is text as a Markdown code span that CommonMark reads back as text:
// its fence is one backtick longer than the longest run of backticks in text,
// and a space pads text inside the fence when text starts or ends with a
// backtick.
func codeSpan(text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if strings.HasPrefix(text, "`") || strings.HasSuffix(text, "`") {
		text = " " + text + " "
	}
	return fence + text + fence
}

// oneLine collapses each run of whitespace in text to one space and trims it.
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// clip cuts text to at most n runes, and ends a cut text with an ellipsis.
func clip(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return string([]rune(text)[:n]) + "…"
}
