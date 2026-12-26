package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LeonBerner/tsune/internal/config"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/database/databasetest"
	"github.com/LeonBerner/tsune/internal/fleet"
	"github.com/LeonBerner/tsune/internal/identity"
	jobstore "github.com/LeonBerner/tsune/internal/jobs/store"
)

func TestAStartOnPostgreSQLMakesNoTokenForTheCommands(t *testing.T) {
	address := databasetest.PostgresDatabase(t, databasetest.RequirePostgres(t))
	t.Setenv(config.DatabaseURLEnv, address)
	found := prepare(t, options{})
	db, err := database.Open(address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := jobstore.New(db)
	listen := freeAddress(t)
	c := &crashable{configPath: found.writeConfig(t, options{}, listen), system: &system{db: db, store: store, log: &lockedBuffer{}, address: listen}}

	c.start(t)
	c.stop()

	if tokens, err := identity.New(db, fleet.New(db, store)).ListTokens(t.Context()); err != nil || len(tokens) != 0 {
		t.Errorf("tokens = %+v, err = %v; want none", tokens, err)
	}
	if _, err := os.Lstat(filepath.Join(found.root, "state", "commands.token")); !os.IsNotExist(err) {
		t.Errorf("err = %v, want no token file", err)
	}
}

func TestAFlagNamesTheFileForTheFirstTokenOnPostgreSQL(t *testing.T) {
	address := databasetest.PostgresDatabase(t, databasetest.RequirePostgres(t))
	t.Setenv(config.DatabaseURLEnv, address)
	db, err := database.Open(address)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := jobstore.New(db)
	people := identity.New(db, fleet.New(db, store))
	server := func(tokenFile string) *crashable {
		found, listen := prepare(t, options{}), freeAddress(t)
		return &crashable{configPath: found.writeConfig(t, options{}, listen), flags: []string{"--commands-token-file", tokenFile}, system: &system{db: db, store: store, log: &lockedBuffer{}, address: listen}}
	}
	tokenIn := func(path string) string {
		t.Helper()
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		body, err := os.ReadFile(path)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("mode %o, err = %v; want a file for the person alone", info.Mode().Perm(), err)
		}
		return strings.TrimSpace(string(body))
	}
	works := func(token string) bool {
		known, err := people.Authenticate(t.Context(), token)
		return err == nil && known.Role == identity.RoleOperator
	}

	path := filepath.Join(t.TempDir(), "first.token")
	first := server(path)
	first.start(t)
	first.stop()
	token := tokenIn(path)
	if !works(token) {
		t.Errorf("the token in %s does not work as an operator", path)
	}
	if log := first.log.String(); !strings.Contains(log, path) || strings.Contains(log, token) {
		t.Errorf("the log must name %s and not show the token:\n%s", path, log)
	}
	first.start(t)
	first.stop()
	if again := tokenIn(path); again != token {
		t.Error("the second start replaced the token that a person can use")
	}

	other := filepath.Join(t.TempDir(), "other.token")
	second := server(other)
	second.start(t)
	second.stop()
	if !works(token) || !works(tokenIn(other)) {
		t.Error("a second server on the same database ended the token of the first one, or got none")
	}

	before, err := people.ListTokens(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), "no-folder", "first.token")
	third := server(gone)
	output, err := exec.Command(filepath.Join(tsuneBin, "tsune"), append([]string{"start", "--config", third.configPath}, third.flags...)...).CombinedOutput()
	if err == nil || !strings.Contains(string(output), gone) || strings.Contains(string(output), "listening on") {
		t.Errorf("err = %v, want no server without the file that the person asked for:\n%s", err, output)
	}
	if after, err := people.ListTokens(t.Context()); err != nil || len(after) != len(before) {
		t.Errorf("%d tokens, err = %v; want %d, because nobody can read a new one", len(after), err, len(before))
	}
}

func TestACommandReachesTheServerProcessOnlyWhileItLives(t *testing.T) {
	t.Setenv("TSUNE_URL", "")
	t.Setenv("TSUNE_TOKEN", "")
	c := prepare(t, options{}).startPlaneProcess(t, options{})
	reload := func() (string, error) {
		output, err := exec.Command(filepath.Join(tsuneBin, "tsune"), "--config", c.configPath, "reload").CombinedOutput()
		return string(output), err
	}

	eventually(t, "the reload to work", func() bool { _, err := reload(); return err == nil })
	c.kill(t)

	if output, err := reload(); err == nil || !strings.Contains(output, "no control plane runs") {
		t.Errorf("output = %q, err = %v; want it to say that no control plane runs", output, err)
	}
}
