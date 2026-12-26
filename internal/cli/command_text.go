package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/pflag"
)

// The control plane refuses a longer call.
const maxCallBytes = 1 << 20

const fromStdin = "-"

// textSource is where a person gives the text of a command: in an argument, on stdin or in a file.
type textSource struct {
	name     string
	argument *string
	file     *string
}

const fileFlag = "file"

func textSourceOf(name string, args []string, flags *pflag.FlagSet) (textSource, error) {
	source := textSource{name: name}
	file := flags.Lookup(fileFlag)
	if len(args) > 1 {
		others := "You can also give - for stdin"
		if file != nil {
			others += ", or --" + fileFlag
		}
		return source, wrongUse(fmt.Errorf("the %s must be one argument, so put it in quotes. %s", name, others))
	}
	if file != nil && file.Changed {
		path := file.Value.String()
		source.file = &path
	}
	if len(args) == 1 {
		source.argument = &args[0]
	}
	if source.argument != nil && source.file != nil {
		return source, wrongUse(fmt.Errorf("give the %s only once: as an argument, on stdin with -, or with --file", name))
	}
	return source, nil
}

func (s textSource) given() bool { return s.argument != nil || s.file != nil }

func (s textSource) read(ctx context.Context, options *commandOptions) (string, error) {
	var text string
	switch {
	case s.argument != nil && *s.argument != fromStdin:
		text = *s.argument
	case s.argument != nil || *s.file == fromStdin:
		if isTerminal(options.stdin) {
			fmt.Fprintf(options.stderr, "Type the %s, and end it with Ctrl+D on a line of its own.\n", s.name)
		}
		read, err := besideContext(ctx, func() (string, error) { return readStart(options.stdin) })
		if err != nil {
			if isTerminal(options.stdin) {
				fmt.Fprintln(options.stderr)
			}
			return "", fmt.Errorf("read the %s from stdin: %w", s.name, err)
		}
		text = read
	default:
		read, err := besideContext(ctx, func() (string, error) {
			file, err := os.Open(*s.file)
			if err != nil {
				return "", err
			}
			defer file.Close()
			return readStart(file)
		})
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if err != nil {
			return "", wrongUse(fmt.Errorf("read the %s: %w", s.name, err))
		}
		text = read
	}
	switch {
	case len(text) > maxCallBytes:
		return "", tooLong(s.name)
	case !utf8.ValidString(text):
		return "", wrongUse(fmt.Errorf("the %s is not UTF-8 text", s.name))
	case strings.TrimSpace(text) == "":
		return "", wrongUse(fmt.Errorf("the %s is empty", s.name))
	}
	return text, nil
}

func tooLong(name string) error {
	return wrongUse(fmt.Errorf("the %s is too long, because a call to the control plane has at most 1 MiB", name))
}

func readStart(from io.Reader) (string, error) {
	if from == nil {
		return "", errors.New("there is no input")
	}
	body, err := io.ReadAll(io.LimitReader(from, maxCallBytes+1))
	return string(body), err
}

// besideContext ends with the context, because Ctrl+C does not end a read of a terminal or a pipe.
func besideContext(ctx context.Context, read func() (string, error)) (string, error) {
	type answer struct {
		text string
		err  error
	}
	answers := make(chan answer, 1)
	go func() {
		text, err := read()
		answers <- answer{text, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case got := <-answers:
		return got.text, got.err
	}
}
