package config

import (
	"strings"
	"testing"
)

func TestProjectsKeyEachCapByTheListedRepository(t *testing.T) {
	t.Setenv("FORGEJO_TOKEN", "token")
	loaded, err := loadForges(t, `github:
  handle: jidoka-bot
  repositories: [Octo/App, octo/site]
forges:
  - host: git.example.com
    kind: forgejo
    handle: jidoka
    repositories: [team/app]
    token_env: FORGEJO_TOKEN
projects:
  octo/app:
    max_running_jobs: 2
  https://git.example.com/team/app.git:
    max_running_jobs: 1
  octo/site: {}
`)
	if err != nil {
		t.Fatal(err)
	}
	caps := map[string]int{}
	for repository, project := range loaded.Projects {
		if project.MaxRunningJobs != nil {
			caps[repository] = *project.MaxRunningJobs
		}
	}
	if len(caps) != 2 || caps["Octo/App"] != 2 || caps["git.example.com/team/app"] != 1 {
		t.Fatalf("caps = %v, want Octo/App at 2 and git.example.com/team/app at 1", caps)
	}
	if _, listed := loaded.Projects["octo/site"]; !listed {
		t.Fatalf("projects = %v, want octo/site with no cap", loaded.Projects)
	}
}

func TestProjectsRejectWhatIsNotACapOfAListedRepository(t *testing.T) {
	for _, tc := range []struct {
		name, projects, want string
	}{
		{"unlisted", "  octo/other:\n    max_running_jobs: 1\n", "projects: octo/other is not in github.repositories"},
		{"zero", "  octo/app:\n    max_running_jobs: 0\n", "octo/app.max_running_jobs must be at least 1"},
		{"twice", "  octo/app:\n    max_running_jobs: 1\n  OCTO/APP:\n    max_running_jobs: 2\n", "projects names octo/app twice"},
		{"not a repository", "  octo:\n    max_running_jobs: 1\n", "projects: "},
		{"unknown key", "  octo/app:\n    max_jobs: 1\n", "max_jobs"},
		{"empty daily budget", "  octo/app:\n    daily_budget: {}\n", "octo/app.daily_budget: give tokens, usd or both"},
		{"daily budget below zero", "  octo/app:\n    daily_budget: {usd: -1}\n", "octo/app.daily_budget: usd must be"},
		{"daily budget in an unknown unit", "  octo/app:\n    daily_budget: {dollars: 5}\n", "dollars"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadForges(t, "github:\n  handle: jidoka-bot\n  repositories: [octo/app]\nprojects:\n"+tc.projects)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestAProjectNamesItsHomeRepositoryAsItIsListed(t *testing.T) {
	loaded, err := loadForges(t, `github:
  handle: jidoka-bot
  repositories: [Octo/Home, octo/app, octo/site]
projects:
  octo/app:
    home: https://github.com/octo/home
  octo/site:
    home: ""
`)
	if err != nil {
		t.Fatal(err)
	}
	if app, site := loaded.Projects["octo/app"].Home, loaded.Projects["octo/site"].Home; app != "Octo/Home" || site != "" {
		t.Fatalf("homes = %q and %q, want Octo/Home and none", app, site)
	}
}

func TestProjectsRejectAHomeRepositoryThatCannotBeOne(t *testing.T) {
	for _, tc := range []struct {
		name, projects, want string
	}{
		{"not a project", "  octo/app:\n    home: octo/other\n", "projects: octo/app.home: octo/other is not in github.repositories"},
		{"not a repository", "  octo/app:\n    home: octo\n", "projects: octo/app.home: "},
		{"itself", "  octo/app:\n    home: Octo/App\n", "octo/app cannot be its own home repository"},
		{"a chain", "  octo/app:\n    home: octo/site\n  octo/site:\n    home: octo/home\n", "the home repository of octo/app, octo/site, has a home repository itself, octo/home"},
		{"two", "  octo/app:\n    home: [octo/site, octo/home]\n", "cannot unmarshal !!seq into string"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadForges(t, "github:\n  handle: jidoka-bot\n  repositories: [octo/app, octo/site, octo/home]\nprojects:\n"+tc.projects)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestOnlyAProjectThatSaysSoAutoMerges(t *testing.T) {
	loaded, err := loadForges(t, `github:
  handle: jidoka-bot
  repositories: [Octo/App, octo/site, octo/docs]
projects:
  octo/app:
    auto_merge: true
  octo/site:
    max_running_jobs: 1
`)
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.Projects["Octo/App"].AutoMerge || loaded.Projects["octo/site"].AutoMerge || loaded.Projects["octo/docs"].AutoMerge {
		t.Fatalf("projects = %+v, want only Octo/App to auto-merge", loaded.Projects)
	}
}

func TestAProjectsDailyBudgetParses(t *testing.T) {
	loaded, err := loadForges(t, `github:
  handle: jidoka-bot
  repositories: [octo/app]
projects:
  octo/app:
    daily_budget:
      tokens: 5000000
      usd: 50
`)
	if err != nil {
		t.Fatal(err)
	}
	budget := loaded.Projects["octo/app"].DailyBudget
	if budget == nil || budget.Tokens == nil || *budget.Tokens != 5_000_000 || budget.USD == nil || *budget.USD != 50 {
		t.Fatalf("daily budget = %v, want 5M tokens and $50.00", budget)
	}
}
