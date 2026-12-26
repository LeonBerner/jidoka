package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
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
	if authToken != "" {
		return plane, nil
	}
	if !isLoopbackHost(parsed.Hostname()) {
		return controlPlane{}, fmt.Errorf("the control plane at %s is not on this machine; pass --url and --token (or set TSUNE_URL and TSUNE_TOKEN) to reach it", plane.url)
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
