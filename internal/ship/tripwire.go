package ship

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/step/contract"
)

type skippedTestMarker struct {
	needle string
	label  string
	jsOnly bool
}

var skippedTestMarkers = []skippedTestMarker{
	{needle: "t.Skip(", label: "t.Skip"},
	{needle: "t.Skipf(", label: "t.Skipf"},
	{needle: "t.SkipNow(", label: "t.SkipNow"},
	{needle: "b.Skip(", label: "b.Skip"},
	{needle: "b.Skipf(", label: "b.Skipf"},
	{needle: "b.SkipNow(", label: "b.SkipNow"},
	{needle: "it.skip(", label: "it.skip"},
	{needle: "test.skip(", label: "test.skip"},
	{needle: "describe.skip(", label: "describe.skip"},
	{needle: "xit(", label: "xit"},
	{needle: "xtest(", label: "xtest"},
	{needle: "xdescribe(", label: "xdescribe"},
	{needle: "it.fixme(", label: "it.fixme"},
	{needle: "test.fixme(", label: "test.fixme"},
	{needle: "test.describe.skip(", label: "test.describe.skip"},
	{needle: "test.describe.fixme(", label: "test.describe.fixme"},
	{needle: "it.todo(", label: "it.todo"},
	{needle: "test.todo(", label: "test.todo"},
	{needle: "describe.todo(", label: "describe.todo"},
	{needle: "it.skipIf(", label: "it.skipIf"},
	{needle: "test.skipIf(", label: "test.skipIf"},
	{needle: "describe.skipIf(", label: "describe.skipIf"},
	{needle: ".skip.each(", label: ".skip.each"},
	{needle: ".concurrent.skip(", label: ".concurrent.skip"},
	// node:test's context: t.skip() and t.todo() inside a running test.
	{needle: "t.skip(", label: "t.skip", jsOnly: true},
	{needle: "t.todo(", label: "t.todo", jsOnly: true},
	{needle: "@pytest.mark.skip", label: "@pytest.mark.skip"},
	{needle: "@unittest.skip", label: "@unittest.skip"},
	{needle: "pytest.skip(", label: "pytest.skip"},
	{needle: "#[ignore", label: "#[ignore]"},
}

// skipOptionPattern finds node:test's { skip } and { todo } options set to
// true or to a string reason. It leaves out skip: false, numbers such as a
// page's skip: 10, and longer names such as shouldSkip or skipLines.
var skipOptionPattern = regexp.MustCompile("(?:^|[^\\w$.])(skip|todo)\\s*:\\s*(?:true\\b|['\"`])")

// CheckTripwire runs deterministic checks on the branch diff against base
// (defaulting to origin/HEAD) that no LLM judgment can override:
//   - changes to CI/CD workflow files (.github/workflows/, and Forgejo
//     Actions' .forgejo/workflows/ and .gitea/workflows/)
//   - changes to local CI actions (.github/actions/, .forgejo/actions/,
//     .gitea/actions/), which workflows run with their secrets
//   - changes to agent settings (.claude/, .mcp.json, .codex/), which can
//     start hooks and MCP servers in later agent steps
//   - changes to agent instructions (AGENTS.md, CLAUDE.md), which every later
//     agent step in the repository reads
//   - changes to CODEOWNERS, which decides who must approve a change
//   - changes to the merge policy (.jidoka/merge-policy.md, MERGE_POLICY.md)
//   - changes to the warm workspace setup (.jidoka/setup.yaml), which runs on
//     every warm runner and reaches every later run of the project
//   - changes to the repository's checks (.jidoka/checks.yaml), so no change
//     weakens what later changes must pass without a person seeing it
//   - changes to formal checks (.jidoka/verify/), so no change weakens a
//     property without a person seeing it
//   - changes to database/SQL migration files
//   - added skipped/disabled tests in test files
func CheckTripwire(ctx context.Context, git Git, base string) ([]string, error) {
	if base == "" {
		base = "origin/HEAD"
	}
	diffRange := base + "...HEAD"
	// Disable rename detection. Then a protected file that moves out of its
	// folder (such as .github/workflows/ci.yml -> ci.yml.disabled) still shows
	// as a deletion of its protected source path. Use -z, so core.quotePath
	// never quotes or escapes non-ASCII paths.
	namesOut, err := gitOutput(ctx, git, "diff", "--no-renames", "--name-only", "-z", diffRange)
	if err != nil {
		return nil, fmt.Errorf("tripwire could not inspect changed files: %w", err)
	}
	var findings []string
	var testFiles []string
	for path := range strings.SplitSeq(namesOut, "\x00") {
		if path == "" {
			continue
		}
		findings = addFinding(findings, protectedPathReason(path))
		if isTestFile(path) && !slices.Contains(testFiles, path) {
			testFiles = append(testFiles, path)
		}
	}
	if len(testFiles) > 0 {
		// Here a moved test file must show only the lines it changed, or the
		// skips it held before the move read as added. Renames are found only between
		// test files, so a file that becomes a test by its move still shows
		// every line.
		args := append([]string{"diff", "--find-renames", "--unified=0", "--no-color", diffRange, "--"}, testFiles...)
		patchOut, err := gitOutput(ctx, git, args...)
		if err != nil {
			return nil, fmt.Errorf("tripwire could not inspect test diff: %w", err)
		}
		findings = append(findings, findSkippedTests(patchOut)...)
	}
	return findings, nil
}

