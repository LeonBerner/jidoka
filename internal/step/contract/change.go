package contract

import (
	"fmt"
	"mime"
	"regexp"
	"strconv"
	"strings"

	runnerv1 "github.com/LeonBerner/tsune/api/runner/v1"
)

// Change is what a job changed, as a checkpoint keeps it.
type Change struct {
	Commits []CommitChange
	// Uncommitted is what the workspace held on top of the commits.
	Uncommitted     []FileChange
	UncommittedDiff string
}

type CommitChange struct {
	SHA     string
	Subject string
	// Object is the whole Git object of the commit, which only SaveCommit keeps.
	Object string
	// Files is what a person sees of Diff, and a restore applies Diff. A merge has
	// both in Parents.
	Files []FileChange
	Diff  string
	// Parents is set only for a merge, with each parent in the order of the commit.
	Parents []ParentChange
}

// ParentChange is what a merge changes against one of its parents.
type ParentChange struct {
	SHA string
	// BaseBranch is the name of the base branch when SHA is one of its commits.
	BaseBranch string
	Files      []FileChange
	Diff       string
}

// AgainstParents gives one change with no SHA for a commit that is no merge.
func (c CommitChange) AgainstParents() []ParentChange {
	if len(c.Parents) > 0 {
		return c.Parents
	}
	return []ParentChange{{Files: c.Files, Diff: c.Diff}}
}

type FileChangeKind int

const (
	FileModified FileChangeKind = iota
	FileAdded
	FileDeleted
	FileRenamed
)

type FileChange struct {
	Path string
	// OldPath is set only for a renamed file.
	OldPath string
	Kind    FileChangeKind
	Binary  bool
	Hunks   []Hunk
}

// Hunk holds each line with its mark from the diff: a space, "+", "-" or a
// backslash.
type Hunk struct {
	OldStart, NewStart int
	Lines              []string
}

// Line finds a line that the diff shows, on the old or the new side.
func (f FileChange) Line(number int, old bool) (string, bool) {
	for _, hunk := range f.Hunks {
		oldLine, newLine := hunk.OldStart, hunk.NewStart
		for _, line := range hunk.Lines {
			onOld, onNew := line[0] == '-' || line[0] == ' ', line[0] == '+' || line[0] == ' '
			if old && onOld && oldLine == number || !old && onNew && newLine == number {
				return line[1:], true
			}
			if onOld {
				oldLine++
			}
			if onNew {
				newLine++
			}
		}
	}
	return "", false
}

const (
	objectHeader = "Object: "
	// parentHeader starts the change of a merge against one parent, with its commit
	// and the name of the base branch that has it. No line of a diff starts like this.
	parentHeader = "Parent: "
)

var (
	// git format-patch starts each commit with this line and this fixed date.
	patchStart = regexp.MustCompile(`^From ([0-9a-f]{40,64}) Mon Sep 17 00:00:00 2001$`)
	patchCount = regexp.MustCompile(`^\[PATCH[^\]]*\] `)
)

// StartsCommit reports whether a line of git format-patch starts a commit.
func StartsCommit(line string) bool { return patchStart.MatchString(line) }

// FirstCommit is empty for a patch that does not start with a commit.
func FirstCommit(patch string) string {
	line, _, _ := strings.Cut(patch, "\n")
	if start := patchStart.FindStringSubmatch(line); start != nil {
		return start[1]
	}
	return ""
}

// SaveMerge is a merge of Checkpoint.Patch, with its change against each parent.
func SaveMerge(sha, object string, parents []ParentChange) string {
	var diffs strings.Builder
	for _, parent := range parents {
		diffs.WriteString(strings.TrimSuffix(parentHeader+parent.SHA+" "+parent.BaseBranch, " ") + "\n" + parent.Diff)
	}
	return SaveCommit(sha, object, diffs.String())
}

// SaveCommit is one commit of Checkpoint.Patch. It quotes the object on one
// line, so no commit message can read like a part of the change.
func SaveCommit(sha, object, diff string) string {
	return fmt.Sprintf("From %s Mon Sep 17 00:00:00 2001\n%s%s\n\n---\n%s", sha, objectHeader, strconv.Quote(object), diff)
}

// CommitObject reads the Git object from its line in a commit of SaveCommit.
func CommitObject(line string) (string, bool) {
	quoted, ok := strings.CutPrefix(line, objectHeader)
	if !ok {
		return "", false
	}
	object, err := strconv.Unquote(quoted)
	return object, err == nil
}

// ReadCheckpoint is the only reader of the change in a checkpoint, so a gate shows
// the same change that a restore applies.
func ReadCheckpoint(checkpoint *runnerv1.Checkpoint) Change {
	return ReadChange(string(checkpoint.Patch), string(checkpoint.Worktree))
}

