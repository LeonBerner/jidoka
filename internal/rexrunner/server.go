package rexrunner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"
)

var (
	errNotFound = errors.New("not found")
	// The programs on a server that does not answer can still run.
	errAway = errors.New("the Rex server does not answer")
	// Rex ends the programs of a server that stops.
	errStopped   = errors.New("no Rex server runs there")
	errRestarted = errors.New("the Rex server started again")
)

type tab struct {
	Server  string `json:"server"`
	Session string `json:"session"`
	Block   string `json:"block"`
	// After a restart, the block has the same ID and a new shell in it, and only this is different.
	Instance string `json:"instance"`
}

type server interface {
	Instance(ctx context.Context) (string, error)
	Sockets(ctx context.Context) ([]string, error)
	// A remote path starts at the home directory of the host.
	Put(ctx context.Context, opened tab, local, remote string) error
	Get(ctx context.Context, opened tab, remote, local string) error
	Open(ctx context.Context, label string, command []string) (tab, error)
	HidesInput(ctx context.Context, opened tab) (bool, error)
	Type(ctx context.Context, opened tab, text []byte) error
	Interrupt(ctx context.Context, opened tab) error
	Ended(ctx context.Context, opened tab) (bool, error)
	Screen(ctx context.Context, opened tab) (string, error)
	Close(ctx context.Context, opened tab) error
}

const (
	commandTimeout = 60 * time.Second
	maxAnswerBytes = 1 << 20

	statusNotFound = 3
	statusAway     = 4
)

// rex can start a server, which keeps the environment that it gets, so it gets no key of the runner.
var rexEnvironment = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TMPDIR", "SSH_AUTH_SOCK", "XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "REX_CONFIG"}

type command struct {
	program string
	address string
}

func (c command) run(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	process := exec.CommandContext(ctx, c.program, append([]string{"-S", c.address}, args...)...)
	process.WaitDelay = time.Second
	process.Stdin = bytes.NewReader(stdin)
	process.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		name, _, _ := strings.Cut(entry, "=")
		return !slices.Contains(rexEnvironment, name)
	})
	var stdout, stderr bytes.Buffer
	process.Stdout, process.Stderr = &stdout, &stderr
	err := process.Run()
	if err == nil {
		if stdout.Len() > maxAnswerBytes {
			return nil, fmt.Errorf("rex %s: the answer is too long", args[0])
		}
		return stdout.Bytes(), nil
	}
	said := strings.TrimSpace(stderr.String())
	kind := errAway
	var exit *exec.ExitError
	if errors.As(err, &exit) && ctx.Err() == nil {
		switch {
		case strings.Contains(said, "no Rex server is running at"):
			kind = errStopped
		case exit.ExitCode() == statusNotFound, strings.HasPrefix(said, "Error: not found:"):
			kind = errNotFound
		case exit.ExitCode() != statusAway:
			kind = err
		}
	}
	said, _, _ = strings.Cut(said, "\n")
	return nil, fmt.Errorf("rex %s: %w: %s", args[0], kind, said)
}

func (c command) read(ctx context.Context, answer any, args ...string) error {
	body, err := c.run(ctx, nil, args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, answer); err != nil {
		return fmt.Errorf("rex %s: read the answer: %w", args[0], err)
	}
	return nil
}

type serverStatus struct {
	Instance  string `json:"instance_id"`
	Listeners []struct {
		Endpoint  string   `json:"endpoint"`
		Transport string   `json:"transport"`
		Addresses []string `json:"addresses"`
	} `json:"listeners"`
}

func (c command) status(ctx context.Context) (serverStatus, error) {
	var status serverStatus
	err := c.read(ctx, &status, "api", "call", "server.status")
	return status, err
}

func (c command) Sockets(ctx context.Context) ([]string, error) {
	status, err := c.status(ctx)
	if err != nil {
		return nil, err
	}
	return status.sockets()
}

func (s serverStatus) sockets() ([]string, error) {
	var sockets []string
	for _, listener := range s.Listeners {
		if listener.Transport != "unix" {
			return nil, fmt.Errorf("the Rex server listens on %s, which a step in the sandbox can reach: use a server that listens only on a Unix socket", listener.Endpoint)
		}
		sockets = append(sockets, listener.Addresses...)
	}
	if len(sockets) == 0 {
		return nil, errors.New("the Rex server names no socket, so the sandbox cannot protect it")
	}
	return sockets, nil
}

func (c command) Instance(ctx context.Context) (string, error) {
	status, err := c.status(ctx)
	if err != nil {
		return "", err
	}
	if status.Instance == "" {
		return "", errors.New("rex api: the server has no instance ID")
	}
	return status.Instance, nil
}

func (c command) Put(ctx context.Context, opened tab, local, remote string) error {
	_, err := c.run(ctx, nil, "cp", "-s", opened.Session, local, ":"+remote)
	return err
}

func (c command) Get(ctx context.Context, opened tab, remote, local string) error {
	_, err := c.run(ctx, nil, "cp", "-s", opened.Session, ":"+remote, local)
	return err
}

func (c command) Open(ctx context.Context, label string, program []string) (tab, error) {
	instance, err := c.Instance(ctx)
	if err != nil {
		return tab{}, err
	}
	var created struct {
		Session string `json:"session_id"`
		Windows []struct {
			Blocks []string `json:"block_ids"`
		} `json:"initial_windows"`
	}
	if err := c.read(ctx, &created, append([]string{"new", label, "--json", "--keep-open", "--"}, program...)...); err != nil {
		return tab{}, err
	}
	if created.Session == "" || len(created.Windows) != 1 || len(created.Windows[0].Blocks) != 1 {
		return tab{}, errors.New("rex new: the answer names no block")
	}
	return tab{Server: c.address, Session: created.Session, Block: created.Windows[0].Blocks[0], Instance: instance}, nil
}

func (c command) block(ctx context.Context, answer any, opened tab, method string) error {
	return c.read(ctx, answer, "block", "call", "-s", opened.Session, "-b", opened.Block, method)
}

func (c command) HidesInput(ctx context.Context, opened tab) (bool, error) {
	mode := struct {
		Echo bool `json:"echo"`
	}{Echo: true}
	err := c.block(ctx, &mode, opened, "input_mode")
	return !mode.Echo, err
}

func (c command) Type(ctx context.Context, opened tab, text []byte) error {
	_, err := c.run(ctx, text, "send", "-s", opened.Session, "-b", opened.Block)
	return err
}

func (c command) Interrupt(ctx context.Context, opened tab) error {
	_, err := c.run(ctx, nil, "send-key", "-s", opened.Session, "-b", opened.Block, "ctrl+c")
	return err
}

func (c command) Ended(ctx context.Context, opened tab) (bool, error) {
	var process struct {
		LastExit *struct{} `json:"last_exit"`
	}
	err := c.block(ctx, &process, opened, "process")
	return process.LastExit != nil, err
}

func (c command) Screen(ctx context.Context, opened tab) (string, error) {
	body, err := c.run(ctx, nil, "capture", "-s", opened.Session, "-b", opened.Block, "--trim")
	return string(body), err
}

func (c command) Close(ctx context.Context, opened tab) error {
	_, err := c.run(ctx, nil, "kill", opened.Session)
	return err
}
