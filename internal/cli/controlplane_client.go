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

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/identity"
)

// operatorCallTimeout bounds one call an operator command makes to the control plane.
const operatorCallTimeout = 30 * time.Second

// ownTokenLifetime is how long a token an operator command makes for itself
// works. It covers one call with room to spare, so a command that cannot
// delete its token leaves nothing that works for long.
const ownTokenLifetime = 5 * time.Minute

// controlPlane is a running control plane an operator command calls: its URL,
// the token it calls with, and close, which deletes a token the command made
// for itself.
type controlPlane struct {
	url, token string
	close      func()
}

// authorize sets the token on a request to the control plane.
func (p controlPlane) authorize(request connect.AnyRequest) {
	request.Header().Set("Authorization", "Bearer "+p.token)
}

// failed is what an operator reads about a call that failed: that the control
// plane could not be reached, or why it refused.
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

// dialControlPlane finds the control plane an operator command calls, and a
// token to call it with: --url and --token, else JIDOKA_URL and JIDOKA_TOKEN,
// else the control plane this configuration runs and a short-lived operator
// token, named after purpose, made in its local database. A token it makes is
// sent only to a control plane on this machine.
func dialControlPlane(ctx context.Context, options *commandOptions, flagURL, flagToken, purpose string) (controlPlane, error) {
	targetURL := strings.TrimSpace(flagURL)
	if targetURL == "" {
		targetURL = strings.TrimSpace(os.Getenv("JIDOKA_URL"))
	}
	authToken := strings.TrimSpace(flagToken)
	if authToken == "" {
		authToken = strings.TrimSpace(os.Getenv("JIDOKA_TOKEN"))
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
			cfg, err := config.LoadConfig(options.configPath)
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
		return controlPlane{}, fmt.Errorf("the control plane at %s is not on this machine; pass --url and --token (or set JIDOKA_URL and JIDOKA_TOKEN) to reach it", plane.url)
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

// isLoopbackHost reports whether host names this machine: localhost or a
// loopback address.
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
