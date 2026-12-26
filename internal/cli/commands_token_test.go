package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"connectrpc.com/connect"

	"github.com/LeonBerner/tsune/api/tsune/revision"
	tsunev1 "github.com/LeonBerner/tsune/api/tsune/v1"
	"github.com/LeonBerner/tsune/api/tsune/v1/tsunev1connect"
	"github.com/LeonBerner/tsune/internal/database"
	"github.com/LeonBerner/tsune/internal/fakegh"
	"github.com/LeonBerner/tsune/internal/identity"
)

const reloadPath = "/api/tsune.v1.PipelineService/Reload"

func tokenFileOf(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), ".tsune", "commands.token")
}

func readTokenFile(t *testing.T, configPath string) string {
	t.Helper()
	body, err := os.ReadFile(tokenFileOf(configPath))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(body))
}

type storedToken struct {
	name, role, scope string
	expires, revoked  bool
}

func openStartDatabase(t *testing.T, configPath string) *database.DB {
	t.Helper()
	db, err := database.Open(filepath.Join(filepath.Dir(configPath), "jobs.db"))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func storedTokens(t *testing.T, configPath string) []storedToken {
	t.Helper()
	db := openStartDatabase(t, configPath)
	defer db.Close()
	rows, err := db.Pool().QueryContext(t.Context(), `SELECT name, role, scope, expires_at IS NOT NULL, revoked_at IS NOT NULL FROM tokens ORDER BY created_at, name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var tokens []storedToken
	for rows.Next() {
		var token storedToken
		if err := rows.Scan(&token.name, &token.role, &token.scope, &token.expires, &token.revoked); err != nil {
			t.Fatal(err)
		}
		tokens = append(tokens, token)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return tokens
}

func activeTokens(t *testing.T, configPath string) []storedToken {
	t.Helper()
	return slices.DeleteFunc(storedTokens(t, configPath), func(token storedToken) bool { return token.revoked })
}

func tokenWorks(t *testing.T, configPath, token string) bool {
	t.Helper()
	db := openStartDatabase(t, configPath)
	defer db.Close()
	_, err := identityOn(db).Authenticate(t.Context(), token)
	if err != nil && !errors.Is(err, identity.ErrNotFound) {
		t.Fatal(err)
	}
	return err == nil
}

func startAndStop(t *testing.T, configPath string) (logs string) {
	t.Helper()
	logs = runStartUntilListening(t, configPath)
	if strings.Contains(logs, identity.TokenPrefix) {
		t.Fatalf("the log shows a token:\n%s", logs)
	}
	return logs
}

func removeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func changeMode(t *testing.T, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func TestTheFirstStartMakesATokenForTheCommandsOfThisMachine(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	state := filepath.Join(filepath.Dir(configPath), ".tsune")
	if err := os.Mkdir(state, 0o700); err != nil {
		t.Fatal(err)
	}
	changeMode(t, state, 0o755)

	startAndStop(t, configPath)

	if token := readTokenFile(t, configPath); !tokenWorks(t, configPath, token) {
		t.Error("the token in the file does not work")
	}
	if tokens := storedTokens(t, configPath); !slices.Equal(tokens, []storedToken{{name: "local-commands", role: identity.RoleOperator}}) {
		t.Errorf("tokens = %+v, want one full operator token named local-commands that does not end", tokens)
	}
	for path, want := range map[string]fs.FileMode{state: fs.ModeDir | 0o700, tokenFileOf(configPath): 0o600} {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("%s has mode %v, want %v", path, info.Mode(), want)
		}
	}
	entries, err := os.ReadDir(state)
	if err != nil || len(entries) != 1 {
		t.Errorf("the state folder holds %v, err = %v; want only the token after the control plane stopped", entries, err)
	}
}

func TestALaterStartKeepsTheTokenOfTheCommands(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	startAndStop(t, configPath)
	token := readTokenFile(t, configPath)

	logs := startAndStop(t, configPath)

	if readTokenFile(t, configPath) != token || !tokenWorks(t, configPath, token) {
		t.Error("the second start replaced the token")
	}
	if tokens := storedTokens(t, configPath); len(tokens) != 1 {
		t.Errorf("tokens = %+v, want one", tokens)
	}
	if !strings.Contains(logs, "tsune token create <name>") {
		t.Errorf("the log lacks the hint to make a token to sign in with, which the token of the commands is not:\n%s", logs)
	}
}

func TestAStartAfterACrashOrALostFileReplacesTheTokenThatNobodyCanRead(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	startAndStop(t, configPath)
	lost := readTokenFile(t, configPath)
	removeFile(t, tokenFileOf(configPath))

	startAndStop(t, configPath)

	if token := readTokenFile(t, configPath); token == lost || !tokenWorks(t, configPath, token) {
		t.Error("the file does not hold a new token that works")
	}
	if tokenWorks(t, configPath, lost) {
		t.Error("the token of the lost file still works")
	}
	if tokens := activeTokens(t, configPath); len(tokens) != 1 || tokens[0].name != "local-commands" {
		t.Errorf("tokens that work = %+v, want only local-commands", tokens)
	}
}

func TestARevokedTokenComesBackOnlyWhenThePersonDeletesItsFile(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	path := tokenFileOf(configPath)
	startAndStop(t, configPath)
	names := []string{"local-commands"}
	for range 2 {
		revoked, last := readTokenFile(t, configPath), names[len(names)-1]
		if code, _, stderr := runToken(t, configPath, "revoke", last); code != 0 {
			t.Fatalf("revoke %s: code = %d, stderr = %q", last, code, stderr)
		}

		logs := startAndStop(t, configPath)

		if tokens := activeTokens(t, configPath); len(tokens) != 0 {
			t.Fatalf("start made %+v after the person revoked the token", tokens)
		}
		if !strings.Contains(logs, path) || !strings.Contains(logs, "delete") {
			t.Fatalf("the log does not say to delete %s for a new token:\n%s", path, logs)
		}
		if readTokenFile(t, configPath) != revoked {
			t.Fatal("start changed the file of a revoked token")
		}

		removeFile(t, path)
		startAndStop(t, configPath)

		tokens := activeTokens(t, configPath)
		if len(tokens) != 1 || !strings.HasPrefix(tokens[0].name, "local-commands") || slices.Contains(names, tokens[0].name) {
			t.Fatalf("tokens that work = %+v, want one with a name that is not in %v", tokens, names)
		}
		if !tokenWorks(t, configPath, readTokenFile(t, configPath)) || tokenWorks(t, configPath, revoked) {
			t.Fatal("want the new token to work and the revoked one not to")
		}
		names = append(names, tokens[0].name)
	}

	removeFile(t, path)
	startAndStop(t, configPath)
	if tokens := activeTokens(t, configPath); len(tokens) != 1 || tokens[0].name != names[len(names)-1] {
		t.Errorf("tokens that work after the file was lost = %+v, want only %s", tokens, names[len(names)-1])
	}
}

var untrustedTokenFiles = map[string]func(t *testing.T, path string){
	"others can read it":    func(t *testing.T, path string) { changeMode(t, path, 0o604) },
	"the group can read it": func(t *testing.T, path string) { changeMode(t, path, 0o640) },
	"it is a link": func(t *testing.T, path string) {
		target := filepath.Join(t.TempDir(), "token")
		if err := errors.Join(os.Rename(path, target), os.Symlink(target, path)); err != nil {
			t.Fatal(err)
		}
	},
	"it is a folder": func(t *testing.T, path string) {
		removeFile(t, path)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	},
	"it is empty": func(t *testing.T, path string) {
		if err := os.Truncate(path, 0); err != nil {
			t.Fatal(err)
		}
	},
}

func describeFile(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	target, _ := os.Readlink(path)
	body, _ := os.ReadFile(path)
	return fmt.Sprintf("%v %q %q", info.Mode(), target, body)
}

func TestStartWarnsAboutATokenFileThatItCannotUseAndLeavesIt(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	cases := maps.Clone(untrustedTokenFiles)
	cases["its token is from a deleted database"] = func(t *testing.T, path string) {
		databasePath := filepath.Join(filepath.Dir(filepath.Dir(path)), "jobs.db")
		for _, suffix := range []string{"", "-wal", "-shm"} {
			if err := os.Remove(databasePath + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
		}
	}
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			configPath := writeStartConfig(t)
			path := tokenFileOf(configPath)
			startAndStop(t, configPath)
			spoil(t, path)
			file, tokens := describeFile(t, path), storedTokens(t, configPath)

			logs := startAndStop(t, configPath)

			if !strings.Contains(logs, "tsune: warning: ") || !strings.Contains(logs, path) || !strings.Contains(logs, "delete") {
				t.Errorf("the log does not warn about %s and say to delete it:\n%s", path, logs)
			}
			if got := describeFile(t, path); got != file {
				t.Errorf("start changed the file from %s to %s", file, got)
			}
			if got := storedTokens(t, configPath); !slices.Equal(got, tokens) {
				t.Errorf("start changed the tokens from %+v to %+v", tokens, got)
			}
		})
	}
}

func TestAStartThatCannotWriteTheFileMakesNoToken(t *testing.T) {
	fakegh.Install(t, "tsune-bot")
	configPath := writeStartConfig(t)
	state := filepath.Join(filepath.Dir(configPath), ".tsune")
	if err := os.WriteFile(state, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	logs := startAndStop(t, configPath)

	if !strings.Contains(logs, "tsune: warning: ") || !strings.Contains(logs, state) {
		t.Errorf("the log does not warn about %s:\n%s", state, logs)
	}
	if tokens := storedTokens(t, configPath); len(tokens) != 0 {
		t.Errorf("tokens = %+v, want none that nobody can read", tokens)
	}
}

func TestStartsAtTheSameTimeLeaveOneTokenAndItsFile(t *testing.T) {
	configPath := writeStartConfig(t)
	stores := make([]*identity.Store, 4)
	for i := range stores {
		db := openStartDatabase(t, configPath)
		defer db.Close()
		stores[i] = identityOn(db)
	}
	const rounds = 20
	for range rounds {
		names, errs := make([]string, len(stores)), make([]error, len(stores))
		var group sync.WaitGroup
		for i, store := range stores {
			group.Go(func() { names[i], errs[i] = ensureCommandsToken(t.Context(), store, configPath) })
		}
		group.Wait()

		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(names, func(name string) bool { return name != "local-commands" }) {
			t.Fatalf("names = %q, want local-commands from each start", names)
		}
		if _, err := stores[0].Authenticate(t.Context(), readTokenFile(t, configPath)); err != nil {
			t.Fatalf("the token in the file does not work: %v", err)
		}
		removeFile(t, tokenFileOf(configPath))
	}
	if made, active := len(storedTokens(t, configPath)), len(activeTokens(t, configPath)); made != rounds || active != 1 {
		t.Fatalf("%d rounds made %d tokens, and %d of them work; want one for each round, and only the last to work", rounds, made, active)
	}
}

func writeStateFiles(t *testing.T, url, token string) (configPath string) {
	t.Helper()
	directory := t.TempDir()
	configPath = writeConfigFile(t, directory, "config.yaml", "server:\n  database: jobs.db\ngithub:\n  handle: bot\n")
	if url != "" {
		writeConfigFile(t, directory, ".tsune/control-plane.json", fmt.Sprintf("{\"url\":%q}\n", url))
	}
	if token != "" {
		writeConfigFile(t, directory, ".tsune/commands.token", token+"\n")
	}
	return configPath
}

type anyReload struct {
	tsunev1connect.UnimplementedPipelineServiceHandler
	err error
}

func (r anyReload) Reload(context.Context, *connect.Request[tsunev1.ReloadRequest]) (*connect.Response[tsunev1.ReloadResponse], error) {
	return connect.NewResponse(&tsunev1.ReloadResponse{}), r.err
}

func serveReload(t *testing.T, err error) *recordingServer {
	t.Helper()
	mux := onlyServerService(atRevision(clientRevision))
	path, handler := tsunev1connect.NewPipelineServiceHandler(anyReload{err: err})
	mux.Handle("/api"+path, http.StripPrefix("/api", handler))
	return recordCalls(t, mux)
}

func runLocalReload(t *testing.T, configPath string, args ...string) (code int, output string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var out bytes.Buffer
	code = Execute(ctx, append([]string{"reload", "--config=" + configPath}, args...), strings.NewReader(""), &out, &out, "test")
	return code, out.String()
}

func clearServerVariables(t *testing.T) {
	t.Helper()
	t.Setenv("TSUNE_URL", "")
	t.Setenv("TSUNE_TOKEN", "")
}

func reloadWith(token string) []apiCall {
	return []apiCall{{path: getServerPath}, {path: reloadPath, authorization: "Bearer " + token}}
}

func sentAToken(calls []apiCall) bool {
	return slices.ContainsFunc(calls, func(call apiCall) bool { return call.authorization != "" })
}

func TestACommandReadsOnlyTheAddressAndTheToken(t *testing.T) {
	clearServerVariables(t)
	for name, settings := range map[string]string{
		"a database that cannot open": "server:\n  database: config.yaml/jobs.db\ngithub:\n  handle: bot\n",
		"settings that do not parse":  "server: [\n",
		"no settings":                 "",
	} {
		t.Run(name, func(t *testing.T) {
			server := serveReload(t, nil)
			configPath := writeStateFiles(t, server.URL, "mch_local")
			removeFile(t, configPath)
			if settings != "" {
				writeConfigFile(t, filepath.Dir(configPath), "config.yaml", settings)
			}

			code, output := runLocalReload(t, configPath)

			if code != 0 {
				t.Errorf("code = %d, output = %q", code, output)
			}
			if calls := server.seen(); !slices.Equal(calls, reloadWith("mch_local")) {
				t.Errorf("calls = %+v, want the reload with the token of the file", calls)
			}
		})
	}
}

func TestATokenThatAPersonGivesComesBeforeTheFile(t *testing.T) {
	clearServerVariables(t)
	server := serveReload(t, nil)
	configPath := writeStateFiles(t, server.URL, "mch_local")
	changeMode(t, tokenFileOf(configPath), 0o644)
	// Go dials the unspecified address as this machine, but it is no loopback address.
	unspecified := fmt.Sprintf("http://0.0.0.0:%d", server.Listener.Addr().(*net.TCPAddr).Port)

	t.Setenv("TSUNE_TOKEN", "from-variable")
	for _, args := range [][]string{nil, {"--token=from-flag"}, {"--token=from-flag", "--url=" + unspecified}} {
		if code, output := runLocalReload(t, configPath, args...); code != 0 {
			t.Fatalf("%v: code = %d, output = %q", args, code, output)
		}
	}

	if calls, want := server.seen(), slices.Concat(reloadWith("from-variable"), reloadWith("from-flag"), reloadWith("from-flag")); !slices.Equal(calls, want) {
		t.Errorf("calls = %+v, want %+v", calls, want)
	}
}

func TestTheTokenOfTheFileGoesOnlyToThisMachine(t *testing.T) {
	clearServerVariables(t)
	timeout := operatorCallTimeout
	operatorCallTimeout = 2 * time.Second
	t.Cleanup(func() { operatorCallTimeout = timeout })
	server := serveReload(t, nil)
	port := server.Listener.Addr().(*net.TCPAddr).Port
	configPath := writeStateFiles(t, server.URL, "mch_local")

	for _, elsewhere := range []string{"http://tsune.example.com:8080", "https://10.0.0.5:8080", "http://[2001:db8::1]:8080", "http://127.0.0.1.example.com:8080", fmt.Sprintf("http://0.0.0.0:%d", port)} {
		for name, run := range map[string]struct {
			configPath string
			args       []string
		}{
			"the flag":       {configPath, []string{"--url=" + elsewhere}},
			"the state file": {writeStateFiles(t, elsewhere, "mch_local"), nil},
		} {
			if code, output := runLocalReload(t, run.configPath, run.args...); code == 0 || !strings.Contains(output, "not on this machine") {
				t.Errorf("%s from %s: code = %d, output = %q; want a refusal", elsewhere, name, code, output)
			}
		}
	}
	if calls := server.seen(); len(calls) != 0 {
		t.Fatalf("calls = %+v, want none", calls)
	}

	if !isLoopbackHost("::1") {
		t.Error("::1 is not this machine")
	}
	for _, local := range []string{"127.0.0.1", "localhost"} {
		if code, output := runLocalReload(t, configPath, fmt.Sprintf("--url=http://%s:%d", local, port)); code != 0 {
			t.Errorf("%s: code = %d, output = %q", local, code, output)
		}
	}
	if calls, want := server.seen(), slices.Concat(reloadWith("mch_local"), reloadWith("mch_local")); !slices.Equal(calls, want) {
		t.Errorf("calls = %+v, want %+v", calls, want)
	}
}

func TestACommandSendsNoTokenFromAFileThatItDoesNotTrust(t *testing.T) {
	clearServerVariables(t)
	for name, spoil := range untrustedTokenFiles {
		t.Run(name, func(t *testing.T) {
			server := serveReload(t, nil)
			configPath := writeStateFiles(t, server.URL, "mch_local")
			path := tokenFileOf(configPath)
			spoil(t, path)

			code, output := runLocalReload(t, configPath)

			if code == 0 || !strings.Contains(output, path) || !strings.Contains(output, "delete") || !strings.Contains(output, "tsune start") {
				t.Errorf("code = %d, output = %q; want it to say to delete %s and run tsune start", code, output, path)
			}
			if strings.Contains(output, "mch_local") {
				t.Errorf("output = %q, and it shows the token", output)
			}
			if calls := server.seen(); sentAToken(calls) {
				t.Errorf("calls = %+v, want none with a token", calls)
			}
		})
	}
}

func TestACommandWithNoServerAsksNothingOfTheConfiguredAddress(t *testing.T) {
	clearServerVariables(t)
	other := serveReload(t, nil)
	configPath := writeStateFiles(t, "", "mch_local")
	directory := filepath.Dir(configPath)
	writeConfigFile(t, directory, "config.yaml", "server:\n  listen: "+other.Listener.Addr().String()+"\n  database: jobs.db\ngithub:\n  handle: bot\n")

	code, output := runLocalReload(t, configPath)

	for _, want := range []string{directory, "tsune start", "--url"} {
		if code == 0 || !strings.Contains(output, want) {
			t.Errorf("code = %d, output = %q; want it to say that no control plane runs there, and to name %s", code, output, want)
		}
	}
	if calls := other.seen(); len(calls) != 0 {
		t.Errorf("the program at the configured address got %+v, want nothing", calls)
	}
}

func TestACommandWithNoTokenSaysHowToGetOne(t *testing.T) {
	clearServerVariables(t)
	server := serveReload(t, nil)
	configPath := writeStateFiles(t, server.URL, "")

	code, output := runLocalReload(t, configPath)

	for _, want := range []string{tokenFileOf(configPath), "tsune start", "TSUNE_TOKEN"} {
		if code == 0 || !strings.Contains(output, want) {
			t.Errorf("code = %d, output = %q; want it to name %s", code, output, want)
		}
	}
	if calls := server.seen(); sentAToken(calls) {
		t.Errorf("calls = %+v, want none with a token", calls)
	}
}

func TestARefusedTokenOfTheFileNamesTheFile(t *testing.T) {
	clearServerVariables(t)
	server := serveReload(t, connect.NewError(connect.CodeUnauthenticated, errors.New("invalid token")))
	configPath := writeStateFiles(t, server.URL, "mch_revoked")
	path := tokenFileOf(configPath)

	code, output := runLocalReload(t, configPath)
	if code == 0 || !strings.Contains(output, path) || !strings.Contains(output, "delete") || !strings.Contains(output, "tsune start") {
		t.Errorf("code = %d, output = %q; want it to say to delete %s and run tsune start", code, output, path)
	}

	code, output = runLocalReload(t, configPath, "--token=mine")
	if code == 0 || !strings.Contains(output, "invalid token") || strings.Contains(output, path) {
		t.Errorf("code = %d, output = %q; want only that the token that the person gave is invalid", code, output)
	}
}

func TestARefusedServerGetsNoToken(t *testing.T) {
	clearServerVariables(t)
	useClientRevision(t, revision.Side{Revision: 40, OldestAccepted: 30})
	server := serveServer(t, atRevision(revision.Side{Revision: 60, OldestAccepted: 50}))
	configPath := writeStateFiles(t, server.URL, "mch_local")

	code, output := runLocalReload(t, configPath)

	if code == 0 || !strings.Contains(output, "update the client") {
		t.Errorf("code = %d, output = %q; want it to say \"update the client\"", code, output)
	}
	if calls := server.seen(); !slices.Equal(calls, []apiCall{{path: getServerPath}}) {
		t.Errorf("calls = %+v, want one %s with no token", calls, getServerPath)
	}
}

func TestAFolderThatRefusesTheFileLeavesNoToken(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can write to each folder")
	}
	configPath := writeStartConfig(t)
	state := filepath.Join(filepath.Dir(configPath), ".tsune")
	if err := os.Mkdir(state, 0o500); err != nil {
		t.Fatal(err)
	}
	db := openStartDatabase(t, configPath)
	defer db.Close()

	if _, err := ensureCommandsToken(t.Context(), identityOn(db), configPath); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("err = %v, want that the folder refuses the file", err)
	}
	if tokens := storedTokens(t, configPath); len(tokens) != 0 {
		t.Errorf("tokens = %+v, want none that nobody can read", tokens)
	}
}

func TestAPipeInPlaceOfTheTokenFileDoesNotStopACommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "commands.token")
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCommandsToken(path); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v, want a refusal", err)
	}
}
