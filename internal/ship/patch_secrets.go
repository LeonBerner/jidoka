package ship

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/LeonBerner/tsune/internal/step/contract"
)

// PatchSecret is a secret that a patch adds. It never holds the secret.
type PatchSecret struct {
	Finding string
	// Hash is the same only for the same kind of secret, in the same file, with the
	// same added lines around it.
	Hash string
	// guard is how a finding of the push guard about this secret starts.
	guard string
	value [sha256.Size]byte
}

// SecretsInPatch does not look inside a binary file, because git encodes it.
func SecretsInPatch(patch string, secrets []Secret) []PatchSecret {
	var found []PatchSecret
	add := func(secret foundSecret, finding, guard, path, text string) {
		sum := sha256.Sum256([]byte(secret.what + "\x00" + path + "\x00" + text))
		each := PatchSecret{finding, hex.EncodeToString(sum[:]), guard, sha256.Sum256([]byte(secret.value))}
		if !slices.Contains(found, each) {
			found = append(found, each)
		}
	}
	for _, hunk := range addedHunks(patch) {
		for _, secret := range findSecrets(hunk.text, secrets) {
			start := addsSecret(secret.what, hunk.path)
			add(secret, start+hunk.line(secret.offset), start, hunk.path, hunk.text)
		}
	}
	headers := patchHeaders(patch)
	commit := contract.FirstCommit(patch)
	for _, secret := range findSecrets(headers, secrets) {
		add(secret, fmt.Sprintf("has what looks like %s in a commit message or a path", secret.what), hasSecret(secret.what, commit), "", headers)
	}
	return found
}

// NamedSecrets gives the Hash of each secret in the patches that the findings of
// a held push name. When a file or a commit message has more secrets of one kind
// than the findings name there, it gives none of them. Each patch has one commit,
// and allowed has the secrets that a person allowed before.
func NamedSecrets(patches []string, secrets []Secret, findings, allowed []string) []string {
	places := map[string][]PatchSecret{}
	for _, patch := range patches {
		for _, secret := range SecretsInPatch(patch, secrets) {
			if !slices.Contains(allowed, secret.Hash) {
				places[secret.guard] = append(places[secret.guard], secret)
			}
		}
	}
	var named []string
	for start, found := range places {
		values := map[[sha256.Size]byte]bool{}
		for _, secret := range found {
			values[secret.value] = true
		}
		if len(values) > namedAt(start, findings) {
			continue
		}
		for _, secret := range found {
			named = append(named, secret.Hash)
		}
	}
	slices.Sort(named)
	return slices.Compact(named)
}

// The push guard and NamedSecrets share these words, so a finding counts only for
// the place that it names.
func addsSecret(what, path string) string {
	return fmt.Sprintf("adds what looks like %s at %s:", what, shownPath(path))
}

func hasSecret(what, commit string) string {
	return fmt.Sprintf("has what looks like %s in the message of commit %s", what, shortSHA(commit))
}

var (
	lineEnd    = regexp.MustCompile(`^[0-9]+(?: in commit [0-9a-f]+)?(?: \(([0-9]+) secrets\))?$`)
	messageEnd = regexp.MustCompile(`^(?: \(([0-9]+) secrets\))?$`)
)

func namedAt(start string, findings []string) int {
	findingEnd := messageEnd
	if strings.HasSuffix(start, ":") {
		findingEnd = lineEnd
	}
	count := 0
	for _, finding := range slices.Compact(slices.Sorted(slices.Values(findings))) {
		end, ok := strings.CutPrefix(finding, start)
		parts := findingEnd.FindStringSubmatch(end)
		if !ok || parts == nil {
			continue
		}
		number, err := strconv.Atoi(cmp.Or(parts[1], "1"))
		if err == nil {
			count += number
		}
	}
	return count
}

// secretFindings has one finding for each place, with the number of its secrets.
type secretFindings struct {
	order  []string
	values map[string][]string
}

func (f *secretFindings) add(finding, value string) {
	if f.values == nil {
		f.values = map[string][]string{}
	}
	if f.values[finding] == nil {
		f.order = append(f.order, finding)
	}
	if !slices.Contains(f.values[finding], value) {
		f.values[finding] = append(f.values[finding], value)
	}
}

func (f *secretFindings) texts() []string {
	var texts []string
	for _, finding := range f.order {
		if number := len(f.values[finding]); number > 1 {
			finding += fmt.Sprintf(" (%d secrets)", number)
		}
		texts = append(texts, finding)
	}
	return texts
}

func patchHeaders(patch string) string {
	var headers strings.Builder
	binary := false
	for kind, raw := range contract.DiffLines(patch) {
		if kind != contract.HeaderLine {
			continue
		}
		line := strings.TrimRight(raw, "\r\n")
		if object, ok := contract.CommitObject(line); ok {
			headers.WriteString(object + "\n")
			continue
		}
		if strings.HasPrefix(line, "diff --git ") || contract.StartsCommit(line) {
			binary = false
		}
		// Encoded data can look like a token by chance.
		if binary = binary || line == "GIT binary patch"; !binary {
			headers.WriteString(raw)
		}
	}
	return headers.String()
}
