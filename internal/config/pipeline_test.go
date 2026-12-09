package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigPipelines(t *testing.T) {
	write := func(t *testing.T, body string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.yaml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	t.Run("server.default_pipeline, linear.pipeline, and github_issues.pipeline", func(t *testing.T) {
		path := write(t, `server:
  default_pipeline: fast

github:
  handle: jidoka-bot
  repositories:
    - owner/repo

github_issues:
  allowed_users: [583231]
  pipeline: issues-fast

linear:
  app_user_id: app-1
  allowed_users: [user-1]
  pipeline: linear-fast
  teams:
    ENG: owner/repo
`)
		cfg, err := LoadConfig(path)
		if err != nil {
			t.Fatalf("LoadConfig() error = %v", err)
		}
		if cfg.Server.DefaultPipeline != "fast" || cfg.Server.EffectiveDefaultPipeline() != "fast" {
			t.Fatalf("Server default = pipeline:%q effective:%q", cfg.Server.DefaultPipeline, cfg.Server.EffectiveDefaultPipeline())
		}
		if cfg.Linear.Pipeline != "linear-fast" || cfg.Linear.EffectivePipeline() != "linear-fast" {
			t.Fatalf("Linear = pipeline:%q effective:%q", cfg.Linear.Pipeline, cfg.Linear.EffectivePipeline())
		}
		if cfg.GitHubIssues.Pipeline != "issues-fast" || cfg.GitHubIssues.EffectivePipeline() != "issues-fast" {
			t.Fatalf("GitHubIssues = pipeline:%q effective:%q", cfg.GitHubIssues.Pipeline, cfg.GitHubIssues.EffectivePipeline())
		}
	})

	t.Run("direct struct accessors resolve cleanly", func(t *testing.T) {
		if got := (Server{}).EffectiveDefaultPipeline(); got != "default" {
			t.Fatalf("empty Server.EffectiveDefaultPipeline() = %q, want default", got)
		}
		if got := (Server{DefaultPipeline: "b"}).EffectiveDefaultPipeline(); got != "b" {
			t.Fatalf("Server{DefaultPipeline:b} = %q", got)
		}
		if got := (Linear{Pipeline: "lpipe"}).EffectivePipeline(); got != "lpipe" {
			t.Fatalf("Linear{Pipeline:lpipe} = %q", got)
		}
		if got := (GitHubIssues{Pipeline: "gpipe"}).EffectivePipeline(); got != "gpipe" {
			t.Fatalf("GitHubIssues{Pipeline:gpipe} = %q", got)
		}
	})
}
