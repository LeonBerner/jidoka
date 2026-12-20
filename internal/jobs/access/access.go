// Package access decides whether the forge lets whoever a job acts for have
// Jidoka write to a repository, or read one for them. It also decides which
// repositories a person may read. Every path that makes Jidoka act, or shows what
// it did, asks it. It fails closed: nobody known, no linked account and no answer
// from the forge are all a no.
package access

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/LeonBerner/jidoka/internal/forge"
	"github.com/LeonBerner/jidoka/internal/jobs"
)

// ErrNoPerson is what People returns for someone who is not a team member.
var ErrNoPerson = errors.New("no such team member")

// Person is a team member, as far as this package needs to know them.
type Person struct {
	ID   string
	Name string
	// Admin says they are an admin of Jidoka, whom no forge is asked about.
	Admin bool
	// MayStartJobs says their role lets them start jobs, and that they are not
	// turned off.
	MayStartJobs bool
	// Accounts are their linked accounts by forge host.
	Accounts map[string]forge.Account
}

// People finds team members.
type People interface {
	// Person is the member with that ID.
	Person(ctx context.Context, id string) (Person, error)
	// Holder is the member linked to the account with that ID on host.
	Holder(ctx context.Context, host, accountID string) (Person, error)
}

// Request asks whether ActsFor may have Jidoka do Action in Repo.
type Request struct {
	ActsFor jobs.ActsFor
	Repo    string
	// Reads asks only whether they may read Repo, for a job in another repository
	// that reads it.
	Reads bool
	// Action is what Jidoka would do, as it reads after "Jidoka will not", such
	// as "start a job".
	Action string
	// Target is what it would be done to, for the audit log: a job's ID, an
	// automation or an issue. Empty is the repository.
	Target string
	// Repeats says the request comes again and again until it is let through, as
	// a schedule's does. So the audit log has one refusal an hour and not each.
	Repeats bool
	// Quiet says nobody asked Jidoka for anything yet, only whether they could, so
	// a refusal stays out of the audit log.
	Quiet bool
}

// Refusal is a request that was not let through, and why.
type Refusal struct {
	Request
	// Who is whom the refusal is about, as the audit log names them.
	Who    string
	Reason string
	// Transient says nobody could answer now, so asking again may work.
	Transient bool
	err       error
}

func (r *Refusal) Error() string {
	if r.Reads {
		return fmt.Sprintf("Jidoka will not %s that reads %s: %s", r.Action, r.Repo, r.Reason)
	}
	return fmt.Sprintf("Jidoka will not %s in %s: %s", r.Action, r.Repo, r.Reason)
}

func (r *Refusal) Unwrap() error { return r.err }

// Unanswered reports whether nobody could say, now or ever, rather than that
// the answer was no.
func (r *Refusal) Unanswered() bool { return r.err != nil }

// Refused is err's refusal, or nil when err is not one.
func Refused(err error) *Refusal {
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal
	}
	return nil
}

// Permanent reports whether err refuses for a reason asking again does not
// change.
func Permanent(err error) bool {
	refusal := Refused(err)
	return refusal != nil && !refusal.Transient
}

// repeatQuiet is how long a repeated refusal is kept out of the audit log.
const repeatQuiet = time.Hour

// Checker answers requests.
type Checker struct {
	People People
	// Forges are the forges as they are configured now.
	Forges func() forge.Forges
	// Apps are the account IDs of the apps whose labels start jobs on a host. No
	// other app's do.
	Apps func(host string) []string
	// Refused hears of each refusal, for the audit log.
	Refused func(ctx context.Context, refusal *Refusal)
	// Unread hears, at most once an hour for each repository, that the forge did
	// not say who may read it, so it was hidden.
	Unread func(repo string, err error)
	// Now is the clock, time.Now when nil.
	Now func() time.Time

	mu   sync.Mutex
	said map[string]time.Time
}

