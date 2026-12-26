package access

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/LeonBerner/tsune/internal/forge"
	"github.com/LeonBerner/tsune/internal/jobs"
)

const maxReadQuestions = 8

// Readable leaves out a repository whose forge gives no answer. It is incomplete if the forge can answer later.
func (c *Checker) Readable(ctx context.Context, reader jobs.ActsFor, repos []string) (jobs.Repos, error) {
	person, every, err := c.reader(ctx, reader)
	if err != nil {
		return jobs.Repos{}, err
	}
	if every {
		return jobs.EveryRepo(), nil
	}
	return c.readBy(ctx, person, repos), nil
}

func (c *Checker) readBy(ctx context.Context, person Person, repos []string) jobs.Repos {
	may, silent := make([]bool, len(repos)), make([]bool, len(repos))
	var wait sync.WaitGroup
	places := make(chan struct{}, maxReadQuestions)
	for i, repo := range repos {
		places <- struct{}{}
		wait.Go(func() {
			defer func() { <-places }()
			var err error
			if may[i], err = c.reads(ctx, person, repo); err != nil {
				may[i], silent[i] = false, canPass(err)
				c.unread(repo, err)
			}
		})
	}
	wait.Wait()
	var names []string
	for i, repo := range repos {
		if may[i] {
			names = append(names, repo)
		}
	}
	readable := jobs.OnlyRepos(names...)
	if slices.Contains(silent, true) {
		return readable.AsIncomplete()
	}
	return readable
}

// An answer from ReadFor may be an hour old, which is how long a token it leads
// to lasts.
func (c *Checker) ReadFor(ctx context.Context, actsFor jobs.ActsFor, repos []string) ([]string, error) {
	if len(repos) == 0 {
		return nil, nil
	}
	if actsFor == jobs.ActsForOperator {
		return repos, nil
	}
	if _, ok := actsFor.Tracker(); ok {
		return repos, nil
	}
	if host, id, ok := actsFor.App(); ok {
		if !c.appAllowed(host, id) {
			return nil, nil
		}
		return repos, nil
	}
	id, ok := actsFor.User()
	if !ok {
		return nil, nil
	}
	person, err := c.People.Person(ctx, id)
	if errors.Is(err, ErrNoPerson) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	switch {
	case !person.MayStartJobs:
		return nil, nil
	case person.Admin:
		return repos, nil
	}
	return c.readBy(ctx, person, repos).Names(), nil
}

// MayRead is Readable for one repository, except that no answer is an error.
func (c *Checker) MayRead(ctx context.Context, reader jobs.ActsFor, repo string) (bool, error) {
	person, every, err := c.reader(ctx, reader)
	if err != nil || every {
		return every, err
	}
	may, err := c.reads(ctx, person, repo)
	if err != nil {
		c.unread(repo, err)
		return false, err
	}
	return may, nil
}

// CheckReadsAll refuses with a *Refusal. It asks the forge about an admin of
// Tsune too, because what it guards leaves Tsune.
func (c *Checker) CheckReadsAll(ctx context.Context, owner jobs.ActsFor, request Request) error {
	if refusal := c.judgeReadsAll(ctx, owner, request.Repo); refusal != nil {
		refusal.Request = request
		return refusal
	}
	return nil
}

func (c *Checker) judgeReadsAll(ctx context.Context, owner jobs.ActsFor, repo string) *Refusal {
	id, ok := owner.User()
	if !ok {
		return &Refusal{Who: "unknown", Reason: "it belongs to no member of Tsune's team"}
	}
	person, err := c.People.Person(ctx, id)
	if errors.Is(err, ErrNoPerson) {
		return &Refusal{Who: id, Reason: "its owner is no longer a member of Tsune's team"}
	}
	if err != nil {
		return unanswered(id, "Tsune could not look up its owner", err)
	}
	host, ref, err := c.Forges().Resolve(repo)
	if err != nil {
		return unanswered(person.Name, "Tsune cannot ask the forge", err)
	}
	account := person.Accounts[ref.Host]
	if account.ID == "" {
		return &Refusal{Who: person.Name, Reason: fmt.Sprintf("%s has no linked account on %s. An admin can link one in Settings → Team", person.Name, ref.Host)}
	}
	may, err := host.ReadsAll(ctx, ref, account)
	if err != nil {
		return unanswered(person.Name, fmt.Sprintf("%s did not say what %s may read there", ref.ForgeName(), account.Login), err)
	}
	if !may {
		return &Refusal{Who: person.Name, Reason: fmt.Sprintf("%s may not read all of its code, issues and pull requests on %s", account.Login, ref.ForgeName())}
	}
	return nil
}

func (c *Checker) reader(ctx context.Context, reader jobs.ActsFor) (Person, bool, error) {
	if reader == jobs.ActsForOperator {
		return Person{}, true, nil
	}
	id, ok := reader.User()
	if !ok {
		return Person{}, false, nil
	}
	person, err := c.People.Person(ctx, id)
	if errors.Is(err, ErrNoPerson) {
		return Person{}, false, nil
	}
	if err != nil {
		return Person{}, false, err
	}
	return person, person.Admin, nil
}

func (c *Checker) reads(ctx context.Context, person Person, repo string) (bool, error) {
	ref, err := forge.ParseRepo(repo)
	if err != nil {
		return false, forge.Classify(forge.Permanent, err)
	}
	account := person.Accounts[ref.Host]
	if account.ID == "" {
		return false, nil
	}
	host, err := c.Forges().For(ref)
	if err != nil {
		return false, err
	}
	return host.Reads(ctx, ref, account)
}

func canPass(err error) bool {
	return !forge.IsPermanent(err) && !errors.Is(err, forge.ErrNoForge)
}

func (c *Checker) unread(repo string, err error) {
	if c.Unread != nil && c.firstOf("read", repo) {
		c.Unread(repo, err)
	}
}
