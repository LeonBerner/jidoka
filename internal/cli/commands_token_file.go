package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/controlplane"
	"github.com/LeonBerner/tsune/internal/database/dsn"
	"github.com/LeonBerner/tsune/internal/identity"
)

const tokenFileFlag = "commands-token-file"

// checkTokenFile refuses the flag with SQLite, because the commands read the usual file there.
func checkTokenFile(tsuneConfig config.Config, tokenFile string) (path string, err error) {
	if strings.TrimSpace(tokenFile) == "" {
		return "", wrongUse(errors.New("--" + tokenFileFlag + " is empty; name a file on a disk that stays, or leave the flag out"))
	}
	if dsn.IsPostgres(tsuneConfig.Server.Database) {
		return filepath.Abs(tokenFile)
	}
	usual, err := statePath(tsuneConfig.Path(), commandsTokenFile)
	if err != nil {
		return "", err
	}
	decides := "server.database in " + tsuneConfig.Path()
	if strings.TrimSpace(os.Getenv(config.DatabaseURLEnv)) != "" {
		decides = "the variable " + config.DatabaseURLEnv
	}
	return "", wrongUse(fmt.Errorf("--%s is only for a server on PostgreSQL, and this one uses the SQLite file %s. Leave the flag out, because the token of the commands is in %s then, or set %s to a PostgreSQL URL", tokenFileFlag, tsuneConfig.Server.Database, usual, decides))
}

// namedTokenFile is the file that a person named for the token of the commands of a server on PostgreSQL.
type namedTokenFile struct {
	people     *identity.Store
	path       string
	configPath string
	flag       string
	role       controlplane.Role
	log        io.Writer
}

// ensure only warns about a file that Tsune cannot use, because the server still works for other clients.
func (f namedTokenFile) ensure(ctx context.Context) error {
	err := f.prepareFolder()
	if err == nil {
		_, err = ensureTokenFile(ctx, f.people, f.path, f.startAgain(), f.flag, issueOwnToken)
	}
	if errors.Is(err, fs.ErrPermission) {
		if _, missing := os.Lstat(f.path); missing == nil {
			err = unusableToken{f.path, "is closed to the user of this server"}
		}
	}
	if unusable, ok := errors.AsType[unusableToken](err); ok {
		var warning string
		if warning, err = f.explain(ctx, unusable); err == nil {
			fmt.Fprintf(f.log, "tsune: warning: --%s: %s\n", tokenFileFlag, warning)
			return nil
		}
	}
	if err != nil {
		return fmt.Errorf("--%s %s: %w", tokenFileFlag, f.path, err)
	}
	use := "the commands find it there"
	if usual, err := statePath(f.configPath, commandsTokenFile); err != nil || f.path != usual {
		use = "to use it, run a command with TSUNE_TOKEN=\"$(cat " + shellWord(f.path) + ")\""
	}
	fmt.Fprintf(f.log, "tsune: the token of the commands on this machine is in %s; %s\n", f.path, use)
	return nil
}

func (f namedTokenFile) startAgain() string {
	command := "tsune start" + f.flag
	if f.role != controlplane.RoleAll {
		command += " --role " + f.role.String()
	}
	return command + " --" + tokenFileFlag + " " + shellWord(f.path)
}

// prepareFolder makes only the state folder of Tsune. Each other folder belongs to the person.
func (f namedTokenFile) prepareFolder() error {
	folder := filepath.Dir(f.path)
	state, err := statePath(f.configPath, "")
	if err != nil {
		return err
	}
	if folder == state {
		return ensureStateDirectory(state, "tsune: ", f.log)
	}
	if info, err := os.Stat(folder); err == nil && info.Mode().Perm()&0o022 != 0 {
		fmt.Fprintf(f.log, "tsune: warning: other users can write to %s, so they can replace the token file in it; run chmod go-w %s, or name a file in another folder\n", folder, shellWord(folder))
	}
	return nil
}

func (f namedTokenFile) explain(ctx context.Context, unusable unusableToken) (string, error) {
	const another = ". Tsune did not make this file, so name another file with --" + tokenFileFlag
	remove := "delete it, then run " + f.startAgain() + " again to get a new token"
	content, readable := smallFile(f.path)
	switch {
	case !readable:
		return unusable.Error() + another, nil
	case content == "":
		return f.path + " is empty; " + remove, nil
	case !strings.HasPrefix(content, identity.TokenPrefix) || strings.ContainsAny(content, " \t\r\n"):
		return f.path + " holds no token" + another, nil
	}
	known, err := f.people.Authenticate(ctx, content)
	if errors.Is(err, identity.ErrNotFound) {
		return unusable.Error() + "; " + remove, nil
	}
	if err != nil {
		return "", err
	}
	tokens, err := f.people.ListTokens(ctx)
	if err != nil {
		return "", err
	}
	if token, active := activeToken(tokens, known.Name); active && !isCommandsToken(token) {
		return unusable.Error() + another, nil
	}
	return unusable.Error() + ", so somebody else can know its token. Run tsune token revoke " + shellWord(known.Name) + f.flag + " first. Then " + remove, nil
}

func smallFile(path string) (content string, readable bool) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return "", false
	}
	body, err := io.ReadAll(io.LimitReader(file, maxCommandsToken))
	return strings.TrimSpace(string(body)), err == nil
}

// issueOwnToken ends no other token, because servers on other machines share the database.
func issueOwnToken(ctx context.Context, people *identity.Store) (name, secret string, err error) {
	host, _ := os.Hostname()
	base := strings.TrimSuffix(commandsTokenName+"-"+strings.ReplaceAll(host, "/", "-"), "-")
	if name, secret, err = people.CreateNumberedToken(ctx, base, identity.RoleOperator); err != nil {
		// A connection that breaks at the commit does not say if the token exists.
		err = fmt.Errorf("make the token %s: %w. Look at tsune token list after a minute. If it shows this token as active, revoke it", name, err)
	}
	return name, secret, err
}
