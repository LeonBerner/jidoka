package egress

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

type Credential struct {
	Name        string
	Placeholder string
	// Each host is lowercase, with an optional port, and binds the value to
	// HTTPS on port 443 unless it says otherwise. Only a host with the prefix
	// http:// binds it to plain HTTP, on port 80 without a port.
	Hosts []string
	Value func() (string, error)
}

var placeholderShape = regexp.MustCompile(`jidoka-placeholder-[0-9a-f]{32}`)

// No tool checks a key's shape before it sends it (docs/credentials.md, "Spike
// results"), so the placeholder says what it is.
func NewPlaceholder() string { return "jidoka-placeholder-" + randomHex() }

func randomHex() string {
	random := make([]byte, 16)
	_, _ = rand.Read(random)
	return hex.EncodeToString(random)
}

func (c Credential) boundTo(scheme, host, port string) bool {
	return slices.ContainsFunc(c.Hosts, func(bound string) bool {
		boundScheme, boundPort := "https", "443"
		if rest, plain := strings.CutPrefix(bound, "http://"); plain {
			bound, boundScheme, boundPort = rest, "http", "80"
		}
		boundHost, named, err := net.SplitHostPort(bound)
		if err != nil {
			boundHost = bound
		} else {
			boundPort = named
		}
		return boundScheme == scheme && boundHost == host && boundPort == port
	})
}

type secret struct{ name, placeholder, value string }

func resolve(credentials []Credential) ([]secret, error) {
	secrets := make([]secret, 0, len(credentials))
	for _, credential := range credentials {
		value, err := credential.Value()
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", credential.Name, err)
		}
		if value == "" || strings.ContainsAny(value, "\r\n\x00") {
			return nil, fmt.Errorf("read %s: the value must be one line", credential.Name)
		}
		secrets = append(secrets, secret{credential.Name, credential.Placeholder, value})
	}
	return secrets, nil
}

var errForeignPlaceholder = errors.New("this request carries the placeholder of a credential that is not bound to this host")

// fill does not touch the path, other parameters or the body. A host can store
// and show those, such as a comment on a forge, and the value would leave with
// them.
func fill(header http.Header, address *url.URL, secrets []secret) error {
	replace := func(text string) string {
		for _, each := range secrets {
			text = strings.ReplaceAll(text, each.placeholder, each.value)
		}
		return text
	}
	for _, values := range header {
		for index, value := range values {
			scheme, encoded, _ := strings.Cut(value, " ")
			if pair, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded)); err == nil && strings.EqualFold(scheme, "Basic") {
				filled := replace(string(pair))
				if placeholderShape.MatchString(filled) {
					return errForeignPlaceholder
				}
				if filled != string(pair) {
					values[index] = scheme + " " + base64.StdEncoding.EncodeToString([]byte(filled))
				}
				continue
			}
			values[index] = replace(value)
			if placeholderShape.MatchString(values[index]) {
				return errForeignPlaceholder
			}
		}
	}
	parameters := strings.Split(address.RawQuery, "&")
	for index, parameter := range parameters {
		name, value, _ := strings.Cut(parameter, "=")
		for _, each := range secrets {
			if value == each.placeholder && carriesKey(name) {
				parameters[index] = name + "=" + url.QueryEscape(each.value)
			}
		}
	}
	address.RawQuery = strings.Join(parameters, "&")
	for _, part := range []string{address.Path, address.RawQuery} {
		for _, found := range placeholderShape.FindAllString(part, -1) {
			if !slices.ContainsFunc(secrets, func(each secret) bool { return each.placeholder == found }) {
				return errForeignPlaceholder
			}
		}
	}
	return nil
}

func carriesKey(name string) bool {
	name = strings.ToLower(name)
	return strings.HasSuffix(name, "key") || strings.HasSuffix(name, "token")
}

func hide(text string, secrets []secret) string {
	for _, each := range secrets {
		text = strings.ReplaceAll(text, each.value, each.placeholder)
	}
	return text
}

type hider struct {
	source      io.ReadCloser
	secrets     []secret
	held, ready []byte
	buffer      []byte
	err         error
}

func newHider(source io.ReadCloser, secrets []secret) *hider {
	return &hider{source: source, secrets: secrets, buffer: make([]byte, 32<<10)}
}

func (h *hider) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for len(h.ready) == 0 {
		if h.err != nil {
			return 0, h.err
		}
		n, err := h.source.Read(h.buffer)
		h.err = err
		// Whole values go first: the end of one can look like the start of
		// another, and cutting there would let the rest of it through.
		h.held = []byte(hide(string(append(h.held, h.buffer[:n]...)), h.secrets))
		cut := len(h.held)
		if err == nil {
			cut -= h.partial()
		}
		h.ready, h.held = h.held[:cut], bytes.Clone(h.held[cut:])
	}
	n := copy(p, h.ready)
	h.ready = h.ready[n:]
	return n, nil
}

func (h *hider) partial() int {
	longest := 0
	for _, each := range h.secrets {
		for size := min(len(each.value)-1, len(h.held)); size > longest; size-- {
			if strings.HasPrefix(each.value, string(h.held[len(h.held)-size:])) {
				longest = size
				break
			}
		}
	}
	return longest
}

func (h *hider) Close() error { return h.source.Close() }
