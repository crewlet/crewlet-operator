package render

import (
	"maps"
	"slices"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// A Human seat's spec.contact: the accounts it renders to Crewlet's role
// contact, and how two seats' claims of one are compared.

// contactModules is the field of the accounts at connected modules, and
// contactModulesKey Crewlet's name for it. Whether an app compares accounts
// without case is its module's to say, so two seats' claims are compared
// exactly here and the engine refuses the rest.
const (
	contactModules    = "accounts"
	contactModulesKey = "accounts"
)

// contact is Crewlet's role contact for c, with the accounts under their
// connections' names, or nil when c names no account.
func contact(c *v1alpha1.SeatContact) map[string]any {
	if len(c.Accounts) == 0 {
		return nil
	}
	accounts := make(map[string]string, len(c.Accounts))
	for _, a := range c.Accounts {
		accounts[a.Connection] = a.Account
	}
	return map[string]any{contactModulesKey: accounts}
}

// moduleClaim is the account c claims at connection, or "" for none.
func moduleClaim(c *v1alpha1.SeatContact, connection string) string {
	for _, a := range c.Accounts {
		if a.Connection == connection {
			return a.Account
		}
	}
	return ""
}

// contactConnections are the connections at which any of seats has an account,
// sorted.
func contactConnections(seats []*v1alpha1.Seat) []string {
	names := map[string]bool{}
	for _, s := range seats {
		for _, a := range s.Spec.Contact.Accounts {
			names[a.Connection] = true
		}
	}
	return slices.Sorted(maps.Keys(names))
}