// ReadChange reads commits of SaveCommit or of git format-patch, and the output
// of git diff.
func ReadChange(patch, uncommitted string) Change {
	var change Change
	var section strings.Builder
	add := func() {
		if len(change.Commits) > 0 {
			readCommitChange(&change.Commits[len(change.Commits)-1], section.String())
		}
		section.Reset()
	}
	// Each line of a hunk starts with its mark, so none can start a commit.
	for raw := range strings.Lines(patch) {
		if start := patchStart.FindStringSubmatch(strings.TrimRight(raw, "\r\n")); start != nil {
			add()
			change.Commits = append(change.Commits, CommitChange{SHA: start[1]})
			continue
		}
		section.WriteString(raw)
	}
	add()
	change.Uncommitted, change.UncommittedDiff = fileChanges(uncommitted), uncommitted
	return change
}

func readCommitChange(commit *CommitChange, section string) {
	headers, message, _ := strings.Cut(section, "\n\n")
	inSubject := false
	for line := range strings.SplitSeq(headers, "\n") {
		if object, ok := CommitObject(line); ok {
			commit.Object = object
		} else if subject, ok := strings.CutPrefix(line, "Subject: "); ok {
			commit.Subject, inSubject = subject, true
		} else if inSubject && strings.HasPrefix(line, " ") {
			commit.Subject += line
		} else {
			inSubject = false
		}
	}
	if decoded, err := new(mime.WordDecoder).DecodeHeader(commit.Subject); err == nil {
		commit.Subject = decoded
	}
	commit.Subject = patchCount.ReplaceAllString(commit.Subject, "")
	if commit.Object != "" {
		commit.Subject = objectSubject(commit.Object)
	}
	// The message can quote a diff of its own. The change starts after "---".
	_, diff, _ := strings.Cut("\n"+message, "\n---\n")
	if commit.Object != "" && strings.HasPrefix(diff, parentHeader) {
		commit.Parents = parentChanges(diff)
		return
	}
	commit.Files, commit.Diff = fileChanges(diff), diff
}

func parentChanges(diffs string) []ParentChange {
	var parents []ParentChange
	for part := range strings.SplitSeq("\n"+strings.TrimSuffix(diffs, "\n"), "\n"+parentHeader) {
		if part == "" {
			continue
		}
		header, diff, _ := strings.Cut(part+"\n", "\n")
		// Git allows no space in the name of a branch.
		sha, branch, _ := strings.Cut(header, " ")
		parents = append(parents, ParentChange{SHA: sha, BaseBranch: branch, Files: fileChanges(diff), Diff: diff})
	}
	return parents
}

func objectSubject(object string) string {
	_, message, _ := strings.Cut(object, "\n\n")
	subject, _, _ := strings.Cut(strings.TrimLeft(message, "\n"), "\n\n")
	return strings.Join(strings.FieldsFunc(subject, func(r rune) bool { return r == '\n' }), " ")
}

func fileChanges(diff string) []FileChange {
	var files []FileChange
	for kind, raw := range DiffLines(diff) {
		line := strings.TrimRight(raw, "\r\n")
		if strings.HasPrefix(line, "diff --git ") {
			oldPath, newPath := GitHeaderPaths(strings.TrimPrefix(line, "diff --git "))
			files = append(files, FileChange{Path: newPath, OldPath: oldPath})
			continue
		}
		if len(files) == 0 {
			continue
		}
		file := &files[len(files)-1]
		if kind != HeaderLine {
			if at := len(file.Hunks) - 1; at >= 0 {
				if line == "" {
					line = " "
				}
				file.Hunks[at].Lines = append(file.Hunks[at].Lines, line)
			}
			continue
		}
		readFileHeader(file, line)
	}
	for i := range files {
		if files[i].Kind != FileRenamed {
			files[i].OldPath = ""
		}
	}
	return files
}

func readFileHeader(file *FileChange, line string) {
	switch {
	case strings.HasPrefix(line, "@@ "):
		old, added := HunkStarts(line)
		file.Hunks = append(file.Hunks, Hunk{OldStart: old, NewStart: added})
	case strings.HasPrefix(line, "new file mode "):
		file.Kind = FileAdded
	case strings.HasPrefix(line, "deleted file mode "):
		file.Kind = FileDeleted
	case strings.HasPrefix(line, "rename from "):
		file.Kind, file.OldPath = FileRenamed, DiffPath(strings.TrimPrefix(line, "rename from "))
	case strings.HasPrefix(line, "rename to "):
		file.Path = DiffPath(strings.TrimPrefix(line, "rename to "))
	case line == "GIT binary patch", strings.HasPrefix(line, "Binary files "):
		file.Binary = true
	}
}
