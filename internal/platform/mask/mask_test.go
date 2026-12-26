package mask

import (
	"strings"
	"testing"
)

const (
	githubToken = "ghs_0123456789abcdefABCDEF0123456789abcd"
	// The format is ghs_APPID_JWT. A real token has about 520 characters.
	statelessToken = "ghs_1234567_eyJhbGciOiJSUzI1NiJ9.eyJpc3MiOiJnaXRodWIifQ_-0123456789abcdefABCDEF0123456789abcdefABCDEF.c2lnbmF0dXJl-X2JpdHM_c2lnbmF0dXJl"
	anthropicKey   = "sk-ant-api03-0123456789abcdefghijklmnopqrstuv"
	tsuneToken     = "mch_0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func TestMaskSecretsHidesTheValuesAndTokensItKnows(t *testing.T) {
	text := "key=very-secret-value token=" + githubToken + " " + anthropicKey + " " + tsuneToken + " short=abc1234 AKIAABCDEFGHIJKLMNOP"
	got := MaskSecrets(text, "very-secret-value", "abc1234", "")
	for _, secret := range []string{"very-secret-value", githubToken, anthropicKey, tsuneToken, "AKIAABCDEFGHIJKLMNOP"} {
		if strings.Contains(got, secret) {
			t.Errorf("%q still shows %q", got, secret)
		}
	}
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

func TestMaskSecretsHidesAPrivateKeyWithoutItsEndAndKeepsTheRest(t *testing.T) {
	for text, want := range map[string]string{
		"-----BEGIN RSA PRIVATE KEY-----\nc2VjcmV0c2VjcmV0\nbW9yZQ==\n--- FAIL: TestX\n":                                                     "***\n--- FAIL: TestX\n",
		"-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,00\n\nc2VjcmV0\n--- FAIL":                            "***\n--- FAIL",
		"-----BEGIN RSA PRIVATE KEY-----\r\nc2VjcmV0c2VjcmV0\r\nbW9yZQ==\r\n--- FAIL: TestX\r\n":                                             "***\n--- FAIL: TestX\r\n",
		"-----BEGIN RSA PRIVATE KEY-----\r\nProc-Type: 4,ENCRYPTED\r\n\r\nc2VjcmV0\r\n--- FAIL":                                              "***\n--- FAIL",
		`{"key": "-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\nDEK-Info: AES-128-CBC,00\n\nc2VjcmV0\nbW9yZQ==", "next": "kept"}`: `{"key": "***", "next": "kept"}`,
		`{"key": "-----BEGIN RSA PRIVATE KEY-----\r\nProc-Type: 4,ENCRYPTED\r\n\r\nc2VjcmV0\r\n"}`:                                           `{"key": "***\r\n"}`,
		`{"key": "-----BEGIN PRIVATE KEY-----\nc2VjcmV0\nbW9yZQ=="}`:                                                                         `{"key": "***"}`,
		"expected -----BEGIN PRIVATE KEY----- header here\n":                                                                                 "expected *** header here\n",
		"-----BEGIN PRIVATE KEY-----\nc2VjcmV0 " + githubToken:                                                                               "***\nc2VjcmV0 ***",
	} {
		if got := MaskSecrets(text); got != want {
			t.Errorf("MaskSecrets(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestReplaceGitHubTokensHidesATokenOfAnyLength(t *testing.T) {
	text := "ghp_abc gho_1 ghs_short1 GHU_x ghr_9 github_pat_a1 " + githubToken + " " + statelessToken + " done"
	if got, want := ReplaceGitHubTokens(text, "$0"), strings.Repeat("$0 ", 8)+"done"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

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

func TestMaskerHidesAStatelessTokenWhereverAWriteSplitsIt(t *testing.T) {
	for at := 1; at < len(statelessToken); at++ {
		masker := NewMasker()
		got := string(masker.Write([]byte("token=" + statelessToken[:at])))
		got += string(masker.Write([]byte(statelessToken[at:] + "\nlast")))
		got += string(masker.Flush())
		if got != "token=***\nlast" {
			t.Fatalf("split at %d: got %q", at, got)
		}
	}
}

func TestMaskerHoldsATokenThatStartsAtTheEndOfALargeWrite(t *testing.T) {
	masker := NewMasker()
	filler := strings.Repeat("x", 32<<10) + " "
	if got := string(masker.Write([]byte(filler + githubToken[:10]))); got != filler {
		t.Fatalf("Write let out %d bytes, want %d", len(got), len(filler))
	}
	if got := string(masker.Write([]byte(githubToken[10:] + "\n"))); got != "***\n" {
		t.Errorf("Write = %q, want %q", got, "***\n")
	}
}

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

func TestMaskAndFindAgree(t *testing.T) {
	const value = "very-secret-value"
	long := strings.Repeat("A1b2", 20)
	for _, test := range []struct {
		name, text, want string
	}{
		{"a GitHub token", "ghp_" + long, "a GitHub token"},
		{"an OAuth token", "gho_" + long, "a GitHub token"},
		{"an App token", githubToken, "a GitHub token"},
		{"a stateless App token", statelessToken, "a GitHub token"},
		{"a user token", "ghu_" + long, "a GitHub token"},
		{"a refresh token", "ghr_" + long, "a GitHub token"},
		{"a fine-grained token", "github_pat_" + long, "a GitHub token"},
		{"a model provider's key", anthropicKey, "an Anthropic or OpenAI key"},
		{"a Tsune token", tsuneToken, "a Tsune token"},
		{"an AWS key ID", "AKIAABCDEFGHIJKLMNOP", "an AWS access key ID"},
		{"a private key", "-----BEGIN EC PRIVATE KEY-----\nMIIE\n-----END EC PRIVATE KEY-----", "a private key"},
		{"a value", value, ""},
		{"a token cut short", "ghp_abc", "nothing"},
		{"a long name", "ghs_installation_token_for_the_repository_of_the_run.go", "nothing"},
		{"an ordinary word", "a risk-based-approach-to-everything", "nothing"},
	} {
		t.Run(test.name, func(t *testing.T) {
			text := "one line\nkey=" + test.text + "\nlast"
			found := FindSecrets(text, "short", value)
			masked := MaskSecrets(text, "short", value)
			if test.want == "nothing" {
				if len(found) != 0 || masked != text {
					t.Fatalf("found %+v, masked %q", found, masked)
				}
				return
			}
			if masked != "one line\nkey=***\nlast" {
				t.Errorf("masked = %q", masked)
			}
			start := len("one line\nkey=")
			want := SecretFinding{Name: test.want, Offset: start, End: start + len(test.text)}
			if test.want == "" {
				want.Value = 1
			}
			if len(found) != 1 || found[0] != want {
				t.Fatalf("found %+v, want %+v", found, want)
			}
		})
	}
	if covered := len(secretShapes); covered != 10 {
		t.Errorf("secretShapes has %d shapes; give each a case above", covered)
	}
}

func TestFindSecretsReportsOneSecretOnceAndAPrivateKeyWithoutItsEnd(t *testing.T) {
	text := githubToken + " then -----BEGIN PRIVATE KEY-----"
	found := FindSecrets(text, githubToken)
	if len(found) != 2 || found[0].Name != "" || found[0].Offset != 0 || found[1].Name != "a private key" {
		t.Fatalf("found %+v", found)
	}
}
