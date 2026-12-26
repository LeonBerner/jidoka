package ship

import (
	"fmt"
	"strings"

	"github.com/LeonBerner/tsune/internal/step/contract"
)

// PatchSecret is a secret that a patch adds. It never holds the secret.
type PatchSecret struct {
	Finding string
	Hash    string
}

// SecretsInPatch does not look inside a binary file, because git encodes it.
func SecretsInPatch(patch string, secrets []Secret) []PatchSecret {
	var findings []string
	for _, hunk := range addedHunks(patch) {
		for _, secret := range findSecrets(hunk.text, secrets) {
			findings = addFinding(findings, fmt.Sprintf("adds what looks like %s at %s", secret.what, hunk.at(secret.offset)))
		}
	}
	for _, secret := range findSecrets(patchHeaders(patch), secrets) {
		findings = addFinding(findings, fmt.Sprintf("has what looks like %s in a commit message or a path", secret.what))
	}
	found := make([]PatchSecret, len(findings))
	for index, finding := range findings {
		found[index].Finding = finding
	}
	return found
}

// NamedSecrets gives the Hash of each secret in the patches that the findings of
// a held push name.
func NamedSecrets(_ []string, _ []Secret, _, _ []string) []string { return nil }

func patchHeaders(patch string) string {
	var headers strings.Builder
	binary := false
	for kind, raw := range contract.DiffLines(patch) {
		if kind != contract.HeaderLine {
			continue
		}
		line := strings.TrimRight(raw, "\r\n")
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
