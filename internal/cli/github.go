package cli

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"connectrpc.com/connect"
	"github.com/spf13/cobra"

	jidokav1 "github.com/LeonBerner/jidoka/api/jidoka/v1"
	"github.com/LeonBerner/jidoka/api/jidoka/v1/jidokav1connect"
	"github.com/LeonBerner/jidoka/internal/forge"
)

const (
	localControlPlane = "http://127.0.0.1:7331"
	maxTokenFileBytes = 4 << 10
	// credentialMargin keeps git from the start of a long fetch with a token that is about to expire.
	credentialMargin = 5 * time.Minute
)

func newGitHubCommand(options *commandOptions) *cobra.Command {
	var source githubTokenSource
	root := &cobra.Command{
		Use:   "github",
		Short: "Get GitHub tokens for coding agents outside Jidoka",
		Long: "Get a token of Jidoka's GitHub App for a coding agent that runs outside Jidoka. The running control plane makes " +
			"the token. It reads one repository and lasts an hour. The commands need a Jidoka token from " +
			"jidoka token create --forge-read, in --token-file or $JIDOKA_TOKEN. They never read config.yaml, because git " +
			"runs a credential helper in the folder of any repository.",
	}
	root.PersistentFlags().StringVar(&source.url, "url", "", "control plane URL (default $JIDOKA_URL or "+localControlPlane+")")
	root.PersistentFlags().StringVar(&source.tokenFile, "token-file", "", "file that holds the Jidoka token (default $JIDOKA_TOKEN)")

	var repository string
	token := &cobra.Command{
		Use:   "token",
		Short: "Print a GitHub token that reads one repository",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			minted, err := source.get(command.Context(), repository)
			if err != nil {
				return err
			}
			fmt.Fprintln(options.stdout, minted.Secret)
			return nil
		},
	}
	token.Flags().StringVar(&repository, "repo", "", "the repository, as owner/name")
	_ = token.MarkFlagRequired("repo")
	root.AddCommand(token)

	root.AddCommand(&cobra.Command{
		Use:   "credential",
		Short: "Answer git as a credential helper",
		Long: "Answer git as a credential helper for https://github.com. Set credential.useHttpPath, so that git names the " +
			"repository. If the command gets no token, it tells git to stop, so git does not ask for a password.",
		Example: "  git config --global credential.helper '!jidoka github credential --token-file ~/.config/jidoka/agent.token'",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if len(args) == 0 {
				return errors.New("git gives the operation, such as get")
			}
			// Git adds operations over time, and a helper must ignore those that it does not know.
			if args[0] != "get" {
				return nil
			}
			return source.answerGit(command.Context(), options.stdin, options.stdout)
		},
	})
	return root
}

type githubTokenSource struct{ url, tokenFile string }

func (s githubTokenSource) answerGit(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	asked, err := readCredentialRequest(stdin)
	if err != nil {
		return err
	}
	if asked["protocol"] != "https" || !strings.EqualFold(asked["host"], forge.GitHubHost) {
		return nil
	}
	minted, err := s.forPath(ctx, asked["path"])
	if err != nil {
		fmt.Fprintln(stdout, "quit=1")
		return err
	}
	expires := minted.ExpiresAt.AsTime().Add(-credentialMargin).Unix()
	_, err = fmt.Fprintf(stdout, "username=x-access-token\npassword=%s\npassword_expiry_utc=%d\n", minted.Secret, expires)
	return err
}

// forPath takes the path of a clone URL. Git LFS adds more parts after the repository.
func (s githubTokenSource) forPath(ctx context.Context, path string) (*jidokav1.CreateReadTokenResponse, error) {
	if path == "" {
		return nil, errors.New("git did not name the repository; run git config --global credential.useHttpPath true")
	}
	parts := strings.SplitN(path, "/", 3)
	if len(parts) < 2 {
		return nil, fmt.Errorf("%q is not a repository like owner/name", path)
	}
	return s.get(ctx, parts[0]+"/"+strings.TrimSuffix(parts[1], ".git"))
}

func readCredentialRequest(stdin io.Reader) (map[string]string, error) {
	asked := map[string]string{}
	lines := bufio.NewScanner(io.LimitReader(stdin, 1<<20))
	for lines.Scan() && lines.Text() != "" {
		key, value, _ := strings.Cut(lines.Text(), "=")
		asked[key] = value
	}
	return asked, lines.Err()
}

func (s githubTokenSource) get(ctx context.Context, repository string) (*jidokav1.CreateReadTokenResponse, error) {
	if _, err := forge.ParseGitHubRepo(repository); err != nil {
		return nil, err
	}
	token, err := s.token()
	if err != nil {
		return nil, err
	}
	target := strings.TrimRight(cmp.Or(strings.TrimSpace(s.url), strings.TrimSpace(os.Getenv("JIDOKA_URL")), localControlPlane), "/")
	if parsed, err := url.Parse(target); err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("invalid control plane URL %q", target)
	}
	plane := controlPlane{url: target, token: token}
	ctx, cancel := context.WithTimeout(ctx, operatorCallTimeout)
	defer cancel()
	request := connect.NewRequest(&jidokav1.CreateReadTokenRequest{Repository: repository})
	plane.authorize(request)
	response, err := jidokav1connect.NewForgeServiceClient(http.DefaultClient, target+"/api").CreateReadToken(ctx, request)
	var refusal *connect.Error
	if errors.As(err, &refusal) && connect.IsWireError(err) {
		return nil, errors.New(refusal.Message())
	}
	if err != nil {
		return nil, plane.failed(err)
	}
	return response.Msg, nil
}

func (s githubTokenSource) token() (string, error) {
	token := os.Getenv("JIDOKA_TOKEN")
	if s.tokenFile != "" {
		file, err := os.Open(s.tokenFile)
		if err != nil {
			return "", fmt.Errorf("read --token-file: %w", err)
		}
		defer file.Close()
		body, err := io.ReadAll(io.LimitReader(file, maxTokenFileBytes))
		if err != nil {
			return "", fmt.Errorf("read --token-file: %w", err)
		}
		token = string(body)
	}
	if token = strings.TrimSpace(token); token == "" {
		return "", errors.New("a Jidoka token is needed; make one with jidoka token create <name> --forge-read owner/name, and name its file with --token-file")
	}
	return token, nil
}
