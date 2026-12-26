package ghclient

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/fakegh"
)

func TestACallWithNoTokenNeverStartsGh(t *testing.T) {
	for name, variables := range map[string][2]string{"no token": {"", ""}, "a blank token beside another": {" ", "fixture"}} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GH_TOKEN", variables[0])
			t.Setenv("GITHUB_TOKEN", variables[1])
			github := fakegh.Install(t, "octo")
			github.SetStoredLogin("stored")
			client := New()
			for call, err := range map[string]error{
				"a repository":  func() error { _, err := client.Issue(t.Context(), "owner/repo", 1); return err }(),
				"no repository": func() error { _, err := client.TokenLogin(t.Context()); return err }(),
				"the scopes":    func() error { _, err := client.TokenScopes(t.Context()); return err }(),
			} {
				if !IsAuthentication(err) || !strings.Contains(err.Error(), "GH_TOKEN") {
					t.Errorf("%s: err = %v, want one that names GH_TOKEN", call, err)
				}
			}
			if calls := github.Calls(); len(calls) != 0 {
				t.Errorf("gh got %q, and it would use the login that a person stored", calls)
			}
		})
	}
}

func TestOnlyStoredTokenReadsTheLoginOfAPerson(t *testing.T) {
	t.Setenv("GH_TOKEN", "exported")
	github := fakegh.Install(t, "octo")
	github.SetStoredLogin("stored")
	if token, err := New().StoredToken(t.Context()); err != nil || token != "stored" {
		t.Errorf("token = %q, err = %v; want the one that the person stored", token, err)
	}
	github.RemoveStoredLogin()
	if token, err := New().StoredToken(t.Context()); err == nil {
		t.Errorf("token = %q, want an error, because nobody is signed in", token)
	}
	if _, err := New().WithOwnToken("own").TokenLogin(t.Context()); err != nil {
		t.Error(err)
	}
	if tokens := github.Tokens(); !slices.Equal(tokens, []string{"", "", "own"}) {
		t.Errorf("gh got the tokens %q", tokens)
	}
}

func TestGhGetsNoOtherSecretOfTheServer(t *testing.T) {
	directory := t.TempDir()
	script := filepath.Join(directory, "gh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nenv > '"+directory+"/seen'\necho '{}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LINEAR_CLIENT_SECRET", "a-secret")
	t.Setenv("DATABASE_URL", "postgres://a-secret@db")
	t.Setenv("HTTPS_PROXY", "http://proxy.test")
	for name, test := range map[string]struct {
		client *Client
		passes bool
	}{
		"the server": {&Client{executable: script, timeout: time.Minute}, false},
		"a step":     {(&Client{executable: script, timeout: time.Minute}).InStep(), true},
	} {
		if _, err := test.client.WithOwnToken("own").Issue(t.Context(), "owner/repo", 1); err != nil {
			t.Fatal(err)
		}
		seen, err := os.ReadFile(filepath.Join(directory, "seen"))
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(string(seen), "a-secret"); got != test.passes {
			t.Errorf("%s: gh got the other secrets: %t, want %t", name, got, test.passes)
		}
		for _, want := range []string{"GH_TOKEN=own\n", "HTTPS_PROXY=http://proxy.test\n", "HOME="} {
			if !strings.Contains(string(seen), want) {
				t.Errorf("%s: gh did not get %q", name, want)
			}
		}
	}
}
