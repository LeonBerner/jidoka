//go:build darwin || linux

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/LeonBerner/tsune/internal/cli"
)

// The release, the Dockerfiles and CI set version with -ldflags "-X main.version=...", which does
// nothing for a constant or for another name.
var version = "dev"

func main() {
	os.Exit(run())
}

func run() int {
	if err := cli.HideEnvironment(os.Args[1:]); err != nil {
		return cli.FailToStart(os.Args[1:], os.Stderr, err)
	}
	sigpipe := make(chan os.Signal, 1)
	signal.Notify(sigpipe, syscall.SIGPIPE)
	defer signal.Stop(sigpipe)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	stdout, closeStdout, err := interruptibleOutput(os.Stdout)
	if err != nil {
		return cli.FailToStart(os.Args[1:], os.Stderr, fmt.Errorf("prepare stdout: %w", err))
	}
	defer closeStdout()
	stderr, closeStderr, err := interruptibleOutput(os.Stderr)
	if err != nil {
		return cli.FailToStart(os.Args[1:], os.Stderr, fmt.Errorf("prepare stderr: %w", err))
	}
	defer closeStderr()

	return cli.Execute(ctx, os.Args[1:], os.Stdin, stdout, stderr, version)
}

// On a pipe or socket, a blocking write to a reader that stopped can never end, and an interrupt
// cannot end it either.
func interruptibleOutput(file *os.File) (*os.File, func(), error) {
	info, err := file.Stat()
	if err != nil {
		return nil, func() {}, err
	}
	if info.Mode()&(os.ModeNamedPipe|os.ModeSocket) == 0 {
		return file, func() {}, nil
	}
	descriptor, err := syscall.Dup(int(file.Fd()))
	if err != nil {
		return nil, func() {}, err
	}
	syscall.CloseOnExec(descriptor)
	if err := syscall.SetNonblock(descriptor, true); err != nil {
		_ = syscall.Close(descriptor)
		return nil, func() {}, err
	}
	duplicate := os.NewFile(uintptr(descriptor), file.Name())
	if duplicate == nil {
		_ = syscall.Close(descriptor)
		return nil, func() {}, fmt.Errorf("wrap duplicated descriptor")
	}
	return duplicate, func() { _ = duplicate.Close() }, nil
}
