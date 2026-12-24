package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func gatedSources(rules string) map[string]string {
	return map[string]string{
		"pipelines/default.yaml": "description: Ship it.\nsteps:\n  - name: checkout\n    run: git-clone\n  - name: approve\n    gate:\n      message: Ship it?\n  - name: ship\n    run: deploy.sh\n",
		"prompts/rules.md":       rules,
	}
}

func loaded(t *testing.T, files map[string]string) *factory.Factory {
	t.Helper()
	found, err := factory.FromSources(files)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestSnapshotsRoundTrip(t *testing.T) {
	files := gatedSources("rules one")
	files["automations/nightly.md"] = "---\nschedule: \"0 6 * * 1\"\ntimezone: UTC\nrepo: owner/repo\npipeline: default\n---\nCheck the repo.\n"
	original := newRunConfig(loaded(t, files), 45*time.Minute, "bot")
	if original.hash == "" {
		t.Fatal("a factory with sources has no snapshot")
	}
	again := newRunConfig(loaded(t, maps.Clone(files)), 45*time.Minute, "bot")
	if again.hash != original.hash {
		t.Fatal("the same config hashed to two addresses")
	}
	for name, changed := range map[string]*runConfig{
		"factory": newRunConfig(loaded(t, gatedSources("rules two")), 45*time.Minute, "bot"),
		"timeout": newRunConfig(loaded(t, files), time.Hour, "bot"),
		"handle":  newRunConfig(loaded(t, files), 45*time.Minute, "other"),
	} {
		if changed.hash == original.hash {
			t.Errorf("changing the %s did not change the address", name)
		}
	}

	decoded, err := decodeSnapshot(original.hash, original.body)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.runTimeout != 45*time.Minute || decoded.handle != "bot" || decoded.hash != original.hash {
		t.Fatalf("decoded = %+v", decoded)
	}
	if !maps.Equal(decoded.factory.Sources, files) || len(decoded.factory.Pipelines) != 1 || len(decoded.factory.Automations) != 1 || decoded.factory.Files["prompts/rules.md"] != "rules one" {
		t.Fatalf("decoded factory = %+v", decoded.factory)
	}
	steps := decoded.factory.Pipelines["default"].Steps
	if len(steps) != 3 || steps[1].Gate == nil || steps[1].Gate.Message != "Ship it?" {
		t.Fatalf("decoded steps = %+v", steps)
	}
}

func TestDecodingASnapshotChecksWhatItReads(t *testing.T) {
	cfg := newRunConfig(loaded(t, gatedSources("rules one")), time.Minute, "bot")
	if _, err := decodeSnapshot("0000", cfg.body); err == nil || !strings.Contains(err.Error(), "hash") {
		t.Fatalf("a body under the wrong hash decoded: %v", err)
	}
	newer := []byte(strings.Replace(string(cfg.body), fmt.Sprintf(`"version":%d`, snapshotVersion), `"version":99`, 1))
	sum := sha256.Sum256(newer)
	if _, err := decodeSnapshot(hex.EncodeToString(sum[:]), newer); err == nil || !strings.Contains(err.Error(), "version 99") {
		t.Fatalf("a newer snapshot decoded: %v", err)
	}
}

func TestAFactoryWithoutSourcesHasNoSnapshot(t *testing.T) {
	cfg := newRunConfig(&factory.Factory{Pipelines: map[string]factory.Pipeline{"default": {Name: "default", Steps: []runnerv1.Step{{Name: "work", Run: "true"}}}}}, time.Minute, "bot")
	if cfg.hash != "" || cfg.body != nil {
		t.Fatalf("config = %+v", cfg)
	}
}

func TestOldConfigsStayCachedOnlyUpToALimit(t *testing.T) {
	var cache configCache
	var first *runConfig
	for i := range maxCachedConfigs + 2 {
		cfg := newRunConfig(&factory.Factory{Sources: map[string]string{"n": strings.Repeat("x", i+1)}}, time.Minute, "bot")
		if i == 0 {
			first = cfg
		}
		cache.put(cfg)
	}
	if len(cache.byHash) != maxCachedConfigs || cache.get(first.hash) != nil {
		t.Fatalf("cache holds %d configs, and still has the oldest: %v", len(cache.byHash), cache.get(first.hash) != nil)
	}
}
