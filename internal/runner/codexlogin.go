package runner

import (
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// codexLoginTimeout bounds codex login, which only writes a file.
const codexLoginTimeout = 30 * time.Second

// loginCodex logs Codex in to the run's private home with the runner's
// OPENAI_API_KEY, so a Codex step sends it: codex exec reads no
// OPENAI_API_KEY of its own (docs/credentials.md, Spike results). The key
// goes on stdin, never on the command line. Nothing happens without a key or
// without codex on the runner's own PATH, the one before the factory's
// scripts, so no factory file runs here. environment is the steps', so the
// login lands in the HOME or CODEX_HOME a step's codex reads.
func loginCodex(base, environment []string) error {
	key := lastValue(environment, "OPENAI_API_KEY")
	if key == "" {
		return nil
	}
	path := lastValue(base, "PATH")
	if path == "" {
		path = defaultPath
	}
	program := ""
	for _, directory := range filepath.SplitList(path) {
		if found, err := exec.LookPath(filepath.Join(directory, "codex")); err == nil && filepath.IsAbs(found) {
			program = found
			break
		}
	}
	if program == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), codexLoginTimeout)
	defer cancel()
	login := exec.CommandContext(ctx, program, "login", "--with-api-key")
	login.Env = environment
	login.Stdin = strings.NewReader(key)
	// Its output is not kept: it could echo the key.
	if err := login.Run(); err != nil {
		return fmt.Errorf("log Codex in with OPENAI_API_KEY: %s login --with-api-key: %w", program, err)
	}
	return nil
}

// lastValue is the value of name in environment, the last one when it is
// listed twice, as a process sees it.
func lastValue(environment []string, name string) string {
	value := ""
	for _, entry := range environment {
		if found, ok := strings.CutPrefix(entry, name+"="); ok {
			value = found
		}
	}
	return value
}
