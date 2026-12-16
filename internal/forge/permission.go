package forge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Permission is what an account may do to a repository's code.
type Permission string

const (
	// PermissionNone is also what an account the forge does not have gets.
	PermissionNone Permission = "none"
	// PermissionRead is what every account has on a public repository, so it
	// never means the account was given anything.
	PermissionRead  Permission = "read"
	PermissionWrite Permission = "write"
	PermissionAdmin Permission = "admin"
)

const (
	// maxPermissionAge is the longest an answer stands without being read
	// again whole.
	maxPermissionAge = 5 * time.Minute
	// maxNoneAge is how long PermissionNone stands, so someone who was just
	// given access is not kept out.
	maxNoneAge = 5 * time.Second
)

// PermissionAnswer is a forge's answer for the account that has a login now.
type PermissionAnswer struct {
	Permission Permission
	// AccountID is the account the answer is about.
	AccountID string
	// ETag lets the next question ask only whether the answer changed. It is
	// empty when the forge gives none.
	ETag string
	// Unchanged means the answer the ETag came with still stands, and the
	// other fields are empty.
	Unchanged bool
}

// Permissions answers Forge.Permission for an adapter, which asks its forge
// by login. It holds the answer to the account's ID, follows a rename, and
// remembers answers for a short while. Create it once for each Forge.
type Permissions struct {
	// Ask reads the permission of the account that has login now. Its error
	// is NotFound when no account has it. etag is empty, or one Ask gave.
	Ask func(ctx context.Context, repo RepoRef, login, etag string) (PermissionAnswer, error)
	// AccountByID finds an account under the login it has now, or
	// ErrNoAccount. repo is the one the permission is for.
	AccountByID func(ctx context.Context, repo RepoRef, id string) (Account, error)
	// Fresh is how long an answer stands before the forge is asked again, at
	// most maxPermissionAge.
	Fresh time.Duration
	// Now is the clock, time.Now when nil.
	Now func() time.Time

	mu    sync.Mutex
	known map[string]knownPermission
}

type knownPermission struct {
	permission  Permission
	login, etag string
	// read is when the forge was asked for the whole answer, and checked when
	// it last said so, or that it had not changed.
	read, checked time.Time
}

// Of is account's permission on repo. An answer is at most Fresh old, and an
// error means the forge gave none: an older one is never used in its place.
func (p *Permissions) Of(ctx context.Context, repo RepoRef, account Account) (Permission, error) {
	if !ValidAccountID(account.ID) {
		return PermissionNone, nil
	}
	now := time.Now
	if p.Now != nil {
		now = p.Now
	}
	key, asked := repo.String()+" "+account.ID, now()
	p.mu.Lock()
	known, ok := p.known[key]
	p.mu.Unlock()
	fresh := p.Fresh
	if known.permission == PermissionNone {
		fresh = maxNoneAge
	}
	if ok && asked.Sub(known.checked) < fresh {
		return known.permission, nil
	}
	found, err := p.ask(ctx, repo, account, known, asked)
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.known == nil {
		p.known = map[string]knownPermission{}
	}
	for each, held := range p.known {
		if asked.Sub(held.checked) >= maxPermissionAge {
			delete(p.known, each)
		}
	}
	// A slow answer never replaces one asked for after it.
	if !p.known[key].checked.After(asked) {
		p.known[key] = found
	}
	return found.permission, nil
}

func (p *Permissions) ask(ctx context.Context, repo RepoRef, account Account, known knownPermission, asked time.Time) (knownPermission, error) {
	if asked.Sub(known.read) >= maxPermissionAge {
		known = knownPermission{}
	}
	if known.etag != "" {
		account.Login = known.login
	}
	none := knownPermission{permission: PermissionNone, read: asked, checked: asked}
	found, err := p.read(ctx, repo, account, known, asked)
	if err == nil || !errors.Is(err, errOtherAccount) && !IsNotFound(err) {
		return found, err
	}
	// The login is no longer this account's, or never was. Whoever has it now
	// is someone else.
	current, lookupErr := p.AccountByID(ctx, repo, account.ID)
	switch {
	case errors.Is(lookupErr, ErrNoAccount):
		return none, nil
	case lookupErr != nil:
		return knownPermission{}, lookupErr
	case IsNotFound(err) && strings.EqualFold(current.Login, account.Login):
		// The forge has the account and says not found for the repository.
		return none, nil
	}
	account.Login = current.Login
	found, err = p.read(ctx, repo, account, knownPermission{}, asked)
	if IsNotFound(err) {
		return none, nil
	}
	return found, err
}

// errOtherAccount means another account has the login. It may be gone when
// the forge is asked again.
var errOtherAccount = Classify(Transient, errors.New("another account has this login now"))

// read asks for the answer, or whether known still stands when it has an
// ETag. It takes an answer only when it is about account.
func (p *Permissions) read(ctx context.Context, repo RepoRef, account Account, known knownPermission, asked time.Time) (knownPermission, error) {
	if !ValidLogin(account.Login) {
		return knownPermission{}, Classify(NotFound, fmt.Errorf("%q is no login", account.Login))
	}
	answer, err := p.Ask(ctx, repo, account.Login, known.etag)
	if err != nil {
		return knownPermission{}, err
	}
	if answer.Unchanged && known.etag != "" {
		known.checked = asked
		return known, nil
	}
	if answer.AccountID != account.ID {
		return knownPermission{}, errOtherAccount
	}
	switch answer.Permission {
	case PermissionNone, PermissionRead, PermissionWrite, PermissionAdmin:
	default:
		return knownPermission{}, fmt.Errorf("the forge says %s has the permission %q on %s, which Jidoka does not know", account.Login, answer.Permission, repo)
	}
	return knownPermission{permission: answer.Permission, login: account.Login, etag: answer.ETag, read: asked, checked: asked}, nil
}
