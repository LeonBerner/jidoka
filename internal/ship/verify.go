package ship

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
)

// VerifyFile is the file jidoka verify writes in the control directory.
const VerifyFile = "verify.json"

// Result is what running one formal check found.
type Result string

const (
	// CheckPass means the check's command passed and the check describes
	// the code it covers.
	CheckPass Result = "pass"
	// CheckFail means the check's command failed, or the check could not be
	// read or run.
	CheckFail Result = "fail"
	// CheckDrift means the check's command passed, but code it covers changed
	// after its sync_commit and the change did not update the check.
	CheckDrift Result = "drift"
)

// CheckReport is what verify.json says about one formal check.
type CheckReport struct {
	Name   string `json:"name"`
	Result Result `json:"result"`
	// Detail says why the check failed or drifted.
	Detail string `json:"detail,omitempty"`
}

// Verification is verify.json: what each formal check that a change touches
// found, at the commit it ran on.
type Verification struct {
	Head   string        `json:"head"`
	Checks []CheckReport `json:"checks"`
}

// Shell runs a check's command in the workspace, from the repository's root,
// and returns an error when it fails.
type Shell func(ctx context.Context, command string) error

// VerifyOptions configures jidoka verify.
type VerifyOptions struct {
	// Git runs Jidoka's own git commands in the workspace.
	Git Git
	// Shell runs each check's command.
	Shell Shell
	// Base is the base branch's ref. The checks come from it, never from the
	// change, so a change cannot remove a check meant to run on it.
	Base string
	// Control is the control directory, where verify.json goes.
	Control string
	Log     io.Writer
}

// Verify runs each formal check in the base branch's VerifyDir whose covers
// the change since the merge base touches, and writes verify.json with what
// each found. A check whose command fails fails. One that passes drifts when
// code it covers changed after its sync_commit and the change did not update
// the check. A check the base branch has but cannot be read fails whatever the
// change touches, since nothing says what it covers. It returns an error only
// when it cannot look at the repository or write verify.json.
func Verify(ctx context.Context, options VerifyOptions) (Verification, error) {
	if options.Log == nil {
		options.Log = io.Discard
	}
	log := options.Log
	head, err := commitOf(ctx, options.Git, "HEAD")
	if err != nil {
		return Verification{}, err
	}
	base, err := commitOf(ctx, options.Git, options.Base)
	if err != nil {
		return Verification{}, err
	}
	from, err := gitOutput(ctx, options.Git, "merge-base", base, head)
	if err != nil {
		return Verification{}, fmt.Errorf("find where the change starts from %s: %w", options.Base, err)
	}
	folders, err := gitOutput(ctx, options.Git, "ls-tree", "--full-tree", "-d", "-z", "--name-only", base, VerifyDir+"/")
	if err != nil {
		return Verification{}, fmt.Errorf("list the formal checks on %s: %w", options.Base, err)
	}
	fmt.Fprintf(log, "▸ Formal checks from %s (%s)\n", options.Base, shortSHA(base))
	verification := Verification{Head: head, Checks: []CheckReport{}}
	for folder := range strings.SplitSeq(folders, "\x00") {
		if folder == "" {
			continue
		}
		name := path.Base(folder)
		report, touched := verifyCheck(ctx, options, name, base, from, head)
		if ctx.Err() != nil {
			return Verification{}, ctx.Err()
		}
		if !touched {
			fmt.Fprintf(log, "%s: not touched by this change\n", name)
			continue
		}
		fmt.Fprintf(log, "%s: %s", name, report.Result)
		if report.Detail != "" {
			fmt.Fprintf(log, ": %s", report.Detail)
		}
		fmt.Fprintln(log)
		verification.Checks = append(verification.Checks, report)
	}
	body, err := json.MarshalIndent(verification, "", "  ")
	if err != nil {
		return Verification{}, err
	}
	if err := os.WriteFile(filepath.Join(options.Control, VerifyFile), append(body, '\n'), 0o600); err != nil {
		return Verification{}, err
	}
	return verification, nil
}