// ApplyTripwire also rewrites merge-gate.json in control, so downstream merge
// checks enforce the findings.
func ApplyTripwire(control string, gate contract.Gate, findings []string) (contract.Gate, error) {
	if len(findings) == 0 {
		return gate, nil
	}
	reason := "Tripwire: " + strings.Join(findings, "; ")
	runes := []rune(reason)
	if len(runes) > contract.MaxGateReasonRunes {
		reason = string(runes[:contract.MaxGateReasonRunes-1]) + "…"
	}
	overridden := contract.Gate{
		Decision: contract.GateHumanReview,
		Risk:     contract.RiskHigh,
		Reason:   reason,
		Tripwire: true,
	}
	body, err := json.MarshalIndent(overridden, "", "  ")
	if err != nil {
		return gate, err
	}
	body = append(body, '\n')
	if err := os.WriteFile(filepath.Join(control, contract.GateFile), body, 0o600); err != nil {
		return gate, err
	}
	return overridden, nil
}

var agentInstructionFiles = []string{"agents.md", "agents.override.md", "claude.md", "claude.local.md"}

// codeOwnersPaths holds every place GitHub, Forgejo and Gitea read CODEOWNERS.
var codeOwnersPaths = []string{"codeowners", ".github/codeowners", "docs/codeowners", ".forgejo/codeowners", ".gitea/codeowners"}

func protectedPathReason(name string) string {
	clean := filepath.ToSlash(strings.TrimPrefix(name, "./"))
	lower := strings.ToLower(clean)
	switch {
	case strings.HasPrefix(lower, ".github/workflows/"), strings.HasPrefix(lower, ".forgejo/workflows/"), strings.HasPrefix(lower, ".gitea/workflows/"):
		return "modifies workflow file " + clean
	case strings.HasPrefix(lower, ".github/actions/"), strings.HasPrefix(lower, ".forgejo/actions/"), strings.HasPrefix(lower, ".gitea/actions/"):
		return "modifies CI action " + clean
	case strings.HasPrefix(lower, ".claude/"), lower == ".mcp.json", strings.HasPrefix(lower, ".codex/"):
		return "modifies agent settings " + clean
	case slices.Contains(agentInstructionFiles, path.Base(lower)):
		return "modifies agent instructions " + clean
	case slices.Contains(codeOwnersPaths, lower):
		return "modifies code owners " + clean
	case lower == ".jidoka/merge-policy.md" || lower == "merge_policy.md":
		return "modifies merge policy " + clean
	case lower == ".jidoka/setup.yaml":
		return "modifies warm workspace setup " + clean
	case lower == RepositoryChecksPath:
		return "modifies repository checks " + clean
	case strings.HasPrefix(lower, VerifyDir+"/"):
		return "modifies formal check " + clean
	case isMigrationPath(lower):
		return "modifies migration " + clean
	default:
		return ""
	}
}

func isMigrationPath(lower string) bool {
	if strings.HasPrefix(lower, "migrations/") || strings.Contains(lower, "/migrations/") {
		return true
	}
	if strings.HasSuffix(lower, ".sql") && (strings.HasPrefix(lower, "db/") || strings.Contains(lower, "/db/") || strings.HasPrefix(lower, "schema/") || strings.Contains(lower, "/schema/")) {
		return true
	}
	return false
}

func isJSTestFile(path string) bool {
	return isJSFile(path) && isTestFile(path)
}

func isJSFile(path string) bool {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
		return true
	}
	return false
}

