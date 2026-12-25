package cli

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/step/contract"
)

const (
	maxHomeDocs = 50
)

var (
	homeInstructionFiles = []string{"AGENTS.md", "CLAUDE.md"}
	homeSkillFolders     = []string{"skills", ".agents/skills", ".claude/skills"}
)

func homeClone() (name, directory string, cloned bool) {
	name, directory = os.Getenv(contract.HomeRepoEnv), os.Getenv(contract.HomeRepoDirEnv)
	if name == "" || directory == "" {
		return name, directory, false
	}
	_, err := os.Stat(filepath.Join(directory, ".git"))
	return name, directory, err == nil
}

func homeInstructions() []string {
	_, directory, cloned := homeClone()
	if !cloned {
		return nil
	}
	var paths []string
	var seen []os.FileInfo
	for _, name := range homeInstructionFiles {
		full := filepath.Join(directory, name)
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() || slices.ContainsFunc(seen, func(other os.FileInfo) bool { return os.SameFile(other, info) }) {
			continue
		}
		seen = append(seen, info)
		paths = append(paths, full)
	}
	return paths
}

func homePrompt() string {
	name, directory, cloned := homeClone()
	switch {
	case name == "":
		return ""
	case !cloned:
		return fmt.Sprintf("This project's home repository is %s, which holds what the team's projects share, "+
			"but no step cloned it to %s, so you cannot read it. Where your work depends on the team's shared rules, say so in assumptions.md.", name, directory)
	}
	at := ""
	if commit := os.Getenv(contract.HomeRepoCommitEnv); commit != "" {
		at = ", at commit " + commit + " of its default branch"
	}
	lines := []string{fmt.Sprintf("This project's home repository is %s: it holds what the team's projects share. "+
		"Its clone is at %s%s, for you to read. You cannot change it.", name, directory, at)}
	instructions := homeInstructions()
	if len(instructions) == 0 {
		lines = append(lines, "It has no AGENTS.md or CLAUDE.md at its root.")
	} else {
		lines = append(lines, "Read "+strings.Join(instructions, " and ")+" before you start. "+
			"Paths there, such as where the other repositories are kept, are for people's machines and not for this run. "+
			"Where they and this repository's own instructions disagree, follow this repository's: they are closer to the code.")
	}
	lines = append(lines, "The whole clone is there to read. Before you decide something the home may have settled, "+
		"such as a name, a pattern or the form of an API, look there for a doc on it. "+
		"Where a doc in it is wrong or out of date, say so in assumptions.md: a job of this project cannot change the home.")
	if docs := homeDocs(directory); docs != "" {
		lines = append(lines, docs)
	}
	return strings.Join(lines, "\n")
}

func homeDocs(directory string) string {
	var docs []string
	_ = filepath.WalkDir(directory, func(full string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		relative, err := filepath.Rel(directory, full)
		if err != nil {
			return nil
		}
		relative = filepath.ToSlash(relative)
		if entry.IsDir() {
			if relative != "." && (strings.HasPrefix(entry.Name(), ".") || entry.Name() == "node_modules" || slices.Contains(homeSkillFolders, relative)) {
				return filepath.SkipDir
			}
			return nil
		}
		if extension := strings.ToLower(path.Ext(relative)); (extension == ".md" || extension == ".markdown") && !slices.Contains(homeInstructionFiles, relative) {
			docs = append(docs, relative)
		}
		return nil
	})
	if len(docs) == 0 {
		return ""
	}
	slices.Sort(docs)
	if len(docs) <= maxHomeDocs {
		lines := []string{"Its docs, by their path in the clone:"}
		for _, doc := range docs {
			lines = append(lines, "- "+doc)
		}
		return strings.Join(lines, "\n")
	}
	counts := map[string]int{}
	var folders []string
	for _, doc := range docs {
		folder := "the top folder"
		if top, _, nested := strings.Cut(doc, "/"); nested {
			folder = top + "/"
		}
		if counts[folder] == 0 {
			folders = append(folders, folder)
		}
		counts[folder]++
	}
	lines := []string{fmt.Sprintf("It has %d docs, too many to list. Search the clone for one. By folder:", len(docs))}
	for index, folder := range folders {
		if index == maxHomeDocs {
			lines = append(lines, fmt.Sprintf("- and %d more folders", len(folders)-index))
			break
		}
		lines = append(lines, fmt.Sprintf("- %s (%d)", folder, counts[folder]))
	}
	return strings.Join(lines, "\n")
}

type listedSkill struct {
	factory.Skill
	Path string
}

// homeSkills leaves out the skills in taken, because the shipped agents depend on the factory's
// skills. A skill that does not read only gets a warning, so one repository's mistake does not stop
// its projects' jobs.
func homeSkills(taken []string, warn io.Writer) []listedSkill {
	_, directory, cloned := homeClone()
	if !cloned {
		return nil
	}
	var skills []listedSkill
	var folders []string
	for _, parent := range homeSkillFolders {
		paths, _ := filepath.Glob(filepath.Join(directory, filepath.FromSlash(parent), "*", "SKILL.md"))
		slices.Sort(paths)
		for _, full := range paths {
			folder, err := filepath.EvalSymlinks(filepath.Dir(full))
			if err != nil || slices.Contains(folders, folder) {
				continue
			}
			folders = append(folders, folder)
			relative, _ := filepath.Rel(directory, filepath.Dir(full))
			relative = filepath.ToSlash(relative)
			body, err := os.ReadFile(full)
			if err != nil {
				fmt.Fprintf(warn, "jidoka: left out the home repository's skill in %s: %v\n", relative, err)
				continue
			}
			skill, err := factory.ParseSkill(string(body))
			switch {
			case err != nil:
				fmt.Fprintf(warn, "jidoka: left out the home repository's skill in %s: SKILL.md: %v\n", relative, err)
			case skill.Name != filepath.Base(relative):
				fmt.Fprintf(warn, "jidoka: left out the home repository's skill in %s: SKILL.md names the skill %q, not its folder's\n", relative, skill.Name)
			case slices.Contains(taken, skill.Name):
				fmt.Fprintf(warn, "jidoka: left out the home repository's skill in %s: the factory has a skill %s, which wins\n", relative, skill.Name)
			case slices.ContainsFunc(skills, func(listed listedSkill) bool { return listed.Name == skill.Name }):
				fmt.Fprintf(warn, "jidoka: left out the home repository's skill in %s: the home has another skill %s, listed first\n", relative, skill.Name)
			default:
				skills = append(skills, listedSkill{Skill: skill, Path: full})
			}
		}
	}
	return skills
}
