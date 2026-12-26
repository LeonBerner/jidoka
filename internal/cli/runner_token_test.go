package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/LeonBerner/tsune/internal/identity"
)

func runInFolder(t *testing.T, args ...string) (code int, refusal string) {
	t.Helper()
	var stderr bytes.Buffer
	code = Execute(t.Context(), args, strings.NewReader(""), &bytes.Buffer{}, &stderr, "test")
	return code, stderr.String()
}

func mustRunInFolder(t *testing.T, args ...string) {
	t.Helper()
	if code, refusal := runInFolder(t, args...); code != 0 {
		t.Fatalf("tsune %s: exit code = %d: %s", strings.Join(args, " "), code, refusal)
	}
}

func TestInitSaysWhatToDoWithAnEmptyRunnerToken(t *testing.T) {
	path := filepath.Join(newMachine(t), "state", "runner.token")
	mustRunInFolder(t, "init")
	if err := os.Truncate(path, 0); err != nil {
		t.Fatal(err)
	}

	code, refusal := runInFolder(t, "init")
	for _, want := range []string{filepath.Join("state", "runner.token"), "is empty", "delete it", "tsune init"} {
		if code == 0 || !strings.Contains(refusal, want) {
			t.Errorf("code = %d, stderr = %q, want it to say %q", code, refusal, want)
		}
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	mustRunInFolder(t, "init")
	if body, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(body), "mch_") {
		t.Errorf("the token after the advice = %.4q, err = %v", body, err)
	}
}

func TestInitGivesANameThatNoTokenHad(t *testing.T) {
	directory := newMachine(t)
	mustRunInFolder(t, "init")
	mustRunInFolder(t, "token", "create", "local-2", "--runner")
	mustRunInFolder(t, "token", "revoke", "local-2")
	mustRunInFolder(t, "token", "revoke", "local")
	if err := os.Remove(filepath.Join(directory, "state", "runner.token")); err != nil {
		t.Fatal(err)
	}

	code, refusal := runInFolder(t, "init")
	if code == 0 || !strings.Contains(refusal, "(umask 077; tsune token create local-3 --runner > "+filepath.Join(directory, "state", "runner.token")+")") {
		t.Errorf("code = %d, stderr = %q, want the command with the free name local-3 and the token file", code, refusal)
	}
}

func inConfiguredFolder(t *testing.T) (configPath, runnerToken string) {
	t.Helper()
	directory := newMachine(t)
	if err := os.Rename(filepath.Dir(writeStartConfig(t)), directory); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(directory, "config.yaml"), filepath.Join(directory, "state", "runner.token")
}

func TestInitKeepsATokenNamedLocalThatIsNotARunnerToken(t *testing.T) {
	configPath, path := inConfiguredFolder(t)
	theirs := makeToken(t, configPath, "local", "a token that only reads")

	code, refusal := runInFolder(t, "init")
	if code == 0 || !strings.Contains(refusal, "is not a runner token") || !strings.Contains(refusal, "(umask 077; tsune token create local-2 --runner > "+path+")") {
		t.Errorf("code = %d, stderr = %q, want the reason and the command with a free name", code, refusal)
	}
	if !tokenWorks(t, configPath, theirs) {
		t.Error("init ended the token of the person")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("init left a runner token: %v", err)
	}
}

func TestInitKeepsATokenNamedLocalThatAnotherProgramMakesMeanwhile(t *testing.T) {
	configPath, path := inConfiguredFolder(t)
	db := openStartDatabase(t, configPath)
	defer db.Close()
	other, err := db.Pool().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Rollback() }()
	if _, err := other.ExecContext(t.Context(), `INSERT INTO tokens(id,name,token_hash,created_at,role) VALUES('theirs','local','x','2026-10-01T12:00:00.000000000Z','operator')`); err != nil {
		t.Fatal(err)
	}

	var code int
	var refusal string
	var running sync.WaitGroup
	running.Go(func() { code, refusal = runInFolder(t, "init") })
	time.Sleep(500 * time.Millisecond)
	if err := other.Commit(); err != nil {
		t.Fatal(err)
	}
	running.Wait()

	if code == 0 || !strings.Contains(refusal, "is not a runner token") || !strings.Contains(refusal, "tsune token create local-2 --runner") {
		t.Errorf("code = %d, stderr = %q, want the reason and the command with a free name", code, refusal)
	}
	theirs := storedToken{name: "local", role: identity.RoleOperator}
	if tokens := storedTokens(t, configPath); !slices.Equal(tokens, []storedToken{theirs}) {
		t.Errorf("tokens = %+v, want only %+v", tokens, theirs)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("init left a runner token: %v", err)
	}
}

func setLockWait(t *testing.T) {
	t.Helper()
	wait := stateLockWait
	stateLockWait = 100 * time.Millisecond
	t.Cleanup(func() { stateLockWait = wait })
}

func TestInitStopsWhileAnotherProgramHoldsTheLock(t *testing.T) {
	configPath, path := inConfiguredFolder(t)
	mustRunInFolder(t, "init")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	setLockWait(t)
	before := storedTokens(t, configPath)
	unlock := lockFile(t, filepath.Dir(path), syscall.LOCK_EX)
	defer unlock()

	if code, refusal := runInFolder(t, "init"); code == 0 || !strings.Contains(refusal, "another program holds the lock") {
		t.Errorf("code = %d, stderr = %q, want it to name the lock", code, refusal)
	}
	if after := storedTokens(t, configPath); !slices.Equal(before, after) {
		t.Errorf("tokens = %+v, want %+v as before", after, before)
	}
}

func TestInitsAtOnceLeaveATokenThatWorks(t *testing.T) {
	configPath, path := inConfiguredFolder(t)
	mustRunInFolder(t, "init")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}

	var inits sync.WaitGroup
	for range 6 {
		inits.Go(func() {
			if code, refusal := runInFolder(t, "init"); code != 0 {
				t.Errorf("exit code = %d: %s", code, refusal)
			}
		})
	}
	inits.Wait()

	secret, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !tokenWorks(t, configPath, strings.TrimSpace(string(secret))) {
		t.Error("the token of the file does not work")
	}
	own := storedToken{name: "local", role: identity.RoleRunner}
	if tokens := activeTokens(t, configPath); !slices.Equal(tokens, []storedToken{own}) {
		t.Errorf("active tokens = %+v, want only %+v", tokens, own)
	}
}
