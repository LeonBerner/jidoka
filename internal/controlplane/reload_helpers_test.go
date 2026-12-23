package controlplane

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"

	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/database"
	"github.com/LeonBerner/jidoka/internal/factory"
	"github.com/LeonBerner/jidoka/internal/fakegh"
	"github.com/LeonBerner/jidoka/internal/identity"
)

type reloadFixture struct {
	*fixture
	dir        string
	configPath string
	factoryDir string
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

var reloadConfig = []string{
	"server:\n  listen: 127.0.0.1:0\n  database: .jidoka/jobs.db\n  factory: factory\n  default_pipeline: default\n  run_timeout: 30m\n",
	"github:\n  handle: jidoka-bot\n  repositories:\n    - owner/alpha\n",
	"projects:\n  owner/alpha:\n    auto_merge: true\n    daily_budget: {usd: 50}\n",
}

func configYAML(sections ...string) string {
	all := slices.Clone(reloadConfig)
	for _, section := range sections {
		name, _, _ := strings.Cut(section, ":")
		if i := slices.IndexFunc(all, func(s string) bool { return strings.HasPrefix(s, name+":") }); i >= 0 {
			all[i] = section
		} else {
			all = append(all, section)
		}
	}
	return strings.Join(all, "\n")
}

func (rf *reloadFixture) writeConfig(t *testing.T, sections ...string) {
	t.Helper()
	writeFile(t, rf.configPath, configYAML(sections...))
}

func newReloadFixture(t *testing.T) *reloadFixture {
	t.Helper()
	github := fakegh.Install(t, "jidoka-bot")
	dir := t.TempDir()
	factoryDir := filepath.Join(dir, "factory")
	writeFile(t, filepath.Join(factoryDir, "agents", "implement.md"), "---\nharness: claude\nmodel: sonnet\n---\nImplement v1.\n")
	writeFile(t, filepath.Join(factoryDir, "prompts", "rules.md"), "Old rules v1.\n")
	writeFile(t, filepath.Join(factoryDir, "scripts", "check.sh"), "#!/bin/sh\necho check-v1\n")
	writeFile(t, filepath.Join(factoryDir, "pipelines", "default.yaml"), "description: Default v1.\nsteps:\n  - name: work\n    run: echo old-step\n")
	writeFile(t, filepath.Join(factoryDir, "pipelines", "legacy.yaml"), "description: Legacy pipeline.\nsteps:\n  - name: legacy-step\n    run: echo legacy-run\n")

	configPath := filepath.Join(dir, "config.yaml")
	writeFile(t, configPath, configYAML())

	loadedCfg, err := config.LoadConfig(configPath)
	if err != nil {
		t.Fatal(err)
	}
	loadedFac, err := factory.Load(loadedCfg.Server.Factory)
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(loadedCfg.Server.Database)
	if err != nil {
		t.Fatal(err)
	}
	stores := storesOn(t, db)
	stores.Workflows = loadedCfg.Server.Database
	t.Cleanup(func() { _ = db.Close() })

	server, err := New(loadedCfg, stores, loadedFac, "v1.2.3", io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	token, err := stores.Identity.CreateToken(t.Context(), "alice", identity.RoleOperator)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(server.Handler(RoleAll))
	t.Cleanup(web.Close)

	return &reloadFixture{
		fixture:    &fixture{server: server, store: stores.Jobs, runs: stores.Runs, identity: stores.Identity, fleet: stores.Fleet, http: web, token: token, github: github},
		dir:        dir,
		configPath: configPath,
		factoryDir: factoryDir,
	}
}

func (rf *reloadFixture) postReload(t *testing.T, token string) (int, ReloadResult, string) {
	t.Helper()
	response, err := rf.reloadAs(t, token)
	if err == nil {
		return http.StatusOK, ReloadResult{Changed: response.Changed, RestartNeeded: response.RestartNeeded, FactoryWarning: response.FactoryWarning}, ""
	}
	status := map[connect.Code]int{
		connect.CodeInvalidArgument: http.StatusBadRequest,
	}[connect.CodeOf(err)]
	if status == 0 {
		status = http.StatusInternalServerError
	}
	var failure *connect.Error
	if !errors.As(err, &failure) {
		t.Fatalf("reload: %v", err)
	}
	return status, ReloadResult{}, failure.Message()
}
