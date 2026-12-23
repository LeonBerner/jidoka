package examples_test

import (
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	runnerv1 "github.com/LeonBerner/jidoka/api/runner/v1"
	"github.com/LeonBerner/jidoka/internal/config"
	"github.com/LeonBerner/jidoka/internal/factory"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected go.mod at %s: %v", root, err)
	}
	return root
}

func TestExampleConfigsAndFactoryLoad(t *testing.T) {
	root := repoRoot(t)

	for _, tc := range []struct {
		rel   string
		check func(t *testing.T, cfg config.Config)
	}{
		{
			rel: filepath.Join("examples", "config.yaml"),
			check: func(t *testing.T, cfg config.Config) {
				if cfg.Server.DefaultPipeline != "default" || cfg.Server.EffectiveDefaultPipeline() != "default" {
					t.Fatalf("DefaultPipeline = %q (effective %q), want default", cfg.Server.DefaultPipeline, cfg.Server.EffectiveDefaultPipeline())
				}
				if len(cfg.Projects) != 0 {
					t.Fatalf("projects = %+v, want none, so every project is in observe mode", cfg.Projects)
				}
				if cfg.GitHub.StewardRetryLimit() != config.DefaultStewardRetries {
					t.Fatalf("StewardRetryLimit = %d, want %d", cfg.GitHub.StewardRetryLimit(), config.DefaultStewardRetries)
				}
			},
		},
	} {
		t.Run(tc.rel, func(t *testing.T) {
			cfg, err := config.LoadConfig(filepath.Join(root, tc.rel))
			if err != nil {
				t.Fatalf("LoadConfig(%s): %v", tc.rel, err)
			}
			tc.check(t, cfg)
		})
	}

	t.Run("examples/runner.yaml", func(t *testing.T) {
		runnerCfg, err := config.LoadRunner(filepath.Join(root, "examples", "runner.yaml"))
		if err != nil {
			t.Fatalf("LoadRunner(examples/runner.yaml): %v", err)
		}
		if runnerCfg.Kind() != "local" {
			t.Fatalf("Kind = %q, want local", runnerCfg.Kind())
		}
		if runnerCfg.Slots <= 0 {
			t.Fatalf("Slots = %d, want > 0", runnerCfg.Slots)
		}
	})

	t.Run("examples/factory", func(t *testing.T) {
		loaded, err := factory.Load(filepath.Join(root, "examples", "factory"))
		if err != nil {
			t.Fatalf("factory.Load(examples/factory): %v", err)
		}
		pipeline, ok := loaded.Pipeline("default")
		if !ok {
			t.Fatalf("default pipeline missing from examples/factory")
		}
		wantSteps := []string{"checkout", "implement", "check", "publish", "merge-gate", "merge"}
		gotSteps := make([]string, 0, len(pipeline.Steps))
		for _, step := range pipeline.Steps {
			gotSteps = append(gotSteps, step.Name)
		}
		if !slices.Equal(gotSteps, wantSteps) {
			t.Fatalf("default pipeline steps = %v, want %v", gotSteps, wantSteps)
		}
		mergeStep := pipeline.Steps[len(pipeline.Steps)-1]
		if mergeStep.Run != "jidoka merge --without-review --require-gate" {
			t.Fatalf("default merge step run = %q, want jidoka merge --without-review --require-gate", mergeStep.Run)
		}
		// jidoka init stays small. Its pipelines are the default pipeline,
		// formal-verify, lessons and score. formal-verify does nothing in a
		// repository without formal checks. lessons runs only when an
		// automation starts it, and score only when an on_merge names it. Recipes stay in examples/pipelines.
		if got := slices.Sorted(maps.Keys(loaded.Pipelines)); !slices.Equal(got, []string{"default", "formal-verify", "lessons", "score"}) {
			t.Fatalf("shipped pipelines = %v, want default, formal-verify, lessons and score", got)
		}
		score, _ := loaded.Pipeline("score")
		if len(score.OnMerge) != 0 || score.MergeGateRun != "" || score.Budget == nil {
			t.Fatalf("score = %+v, want a budget, and nothing that merges or that a merge starts", score)
		}
		for _, step := range score.Steps {
			for _, writes := range []string{"jidoka push", "jidoka pr", "jidoka merge", "publish.sh"} {
				if strings.Contains(step.Run, writes) {
					t.Fatalf("score's step %s runs %s; a scorer job changes nothing", step.Name, writes)
				}
			}
		}
		lessons, _ := loaded.Pipeline("lessons")
		if lessons.MergeGateRun != "" || slices.ContainsFunc(lessons.Steps, func(step runnerv1.Step) bool { _, merges := runnerv1.ParseMergeStep(step.Run); return merges }) {
			t.Fatal("the lessons pass can merge its own pull request; a person must decide")
		}
		formal, _ := loaded.Pipeline("formal-verify")
		judged, ok := formal.MergeGate()
		if !ok {
			t.Fatal("formal-verify has no merge gate run")
		}
		wantJudged := []string{"checkout", "merge-gate", "verify", "merge"}
		gotJudged := make([]string, 0, len(judged.Steps))
		for _, step := range judged.Steps {
			gotJudged = append(gotJudged, step.Name)
		}
		if !slices.Equal(gotJudged, wantJudged) || judged.Steps[2].Run != "jidoka verify" || judged.Steps[3].Run != mergeStep.Run {
			t.Fatalf("formal-verify's merge gate run = %v, want %v, with jidoka verify last before the default merge", judged.Steps, wantJudged)
		}
		for _, agent := range []string{"implement", "fix-checks", "review", "revise", "publish", "merge-gate", "lessons-group", "lessons-write", "score"} {
			if _, ok := loaded.Agents[agent]; !ok {
				t.Fatalf("agent %q missing from examples/factory/agents", agent)
			}
		}
		for _, file := range []string{"first-review.json", runnerv1.ReviewHistoryFile} {
			if !strings.Contains(loaded.Agents["review"].Prompt, file) {
				t.Fatalf("agents/review.md never tells the reviewer about %s", file)
			}
		}
		for _, script := range []string{"checkout.sh", "check.sh", "review.sh", "revise.sh", "publish.sh", "merge-gate.sh", "lessons-write.sh"} {
			if _, err := os.Stat(filepath.Join(root, "examples", "factory", "scripts", script)); err != nil {
				t.Fatalf("script %q missing from examples/factory/scripts: %v", script, err)
			}
		}
	})

	t.Run("examples/merge-policies", func(t *testing.T) {
		matches, err := filepath.Glob(filepath.Join(root, "examples", "merge-policies", "*.md"))
		if err != nil {
			t.Fatalf("glob merge policies: %v", err)
		}
		if len(matches) == 0 {
			t.Fatalf("no merge policy templates found in examples/merge-policies")
		}
		for _, path := range matches {
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read %s: %v", path, err)
			}
			if strings.TrimSpace(string(body)) == "" {
				t.Fatalf("%s is empty", path)
			}
		}
	})
}