// verifyCheck reads the check in folder name of the base branch and, when the
// change touches what it covers, runs it. A check that cannot be read counts
// as touched.
func verifyCheck(ctx context.Context, options VerifyOptions, name, base, from, head string) (CheckReport, bool) {
	failed := func(detail string) (CheckReport, bool) {
		return CheckReport{Name: name, Result: CheckFail, Detail: detail}, true
	}
	skill := VerifyDir + "/" + name + "/SKILL.md"
	body, err := gitOutput(ctx, options.Git, "cat-file", "blob", base+":"+skill)
	if err != nil {
		return failed("the base branch has no " + skill)
	}
	check, err := ParseFormalCheck(name, body)
	if err != nil {
		return failed(skill + " " + err.Error())
	}
	touched, err := changedCovers(ctx, options.Git, from, head, check.Covers)
	if err != nil {
		return failed(err.Error())
	}
	if len(touched) == 0 {
		return CheckReport{}, false
	}
	fmt.Fprintf(options.Log, "▸ %s: %s\n", name, check.Command)
	if err := options.Shell(ctx, check.Command); err != nil {
		return failed(fmt.Sprintf("%s failed: %v", check.Command, err))
	}
	drift, err := driftOf(ctx, options.Git, check, from, head)
	switch {
	case err != nil:
		return failed(err.Error())
	case drift != "":
		return CheckReport{Name: name, Result: CheckDrift, Detail: drift}, true
	}
	return CheckReport{Name: name, Result: CheckPass}, true
}

// driftOf says how check drifted from the code it covers, or "" when it did
// not: code it covers is not what it was at the check's sync_commit, and the
// change did not update the check.
func driftOf(ctx context.Context, git Git, check FormalCheck, from, head string) (string, error) {
	updated, err := gitOutput(ctx, git, "diff", "--name-only", from, head, "--", ":(top)"+VerifyDir+"/"+check.Name+"/")
	if err != nil {
		return "", fmt.Errorf("look for changes to the check: %w", err)
	}
	if updated != "" {
		return "", nil
	}
	synced, err := commitOf(ctx, git, check.SyncCommit)
	if err != nil {
		return fmt.Sprintf("its sync_commit %s is not a commit in the repository", check.SyncCommit), nil
	}
	changed, err := changedCovers(ctx, git, synced, head, check.Covers)
	if err != nil || len(changed) == 0 {
		return "", err
	}
	names := make([]string, len(changed))
	for i, cover := range changed {
		names[i] = cover.String()
	}
	return fmt.Sprintf("%s changed since its sync_commit %s, and this change does not update the check", strings.Join(names, ", "), check.SyncCommit), nil
}

// changedCovers lists the covers whose code differs between commits from and
// to.
func changedCovers(ctx context.Context, git Git, from, to string, covers []Cover) ([]Cover, error) {
	var changed []Cover
	for _, cover := range covers {
		before, after := objectAt(ctx, git, from, cover.Path), objectAt(ctx, git, to, cover.Path)
		if before == after {
			continue
		}
		if cover.Symbol != "" {
			declaredBefore, err := declarationIn(ctx, git, before, cover)
			if err != nil {
				return nil, err
			}
			declaredAfter, err := declarationIn(ctx, git, after, cover)
			if err != nil {
				return nil, err
			}
			if declaredBefore == declaredAfter {
				continue
			}
		}
		changed = append(changed, cover)
	}
	return changed, nil
}

// objectAt is the ID of the file or folder at path in commit, or "" when the
// commit has none.
func objectAt(ctx context.Context, git Git, commit, path string) string {
	id, err := gitOutput(ctx, git, "rev-parse", "--verify", "--quiet", commit+":"+path)
	if err != nil {
		return ""
	}
	return id
}

