package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/identity"
)

// The variables of an operator's command that name a control plane and hold its
// token.
const (
	urlEnv   = "TSUNE_URL"
	tokenEnv = "TSUNE_TOKEN"
)

var operatorCallTimeout = 30 * time.Second

var clientRevision = revision.Client()

// ownTokenLifetime is how long a token an operator command makes for itself
// works. It covers one call with room to spare, so a command that cannot
// delete its token leaves nothing that works for long.
const ownTokenLifetime = 5 * time.Minute

type controlPlane struct {
	url, token string
	close      func()
}

func (p controlPlane) authorize(request connect.AnyRequest) {
	request.Header().Set("Authorization", "Bearer "+p.token)
}

func (p controlPlane) failed(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnknown, connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeCanceled:
		return fmt.Errorf("could not reach control plane at %s: %w", p.url, err)
	}
	var failure *connect.Error
	if errors.As(err, &failure) {
		return errors.New(failure.Message())
	}
	return err
}

func (p controlPlane) checkRevision(ctx context.Context) error {
	client := tsunev1connect.NewServerServiceClient(&http.Client{Timeout: operatorCallTimeout}, p.url+"/api")
	response, err := client.GetServer(ctx, connect.NewRequest(&tsunev1.GetServerRequest{}))
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		return fmt.Errorf("the server at %s reports no API revision, but this client has revision %d, so update the server", p.url, clientRevision.Revision)
	}
	if err != nil {
		return p.failed(err)
	}
	server := revision.Side{Revision: response.Msg.ApiRevision, OldestAccepted: response.Msg.OldestClientRevision}
	switch revision.Check(clientRevision, server) {
	case revision.UpdateServer:
		return fmt.Errorf("the server at %s has API revision %d, but this client has revision %d and needs a server of revision %d or later, so update the server",
			p.url, server.Revision, clientRevision.Revision, clientRevision.OldestAccepted)
	case revision.UpdateClient:
		return fmt.Errorf("the server at %s has API revision %d and needs a client of revision %d or later, but this client has revision %d, so update the client",
			p.url, server.Revision, server.OldestAccepted, clientRevision.Revision)
	}
	return nil
}

// dialControlPlane sends a token that it makes only to a control plane on this machine.
func dialControlPlane(ctx context.Context, options *commandOptions, flagURL, flagToken, purpose string) (controlPlane, error) {
	targetURL := strings.TrimSpace(flagURL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(os.Getenv(urlEnv))
	}
	authToken := strings.TrimSpace(flagToken)
	if authToken == "" {
		authToken = strings.TrimSpace(os.Getenv(tokenEnv))
	}

	var dbPath string
	if targetURL == "" || authToken == "" {
		if state, ok := findControlPlaneState(options.configPath); ok {
			if targetURL == "" {
				targetURL = state.URL
			}
			dbPath = state.Database
		}
		if targetURL == "" || (authToken == "" && dbPath == "") {
			cfg, err := loadConfig(options)
			if err != nil {
				return controlPlane{}, err
			}
			if targetURL == "" {
				targetURL = controlPlaneURL(cfg.Server.Listen, cfg.Server.TLSCert != "")
			}
			if dbPath == "" {
				dbPath = cfg.Server.Database
			}
		}
	}

	parsed, err := url.Parse(targetURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return controlPlane{}, fmt.Errorf("invalid control plane URL %q", targetURL)
	}
	plane := controlPlane{url: strings.TrimRight(targetURL, "/"), token: authToken, close: func() {}}
	if authToken == "" && !isLoopbackHost(parsed.Hostname()) {
		return controlPlane{}, fmt.Errorf("the control plane at %s is not on this machine; pass --url and --token (or set TSUNE_URL and TSUNE_TOKEN) to reach it", plane.url)
	}
	if err := plane.checkRevision(ctx); err != nil {
		return controlPlane{}, err
	}
	if authToken != "" {
		return plane, nil
	}
	db, err := database.Open(dbPath)
	if err != nil {
		return controlPlane{}, err
	}
	store := identityOn(db)
	ephemeralName, err := newEphemeralTokenName(purpose)
	if err != nil {
		db.Close()
		return controlPlane{}, err
	}
	if plane.token, err = store.CreateExpiringToken(ctx, ephemeralName, identity.RoleOperator, ownTokenLifetime); err != nil {
		db.Close()
		return controlPlane{}, fmt.Errorf("create %s token: %w", purpose, err)
	}
	plane.close = func() {
		_ = store.DeleteToken(context.WithoutCancel(ctx), ephemeralName)
		db.Close()
	}
	return plane, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func newEphemeralTokenName(purpose string) (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return purpose + "-" + hex.EncodeToString(buf), nil
}
