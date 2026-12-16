package runnerv1

import (
	"bytes"
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// SecretMask stands in for a secret in run output and reports.
const SecretMask = "***"

// minSecretLength is the shortest value masked. A shorter one is too likely
// to be an ordinary word or number in the output.
const minSecretLength = 8

// maxHeld is the most a Masker holds back when a stream ends in what could
// be the start of a secret. A longer start is let out masked as far as it is
// known.
const maxHeld = 4 << 10

// secretShape is a token that looks the same wherever it comes from, so it is
// masked even when the runner does not know its value: a fixed start, then
// the characters the rest is made of. name says what it is to a person.
type secretShape struct {
	name, start, rest string
	// least is the fewest characters of rest that make a whole token.
	least int
}

const gitHubToken = "a GitHub token"

var secretShapes = []secretShape{
	{gitHubToken, "ghp_", "[A-Za-z0-9]", 36}, {gitHubToken, "gho_", "[A-Za-z0-9]", 36}, {gitHubToken, "ghs_", "[A-Za-z0-9]", 36},
	{gitHubToken, "ghu_", "[A-Za-z0-9]", 36}, {gitHubToken, "ghr_", "[A-Za-z0-9]", 36},
	{gitHubToken, "github_pat_", "[A-Za-z0-9_]", 60}, // fine-grained
	{"an Anthropic or OpenAI key", "sk-", "[A-Za-z0-9_-]", 20},
	{"a Jidoka token", "mch_", "[0-9a-f]", 32},
	{"an AWS access key ID", "AKIA", "[0-9A-Z]", 16},
}

var (
	// wholeSecret matches every whole token of a known shape.
	wholeSecret = regexp.MustCompile(shapePattern(func(shape secretShape) string {
		return regexp.QuoteMeta(shape.start) + shape.rest + "{" + strconv.Itoa(shape.least) + ",}"
	}))
	// secretStart matches, at the end of a stream so far, a word that could
	// still grow into a token of a known shape.
	secretStart = regexp.MustCompile(shapePattern(func(shape secretShape) string {
		var starts []string
		for length := 1; length < len(shape.start); length++ {
			starts = append(starts, regexp.QuoteMeta(shape.start[:length]))
		}
		return "(?:" + strings.Join(append(starts, regexp.QuoteMeta(shape.start)+shape.rest+"*"), "|") + ")"
	}) + "$")

	privateKeyBlock = regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`)
	privateKeyBegin = regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)
	privateKeyEnd   = regexp.MustCompile(`-----END [A-Z ]*PRIVATE KEY-----`)
	// keyMarkerStart matches, at the end of a stream so far, what could still
	// grow into a private key's first or last line.
	keyMarkerStart = regexp.MustCompile(`-{1,5}$|-----[A-Z ]*-{0,4}$`)
)

func shapePattern(each func(secretShape) string) string {
	parts := make([]string, len(secretShapes))
	for index, shape := range secretShapes {
		parts[index] = each(shape)
	}
	return `\b(?:` + strings.Join(parts, "|") + `)`
}

// MaskSecrets replaces in text each of values that is 8 characters or
// longer, every token of a known shape, and every private key block, with
// SecretMask.
func MaskSecrets(text string, values ...string) string {
	text = privateKeyBlock.ReplaceAllString(text, SecretMask)
	return string(maskText([]byte(text), secretValues(values)))
}

// Quote is text as Jidoka quotes it: with its secrets masked, and cut to at
// most limit bytes on a character's edge.
func Quote(text string, limit int) string {
	text = strings.TrimSpace(MaskSecrets(text))
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "…"
}

// SecretFinding is where a text holds a secret. It never holds the secret.
type SecretFinding struct {
	// Name says what the secret looks like, such as "a GitHub token". It is
	// empty for one of the values the caller gave, values[Value].
	Name  string
	Value int
	// Offset is the byte of the text the secret starts at.
	Offset int
}

// FindSecrets finds in text what MaskSecrets masks, in order: each of values
// that is 8 characters or longer and every token of a known shape. It also
// finds the first line of every private key, whether or not its last line is
// there.
func FindSecrets(text string, values ...string) []SecretFinding {
	type span struct {
		SecretFinding
		end int
	}
	var spans []span
	for index, value := range values {
		if len(value) < minSecretLength {
			continue
		}
		for from := 0; ; {
			at := strings.Index(text[from:], value)
			if at < 0 {
				break
			}
			spans = append(spans, span{SecretFinding{Value: index, Offset: from + at}, from + at + len(value)})
			from += at + len(value)
		}
	}
	for _, at := range wholeSecret.FindAllStringIndex(text, -1) {
		shape := secretShapes[slices.IndexFunc(secretShapes, func(shape secretShape) bool {
			return strings.HasPrefix(text[at[0]:], shape.start)
		})]
		spans = append(spans, span{SecretFinding{Name: shape.name, Offset: at[0]}, at[1]})
	}
	for _, at := range privateKeyBegin.FindAllStringIndex(text, -1) {
		spans = append(spans, span{SecretFinding{Name: "a private key", Offset: at[0]}, at[1]})
	}
	slices.SortStableFunc(spans, func(a, b span) int { return cmp.Compare(a.Offset, b.Offset) })
	// One secret can be found both as a value and by its shape.
	var found []SecretFinding
	end := 0
	for _, each := range spans {
		if each.Offset >= end {
			found, end = append(found, each.SecretFinding), each.end
		}
	}
	return found
}

func secretValues(values []string) [][]byte {
	var kept [][]byte
	for _, value := range values {
		if len(value) >= minSecretLength {
			kept = append(kept, []byte(value))
		}
	}
	return kept
}

func maskText(text []byte, values [][]byte) []byte {
	for _, value := range values {
		text = bytes.ReplaceAll(text, value, []byte(SecretMask))
	}
	return wholeSecret.ReplaceAll(text, []byte(SecretMask))
}

// Masker masks secrets in a stream as it arrives. It lets out at once all
// but what could be the start of a secret, which it holds back until the
// stream shows whether it is one, so a secret written in two parts is whole
// when it is masked. It drops each private key block whole.
type Masker struct {
	values [][]byte
	held   []byte
	inKey  bool
}

// NewMasker masks values, and every token of a known shape.
func NewMasker(values ...string) *Masker {
	return &Masker{values: secretValues(values)}
}

// Write takes the next part of the stream and returns what of it is ready,
// masked.
func (m *Masker) Write(chunk []byte) []byte {
	m.held = append(m.held, chunk...)
	keep := min(m.startOfSecret(), maxHeld, len(m.held))
	ready := m.mask(m.held[:len(m.held)-keep])
	m.held = append(m.held[:0], m.held[len(m.held)-keep:]...)
	return ready
}

// Flush returns the rest of the stream, masked.
func (m *Masker) Flush() []byte {
	ready := m.mask(m.held)
	m.held = nil
	return ready
}

// startOfSecret is how many bytes at the end of the held text could still
// grow into a secret. Write holds back at most maxHeld bytes, so the patterns
// search only the last maxHeld, not the whole chunk.
func (m *Masker) startOfSecret() int {
	longest := 0
	for _, value := range m.values {
		for length := min(len(value)-1, len(m.held)); length > longest; length-- {
			if bytes.HasSuffix(m.held, value[:length]) {
				longest = length
				break
			}
		}
	}
	tail := m.held[len(m.held)-min(len(m.held), maxHeld):]
	for _, pattern := range []*regexp.Regexp{secretStart, keyMarkerStart} {
		if at := pattern.FindIndex(tail); at != nil {
			longest = max(longest, len(tail)-at[0])
		}
	}
	return longest
}

// mask masks text, and drops what of it is inside a private key.
func (m *Masker) mask(text []byte) []byte {
	if m.inKey {
		at := privateKeyEnd.FindIndex(text)
		if at == nil {
			return nil
		}
		m.inKey = false
		return m.mask(text[at[1]:])
	}
	if at := privateKeyBegin.FindIndex(text); at != nil {
		m.inKey = true
		before := maskText(append([]byte(nil), text[:at[0]]...), m.values)
		return append(append(before, SecretMask...), m.mask(text[at[1]:])...)
	}
	return maskText(append([]byte(nil), text...), m.values)
}
