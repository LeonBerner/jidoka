package forge

import (
	"context"
	"fmt"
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
	PermissionRead Permission = "read"
	// PermissionWrite is also an admin's and the owner's.
	PermissionWrite Permission = "write"
)

const (
	// maxPermissionAge is the longest an answer stands without being read
	// again whole.
	maxPermissionAge = 5 * time.Minute
	// maxNoneAge is how long PermissionNone stands, so someone who was just
	// given access is not kept out.
	maxNoneAge = 5 * time.Second
)

// PermissionAnswer is a forge's answer about one account.
type PermissionAnswer struct {
	Permission Permission
	// Login is the account's login now.
	Login string
	// ETag lets the next question ask only whether the answer changed. It is
	// empty when the forge gives none.
	ETag string
	// Unchanged means the answer the ETag came with still stands, and the
	// other fields are empty.
	Unchanged bool
}

// Permissions answers Forge.Permission for an adapter and remembers answers
// for a short while. Create it once for each Forge.
type Permissions struct {
	// Ask reads the permission of the account with account.ID, whatever its
	// login is now. etag is empty, or one Ask gave.
	Ask func(ctx context.Context, repo RepoRef, account Account, etag string) (PermissionAnswer, error)
	// Fresh is how long an answer stands before the forge is asked again, at
	// most maxPermissionAge.
	Fresh time.Duration
	// Now is the clock, time.Now when nil.
	Now func() time.Time

	mu    sync.Mutex
	known map[string]knownPermission
}

type knownPermission struct {
	answer PermissionAnswer
	// read is when the forge gave the whole answer, and checked when it last
	// did, or said that it had not changed.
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
	known := p.known[key]
	p.mu.Unlock()
	fresh := p.Fresh
	if known.answer.Permission == PermissionNone {
		fresh = maxNoneAge
	}
	if asked.Sub(known.checked) < fresh {
		return known.answer.Permission, nil
	}
	etag := ""
	if asked.Sub(known.read) < maxPermissionAge && known.answer.ETag != "" {
		etag, account.Login = known.answer.ETag, known.answer.Login
	}
	answer, err := p.Ask(ctx, repo, account, etag)
	if err != nil {
		return "", err
	}
	if etag != "" && answer.Unchanged {
		known.checked = asked
	} else {
		known = knownPermission{answer: answer, read: asked, checked: asked}
	}
	switch known.answer.Permission {
	case PermissionNone, PermissionRead, PermissionWrite:
	default:
		return "", fmt.Errorf("the forge says account %s has the permission %q on %s, which Jidoka does not know", account.ID, known.answer.Permission, repo)
	}
	p.remember(key, known)
	return known.answer.Permission, nil
}

func (p *Permissions) remember(key string, found knownPermission) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.known == nil {
		p.known = map[string]knownPermission{}
	}
	for each, held := range p.known {
		if found.checked.Sub(held.checked) >= maxPermissionAge {
			delete(p.known, each)
		}
	}
	// A slow answer never replaces one asked for after it.
	if !p.known[key].checked.After(found.checked) {
		p.known[key] = found
	}
}
