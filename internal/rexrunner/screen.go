package rexrunner

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/runner"
)

// Screen removes the control characters of the steps, because Rex takes commands from what a tab shows.
type Screen struct {
	out   io.Writer
	title string
}

func NewScreen(out io.Writer, request runnerv1.RunRequest) *Screen {
	screen := &Screen{out: out, title: request.JobID + " " + request.Pipeline}
	screen.report("working", "starts")
	return screen
}

func (s *Screen) report(state, message string) {
	text := func(value string) string {
		return base64.StdEncoding.EncodeToString([]byte(truncate(plain(value), 180)))
	}
	// This is the Program Status Protocol of Rex.
	fmt.Fprintf(s.out, "\x1b]7501;state=%s:app=jidoka:title=%s:msg=%s\x1b\\", state, text(s.title), text(message))
}

func (s *Screen) Ended(result runner.RunResult) {
	state, message := "done", string(result.State)
	if result.State != runner.StateSucceeded && result.GateStep == "" {
		state = "error"
	}
	if result.Error != "" {
		message += ": " + result.Error
	}
	fmt.Fprintln(s.out, plain(message))
	s.report(state, message)
}

func (s *Screen) Write(lines []byte) (int, error) {
	for line := range strings.Lines(string(lines)) {
		var event runner.Event
		if json.Unmarshal([]byte(line), &event) != nil {
			continue
		}
		switch event.Type {
		case "run.started":
			s.started(event.Message)
		case "process.output":
			if output, err := base64.StdEncoding.DecodeString(event.Data); err == nil {
				fmt.Fprint(s.out, plain(string(output)))
			}
		}
	}
	return len(lines), nil
}

func (s *Screen) started(message string) {
	name := strings.TrimPrefix(message, "command=")
	fmt.Fprintf(s.out, "\n== %s\n", plain(name))
	s.report("working", name)
}

func plain(text string) string {
	return strings.Map(func(char rune) rune {
		if char == '\n' || char == '\t' {
			return char
		}
		if unicode.IsControl(char) || char == unicode.ReplacementChar {
			return -1
		}
		return char
	}, strings.ReplaceAll(text, "\r\n", "\n"))
}

func truncate(text string, limit int) string {
	text = strings.ReplaceAll(text, "\n", " ")
	for index := range text {
		if index > limit {
			return text[:index]
		}
	}
	return text
}
