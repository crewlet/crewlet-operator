package render

import (
	"errors"
	"fmt"

	"sigs.k8s.io/yaml"
)

// The proof a keyring held in the clear can move into Vault: Crewlet's
// `crewlet secrets vault-check -config <next> -against <current>`, run in a Job
// whose pod mounts KeyringCheck at ConfigDir.
const (
	// KeyringCheckNext and KeyringCheckCurrent are the documents' keys in the
	// check's Secret and their file names under ConfigDir.
	KeyringCheckNext    = "next.yaml"
	KeyringCheckCurrent = "current.yaml"
	// VaultCheckDiffers is the status vault-check exits with when the wrapped
	// copy opened and holds other keys (Crewlet's exitKeyringDiffers): a
	// verdict, told apart from a check that could not run (status 1).
	VaultCheckDiffers int32 = 3
	// keyringCheckStoreDir is the stream directory the documents name, as a
	// Tier A must; vault-check reaches no store, so nothing opens it.
	keyringCheckStoreDir = "/var/lib/crewlet-keyring-check/stream"
)

// ErrNotWrapped is a keyring check asked for with a next keyring not kept in
// Vault.
var ErrNotWrapped = errors.New("the keyring to move to is not kept in Vault")

// KeyringCheck is what a keyring check reads: Tier A documents holding the
// keyring alone, Next keeping it in Vault and Current in the clear, and the
// files Next reads beside it.
type KeyringCheck struct {
	Next, Current []byte
	Files         []BootstrapFile
}

// keyringCheckDoc is a Tier A of a keyring alone.
type keyringCheckDoc struct {
	Stream  streamDirDoc `json:"stream"`
	Secrets keyringDoc   `json:"secrets"`
}

type streamDirDoc struct {
	StoreDir string `json:"store_dir"`
}

// KeyringCheckOf renders the check that next, kept in Vault, holds the keys of
// current, held in the clear. Each keyring is checked as Bootstrap checks it
// (ErrKeyringInvalid), and next must be kept in Vault (ErrNotWrapped).
func KeyringCheckOf(current, next Keyring) (*KeyringCheck, error) {
	if next.Vault == nil {
		return nil, ErrNotWrapped
	}
	current.Vault = nil
	held, _, err := keyringOf(current)
	if err != nil {
		return nil, fmt.Errorf("the keyring held in the clear: %w", err)
	}
	wrapped, files, err := keyringOf(next)
	if err != nil {
		return nil, fmt.Errorf("the keyring wrapped in Vault: %w", err)
	}
	check := &KeyringCheck{Files: files}
	for _, d := range []struct {
		out *[]byte
		doc keyringDoc
	}{{&check.Current, held}, {&check.Next, wrapped}} {
		if *d.out, err = yaml.Marshal(keyringCheckDoc{Stream: streamDirDoc{StoreDir: keyringCheckStoreDir}, Secrets: d.doc}); err != nil {
			return nil, err
		}
	}
	return check, nil
}

// WrappedEntryKey is the key of a Vault keyring's entry id in a bootstrap
// Secret, the file the engine reads it from.
func WrappedEntryKey(id string) string {
	return vaultWrappedDir + "." + id
}
