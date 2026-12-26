package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

type confirmation struct{ yes bool }

func (c *confirmation) add(command *cobra.Command) {
	command.Flags().BoolVar(&c.yes, "yes", false, "do not ask. A script must give this, and so must a call with --json")
}

func (c confirmation) check(options *commandOptions, asJSON bool) error {
	terminal, _ := options.stdin.(*os.File)
	if c.yes || !asJSON && isTerminal(terminal) && isTerminal(options.stderr) && !inBackground(terminal) {
		return nil
	}
	return wrongUse(errors.New("this command asks first, and nobody can answer here. If you are sure, add --yes"))
}

func (c confirmation) ask(ctx context.Context, options *commandOptions, question string) error {
	if c.yes {
		return nil
	}
	if terminal, ok := options.stdin.(*os.File); ok {
		// What came before the question, such as a pasted line, is no answer to it.
		if err := discardInput(terminal); err != nil {
			return fmt.Errorf("empty the input of the terminal before a question: %w", err)
		}
	}
	fmt.Fprintf(options.stderr, "%s [y/N] ", question)
	typed, err := besideContext(ctx, func() (string, error) {
		return bufio.NewReader(io.LimitReader(options.stdin, 1024)).ReadString('\n')
	})
	if err != nil {
		fmt.Fprintln(options.stderr)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if answer := strings.ToLower(strings.TrimSpace(typed)); err == nil && (answer == "y" || answer == "yes") {
		return nil
	}
	return &failure{kind: refused, err: errors.New("nothing changed, because the answer was not yes")}
}
