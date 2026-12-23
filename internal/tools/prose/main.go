// Command prose warns about text that breaks the rules of docs/writing.md that a program can check.
// It reads the Markdown files, and the comments of the Go, proto, TypeScript, shell and Python files
// that Git tracks. A warning never makes it fail.
//
//	prose [-since <commit>] [-github]
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func main() {
	since := flag.String("since", "", "read only the files that changed since this commit")
	github := flag.Bool("github", false, "print each warning as an annotation of GitHub Actions")
	flag.Parse()
	if err := run(*since, *github); err != nil {
		fmt.Fprintln(os.Stderr, "prose:", err)
		os.Exit(1)
	}
}

func run(since string, github bool) error {
	files, err := readFiles(since)
	if err != nil {
		return err
	}
	problems := check(files)
	for _, p := range problems {
		if github {
			fmt.Println(p.annotation())
		} else {
			fmt.Println(p)
		}
	}
	fmt.Printf("Warnings: %d, in %d files. They are advice from docs/writing.md.\n", len(problems), len(files))
	return nil
}

func (p problem) String() string {
	return fmt.Sprintf("%s:%d %s", p.file, p.line, p.text)
}

var escape = strings.NewReplacer("%", "%25", "\r", "%0D", "\n", "%0A")

func (p problem) annotation() string {
	property := strings.NewReplacer(":", "%3A", ",", "%2C")
	return fmt.Sprintf("::warning file=%s,line=%d,title=Writing::%s", property.Replace(escape.Replace(p.file)), p.line, escape.Replace(p.text))
}

func readFiles(since string) (map[string][]byte, error) {
	root, err := git("rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	root = strings.TrimSpace(root)
	list := []string{"-C", root, "ls-files", "-z"}
	if since != "" {
		list = []string{"-C", root, "diff", "--name-only", "--diff-filter=d", "-z", since + "...HEAD"}
	}
	names, err := git(list...)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for name := range strings.SplitSeq(strings.TrimSuffix(names, "\x00"), "\x00") {
		content, err := os.ReadFile(filepath.Join(root, name))
		if name == "" || errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[name] = content
	}
	return files, nil
}

func git(args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Stderr = os.Stderr
	output, err := command.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return string(output), nil
}
