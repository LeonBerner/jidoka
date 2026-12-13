package ship

import (
	"context"
	"encoding/json"
	"fmt"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// skippedTestMarker pairs a substring found in an added test line with the
// short label shown in the tripwire reason.
type skippedTestMarker struct {
	needle string
	label  string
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
	// Playwright, Vitest and Jest spellings. describe.skip( after a "." is not
	// matched, so Playwright's test.describe.* needs entries of its own.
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
	{needle: "@pytest.mark.skip", label: "@pytest.mark.skip"},
	{needle: "@unittest.skip", label: "@unittest.skip"},
	{needle: "pytest.skip(", label: "pytest.skip"},
	{needle: "#[ignore", label: "#[ignore]"},
}

// jsSkippedTestMarkers are node:test's context calls, which skip a running
// test. They are checked only in JavaScript and TypeScript test files.
var jsSkippedTestMarkers = []skippedTestMarker{
	{needle: "t.skip(", label: "t.skip"},
	{needle: "t.todo(", label: "t.todo"},
}

// skipOptionPattern finds node:test's { skip } and { todo } options set to
// true or a string reason. It leaves out skip: false, skip: 10 (pagination),
// skipLines: and shouldSkip: true.
var skipOptionPattern = regexp.MustCompile("(?:^|[^\\w$.])(skip|todo)\\s*:\\s*(?:true\\b|['\"`])")

// CheckTripwire runs deterministic checks on the branch diff against base
// (defaulting to origin/HEAD) that no LLM judgment can override:
//   - changes to CI/CD workflow files (.github/workflows/, and Forgejo
//     Actions' .forgejo/workflows/ and .gitea/workflows/)
//   - changes to agent settings (.claude/, .mcp.json, .codex/), which can
//     start hooks and MCP servers in later agent steps
//   - changes to the merge policy (.jidoka/merge-policy.md, MERGE_POLICY.md)
//   - changes to formal checks (.jidoka/verify/), so no change weakens a
//     property without a person seeing it
//   - changes to database/SQL migration files
//   - added skipped/disabled tests in test files
func CheckTripwire(ctx context.Context, git Git, base string) ([]string, error) {
	if base == "" {
		base = "origin/HEAD"
	}
	diffRange := base + "...HEAD"
	// Disable rename detection so renaming a protected file out of its folder
	// (e.g. .github/workflows/ci.yml -> ci.yml.disabled) still surfaces the
	// protected source path as a deletion, and use -z so non-ASCII paths are
	// never quoted or escaped by core.quotePath.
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
		// skips it already had read as added. Renames are found only between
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

// ApplyTripwire forces human_review with high risk when findings is non-empty,
// and rewrites merge-gate.json in control so downstream merge checks enforce it.
func ApplyTripwire(control string, gate Gate, findings []string) (Gate, error) {
	if len(findings) == 0 {
		return gate, nil
	}
	reason := "Tripwire: " + strings.Join(findings, "; ")
	runes := []rune(reason)
	if len(runes) > maxGateReasonRunes {
		reason = string(runes[:maxGateReasonRunes-1]) + "…"
	}
	overridden := Gate{
		Decision: GateHumanReview,
		Risk:     RiskHigh,
		Reason:   reason,
		Tripwire: true,
	}
	body, err := json.MarshalIndent(overridden, "", "  ")
	if err != nil {
		return gate, err
	}
	body = append(body, '\n')
	if err := os.WriteFile(filepath.Join(control, GateFile), body, 0o600); err != nil {
		return gate, err
	}
	return overridden, nil
}

func protectedPathReason(path string) string {
	clean := filepath.ToSlash(strings.TrimPrefix(path, "./"))
	lower := strings.ToLower(clean)
	switch {
	case strings.HasPrefix(lower, ".github/workflows/"), strings.HasPrefix(lower, ".forgejo/workflows/"), strings.HasPrefix(lower, ".gitea/workflows/"):
		return "modifies workflow file " + clean
	case strings.HasPrefix(lower, ".claude/"), lower == ".mcp.json", strings.HasPrefix(lower, ".codex/"):
		return "modifies agent settings " + clean
	case lower == ".jidoka/merge-policy.md" || lower == "merge_policy.md":
		return "modifies merge policy " + clean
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

func isTestFile(path string) bool {
	clean := strings.ToLower(filepath.ToSlash(strings.TrimPrefix(path, "./")))
	base := filepath.Base(clean)
	if strings.HasSuffix(base, "_test.go") ||
		strings.Contains(base, ".test.") ||
		strings.Contains(base, ".spec.") ||
		(strings.HasPrefix(base, "test_") && strings.HasSuffix(base, ".py")) ||
		strings.HasSuffix(base, "_test.py") ||
		strings.HasSuffix(base, ".rs") {
		return true
	}
	if strings.HasPrefix(clean, "__tests__/") || strings.Contains(clean, "/__tests__/") {
		switch filepath.Ext(base) {
		case ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".mts", ".cts":
			return true
		}
	}
	return false
}

// isJSTestFile reports whether path is a JavaScript or TypeScript test file.
func isJSTestFile(path string) bool {
	if !isTestFile(path) {
		return false
	}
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
		// step's own check reads every line of it; here only the move shows.
		if file.oldPath != "" && file.oldPath != file.newPath && isTestFile(file.newPath) && !isTestFile(file.oldPath) {
			findings = addFinding(findings, fmt.Sprintf("moves %s into test file %s", file.oldPath, file.newPath))
		}
	}
	for _, finding := range findSkippedTests(diff) {
		findings = addFinding(findings, finding)
	}
	return findings
}

// addFinding adds finding to findings unless it is empty or already there.
func addFinding(findings []string, finding string) []string {
	if finding == "" || slices.Contains(findings, finding) {
		return findings
	}
	return append(findings, finding)
}

// diffFile is one file in a unified diff: every path its header names, the
// paths it has before and after the change, and the lines it adds.
type diffFile struct {
	paths   []string
	oldPath string
	newPath string
	added   []string
}

// lineKind is what a line of a unified diff is.
type lineKind int

const (
	// headerLine is outside every hunk: a file's header, a hunk's header, or
	// anything else.
	headerLine lineKind = iota
	addedLine
	removedLine
	unchangedLine
	// noNewlineLine is "\ No newline at end of file", which is about the line
	// before it.
	noNewlineLine
)

// diffLines reads a unified diff line by line, each line with its kind and its
// line ending. It counts each hunk's lines as its @@ header gives them, as
// patch tools do, so a removed line that reads like a header is never taken
// for one.
func diffLines(diff string) iter.Seq2[lineKind, string] {
	return func(yield func(lineKind, string) bool) {
		oldLeft, newLeft := 0, 0
		for raw := range strings.Lines(diff) {
			line := strings.TrimRight(raw, "\r\n")
			kind := headerLine
			switch {
			case strings.HasPrefix(line, "diff --git "):
				oldLeft, newLeft = 0, 0
			case strings.HasPrefix(line, `\`):
				kind = noNewlineLine
			case oldLeft > 0 || newLeft > 0:
				switch {
				case strings.HasPrefix(line, "+"):
					kind = addedLine
					newLeft--
				case strings.HasPrefix(line, "-"):
					kind = removedLine
					oldLeft--
				default:
					kind = unchangedLine
					oldLeft--
					newLeft--
				}
			case strings.HasPrefix(line, "@@ "):
				oldLeft, newLeft = hunkLengths(line)
			}
			if !yield(kind, raw) {
				return
			}
		}
	}
}

// parseDiff splits a unified diff into its files.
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
	for kind, raw := range diffLines(diff) {
		line := strings.TrimRight(raw, "\r\n")
		switch {
		case kind == addedLine:
			file := current()
			file.added = append(file.added, line[1:])
		case kind != headerLine:
		case strings.HasPrefix(line, "diff --git "):
			files = append(files, diffFile{})
			gitHeader = true
			oldPath, newPath := gitHeaderPaths(strings.TrimPrefix(line, "diff --git "))
			name(oldPath, false)
			name(newPath, true)
		case strings.HasPrefix(line, "--- "):
			// A patch without "diff --git" lines starts each file here.
			if !gitHeader {
				files = append(files, diffFile{})
			}
			gitHeader = false
			name(strings.TrimPrefix(diffPath(line[4:]), "a/"), false)
		case strings.HasPrefix(line, "+++ "):
			name(strings.TrimPrefix(diffPath(line[4:]), "b/"), true)
		case strings.HasPrefix(line, "rename from "), strings.HasPrefix(line, "copy from "):
			_, path, _ := strings.Cut(line, " from ")
			name(diffPath(path), false)
		case strings.HasPrefix(line, "rename to "), strings.HasPrefix(line, "copy to "):
			_, path, _ := strings.Cut(line, " to ")
			name(diffPath(path), true)
		case strings.HasPrefix(line, "+"):
			// A patch with no file header, such as a bare hunk.
			file := current()
			file.added = append(file.added, line[1:])
		}
	}
	return files
}

// hunkLengths reads how many old and new lines a "@@ -a,b +c,d @@" header
// says its hunk has. A missing count is one line.
func hunkLengths(header string) (int, int) {
	fields := strings.Fields(header)
	if len(fields) < 3 {
		return 0, 0
	}
	return hunkLength(fields[1], "-"), hunkLength(fields[2], "+")
}

func hunkLength(field, sign string) int {
	lines, ok := strings.CutPrefix(field, sign)
	if !ok {
		return 0
	}
	_, count, hasCount := strings.Cut(lines, ",")
	if !hasCount {
		return 1
	}
	n, err := strconv.Atoi(count)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// gitHeaderPaths reads the two paths of a "diff --git a/X b/Y" line. An
// unquoted header is only unambiguous when both sides are the same path;
// otherwise the rename or ---/+++ lines that follow name them.
func gitHeaderPaths(rest string) (string, string) {
	if strings.HasPrefix(rest, `"`) {
		oldPath, tail := quotedPrefix(rest)
		newPath := strings.TrimPrefix(tail, " ")
		if strings.HasPrefix(newPath, `"`) {
			newPath, _ = quotedPrefix(newPath)
		}
		return strings.TrimPrefix(oldPath, "a/"), strings.TrimPrefix(newPath, "b/")
	}
	if n := (len(rest) - len("a/ b/")) / 2; n > 0 && strings.HasPrefix(rest, "a/") && rest[2+n:] == " b/"+rest[2:2+n] {
		return rest[2 : 2+n], rest[2 : 2+n]
	}
	return "", ""
}

// diffPath unquotes a path git quoted for its special characters.
func diffPath(path string) string {
	if strings.HasPrefix(path, `"`) {
		unquoted, _ := quotedPrefix(path)
		return unquoted
	}
	return strings.TrimSuffix(path, "\t")
}

// quotedPrefix unquotes the C-style quoted string at the start of s and
// returns it with the rest of s.
func quotedPrefix(s string) (string, string) {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			if unquoted, err := strconv.Unquote(s[:i+1]); err == nil {
				return unquoted, s[i+1:]
			}
			return s[1:i], s[i+1:]
		}
	}
	return s, ""
}

// findSkippedTests reports skip markers on lines a patch adds to test files.
func findSkippedTests(patch string) []string {
	var findings []string
	for _, file := range parseDiff(patch) {
		if file.newPath != "" && !isTestFile(file.newPath) {
			continue
		}
		jsTest := isJSTestFile(file.newPath)
		report := func(label string) {
			entry := fmt.Sprintf("skips tests in %s (%s)", file.newPath, label)
			if file.newPath == "" {
				entry = fmt.Sprintf("skips tests (%s)", label)
			}
			if !slices.Contains(findings, entry) {
				findings = append(findings, entry)
			}
		}
		for _, added := range file.added {
			for _, marker := range skippedTestMarkers {
				if containsSkippedMarker(added, marker.needle) {
					report(marker.label)
				}
			}
			if !jsTest {
				continue
			}
			for _, marker := range jsSkippedTestMarkers {
				if containsSkippedMarker(added, marker.needle) {
					report(marker.label)
				}
			}
			for _, match := range skipOptionPattern.FindAllStringSubmatch(added, -1) {
				report("{ " + match[1] + ": … }")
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
