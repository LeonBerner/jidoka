package controlplane

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/forge"
	githubforge "github.com/LeonBerner/tsune/internal/forge/github"
)

var ErrNoGitHubToken = errors.New("found no GitHub token, so the account of Tsune is unknown")

// NameAccount gives a config with no github.handle the login of the token that the server uses.
func NameAccount(ctx context.Context, tsuneConfig config.Config) (config.Config, error) {
	return nameAccount(ctx, tsuneConfig, config.Config{})
}

func nameAccount(ctx context.Context, next, prev config.Config) (config.Config, error) {
	if next.GitHub.Handle != "" {
		return next, nil
	}
	remedy := fmt.Sprintf("set github.handle in %s, or set the variable %s", next.Path(), config.GitHubHandleEnv)
	if next.GitHub.App != nil {
		return config.Config{}, fmt.Errorf("github.handle is not set, and with github.app a token does not name the account; %s", remedy)
	}
	variable := forge.GitHubTokenVariable(os.Getenv)
	if variable == "" {
		return config.Config{}, fmt.Errorf("%w; %s", ErrNoGitHubToken, remedy)
	}
	if prev.GitHub.HandleFrom() == variable {
		return next.WithLogin(prev.GitHub.Handle, variable)
	}
	login, err := githubforge.TokenLogin(ctx)
	if githubforge.RefusesToken(err) {
		remedy = "check the token, or " + remedy
	}
	if err != nil {
		return config.Config{}, fmt.Errorf("ask GitHub for the account of %s: %w; %s", variable, err, remedy)
	}
	return next.WithLogin(login, variable)
}
