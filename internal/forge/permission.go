package forge

import (
	"context"
	"fmt"
	"sync"
	"time"
)

type Permission string

const (
	PermissionNone Permission = "none"
	// PermissionRead is what every account has on a public repository, so it
	// never means the account was given anything.
	PermissionRead  Permission = "read"
	PermissionWrite Permission = "write"
)

const (
	maxPermissionAge = 5 * time.Minute
	// maxNoneAge is how long PermissionNone stands, so someone who was just
	// given access is not kept out.
	maxNoneAge  = 5 * time.Second
	readFresh   = time.Hour
	maxReadAge  = 2 * time.Hour
	readRetry   = time.Minute
	readTimeout = 10 * time.Second
)

type PermissionAnswer struct {
	Permission Permission
	Login      string
	ETag       string
	// Unchanged means the answer the ETag came with still stands, and the
	// other fields are empty.
	Unchanged bool
}

// Create one Permissions for each Forge.
type Permissions struct {
	// Ask asks about the account with account.ID, whatever its login is now.
	Ask          func(ctx context.Context, repo RepoRef, account Account, etag string) (PermissionAnswer, error)
	Public       func(ctx context.Context, repo RepoRef) (bool, error)
	Exists       func(ctx context.Context, repo RepoRef, id string) (bool, error)
	ReadsPrivate func(ctx context.Context, repo RepoRef, account Account) (bool, error)
	Fresh        time.Duration
	Now          func() time.Time

	mu    sync.Mutex
	known map[string]knownPermission

	public, exists, reads readAnswers
}

type knownPermission struct {
	answer        PermissionAnswer
	read, checked time.Time
}

// An error means the forge gave no answer. An older answer is never used in
// its place.
func (p *Permissions) Of(ctx context.Context, repo RepoRef, account Account) (Permission, error) {
	if !ValidAccountID(account.ID) {
		return PermissionNone, nil
	}
	key, asked := repo.String()+" "+account.ID, p.now()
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
	may, err := p.ask(ctx, repo, account, key, known, etag, asked)
	if err == nil {
		// Whoever was just found to write a repository must see what they do there.
		p.reads.learn(key, may != PermissionNone, asked)
	}
	return may, err
}

func (p *Permissions) ask(ctx context.Context, repo RepoRef, account Account, key string, known knownPermission, etag string, asked time.Time) (Permission, error) {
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

func (p *Permissions) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

func (p *Permissions) Reads(ctx context.Context, repo RepoRef, account Account) (bool, error) {
	if !ValidAccountID(account.ID) {
		return false, nil
	}
	public, err := p.public.get(ctx, repo.String(), p.now, func(ctx context.Context) (bool, error) { return p.Public(ctx, repo) })
	if err != nil {
		return false, err
	}
	if public {
		return p.exists.get(ctx, account.ID, p.now, func(ctx context.Context) (bool, error) { return p.Exists(ctx, repo, account.ID) })
	}
	key := repo.String() + " " + account.ID
	return p.reads.get(ctx, key, p.now, func(ctx context.Context) (bool, error) {
		if p.ReadsPrivate != nil {
			return p.ReadsPrivate(ctx, repo, account)
		}
		p.mu.Lock()
		known := p.known[key]
		p.mu.Unlock()
		if known.answer.ETag != "" {
			account.Login = known.answer.Login
		}
		may, err := p.ask(ctx, repo, account, key, known, known.answer.ETag, p.now())
		return err == nil && may != PermissionNone, err
	})
}

func (p *Permissions) remember(key string, found knownPermission) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.known == nil {
		p.known = map[string]knownPermission{}
	}
	for each, held := range p.known {
		// Reads sends an older answer's ETag.
		if found.checked.Sub(held.checked) >= maxReadAge {
			delete(p.known, each)
		}
	}
	// A slow answer never replaces one asked for after it.
	if !p.known[key].checked.After(found.checked) {
		p.known[key] = found
	}
}
