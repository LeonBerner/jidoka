package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// printText writes the exact text, except to a terminal, where a control
// character could hide or change what a person reads.
func printText(out io.Writer, text string) error {
	if file, ok := out.(interface{ Fd() uintptr }); ok && isatty.IsTerminal(file.Fd()) {
		text = visibleControls(text)
	}
	return writeAnswer(out, text)
}

func shownTime(at *timestamppb.Timestamp) string {
	if at == nil {
		return "-"
	}
	return at.AsTime().Format(time.RFC3339)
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

func isControl(r rune) bool {
	return r != '\n' && r != '\t' && (unicode.IsControl(r) || unicode.Is(unicode.Cf, r))
}

func visibleControls(text string) string {
	var visible strings.Builder
	for len(text) > 0 {
		r, size := utf8.DecodeRuneInString(text)
		switch {
		case r == utf8.RuneError && size == 1:
			fmt.Fprintf(&visible, `\x%02x`, text[0])
		case !isControl(r):
			visible.WriteString(text[:size])
		case r == '\r':
			visible.WriteString(`\r`)
		case r < utf8.RuneSelf:
			fmt.Fprintf(&visible, `\x%02x`, r)
		case r > 0xffff:
			fmt.Fprintf(&visible, `\U%08x`, r)
		default:
			fmt.Fprintf(&visible, `\u%04x`, r)
		}
		text = text[size:]
	}
	return visible.String()
}

// oneLine keeps text of an issue or an agent from moving the cursor of the
// terminal.
func oneLine(text string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, text)
}

func enumWord(value protoreflect.Enum, prefix string) string {
	known := value.Descriptor().Values().ByNumber(value.Number())
	if known == nil {
		return fmt.Sprintf("unknown (%d)", value.Number())
	}
	return strings.ToLower(strings.TrimPrefix(string(known.Name()), prefix))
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
		if !isControl(r) {
			escaped.WriteRune(r)
			continue
		}
		for _, unit := range utf16.Encode([]rune{r}) {
			fmt.Fprintf(&escaped, `\u%04x`, unit)
		}
	}
	return escaped.String(), nil
}