// Check returns nil when the request is let through, and a *Refusal, which the
// audit log then has, when it is not.
func (c *Checker) Check(ctx context.Context, request Request) error {
	refusal := c.judge(ctx, request)
	if refusal == nil {
		return nil
	}
	return c.refuse(ctx, request, refusal)
}

// Sender is whom a job acts for when the account with accountID on host asked
// for it, by a label or a reply. That is the team member linked to it, or the
// app, when it is one whose labels start jobs. Anyone else is refused. It does
// not ask what they may do. Check does.
func (c *Checker) Sender(ctx context.Context, host, accountID string, app bool, request Request) (jobs.ActsFor, error) {
	who := "account " + accountID + " on " + host
	switch {
	case accountID == "":
		return "", c.refuse(ctx, request, &Refusal{Who: "unknown", Reason: "who asked is not known"})
	case app:
		actsFor := jobs.ActsForApp(host, accountID)
		if !c.appAllowed(host, accountID) {
			return "", c.refuse(ctx, request, &Refusal{Who: string(actsFor), Reason: appNotAllowed(host, accountID)})
		}
		return actsFor, nil
	}
	person, err := c.People.Holder(ctx, host, accountID)
	if errors.Is(err, ErrNoPerson) {
		return "", c.refuse(ctx, request, &Refusal{Who: who, Reason: who + " is linked to no member of Jidoka's team"})
	}
	if err != nil {
		return "", c.refuse(ctx, request, unanswered(who, "Jidoka could not look up "+who, err))
	}
	return jobs.ActsForUser(person.ID), nil
}

// Account is the linked account, on repo's forge, of the team member actsFor is.
// It is empty for anyone else and for a member with none there. Its login may be
// an old one.
func (c *Checker) Account(ctx context.Context, actsFor jobs.ActsFor, repo string) (forge.Account, error) {
	id, ok := actsFor.User()
	if !ok {
		return forge.Account{}, nil
	}
	ref, err := forge.ParseRepo(repo)
	if err != nil {
		return forge.Account{}, err
	}
	person, err := c.People.Person(ctx, id)
	if errors.Is(err, ErrNoPerson) {
		return forge.Account{}, nil
	}
	return person.Accounts[ref.Host], err
}

// Credit is how commits and pull requests in repo name the team member actsFor
// is, as Account finds them and the forge names them now. It is empty for nobody.
func (c *Checker) Credit(ctx context.Context, actsFor jobs.ActsFor, repo string) (forge.Identity, error) {
	account, err := c.Account(ctx, actsFor, repo)
	if err != nil || account.ID == "" {
		return forge.Identity{}, err
	}
	host, ref, err := c.Forges().Resolve(repo)
	if err != nil {
		return forge.Identity{}, err
	}
	credit, err := host.Credit(ctx, ref, account)
	if errors.Is(err, forge.ErrNoAccount) {
		return forge.Identity{}, nil
	}
	return credit, err
}

// MayWrite reports whether an account may write to repo's code, whether or not
// it belongs to a team member. No answer is an error, never a no.
func (c *Checker) MayWrite(ctx context.Context, repo string, account forge.Account) (bool, error) {
	if account.ID == "" {
		return false, nil
	}
	host, ref, err := c.Forges().Resolve(repo)
	if err != nil {
		return false, err
	}
	permission, err := host.Permission(ctx, ref, account)
	return permission == forge.PermissionWrite, err
}

func (c *Checker) appAllowed(host, id string) bool {
	return c.Apps != nil && slices.Contains(c.Apps(host), id)
}

func appNotAllowed(host, id string) string {
	return fmt.Sprintf("the app with account ID %s on %s is not in allowed_apps", id, host)
}

