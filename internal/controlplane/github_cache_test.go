package controlplane_test

import (
	"context"
	"regexp"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/controlplane/planetest"
)

var setupCalls = regexp.MustCompile(`jidoka_api_request_seconds_count\{method="jidoka.v1.SetupService/GetSetup",code="[a-z_]+"\}`)

func TestACachedLookupAnswersAndAnAbandonedOneAsksNothingWhileGitHubIsBusy(t *testing.T) {
	const atOnce = 4
	repositories := []string{"owner/a", "owner/b", "owner/c", "owner/d", "owner/e"}
	github := planetest.NewGitHubAPI(t)
	options := measured()
	settings, connected := options.Config, withApp(github.App(t, repositories...), repositories...)
	options.GitHubAPI, options.Config = github, func(changed *config.Config) {
		settings(changed)
		connected(changed)
	}
	p := planetest.Start(t, options)
	getSetup(t, p, false)
	total := func() (looks int) {
		for _, repository := range repositories {
			looks += github.Looks(repository)
		}
		return looks
	}
	ended := func() int {
		return len(setupCalls.FindAllString(scraped(t, p), -1))
	}
	before := total()

	release := github.Hold()
	defer release()
	busy := make(chan error, 1)
	go func() {
		_, err := p.Operator.Setup.GetSetup(t.Context(), connect.NewRequest(&jidokav1.GetSetupRequest{Refresh: true}))
		busy <- err
	}()
	for deadline := time.Now().Add(soon); total() < before+atOnce; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d lookups run at once, want %d", total()-before, atOnce)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), soon)
	defer cancel()
	if _, err := p.Operator.Setup.GetSetup(ctx, connect.NewRequest(&jidokav1.GetSetupRequest{})); err != nil {
		t.Fatalf("a cached answer while GitHub is busy: %v", err)
	}
	ctx, cancel = context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	if _, err := p.Operator.Setup.GetSetup(ctx, connect.NewRequest(&jidokav1.GetSetupRequest{Refresh: true})); err == nil || !strings.Contains(err.Error(), context.DeadlineExceeded.Error()) {
		t.Fatalf("a refresh while GitHub is busy = %v, want it to end at its deadline", err)
	}
	for deadline := time.Now().Add(soon); ended() == 1; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the abandoned refresh still waits for GitHub")
		}
	}
	if looks := total() - before; looks != atOnce {
		t.Fatalf("the cached answer and the abandoned refresh waited or asked: %d lookups, want the %d that run", looks, atOnce)
	}
	release()
	if err := <-busy; err != nil {
		t.Fatal(err)
	}
	if looks := total() - before; looks != len(repositories) {
		t.Fatalf("%d lookups, want one for each of the %d repositories of the refresh that went on", looks, len(repositories))
	}
}
