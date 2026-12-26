package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/mattn/go-isatty"
)

// printText writes the exact text, except to a terminal, where a control
// character could hide or change what a person reads.
func printText(out io.Writer, text string) error {
	if file, ok := out.(interface{ Fd() uintptr }); ok && isatty.IsTerminal(file.Fd()) {
		text = visibleControls(text)
	}
	_, err := io.WriteString(out, text)
	return err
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

// printJSON escapes the control characters that encoding/json writes as they are.
func printJSON(out io.Writer, value any) error {
	var encoded strings.Builder
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return err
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
	_, err := io.WriteString(out, escaped.String())
	return err
}