func (c *Checker) judge(ctx context.Context, request Request) *Refusal {
	if request.ActsFor == jobs.ActsForOperator {
		return nil
	}
	if _, ok := request.ActsFor.Tracker(); ok {
		return nil
	}
	if host, id, ok := request.ActsFor.App(); ok {
		if !c.appAllowed(host, id) {
			return &Refusal{Who: string(request.ActsFor), Reason: appNotAllowed(host, id)}
		}
		return nil
	}
	id, ok := request.ActsFor.User()
	if !ok {
		return &Refusal{Who: "unknown", Reason: "who it acts for is not known. Someone with write access can run it again"}
	}
	person, err := c.People.Person(ctx, id)
	if errors.Is(err, ErrNoPerson) {
		return &Refusal{Who: id, Reason: "the person it acts for is no longer a member of Jidoka's team"}
	}
	if err != nil {
		return unanswered(id, "Jidoka could not look up the person it acts for", err)
	}
	if !person.MayStartJobs {
		return &Refusal{Who: person.Name, Reason: person.Name + " may not start jobs in Jidoka"}
	}
	if person.Admin {
		return nil
	}
	return c.judgeAccount(ctx, person, request.Repo, request.Reads)
}

// judgeAccount refuses a person whose own account on repo's forge may not write
// to it. When reads is set, it refuses one that may not even read it. It also
// refuses a person who has no account there.
func (c *Checker) judgeAccount(ctx context.Context, person Person, repo string, reads bool) *Refusal {
	needs := "write"
	if reads {
		needs = "read"
	}
	host, ref, err := c.Forges().Resolve(repo)
	if err != nil {
		return &Refusal{Who: person.Name, Reason: "Jidoka cannot ask the forge: " + err.Error(), err: err}
	}
	account, ok := person.Accounts[ref.Host]
	if !ok || account.ID == "" {
		return &Refusal{Who: person.Name, Reason: fmt.Sprintf("%s has no linked account on %s. An admin can link one in Settings → Team", person.Name, ref.Host)}
	}
	permission, err := host.Permission(ctx, ref, account)
	switch {
	case err != nil:
		return unanswered(person.Name, fmt.Sprintf("%s did not say what %s may do there", ref.ForgeName(), account.Login), err)
	case permission == forge.PermissionWrite, reads && permission == forge.PermissionRead:
		return nil
	case permission == forge.PermissionRead:
		return &Refusal{Who: person.Name, Reason: fmt.Sprintf("%s may only read it on %s, and this needs write access", account.Login, ref.ForgeName())}
	default:
		return &Refusal{Who: person.Name, Reason: fmt.Sprintf("%s has no access to it on %s, and this needs %s access", account.Login, ref.ForgeName(), needs)}
	}
}

// unanswered refuses because nobody could say. It may work later unless the
// forge refused for good.
func unanswered(who, what string, err error) *Refusal {
	return &Refusal{Who: who, Reason: what + ": " + strings.TrimSpace(err.Error()), Transient: !forge.IsPermanent(err), err: err}
}

func (c *Checker) refuse(ctx context.Context, request Request, refusal *Refusal) *Refusal {
	if request.Target == "" {
		request.Target = request.Repo
	}
	refusal.Request = request
	if c.Refused != nil && !request.Quiet && (!request.Repeats || c.first(refusal)) {
		c.Refused(ctx, refusal)
	}
	return refusal
}

// first reports whether nobody said a repeated refusal for a while. A
// forge that fails twice rarely words it alike, so the reason is left out.
func (c *Checker) first(refusal *Refusal) bool {
	return c.firstOf(refusal.Action, refusal.Target, refusal.Repo, refusal.Who, fmt.Sprint(refusal.Transient))
}

func (c *Checker) firstOf(what ...string) bool {
	now := time.Now()
	if c.Now != nil {
		now = c.Now()
	}
	key := strings.Join(what, "\x00")
	c.mu.Lock()
	defer c.mu.Unlock()
	for each, at := range c.said {
		if now.Sub(at) >= repeatQuiet {
			delete(c.said, each)
		}
	}
	if _, said := c.said[key]; said {
		return false
	}
	if c.said == nil {
		c.said = map[string]time.Time{}
	}
	c.said[key] = now
	return true
}
