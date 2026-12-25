package contract

import (
	"mime"
	"regexp"
	"strings"
)

// Change is what a job changed, as a checkpoint keeps it.
type Change struct {
	Commits []CommitChange
	// Uncommitted is what the workspace held on top of the commits.
	Uncommitted []FileChange
}

type CommitChange struct {
	SHA     string
	Subject string
	Files   []FileChange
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

var (
	// git format-patch starts each commit with this line and this fixed date.
	patchStart = regexp.MustCompile(`^From ([0-9a-f]{40,64}) Mon Sep 17 00:00:00 2001$`)
	patchCount = regexp.MustCompile(`^\[PATCH[^\]]*\] `)
)

// StartsCommit reports whether a line of git format-patch starts a commit.
func StartsCommit(line string) bool { return patchStart.MatchString(line) }

// ReadChange reads the output of git format-patch and of git diff.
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
	change.Uncommitted = fileChanges(uncommitted)
	return change
}

func readCommitChange(commit *CommitChange, section string) {
	headers, message, _ := strings.Cut(section, "\n\n")
	inSubject := false
	for line := range strings.SplitSeq(headers, "\n") {
		if subject, ok := strings.CutPrefix(line, "Subject: "); ok {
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
	// The message can quote a diff of its own. The change starts after "---".
	if _, diff, ok := strings.Cut("\n"+message, "\n---\n"); ok {
		commit.Files = fileChanges(diff)
	}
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
