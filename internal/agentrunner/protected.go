package agentrunner

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/LeonBerner/tsune/internal/sandbox"
)

const (
	tsuneFolder   = ".tsune"
	factoryFolder = "factory"
	sshAgentEnv   = "SSH_AUTH_SOCK"
)

func (s Settings) protectedPaths(home string) []string {
	paths := []string{filepath.Join(home, tsuneFolder), s.TokenFile, s.DataDirectory}
	for _, credential := range s.Credentials {
		paths = append(paths, credential.File)
	}
	return append(paths, s.Sandbox.Deny...)
}

func (l *Local) sandboxOptions() (sandbox.Options, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return sandbox.Options{}, fmt.Errorf("sandbox: find user home directory: %w", err)
	}
	program, err := os.Executable()
	if err != nil {
		return sandbox.Options{}, fmt.Errorf("sandbox: find the program of the runner: %w", err)
	}
	folder := filepath.Join(home, tsuneFolder)
	return sandbox.Options{
		Read:       l.config.Sandbox.Read,
		Write:      l.config.Sandbox.Write,
		Home:       home,
		Protect:    append(l.config.protectedPaths(home), linksIn(folder)...),
		Unwritable: append([]string{program, filepath.Join(folder, factoryFolder)}, l.config.Sandbox.Unwritable...),
		Agent:      l.getenv(sshAgentEnv),
	}, nil
}

// A step can read a factory that a link leads to, as it can read a factory in any other folder.
func linksIn(folder string) []string {
	entries, _ := os.ReadDir(folder)
	var links []string
	for _, entry := range entries {
		if entry.Type()&fs.ModeSymlink != 0 && entry.Name() != factoryFolder {
			links = append(links, filepath.Join(folder, entry.Name()))
		}
	}
	return links
}

func warnAboutClosedPaths(log io.Writer, options sandbox.Options) {
	for _, read := range options.ClosedReads() {
		fmt.Fprintf(log, "tsune: warning: sandbox.read: no step can read %s, because %s\n", read.Path, closedBecause(read.Path, read.Protected))
	}
	program, _, _ := sandbox.Follow(options.Unwritable[0])
	if closed := options.ClosedBy(program); closed != "" {
		fmt.Fprintf(log, "tsune: warning: no step can run %s, because %s. Install tsune in another folder\n", program, closedBecause(program, closed))
	}
}

func closedBecause(path, protected string) string {
	if path == protected {
		return "the runner closes it to every step"
	}
	return "it is in " + protected + ", which the runner closes to every step"
}
