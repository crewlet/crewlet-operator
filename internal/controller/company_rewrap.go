package controller

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/vault"
)

// vaultRewrapInterval is how often a Vault keyring is checked: rotations are
// rare, and each check costs a login and a read. A failed check is tried again
// after vaultRetryMost.
const vaultRewrapInterval = time.Hour

// rewrapKeyring moves a Vault keyring the operator made to its transit key's
// newest version when its check is due, reports KeyringCurrent, and returns the
// keyring to render from and when the next check is due.
//
// A rewrap changes the ciphertext and never the key. Moved entries are patched
// in one write under an optimistic lock, which rolls the pods onto them; a
// failed check writes nothing, and the older versions still open.
func (r *CompanyReconciler) rewrapKeyring(
	ctx context.Context, c *crewletaiv1alpha1.Company, keyring *corev1.Secret, v *render.VaultKeyring,
) (*corev1.Secret, time.Duration, error) {
	if v == nil {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionKeyringCurrent)
		return keyring, 0, nil
	}
	// A keyring another controller owns is its owner's to rewrap, and one
	// holding anything but ciphertext is reported by the render
	// (KeyringInvalid).
	wrapped, ok := wrappedEntries(keyring)
	if !ok || !metav1.IsControlledBy(keyring, c) {
		meta.RemoveStatusCondition(&c.Status.Conditions, crewletaiv1alpha1.ConditionKeyringCurrent)
		return keyring, 0, nil
	}
	now := r.now()
	if wait := r.rewrapChecks().wait(c.UID, now); wait > 0 {
		return keyring, wait, nil
	}
	moved, err := vault.Rewrap(ctx, &vault.Target{
		Address: v.Address, CABundle: v.CABundle, AuthMount: v.AuthMount, Role: v.OperatorRole,
		TokenFile: r.VaultTokenFile, TransitMount: v.TransitMount, TransitKey: v.TransitKey,
	}, wrapped)
	if err != nil {
		r.rewrapChecks().after(c.UID, now, vaultRetryMost)
		setKeyringCurrent(c, metav1.ConditionFalse, crewletaiv1alpha1.ReasonKeyringRewrapFailed, fmt.Sprintf(
			"The keyring %s/%s could not be checked against, or moved to, the newest version of transit key %s: %v. Nothing "+
				"was written, and the engine keeps starting while Vault's min_decryption_version admits the versions its "+
				"entries are under. The operator tries again in %s.",
			keyring.Namespace, keyring.Name, v.TransitKey, err, vaultRetryMost))
		return keyring, vaultRetryMost, nil
	}
	if len(moved.Entries) > 0 {
		base := keyring.DeepCopy()
		keyring.Data = maps.Clone(base.Data)
		for id, ciphertext := range moved.Entries {
			keyring.Data[id] = []byte(ciphertext)
		}
		patch := client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})
		if err := r.Patch(ctx, keyring, patch, client.FieldOwner(FieldOwner)); err != nil {
			return nil, 0, fmt.Errorf("rewrapping the keyring Secret %s/%s: %w", keyring.Namespace, keyring.Name, err)
		}
	}
	r.rewrapChecks().after(c.UID, now, vaultRewrapInterval)
	setKeyringCurrent(c, metav1.ConditionTrue, crewletaiv1alpha1.ReasonKeyringAtNewestVersion, fmt.Sprintf(
		"Every entry of the keyring %s/%s (%s) is wrapped under version %d of transit key %s, its newest when checked, or a "+
			"newer one.", keyring.Namespace, keyring.Name, strings.Join(slices.Sorted(maps.Keys(wrapped)), ", "),
		moved.Latest, v.TransitKey))
	return keyring, vaultRewrapInterval, nil
}

// wrappedEntries is a keyring Secret's entries by id, and whether every one
// is a transit ciphertext.
func wrappedEntries(keyring *corev1.Secret) (map[string]string, bool) {
	if keyring == nil || len(keyring.Data) == 0 {
		return nil, false
	}
	wrapped := make(map[string]string, len(keyring.Data))
	for id, value := range keyring.Data {
		ciphertext := strings.TrimSpace(string(value))
		if _, ok := vault.KeyVersion(ciphertext); !ok {
			return nil, false
		}
		wrapped[id] = ciphertext
	}
	return wrapped, true
}

func setKeyringCurrent(c *crewletaiv1alpha1.Company, status metav1.ConditionStatus, reason, message string) {
	meta.SetStatusCondition(&c.Status.Conditions, metav1.Condition{
		Type: crewletaiv1alpha1.ConditionKeyringCurrent, Status: status, Reason: reason, Message: message,
		ObservedGeneration: c.Generation,
	})
}

// rewrapSchedule is when each company's keyring is next checked, by UID. It
// lives in the manager's memory: a restart checks every keyring again.
type rewrapSchedule struct {
	mu   sync.Mutex
	next map[types.UID]time.Time
}

// wait is how long company's next check is off, or 0 when it is due.
func (s *rewrapSchedule) wait(company types.UID, now time.Time) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(s.next[company].Sub(now), 0)
}

// after sets company's next check d after now.
func (s *rewrapSchedule) after(company types.UID, now time.Time, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next[company] = now.Add(d)
}
