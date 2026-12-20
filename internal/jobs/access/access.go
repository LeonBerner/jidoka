// Package access decides what the forge lets whoever a job acts for do. It
// fails closed: nobody known, no linked account and no answer from the forge are
// all a no.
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

var ErrNoPerson = errors.New("no such team member")

type Person struct {
	ID   string
	Name string
	// Admin says they are an admin of Jidoka, whom no forge is asked about.
	Admin bool
	// MayStartJobs says their role lets them start jobs, and that they are not
	// turned off.
	MayStartJobs bool
	Accounts     map[string]forge.Account
}

type People interface {
	Person(ctx context.Context, id string) (Person, error)
	Holder(ctx context.Context, host, accountID string) (Person, error)
}

type Request struct {
	ActsFor jobs.ActsFor
	Repo    string
	// Reads asks only whether they may read Repo, not write to it.
	Reads bool
	// Action is what Jidoka would do, as it reads after "Jidoka will not", such
	// as "start a job".
	Action string
	Target string
	// Repeats gives the audit log one refusal an hour, not each one.
	Repeats bool
	// Quiet says nobody asked Jidoka for anything yet, only whether they could, so
	// a refusal stays out of the audit log.
	Quiet bool
}

type Refusal struct {
	Request
	Who       string
	Reason    string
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

func Refused(err error) *Refusal {
	var refusal *Refusal
	if errors.As(err, &refusal) {
		return refusal
	}
	return nil
}

func Permanent(err error) bool {
	refusal := Refused(err)
	return refusal != nil && !refusal.Transient
}

const repeatQuiet = time.Hour

type Checker struct {
	People People
	Forges func() forge.Forges
	// Apps are the account IDs of the apps whose labels start jobs on a host. No
	// other app's do.
	Apps    func(host string) []string
	Refused func(ctx context.Context, refusal *Refusal)
	Unread  func(repo string, err error)
	Now     func() time.Time

	mu   sync.Mutex
	said map[string]time.Time
}

// Check refuses with a *Refusal.
func (c *Checker) Check(ctx context.Context, request Request) error {
	refusal := c.judge(ctx, request)
	if refusal == nil {
		return nil
	}
	return c.refuse(ctx, request, refusal)
}

// Sender refuses anyone who is not a linked team member or an app whose labels
// start jobs. It does not ask what they may do: Check does.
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

// The login of the account that Account returns may be an old one.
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

// For MayWrite, no answer is an error, never a no.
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

// A forge that fails twice rarely words it alike, so first leaves the reason out.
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
