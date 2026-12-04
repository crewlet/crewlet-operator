package sandboxd

import (
	"log/slog"
	"slices"
	"strings"
	"sync"

	corev1 "k8s.io/api/core/v1"

	"github.com/crewlet/crewlet-operator/internal/boxaccount"
)

// AccountStore holds every account the service's namespace states, fed by a
// watch of their Secrets (internal/boxaccount), and finds the one a token is
// of by the token's digest.
type AccountStore struct {
	// Log is where an account that cannot be read is logged.
	Log *slog.Logger

	mu       sync.RWMutex
	bySecret map[string]*boxaccount.Account
	byDigest map[string]*boxaccount.Account
}

// Set takes the account secret states, or drops the one of its name where it
// states none that can be read: the service makes no box it could not place.
func (a *AccountStore) Set(secret *corev1.Secret) {
	account, err := boxaccount.Parse(secret)
	if err != nil {
		if a.Log != nil {
			a.Log.Warn("an account the service cannot serve", "secret", secret.Name, "error", err.Error())
		}
		a.Delete(secret.Name)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.bySecret == nil {
		a.bySecret = map[string]*boxaccount.Account{}
	}
	a.bySecret[account.Name] = account
	a.index()
}

// Delete drops the account of the Secret name.
func (a *AccountStore) Delete(name string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.bySecret, name)
	a.index()
}

// index rebuilds the digest index. The caller holds a.mu.
func (a *AccountStore) index() {
	a.byDigest = map[string]*boxaccount.Account{}
	for _, account := range a.bySecret {
		for _, digest := range account.Digests {
			a.byDigest[digest] = account
		}
	}
}

// Account implements Accounts. A lookup by the token's digest, as the
// accounts hold no token: the digest of a token nobody knows reveals nothing
// of the ones they hold.
func (a *AccountStore) Account(token string) (*boxaccount.Account, bool) {
	if token == "" {
		return nil, false
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	account, ok := a.byDigest[boxaccount.Digest(token)]
	return account, ok
}

// All implements Accounts, by name.
func (a *AccountStore) All() []*boxaccount.Account {
	a.mu.RLock()
	defer a.mu.RUnlock()
	out := make([]*boxaccount.Account, 0, len(a.bySecret))
	for _, account := range a.bySecret {
		out = append(out, account)
	}
	slices.SortFunc(out, func(x, y *boxaccount.Account) int { return strings.Compare(x.Name, y.Name) })
	return out
}
