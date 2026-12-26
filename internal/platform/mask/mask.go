// Package mask hides secrets in text, or finds them.
package mask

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

// A shorter value is too likely to be an ordinary word or number in the output.
const minSecretLength = 8

const maxHeld = 4 << 10

type secretShape struct {
	name, start, rest string
	// least is the fewest characters of rest that make a whole token.
	least int
}

const gitHubToken = "a GitHub token"

var secretShapes = []secretShape{
	{gitHubToken, "ghp_", "[A-Za-z0-9]", 36}, {gitHubToken, "gho_", "[A-Za-z0-9]", 36}, {gitHubToken, "ghs_", "[A-Za-z0-9]", 36},
	// GitHub's newer App tokens are ghs_APPID_JWT, of about 520 characters. The
	// high least keeps out ordinary names, which can hold the same characters.
	{gitHubToken, "ghs_", "[A-Za-z0-9_.-]", 100},
	{gitHubToken, "ghu_", "[A-Za-z0-9]", 36}, {gitHubToken, "ghr_", "[A-Za-z0-9]", 36},
	{gitHubToken, "github_pat_", "[A-Za-z0-9_]", 60}, // fine-grained
	{"an Anthropic or OpenAI key", "sk-", "[A-Za-z0-9_-]", 20},
	{"a Tsune token", "mch_", "[0-9a-f]", 32},
	{"an AWS access key ID", "AKIA", "[0-9A-Z]", 16},
}

var (
	wholeSecret = regexp.MustCompile(shapePattern(func(shape secretShape) string {
		return regexp.QuoteMeta(shape.start) + shape.rest + "{" + strconv.Itoa(shape.least) + ",}"
	}))
	// secretStart matches a word at the end of the stream that could still grow
	// into a token of a known shape.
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
	keyMarkerStart  = regexp.MustCompile(`-{1,5}$|-----[A-Z ]*-{0,4}$`)
	// openPrivateKey is a private key with no last line, up to the first line
	// that cannot be part of it. Its lines end as in a file, or with the \n or
	// \r\n that JSON writes.
	openPrivateKey = regexp.MustCompile(`(?m)-----BEGIN [A-Z ]*PRIVATE KEY-----(?:\s+[A-Za-z0-9+/=]+\r?$|\s+(?:Proc-Type|DEK-Info):.*$|\s*(?:\\[rn])+(?:(?:Proc-Type|DEK-Info):[^\\"\n]*|[A-Za-z0-9+/=]+))*`)

	anyGitHubToken = regexp.MustCompile(`(?i)(github_pat_[A-Za-z0-9_]+|gh[pousr]_[A-Za-z0-9_.-]+)`)
)

func shapePattern(each func(secretShape) string) string {
	parts := make([]string, len(secretShapes))
	for index, shape := range secretShapes {
		parts[index] = each(shape)
	}
	return `\b(?:` + strings.Join(parts, "|") + `)`
}

// MaskSecrets replaces with SecretMask each of values in text that is 8
// characters or longer. It also replaces every token of a known shape and
// every private key. When the last line of a key is not there, it replaces the
// lines after the first that can be part of the key.
func MaskSecrets(text string, values ...string) string {
	text = privateKeyBlock.ReplaceAllString(text, SecretMask)
	text = string(maskText([]byte(text), secretValues(values)))
	return openPrivateKey.ReplaceAllString(text, SecretMask)
}

// ReplaceGitHubTokens replaces every GitHub token of any length. Use it only for
// text from GitHub or gh, because it also replaces a name such as ghs_token.go.
func ReplaceGitHubTokens(text, with string) string {
	return anyGitHubToken.ReplaceAllLiteralString(text, with)
}

// Quote is text as Tsune quotes it: with its secrets masked, and cut to at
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
	// The secret is text[Offset:End].
	Offset, End int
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
			end := from + at + len(value)
			spans = append(spans, span{SecretFinding{Value: index, Offset: from + at, End: end}, end})
			from = end
		}
	}
	for _, at := range wholeSecret.FindAllStringIndex(text, -1) {
		shape := secretShapes[slices.IndexFunc(secretShapes, func(shape secretShape) bool {
			return strings.HasPrefix(text[at[0]:], shape.start)
		})]
		spans = append(spans, span{SecretFinding{Name: shape.name, Offset: at[0], End: at[1]}, at[1]})
	}
	for _, at := range privateKeyBegin.FindAllStringIndex(text, -1) {
		spans = append(spans, span{SecretFinding{Name: "a private key", Offset: at[0], End: at[0] + privateKeyLength(text[at[0]:])}, at[1]})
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

func privateKeyLength(text string) int {
	if whole := privateKeyBlock.FindStringIndex(text); whole != nil && whole[0] == 0 {
		return whole[1]
	}
	return openPrivateKey.FindStringIndex(text)[1]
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
// but what could be the start of a secret. It holds that back until the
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

// The patterns search only the last maxHeld bytes, because Write holds back
// no more than that.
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

// mask also drops all text inside a private key.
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
