package access

import (
	"context"
	"errors"
	"sync"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// maxReadQuestions is how many repositories Readable asks about at once.
const maxReadQuestions = 8

// Readable is which of repos the reader may see what Jidoka keeps of, such as
// jobs and their output: every repository for the operator and Jidoka's admins,
// and for a team member those their own account may read on the forge. A
// repository whose forge gives no answer is left out, and Unread hears of it.
//
// It asks about a person only when they read something, and the forge remembers
// its answers, so it costs at most a question an hour for each of them.
func (c *Checker) Readable(ctx context.Context, reader jobs.ActsFor, repos []string) (jobs.Repos, error) {
	person, every, err := c.reader(ctx, reader)
	if err != nil {
		return jobs.Repos{}, err
	}
	if every {
		return jobs.EveryRepo(), nil
	}
	return jobs.OnlyRepos(c.readBy(ctx, person, repos)...), nil
}

// readBy is which of repos the person's own account may read. A repository
// whose forge gives no answer is left out, and Unread hears of it.
func (c *Checker) readBy(ctx context.Context, person Person, repos []string) []string {
	may := make([]bool, len(repos))
	var wait sync.WaitGroup
	places := make(chan struct{}, maxReadQuestions)
	for i, repo := range repos {
		places <- struct{}{}
		wait.Go(func() {
			defer func() { <-places }()
			var err error
			if may[i], err = c.reads(ctx, person, repo); err != nil {
				may[i] = false
				c.unread(repo, err)
			}
		})
	}
	wait.Wait()
	var readable []string
	for i, repo := range repos {
		if may[i] {
			readable = append(readable, repo)
		}
	}
	return readable
}

// ReadFor is which of repos a job that acts for actsFor may read besides its
// own, in their order: all of them for whoever Check lets write without asking
// a forge, and for a team member those their own account may read. Nobody
// known reads none. It asks as Readable does, so an answer may be an hour old,
// which is how long a token it leads to lasts.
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
	return c.readBy(ctx, person, repos), nil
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

// reader is the team member who reads, who has no accounts when there is none,
// and whether they may read every repository.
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
		return false, err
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

func (c *Checker) unread(repo string, err error) {
	if c.Unread != nil && c.firstOf("read", repo) {
		c.Unread(repo, err)
	}
}
