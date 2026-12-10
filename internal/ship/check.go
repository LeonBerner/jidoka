package ship

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// VerifyDir is where a repository keeps its formal checks: a folder for each
// check, named after it, with a SKILL.md whose front matter FormalCheck reads.
const VerifyDir = ".jidoka/verify"

// FormalCheck is what the front matter of a formal check's SKILL.md says: how
// to run the check, the code it describes, and the commit at which it last
// described that code.
type FormalCheck struct {
	// Name is the check's folder in VerifyDir.
	Name string
	// Description says when an agent should read the check.
	Description string
	// Tool names what the check runs on, such as tlc.
	Tool string
	// Command runs the check from the repository's root. It passes when it
	// exits 0.
	Command string
	// Covers is the code the check describes.
	Covers []Cover
	// SyncCommit is the commit at which the check last described the code it
	// covers.
	SyncCommit string
}

// Cover is code a formal check describes: a file or folder, or one top-level
// declaration in a Go file, written path#symbol.
type Cover struct {
	Path string
	// Symbol names a function, a method (as Type.Method or Method), a type, a
	// constant or a variable. It is empty when the whole path counts.
	Symbol string
}

func (c Cover) String() string {
	if c.Symbol == "" {
		return c.Path
	}
	return c.Path + "#" + c.Symbol
}

var (
	symbolPattern = regexp.MustCompile(`^[\pL_][\pL\pN_]*(\.[\pL_][\pL\pN_]*)?$`)
	commitPattern = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// ParseFormalCheck reads the front matter of the SKILL.md in the check folder
// named folder. Every key it reads must be set, and name must be the folder's.
// It leaves any other key to the harness, as with any skill.
func ParseFormalCheck(folder, body string) (FormalCheck, error) {
	lines := strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n")
	end := -1
	if lines[0] == "---" {
		end = slices.Index(lines[1:], "---")
	}
	if end < 0 {
		return FormalCheck{}, errors.New("has no front matter: open it with a --- line, then name, description, tool, command, covers and sync_commit, then a --- line")
	}
	var front struct {
		Name        string   `yaml:"name"`
		Description string   `yaml:"description"`
		Tool        string   `yaml:"tool"`
		Command     string   `yaml:"command"`
		Covers      []string `yaml:"covers"`
		SyncCommit  string   `yaml:"sync_commit"`
	}
	if err := yaml.Unmarshal([]byte(strings.Join(lines[1:end+1], "\n")), &front); err != nil {
		return FormalCheck{}, fmt.Errorf("front matter: %w", err)
	}
	check := FormalCheck{
		Name:        strings.TrimSpace(front.Name),
		Description: strings.Join(strings.Fields(front.Description), " "),
		Tool:        strings.TrimSpace(front.Tool),
		Command:     strings.TrimSpace(front.Command),
		SyncCommit:  strings.TrimSpace(front.SyncCommit),
	}
	switch {
	case check.Name != folder:
		return FormalCheck{}, fmt.Errorf("front matter names the check %q: give it the name of its folder, %s", check.Name, folder)
	case check.Description == "":
		return FormalCheck{}, errors.New("front matter has no description: say when to read the check")
	case check.Tool == "":
		return FormalCheck{}, errors.New("front matter has no tool: name what the check runs on, such as tlc")
	case check.Command == "":
		return FormalCheck{}, errors.New("front matter has no command: give the one command that runs the check")
	case len(front.Covers) == 0:
		return FormalCheck{}, errors.New("front matter has no covers: list the files, or path#symbol, that the check describes")
	case !commitPattern.MatchString(check.SyncCommit):
		return FormalCheck{}, fmt.Errorf("front matter has sync_commit %q: give the commit, in hex, at which the check last described the code it covers", check.SyncCommit)
	}
	for _, text := range front.Covers {
		cover, err := parseCover(strings.TrimSpace(text))
		if err != nil {
			return FormalCheck{}, err
		}
		check.Covers = append(check.Covers, cover)
	}
	return check, nil
}

// parseCover reads one entry of covers: a path from the repository's root,
// with an optional #symbol.
func parseCover(text string) (Cover, error) {
	file, symbol, hasSymbol := strings.Cut(text, "#")
	file = strings.TrimSuffix(file, "/")
	if file == "" || file == "." || file != path.Clean(file) || path.IsAbs(file) || file == ".." || strings.HasPrefix(file, "../") {
		return Cover{}, fmt.Errorf("covers %q: give a path from the repository's root, such as internal/engine/outbox.go", text)
	}
	if hasSymbol && !symbolPattern.MatchString(symbol) {
		return Cover{}, fmt.Errorf("covers %q: after # name one declaration, such as claim or Store.claim", text)
	}
	return Cover{Path: file, Symbol: symbol}, nil
}