func TestWorkedExamplePipelinesLoad(t *testing.T) {
	root := repoRoot(t)

	raw, err := os.ReadFile(filepath.Join(root, "docs", "linked-jobs.md"))
	if err != nil {
		t.Fatalf("read docs/linked-jobs.md: %v", err)
	}
	doc := string(raw)

	featureYAML := extractYAMLBlockAfterHeading(t, doc, "### `factory/pipelines/feature.yaml`")
	deployYAML := extractYAMLBlockAfterHeading(t, doc, "### `factory/pipelines/deploy.yaml`")

	tmpFactory := t.TempDir()
	if err := os.CopyFS(tmpFactory, os.DirFS(filepath.Join(root, "examples", "factory"))); err != nil {
		t.Fatalf("copy examples/factory: %v", err)
	}
	planAgent, err := os.ReadFile(filepath.Join(root, "examples", "pipelines", "agents", "plan.md"))
	if err != nil {
		t.Fatalf("read plan agent: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpFactory, "agents", "plan.md"), planAgent, 0o644); err != nil {
		t.Fatalf("write plan agent: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpFactory, "pipelines", "feature.yaml"), []byte(featureYAML), 0o644); err != nil {
		t.Fatalf("write feature.yaml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpFactory, "pipelines", "deploy.yaml"), []byte(deployYAML), 0o644); err != nil {
		t.Fatalf("write deploy.yaml: %v", err)
	}

	loaded, err := factory.Load(tmpFactory)
	if err != nil {
		t.Fatalf("factory.Load(worked example): %v", err)
	}

	feature, ok := loaded.Pipeline("feature")
	if !ok {
		t.Fatal("feature pipeline missing")
	}
	wantFeatureSteps := []string{"checkout", "plan", "implement", "check", "publish", "merge-gate", "merge"}
	gotFeatureSteps := make([]string, 0, len(feature.Steps))
	for _, s := range feature.Steps {
		gotFeatureSteps = append(gotFeatureSteps, s.Name)
	}
	if !slices.Equal(gotFeatureSteps, wantFeatureSteps) {
		t.Fatalf("feature steps = %v, want %v", gotFeatureSteps, wantFeatureSteps)
	}
	if len(feature.OnMerge) != 1 || feature.OnMerge[0].Pipeline != "deploy" {
		t.Fatalf("feature.OnMerge = %+v, want [{Pipeline:deploy}]", feature.OnMerge)
	}

	deploy, ok := loaded.Pipeline("deploy")
	if !ok {
		t.Fatal("deploy pipeline missing")
	}
	if !slices.Equal(deploy.RunsOn, []string{"deploy"}) {
		t.Fatalf("deploy.RunsOn = %v, want [deploy]", deploy.RunsOn)
	}
	envInput, ok := deploy.Inputs["environment"]
	if !ok || envInput.Default == nil || *envInput.Default != "staging" {
		t.Fatalf("deploy.Inputs[environment] = %+v, want default=staging", envInput)
	}
	wantDeploySteps := []string{"checkout", "deploy-staging", "smoke-staging", "approve-production", "deploy-production", "smoke-production"}
	gotDeploySteps := make([]string, 0, len(deploy.Steps))
	for _, s := range deploy.Steps {
		gotDeploySteps = append(gotDeploySteps, s.Name)
	}
	if !slices.Equal(gotDeploySteps, wantDeploySteps) {
		t.Fatalf("deploy steps = %v, want %v", gotDeploySteps, wantDeploySteps)
	}
	if deploy.Steps[3].Gate == nil || deploy.Steps[3].Gate.Details != "smoke.md" {
		t.Fatalf("approve-production gate = %+v, want details=smoke.md", deploy.Steps[3].Gate)
	}
}

func TestPipelineGalleryLoads(t *testing.T) {
	root := repoRoot(t)

	pipelineFiles, err := filepath.Glob(filepath.Join(root, "examples", "pipelines", "*.yaml"))
	if err != nil {
		t.Fatalf("glob gallery pipelines: %v", err)
	}
	if len(pipelineFiles) == 0 {
		t.Fatal("no pipeline recipes found in examples/pipelines")
	}

	tmpFactory := t.TempDir()
	if err := os.CopyFS(tmpFactory, os.DirFS(filepath.Join(root, "examples", "factory"))); err != nil {
		t.Fatalf("copy examples/factory: %v", err)
	}
	agentFiles, err := filepath.Glob(filepath.Join(root, "examples", "pipelines", "agents", "*.md"))
	if err != nil {
		t.Fatalf("glob gallery agents: %v", err)
	}
	for _, src := range agentFiles {
		body, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("read %s: %v", src, err)
		}
		dst := filepath.Join(tmpFactory, "agents", filepath.Base(src))
		if err := os.WriteFile(dst, body, 0o644); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
	}
	for _, src := range pipelineFiles {
		body, err := os.ReadFile(src)
		if err != nil {
			t.Fatalf("read %s: %v", src, err)
		}
		dst := filepath.Join(tmpFactory, "pipelines", filepath.Base(src))
		if err := os.WriteFile(dst, body, 0o644); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
	}

	loaded, err := factory.Load(tmpFactory)
	if err != nil {
		t.Fatalf("factory.Load(pipeline gallery): %v", err)
	}

	crossModel, ok := loaded.Pipeline("cross-model-review")
	if !ok {
		t.Fatal("cross-model-review pipeline missing")
	}
	if crossModel.Extends != "default" {
		t.Fatalf("cross-model-review.Extends = %q, want default", crossModel.Extends)
	}
	wantCrossModelSteps := []string{"checkout", "implement", "review", "revise", "check", "publish", "final-review", "merge-gate", "merge"}
	if crossModel.MergeGateRun != "final-review" {
		t.Fatalf("cross-model-review merge gate run starts at %q, want final-review, so the review its merge reads is its own", crossModel.MergeGateRun)
	}
	gotCrossModelSteps := make([]string, 0, len(crossModel.Steps))
	for _, s := range crossModel.Steps {
		gotCrossModelSteps = append(gotCrossModelSteps, s.Name)
	}
	if !slices.Equal(gotCrossModelSteps, wantCrossModelSteps) {
		t.Fatalf("cross-model-review steps = %v, want %v", gotCrossModelSteps, wantCrossModelSteps)
	}
	var foundCodexReview, foundRevise bool
	for _, s := range crossModel.Steps {
		if s.Name == "review" && s.Harness == "codex" && s.Model == "gpt-5-codex" && s.Run == "review.sh" {
			foundCodexReview = true
		}
		if s.Name == "revise" && s.Run == "revise.sh" {
			foundRevise = true
		}
	}
	if !foundCodexReview || !foundRevise {
		t.Fatalf("cross-model-review review/revise steps unexpected: %+v", crossModel.Steps)
	}
	crossMerge := crossModel.Steps[len(crossModel.Steps)-1]
	if crossMerge.Name != "merge" || crossMerge.Run != "jidoka merge --require-gate" {
		t.Fatalf("cross-model-review merge step = %+v, want jidoka merge --require-gate", crossMerge)
	}

	planBuild, ok := loaded.Pipeline("plan-and-build")
	if !ok {
		t.Fatal("plan-and-build pipeline missing")
	}
	wantPlanSteps := []string{"checkout", "plan", "implement", "check", "publish", "merge-gate", "merge"}
	gotPlanSteps := make([]string, 0, len(planBuild.Steps))
	for _, s := range planBuild.Steps {
		gotPlanSteps = append(gotPlanSteps, s.Name)
	}
	if !slices.Equal(gotPlanSteps, wantPlanSteps) {
		t.Fatalf("plan-and-build steps = %v, want %v", gotPlanSteps, wantPlanSteps)
	}
	if got := loaded.StepAgents(planBuild.Steps[1]); len(got) != 1 || got[0].Name != "plan" || got[0].Harness != "claude" || got[0].Model != "fable" {
		t.Fatalf("plan-and-build plan step agents = %+v, want plan on claude with fable", got)
	}

	shipDeploy, ok := loaded.Pipeline("ship-and-deploy")
	if !ok {
		t.Fatal("ship-and-deploy pipeline missing")
	}
	if len(shipDeploy.OnMerge) != 1 || shipDeploy.OnMerge[0].Pipeline != "staged-deploy" {
		t.Fatalf("ship-and-deploy.OnMerge = %+v, want [{Pipeline:staged-deploy}]", shipDeploy.OnMerge)
	}
	stagedDeploy, ok := loaded.Pipeline("staged-deploy")
	if !ok {
		t.Fatal("staged-deploy pipeline missing")
	}
	if !slices.Equal(stagedDeploy.RunsOn, []string{"deploy"}) {
		t.Fatalf("staged-deploy.RunsOn = %v, want [deploy]", stagedDeploy.RunsOn)
	}
	if envInput, ok := stagedDeploy.Inputs["environment"]; !ok || envInput.Default == nil || *envInput.Default != "staging" {
		t.Fatalf("staged-deploy.Inputs[environment] = %+v, want default=staging", envInput)
	}

	releaseCut, ok := loaded.Pipeline("release-cut")
	if !ok {
		t.Fatal("release-cut pipeline missing")
	}
	if !slices.Equal(releaseCut.RequiredInputs(), []string{"release_tag"}) {
		t.Fatalf("release-cut.RequiredInputs() = %v, want [release_tag]", releaseCut.RequiredInputs())
	}
	lastStep := releaseCut.Steps[len(releaseCut.Steps)-1]
	if lastStep.Trigger == nil || lastStep.Trigger.Pipeline != "staged-deploy" {
		t.Fatalf("release-cut last step trigger = %+v, want staged-deploy", lastStep.Trigger)
	}

	prOnly, ok := loaded.Pipeline("pr-only-observe")
	if !ok {
		t.Fatal("pr-only-observe pipeline missing")
	}
	if prOnly.Extends != "default" {
		t.Fatalf("pr-only-observe.Extends = %q, want default", prOnly.Extends)
	}
	mergeStep := prOnly.Steps[len(prOnly.Steps)-1]
	if mergeStep.Name != "merge" || !strings.Contains(mergeStep.Run, "JIDOKA_AUTO_MERGE=false") || !strings.Contains(mergeStep.Run, "--without-review") || !strings.Contains(mergeStep.Run, "--require-gate") {
		t.Fatalf("pr-only-observe merge step = %+v, want JIDOKA_AUTO_MERGE=false with --without-review --require-gate", mergeStep)
	}

	frontend, ok := loaded.Pipeline("frontend")
	if !ok {
		t.Fatal("frontend pipeline missing")
	}
	if frontend.Extends != "default" || !slices.Equal(frontend.RunsOn, []string{"browser"}) {
		t.Fatalf("frontend extends %q and runs on %v, want default on [browser]", frontend.Extends, frontend.RunsOn)
	}

	acrossRepos, ok := loaded.Pipeline("plan-across-repos")
	if !ok {
		t.Fatal("plan-across-repos pipeline missing")
	}
	wantAcrossSteps := []string{"checkout", "projects", "plan", "approve", "start-work"}
	gotAcrossSteps := make([]string, 0, len(acrossRepos.Steps))
	for _, s := range acrossRepos.Steps {
		gotAcrossSteps = append(gotAcrossSteps, s.Name)
	}
	if !slices.Equal(gotAcrossSteps, wantAcrossSteps) {
		t.Fatalf("plan-across-repos steps = %v, want %v", gotAcrossSteps, wantAcrossSteps)
	}
	if acrossRepos.Steps[1].Run != "jidoka checkout --read --all" {
		t.Fatalf("plan-across-repos projects step runs %q, want jidoka checkout --read --all", acrossRepos.Steps[1].Run)
	}
	if got := loaded.StepAgents(acrossRepos.Steps[2]); len(got) != 1 || got[0].Name != "plan-across-repos" {
		t.Fatalf("plan-across-repos plan step agents = %+v, want plan-across-repos", got)
	}
	if acrossRepos.Steps[3].Gate == nil || acrossRepos.Steps[3].Gate.Details != "plan.md" {
		t.Fatalf("plan-across-repos approve gate = %+v, want details=plan.md", acrossRepos.Steps[3].Gate)
	}
	if trigger := acrossRepos.Steps[4].Trigger; trigger == nil || trigger.From != "jobs.json" || !slices.Equal(trigger.Pipelines, []string{"default"}) {
		t.Fatalf("plan-across-repos start-work trigger = %+v, want from jobs.json with pipelines [default]", trigger)
	}
	if acrossRepos.MergeGateRun != "" || slices.ContainsFunc(acrossRepos.Steps, func(step runnerv1.Step) bool {
		_, merges := runnerv1.ParseMergeStep(step.Run)
		return merges || strings.Contains(step.Run, "publish") || strings.Contains(step.Run, "pr open")
	}) {
		t.Fatal("plan-across-repos opens or merges a pull request of its own")
	}

	for _, tc := range []struct {
		pipeline string
		agents   []string
	}{
		{pipeline: "cross-model-review.yaml"},
		{pipeline: "plan-and-build.yaml", agents: []string{"plan.md"}},
		{pipeline: "staged-deploy.yaml"},
		{pipeline: "pr-only-observe.yaml"},
		{pipeline: "frontend.yaml"},
		{pipeline: "plan-across-repos.yaml", agents: []string{"plan-across-repos.md"}},
		{pipeline: "review-lessons.yaml", agents: []string{"review-lessons.md"}},
	} {
		t.Run("standalone/"+tc.pipeline, func(t *testing.T) {
			soloDir := t.TempDir()
			if err := os.CopyFS(soloDir, os.DirFS(filepath.Join(root, "examples", "factory"))); err != nil {
				t.Fatalf("copy examples/factory: %v", err)
			}
			for _, ag := range tc.agents {
				body, err := os.ReadFile(filepath.Join(root, "examples", "pipelines", "agents", ag))
				if err != nil {
					t.Fatalf("read agent %s: %v", ag, err)
				}
				if err := os.WriteFile(filepath.Join(soloDir, "agents", ag), body, 0o644); err != nil {
					t.Fatalf("write agent %s: %v", ag, err)
				}
			}
			body, err := os.ReadFile(filepath.Join(root, "examples", "pipelines", tc.pipeline))
			if err != nil {
				t.Fatalf("read pipeline %s: %v", tc.pipeline, err)
			}
			if err := os.WriteFile(filepath.Join(soloDir, "pipelines", tc.pipeline), body, 0o644); err != nil {
				t.Fatalf("write pipeline %s: %v", tc.pipeline, err)
			}
			if _, err := factory.Load(soloDir); err != nil {
				t.Fatalf("factory.Load(%s): %v", tc.pipeline, err)
			}
		})
	}

	galleryDoc, err := os.ReadFile(filepath.Join(root, "docs", "recipes.md"))
	if err != nil {
		t.Fatalf("read docs/recipes.md: %v", err)
	}
	docText := string(galleryDoc)
	for _, path := range pipelineFiles {
		ref := "../examples/pipelines/" + filepath.Base(path)
		if !strings.Contains(docText, ref) {
			t.Errorf("docs/recipes.md does not link gallery pipeline %s", ref)
		}
	}
}

func TestReviewLessonsLoadsWithItsAutomationAndCannotMerge(t *testing.T) {
	root := repoRoot(t)
	directory := t.TempDir()
	if err := os.CopyFS(directory, os.DirFS(filepath.Join(root, "examples", "factory"))); err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{
		"pipelines/review-lessons.yaml":       "pipelines/review-lessons.yaml",
		"pipelines/agents/review-lessons.md":  "agents/review-lessons.md",
		"pipelines/scripts/review-lessons.py": "scripts/review-lessons.py",
		"automations/review-lessons.md":       "automations/review-lessons.md",
	} {
		body, err := os.ReadFile(filepath.Join(root, "examples", from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(filepath.Join(directory, to)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(directory, to), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	loaded, err := factory.Load(directory)
	if err != nil {
		t.Fatal(err)
	}
	pipeline, ok := loaded.Pipeline("review-lessons")
	if !ok {
		t.Fatal("review-lessons pipeline missing")
	}
	var steps []string
	for _, step := range pipeline.Steps {
		steps = append(steps, step.Name)
		if _, merges := runnerv1.ParseMergeStep(step.Run); merges {
			t.Errorf("step %s merges; a person must decide", step.Name)
		}
	}
	if want := []string{"checkout", "collect", "learn", "propose"}; !slices.Equal(steps, want) || pipeline.MergeGateRun != "" {
		t.Errorf("steps = %v with merge gate run %q, want %v and none", steps, pipeline.MergeGateRun, want)
	}
	if len(loaded.Automations) != 1 || loaded.Automations[0].Pipeline != "review-lessons" {
		t.Errorf("automations = %+v, want one that runs review-lessons", loaded.Automations)
	}
}

func extractYAMLBlockAfterHeading(t *testing.T, doc, heading string) string {
	t.Helper()
	_, after, ok := strings.Cut(doc, heading)
	if !ok {
		t.Fatalf("heading %q not found in docs/linked-jobs.md", heading)
	}
	_, block, ok := strings.Cut(after, "```yaml\n")
	if !ok {
		t.Fatalf("yaml code block not found after %q", heading)
	}
	body, _, ok := strings.Cut(block, "\n```")
	if !ok {
		t.Fatalf("unterminated yaml code block after %q", heading)
	}
	return body + "\n"
}

var (
	markdownLinkPattern = regexp.MustCompile(`\[[^\]]*\]\(([^)]+)\)`)
	htmlAttrPattern     = regexp.MustCompile(`(?:href|src|srcset)="([^"]+)"`)
	htmlAnchorPattern   = regexp.MustCompile(`<a\s+[^>]*id=["']([^"']+)["']`)
	headingPattern      = regexp.MustCompile(`^#{1,6}\s+(.*)$`)
	htmlTagPattern      = regexp.MustCompile(`<[^>]+>`)
)

func TestAllDocLinksResolve(t *testing.T) {
	root := repoRoot(t)

	var mdFiles []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "node_modules", "dist", ".jidoka":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.EqualFold(filepath.Ext(entry.Name()), ".md") {
			mdFiles = append(mdFiles, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk markdown files: %v", err)
	}
	if len(mdFiles) == 0 {
		t.Fatal("found no markdown files")
	}

	anchorsByFile := make(map[string]map[string]bool, len(mdFiles))
	contentsByFile := make(map[string]string, len(mdFiles))
	for _, path := range mdFiles {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		cleaned := stripFencedCodeBlocks(string(raw))
		contentsByFile[path] = cleaned
		anchorsByFile[path] = collectAnchors(cleaned)
	}

	for _, path := range mdFiles {
		relPath, _ := filepath.Rel(root, path)
		cleaned := contentsByFile[path]

		var refs []string
		for _, match := range markdownLinkPattern.FindAllStringSubmatch(cleaned, -1) {
			refs = append(refs, strings.TrimSpace(match[1]))
		}
		for _, match := range htmlAttrPattern.FindAllStringSubmatch(cleaned, -1) {
			refs = append(refs, strings.TrimSpace(match[1]))
		}

		for _, ref := range refs {
			// Strip optional Markdown link title: [text](path "title").
			if idx := strings.IndexAny(ref, " \t"); idx >= 0 {
				ref = ref[:idx]
			}
			if ref == "" || strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "mailto:") {
				continue
			}

			filePart, fragment, hasFragment := strings.Cut(ref, "#")
			targetPath := path
			if filePart != "" {
				targetPath = filepath.Clean(filepath.Join(filepath.Dir(path), filepath.FromSlash(filePart)))
				if _, err := os.Stat(targetPath); err != nil {
					t.Errorf("%s: broken link %q (resolved %s): %v", relPath, ref, targetPath, err)
					continue
				}
			}

			if hasFragment && fragment != "" {
				if anchors, ok := anchorsByFile[targetPath]; ok && !anchors[fragment] {
					t.Errorf("%s: broken anchor %q in %s", relPath, ref, targetPath)
				}
			}
		}
	}
}

func stripFencedCodeBlocks(body string) string {
	var out strings.Builder
	inFence := false
	for _, line := range strings.Split(body, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if !inFence {
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

func collectAnchors(cleaned string) map[string]bool {
	anchors := map[string]bool{}
	counts := map[string]int{}
	for _, line := range strings.Split(cleaned, "\n") {
		if m := headingPattern.FindStringSubmatch(line); m != nil {
			base := githubSlug(m[1])
			if base != "" {
				if n := counts[base]; n == 0 {
					anchors[base] = true
				} else {
					anchors[base+"-"+itoa(n)] = true
				}
				counts[base]++
			}
		}
		for _, m := range htmlAnchorPattern.FindAllStringSubmatch(line, -1) {
			anchors[m[1]] = true
		}
	}
	return anchors
}

func githubSlug(heading string) string {
	s := htmlTagPattern.ReplaceAllString(strings.TrimSpace(heading), "")
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			b.WriteRune(r)
		case unicode.IsSpace(r):
			b.WriteByte('-')
		}
	}
	return b.String()
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestTheContainerExampleTrustsAnAddressNoOtherContainerGets(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "docs", "remote-access.md"))
	if err != nil {
		t.Fatal(err)
	}
	var example string
	for _, block := range regexp.MustCompile("(?s)```sh\n(.*?)```").FindAllStringSubmatch(string(raw), -1) {
		if strings.Contains(block[1], "JIDOKA_TRUSTED_PROXIES=") {
			example = strings.ReplaceAll(block[1], "\\\n", " ")
		}
	}
	flag := func(command, name string) string {
		match := regexp.MustCompile(`(?:^|\s)` + name + `[ =](\S+)`).FindStringSubmatch(command)
		if match == nil {
			return ""
		}
		return match[1]
	}
	var subnet, ipRange, jidokaIP string
	var trusted []netip.Addr
	fixed := map[netip.Addr]bool{}
	for _, command := range strings.Split(example, "\n") {
		switch {
		case strings.HasPrefix(command, "docker network create"):
			subnet, ipRange = flag(command, "--subnet"), flag(command, "--ip-range")
		case strings.HasPrefix(command, "docker run") && strings.Contains(command, "JIDOKA_TRUSTED_PROXIES="):
			jidokaIP = flag(command, "--ip")
			for _, entry := range strings.Split(flag(command, "-e JIDOKA_TRUSTED_PROXIES"), ",") {
				trusted = append(trusted, netip.MustParseAddr(entry))
			}
		case strings.HasPrefix(command, "docker run"):
			if address := flag(command, "--ip"); address != "" {
				fixed[netip.MustParseAddr(address)] = true
			}
		}
	}
	if subnet == "" || ipRange == "" || jidokaIP == "" || len(trusted) == 0 {
		t.Fatalf("the example sets --subnet %q, --ip-range %q, Jidoka's --ip %q and trusts %v; it needs all four:\n%s", subnet, ipRange, jidokaIP, trusted, example)
	}
	network, addresses := netip.MustParsePrefix(subnet), netip.MustParsePrefix(ipRange)
	for _, address := range trusted {
		if !network.Contains(address) || addresses.Contains(address) || !fixed[address] {
			t.Errorf("the example trusts %s, which must be a proxy's fixed address in %s and outside --ip-range %s", address, network, addresses)
		}
	}
	if own := netip.MustParseAddr(jidokaIP); slices.Contains(trusted, own) || !network.Contains(own) {
		t.Errorf("Jidoka's own address %s is trusted or outside %s", own, network)
	}
}
