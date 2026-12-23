package controlplane

import (
	"io"
	"testing"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/sources"
)

func TestLinearSignsInWithTheCredentialsItWasGiven(t *testing.T) {
	jidokaConfig := testConfig()
	jidokaConfig.GitHub.Repositories = []string{"owner/repo"}
	jidokaConfig.Linear = config.Linear{AppUserID: "app-user", AllowedUsers: []string{"octo"}, Teams: map[string]string{"ENG": "owner/repo"}, Token: "lin_api_key"}
	stores := openTestStores(t)
	intake := &sources.Intake{Store: stores.Jobs, FactoryStore: stores.Factory, Repositories: jidokaConfig.GitHub.Repositories}
	poller, err := linearPoller(t.Context(), jidokaConfig, testFactory(), intake, intake.Store, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if tracker := poller.Tracker.(*sources.Linear); tracker.Token != "lin_api_key" || tracker.Credentials != nil {
		t.Fatalf("a fixed token: tracker = %+v", tracker)
	}
	jidokaConfig.Linear.Token = ""
	jidokaConfig.Linear.ClientID, jidokaConfig.Linear.ClientSecret = "client-id", "client-secret"
	poller, err = linearPoller(t.Context(), jidokaConfig, testFactory(), intake, intake.Store, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	tracker := poller.Tracker.(*sources.Linear)
	if tracker.Credentials == nil || tracker.Credentials.ClientID != "client-id" || tracker.Credentials.ClientSecret != "client-secret" {
		t.Fatalf("client credentials: tracker = %+v", tracker)
	}
}
