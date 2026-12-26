package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/LeonBerner/tsune/internal/platform/termtext"
)

// printText writes the exact text, except to a terminal, where a control
// character could hide or change what a person reads.
func printText(out io.Writer, text string) error {
	if file, ok := out.(interface{ Fd() uintptr }); ok && isatty.IsTerminal(file.Fd()) {
		text = termtext.VisibleControls(text)
	}
	return writeAnswer(out, text)
}

func writeAnswer(out io.Writer, text string) error {
	if _, err := io.WriteString(out, text); err != nil {
		return &failure{kind: failed, err: fmt.Errorf("write the answer: %w", err)}
	}
	return nil
}

func endWritesAfter(out io.Writer, left time.Duration) {
	if pipe, ok := out.(interface{ SetWriteDeadline(time.Time) error }); ok {
		_ = pipe.SetWriteDeadline(time.Now().Add(left))
	}
}

const jsonFlag = "json"

func addJSONFlag(command *cobra.Command, asJSON *bool) {
	command.Flags().BoolVar(asJSON, jsonFlag, false, "print the answer as JSON")
}

func printAnswer(out io.Writer, asJSON bool, answer any, text func(io.Writer)) error {
	if asJSON {
		return printJSON(out, answer)
	}
	var written strings.Builder
	text(&written)
	return writeAnswer(out, written.String())
}

func printJSON(out io.Writer, value any) error {
	if message, ok := value.(proto.Message); ok {
		value = apiMessage{message}
	}
	text, err := encodeJSON(value, "  ")
	if err != nil {
		return err
	}
	return writeAnswer(out, text)
}

type apiMessage struct{ proto.Message }

func (m apiMessage) MarshalJSON() ([]byte, error) {
	return protojson.MarshalOptions{EmitDefaultValues: true}.Marshal(m.Message)
}

// encodeJSON escapes the control characters that encoding/json writes as they are.
func encodeJSON(value any, indent string) (string, error) {
	var encoded strings.Builder
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", indent)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	var escaped strings.Builder
	for _, r := range encoded.String() {
		if !termtext.IsControl(r) {
			escaped.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&escaped, `\u%04x`, unit)
		}
	}
	return escaped.String(), nil
}
