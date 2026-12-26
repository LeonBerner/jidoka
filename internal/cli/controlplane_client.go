package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
)

// The variables of an operator's command that name a control plane and hold its
// token.
const (
	urlEnv   = "TSUNE_URL"
	tokenEnv = "TSUNE_TOKEN"
)

var operatorCallTimeout = 30 * time.Second

var clientRevision = revision.Client()

type controlPlane struct{ url, token, tokenFile, configPath string }

func (p controlPlane) authorize(request connect.AnyRequest) {
	request.Header().Set("Authorization", "Bearer "+p.token)
}

func (p controlPlane) failed(err error) error {
	switch connect.CodeOf(err) {
	case connect.CodeUnknown, connect.CodeUnavailable, connect.CodeDeadlineExceeded, connect.CodeCanceled:
		return fmt.Errorf("could not reach control plane at %s: %w", p.url, err)
	}
	if p.tokenFile != "" && connect.CodeOf(err) == connect.CodeUnauthenticated {
		return replaceCommandsToken(unusableToken{p.tokenFile, "holds a token that the control plane refuses"}, "tsune start"+configFlag(p.configPath))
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

func dialControlPlane(ctx context.Context, options *commandOptions, flagURL, flagToken string) (controlPlane, error) {
	target := cmp.Or(strings.TrimSpace(flagURL), strings.TrimSpace(os.Getenv(urlEnv)))
	token := cmp.Or(strings.TrimSpace(flagToken), strings.TrimSpace(os.Getenv(tokenEnv)))
	var local string
	if target == "" || token == "" {
		var err error
		if local, err = readControlPlaneURL(options.configPath); err != nil {
			if target != "" {
				err = fmt.Errorf("found no token for %s: %w", target, err)
			}
			return controlPlane{}, err
		}
	}
	target = cmp.Or(target, local)
	parsed, err := url.Parse(target)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return controlPlane{}, fmt.Errorf("invalid control plane URL %q", target)
	}
	plane := controlPlane{url: strings.TrimRight(target, "/"), token: token, configPath: options.configPath}
	if token == "" {
		if plane.token, plane.tokenFile, err = tokenOfThisMachine(options.configPath, target, local); err != nil {
			return controlPlane{}, err
		}
	}
	return plane, plane.checkRevision(ctx)
}

func tokenOfThisMachine(configPath, target, local string) (token, path string, err error) {
	if path, err = statePath(configPath, commandsTokenFile); err != nil {
		return "", "", err
	}
	if !sameLoopbackAddress(target, local) {
		return "", "", fmt.Errorf("found no token for %s; %s is only for the control plane that runs beside it, at its loopback address. Pass --token or set TSUNE_TOKEN", target, path)
	}
	token, err = readCommandsToken(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", "", fmt.Errorf("%s does not exist; tsune start%s makes it when the database is SQLite. For another control plane, make a token with tsune token create, then pass --token or set TSUNE_TOKEN", path, configFlag(configPath))
	}
	return token, path, replaceCommandsToken(err, "tsune start"+configFlag(configPath))
}