// declarationIn is the source of the declaration cover names in the file with
// ID object, or "" when there is none. Outside a Go file, or in one that does
// not parse, the whole file counts.
func declarationIn(ctx context.Context, git Git, object string, cover Cover) (string, error) {
	if object == "" {
		return "", nil
	}
	source, err := gitOutput(ctx, git, "cat-file", "blob", object)
	if err != nil {
		return "", fmt.Errorf("read %s: %w", cover, err)
	}
	if path.Ext(cover.Path) != ".go" {
		return source, nil
	}
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, cover.Path, source, parser.SkipObjectResolution)
	if err != nil {
		return source, nil
	}
	var found []string
	keep := func(node ast.Node) {
		found = append(found, source[files.Position(node.Pos()).Offset:files.Position(node.End()).Offset])
	}
	for _, declaration := range file.Decls {
		switch declaration := declaration.(type) {
		case *ast.FuncDecl:
			name := declaration.Name.Name
			if name == cover.Symbol || receiverOf(declaration)+"."+name == cover.Symbol {
				keep(declaration)
			}
		case *ast.GenDecl:
			for _, spec := range declaration.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					if spec.Name.Name == cover.Symbol {
						keep(spec)
					}
				case *ast.ValueSpec:
					for _, name := range spec.Names {
						if name.Name == cover.Symbol {
							keep(spec)
							break
						}
					}
				}
			}
		}
	}
	return strings.Join(found, "\n"), nil
}

// receiverOf names the type a method is declared on, or "" for a function.
func receiverOf(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return ""
	}
	receiver := function.Recv.List[0].Type
	for {
		switch typed := receiver.(type) {
		case *ast.StarExpr:
			receiver = typed.X
		case *ast.IndexExpr:
			receiver = typed.X
		case *ast.IndexListExpr:
			receiver = typed.X
		case *ast.Ident:
			return typed.Name
		default:
			return ""
		}
	}
}

// commitOf resolves ref to the full ID of its commit.
func commitOf(ctx context.Context, git Git, ref string) (string, error) {
	id, err := gitOutput(ctx, git, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("%s is not a commit in the repository", ref)
	}
	return id, nil
}

// ErrNoVerification means the control directory has no verify.json.
var ErrNoVerification = errors.New("the verify step wrote no verify.json")

// ReadVerification reads and strictly checks verify.json in the control
// directory.
func ReadVerification(control string) (Verification, error) {
	var verification Verification
	body, err := os.ReadFile(filepath.Join(control, VerifyFile))
	if errors.Is(err, os.ErrNotExist) {
		return verification, ErrNoVerification
	}
	if err != nil {
		return verification, err
	}
	if len(body) > runnerv1.MaxControlFileBytes {
		return verification, errors.New("verify.json exceeds size limit")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&verification); err != nil {
		return verification, fmt.Errorf("verify.json is not valid JSON: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return verification, errors.New("verify.json must contain a single JSON object")
	}
	if verification.Head == "" {
		return verification, errors.New("verify.json names no head commit")
	}
	for _, check := range verification.Checks {
		switch {
		case check.Name == "":
			return verification, errors.New("verify.json has a check with no name")
		case check.Result != CheckPass && check.Result != CheckFail && check.Result != CheckDrift:
			return verification, fmt.Errorf("verify.json has an unknown result %q for %s", check.Result, check.Name)
		}
	}
	return verification, nil
}

// verifyBlocker says why the formal checks stop a merge of head, or "" when
// they allow one. Every check must pass, at head. An empty head skips that
// part.
func verifyBlocker(verification Verification, head string) string {
	if head != "" && verification.Head != head {
		return fmt.Sprintf("the formal checks ran on %s, not on the head %s", shortSHA(verification.Head), shortSHA(head))
	}
	var problems []string
	for _, check := range verification.Checks {
		problem := map[Result]string{CheckFail: "failed", CheckDrift: "drifted"}[check.Result]
		if problem == "" {
			continue
		}
		problem = "formal check " + check.Name + " " + problem
		if check.Detail != "" {
			problem += ": " + check.Detail
		}
		problems = append(problems, problem)
	}
	return strings.Join(problems, "; ")
}
