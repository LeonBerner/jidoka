package engine

import (
	"context"
	"slices"

	"github.com/LeonBerner/jidoka/internal/jobs"
	jobstore "github.com/LeonBerner/jidoka/internal/jobs/store"
)

const hiddenTriggerError = "Jidoka could not start a linked job in a repository that it cannot show you"

// HideTriggerErrors replaces the error of each trigger whose repository
// readable does not let through, because the error names the repository and
// whoever it acts for.
func HideTriggerErrors(ctx context.Context, deliveries []jobstore.Delivery, readable func(ctx context.Context, repos []string) (jobs.Repos, error)) ([]jobstore.Delivery, error) {
	repoOf := make(map[int64]string)
	var repos []string
	for _, delivery := range deliveries {
		if delivery.Kind != jobstore.DeliverTrigger || delivery.LastError == "" {
			continue
		}
		var trigger jobstore.Trigger
		if delivery.Decode(&trigger) != nil {
			trigger.Repo = ""
		}
		repoOf[delivery.ID] = trigger.Repo
		if trigger.Repo != "" && !slices.Contains(repos, trigger.Repo) {
			repos = append(repos, trigger.Repo)
		}
	}
	if len(repoOf) == 0 {
		return deliveries, nil
	}
	var may jobs.Repos
	if len(repos) > 0 {
		var err error
		if may, err = readable(ctx, repos); err != nil {
			return nil, err
		}
	}
	shown := slices.Clone(deliveries)
	for index, delivery := range shown {
		if repo, failed := repoOf[delivery.ID]; failed && (repo == "" || !may.Has(repo)) {
			shown[index].LastError = hiddenTriggerError
		}
	}
	return shown, nil
}
