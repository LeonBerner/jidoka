package runnerv1

import (
	"strings"
	"testing"
)

const (
	githubToken  = "ghs_0123456789abcdefABCDEF0123456789abcd"
	anthropicKey = "sk-ant-api03-0123456789abcdefghijklmnopqrstuv"
	jidokaToken  = "mch_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func TestMaskSecretsHidesTheValuesAndTokensItKnows(t *testing.T) {
	text := "key=very-secret-value token=" + githubToken + " " + anthropicKey + " " + jidokaToken + " short=abc1234 AKIAABCDEFGHIJKLMNOP"
	got := MaskSecrets(text, "very-secret-value", "abc1234", "")
	for _, secret := range []string{"very-secret-value", githubToken, anthropicKey, jidokaToken, "AKIAABCDEFGHIJKLMNOP"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q still shows %q", got, secret)
		}
	}
	// A value shorter than 8 characters is too common to mask.
	if !strings.Contains(got, "short=abc1234") || !strings.Contains(got, "key=***") {
		t.Errorf("got %q", got)
	}
}

func TestMaskSecretsHidesAPrivateKey(t *testing.T) {
	text := "before\n-----BEGIN RSA PRIVATE KEY-----\nMIIEowIBAAKCAQEA\nabcdef\n-----END RSA PRIVATE KEY-----\nafter"
	got := MaskSecrets(text)
	if strings.Contains(got, "MIIEowIBAAKCAQEA") || !strings.HasPrefix(got, "before\n") || !strings.HasSuffix(got, "after") {
		t.Fatalf("got %q", got)
	}
}

// A step can print a secret in two writes. The masker holds back a line until
// it ends, so the secret is whole when it is masked.
func TestMaskerHidesASecretSplitAcrossWrites(t *testing.T) {
	masker := NewMasker("very-secret-value")
	var out strings.Builder
	for _, chunk := range []string{"one line\nkey=very-sec", "ret-value and " + githubToken[:10], githubToken[10:] + "\n-----BEGIN PRIVATE KEY-----\nMIIE", "vQIBADAN\n-----END PRIVATE KEY-----\nlast"} {
		out.Write(masker.Write([]byte(chunk)))
	}
	out.Write(masker.Flush())
	got := out.String()
	for _, secret := range []string{"very-secret-value", githubToken, "MIIEvQIBADAN"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q still shows %q", got, secret)
		}
	}
	if !strings.HasPrefix(got, "one line\nkey=*** and ") || !strings.HasSuffix(got, "last") {
		t.Errorf("got %q", got)
	}
}

// Output streams as it arrives: only what could start a secret waits.
func TestMaskerLetsOutAllButWhatCouldStartASecret(t *testing.T) {
	masker := NewMasker("very-secret-value")
	for _, step := range []struct{ chunk, want string }{
		{"progress 40%", "progress 40%"},
		{" key=very-sec", " key="},
		{"ret-value ghp_", "*** "},
		{"abc done", "ghp_abc done"},
	} {
		if got := string(masker.Write([]byte(step.chunk))); got != step.want {
			t.Errorf("Write(%q) = %q, want %q", step.chunk, got, step.want)
		}
	}
}