// TripwireFindings runs the tripwire on a unified diff, such as the one a forge
// computes for a pull request. Unlike CheckTripwire it trusts nothing in the
// workspace, so the control plane can run it just before a merge.
func TripwireFindings(diff string) []string {
	var findings []string
	for _, file := range parseDiff(diff) {
		for _, path := range file.paths {
			findings = addFinding(findings, protectedPathReason(path))
		}
		// A forge's diff finds renames, so a file moved into a test name
		// shows only the lines it changed, not skips it already had. The
		// step's own check reads every line of it. Here only the move shows.
		if file.oldPath != "" && file.oldPath != file.newPath && isTestFile(file.newPath) && !isTestFile(file.oldPath) {
			findings = addFinding(findings, fmt.Sprintf("moves %s into test file %s", file.oldPath, file.newPath))
		}
	}
	for _, finding := range findSkippedTests(diff) {
		findings = addFinding(findings, finding)
	}
	return findings
}

func addFinding(findings []string, finding string) []string {
	if finding == "" || slices.Contains(findings, finding) {
		return findings
	}
	return append(findings, finding)
}

// paths holds every path the file's header names, and added the lines the
// change adds.
type diffFile struct {
	paths   []string
	oldPath string
	newPath string
	added   []string
}

func parseDiff(diff string) []diffFile {
	var files []diffFile
	gitHeader := false
	current := func() *diffFile {
		if len(files) == 0 {
			files = append(files, diffFile{})
		}
		return &files[len(files)-1]
	}
	name := func(path string, newSide bool) {
		if path == "" || path == "/dev/null" {
			return
		}
		file := current()
		if !slices.Contains(file.paths, path) {
			file.paths = append(file.paths, path)
		}
		if newSide {
			file.newPath = path
		} else {
			file.oldPath = path
		}
	}
	for kind, raw := range contract.DiffLines(diff) {
		line := strings.TrimRight(raw, "\r\n")
		switch {
		case kind == contract.AddedLine:
			file := current()
			file.added = append(file.added, line[1:])
		case kind != contract.HeaderLine:
		case strings.HasPrefix(line, "diff --git "):
			files = append(files, diffFile{})
			gitHeader = true
			oldPath, newPath := contract.GitHeaderPaths(strings.TrimPrefix(line, "diff --git "))
			name(oldPath, false)
			name(newPath, true)
		case strings.HasPrefix(line, "--- "):
			// A patch without "diff --git" lines starts each file here.
			if !gitHeader {
				files = append(files, diffFile{})
			}
			gitHeader = false
			name(strings.TrimPrefix(contract.DiffPath(line[4:]), "a/"), false)
		case strings.HasPrefix(line, "+++ "):
			name(strings.TrimPrefix(contract.DiffPath(line[4:]), "b/"), true)
		case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "):
			_, path, _ := strings.Cut(line, " from ")
			name(contract.DiffPath(path), false)
		case strings.HasPrefix(line, "rename to "), strings.HasPrefix(line, "copy to "):
			_, path, _ := strings.Cut(line, " to ")
			name(contract.DiffPath(path), true)
		case strings.HasPrefix(line, "+"):
			// A patch with no file header, such as a bare hunk.
			file := current()
			file.added = append(file.added, line[1:])
		}
	}
	return files
}

func findSkippedTests(patch string) []string {
	var findings []string
	for _, file := range parseDiff(patch) {
		if file.newPath != "" && !isTestFile(file.newPath) {
			continue
		}
		js := isJSTestFile(file.newPath)
		found := func(label string) {
			entry := fmt.Sprintf("skips tests in %s (%s)", file.newPath, label)
			if file.newPath == "" {
				entry = fmt.Sprintf("skips tests (%s)", label)
			}
			findings = addFinding(findings, entry)
		}
		for _, added := range file.added {
			for _, marker := range skippedTestMarkers {
				if (!marker.jsOnly || js) && containsSkippedMarker(added, marker.needle) {
					found(marker.label)
				}
			}
			if !js {
				continue
			}
			for _, match := range skipOptionPattern.FindAllStringSubmatch(added, -1) {
				found("{ " + match[1] + ": … }")
			}
		}
	}
	return findings
}

func containsSkippedMarker(line, needle string) bool {
	if needle == "" {
		return false
	}
	requireLeadingBoundary := isIdentByte(needle[0])
	requireAttrTerminator := needle == "#[ignore"
	offset := 0
	for {
		idx := strings.Index(line[offset:], needle)
		if idx < 0 {
			return false
		}
		pos := offset + idx
		leadingOK := !requireLeadingBoundary || pos == 0 || (!isIdentByte(line[pos-1]) && line[pos-1] != '.')
		trailingOK := true
		if requireAttrTerminator {
			end := pos + len(needle)
			trailingOK = end < len(line) && (line[end] == ']' || line[end] == '=' || line[end] == ' ' || line[end] == '\t')
		}
		if leadingOK && trailingOK {
			return true
		}
		offset = pos + 1
	}
}

func isIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}
