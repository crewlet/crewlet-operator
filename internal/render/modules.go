package render

import (
	"cmp"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	v1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/secretref"
)

// moduleDoc is one entry of Crewlet's modules block.
type moduleDoc struct {
	Source  string `json:"source,omitempty"`
	Version string `json:"version"`
	Digest  string `json:"digest"`
}

// connectionDoc is one connected module, or one product of a module: an entry
// of Crewlet's integrations block under a name the company chose.
type connectionDoc struct {
	Module    string          `json:"module,omitempty"`
	Base      string          `json:"base,omitempty"`
	Product   string          `json:"product,omitempty"`
	Approvers []string        `json:"approvers,omitempty"`
	Settings  map[string]any  `json:"settings,omitempty"`
	Spend     *growthSpendDoc `json:"spend,omitempty"`
}

// roleConnectionDoc is a seat's part in a connected module.
type roleConnectionDoc struct {
	Enabled     bool              `json:"enabled"`
	Identity    string            `json:"identity,omitempty"`
	Level       string            `json:"level,omitempty"`
	Permissions map[string]string `json:"permissions,omitempty"`
	Scope       []string          `json:"scope,omitempty"`
	Settings    map[string]any    `json:"settings,omitempty"`
}

// MarshalJSON writes the connections beside the engine's own integrations.
//
//nolint:gocritic // hugeParam: the field that holds it is a value, for which a pointer's method is not called.
func (d integrationsDoc) MarshalJSON() ([]byte, error) {
	type fields integrationsDoc
	return marshalOpen(fields(d), d.Connections)
}

// MarshalJSON writes the seat's connections beside its blocks at the engine's
// own integrations.
//
//nolint:gocritic // hugeParam: the field that holds it is a value, for which a pointer's method is not called.
func (d roleIntegrationsDoc) MarshalJSON() ([]byte, error) {
	type fields roleIntegrationsDoc
	return marshalOpen(fields(d), d.Connections)
}

// marshalOpen is fields as a JSON object with the entries of rest beside its
// own. A connection never has the name of a field: ownIntegration refuses it.
func marshalOpen[E any](fields any, rest map[string]E) ([]byte, error) {
	out, err := json.Marshal(fields)
	if err != nil || len(rest) == 0 {
		return out, err
	}
	more, err := json.Marshal(rest)
	if err != nil {
		return nil, err
	}
	if string(out) == "{}" {
		return more, nil
	}
	return slices.Concat(out[:len(out)-1], []byte(","), more[1:]), nil
}

// ownIntegrations are the keys of Crewlet's integrations block that are the
// engine's own, which no connection may be called.
var ownIntegrations = func() map[string]bool {
	own := map[string]bool{}
	for f := range reflect.TypeFor[integrationsDoc]().Fields() {
		if key, _, _ := strings.Cut(f.Tag.Get("json"), ","); key != "-" {
			own[key] = true
		}
	}
	return own
}()

// SeatSecret is an agent's own credential at a connected module. No document
// holds one: the engine takes it apart from the document, checks at the app
// whose it is, and keeps it sealed.
type SeatSecret struct {
	// Seat is the Seat's metadata.name, and Handle its seat's handle.
	Seat, Handle string
	// Connection is the connection's name, and Setting the module's setting
	// the credential answers.
	Connection, Setting string
	// Key is the Secret key that holds the value, and Field the Seat's field
	// that names it.
	Key   secretref.Key
	Field string
}

// modules renders the company's installed modules.
func (r *renderer) modules() map[string]moduleDoc {
	if len(r.in.Company.Spec.Modules) == 0 {
		return nil
	}
	out := map[string]moduleDoc{}
	for _, m := range r.in.Company.Spec.Modules {
		out[m.Name] = moduleDoc{Source: m.Source, Version: m.Version, Digest: m.Digest}
	}
	return out
}

// ConnectionName is what the company calls the connection a module Integration
// makes.
func ConnectionName(m *v1alpha1.ModuleIntegration) string {
	return cmp.Or(m.Connection, m.Product, m.Name)
}

// base is the connection that the product in connects rests on. The engine
// knows the module by that connection alone, so one to another module, which
// may have a product of the same name, is refused here.
func (r *renderer) base(in *v1alpha1.Integration) string {
	m := &in.Spec.Module
	name := cmp.Or(m.Base, m.Name)
	for i := range r.in.Integrations {
		other := &r.in.Integrations[i].Spec.Module
		if other.Name == "" || other.Name == m.Name || ConnectionName(other) != name {
			continue
		}
		r.errs.add(HarmsBeyond, KindIntegration, in.Name, "spec.module.base", v1alpha1.ReasonConflict, fmt.Sprintf(
			"connection %s is to module %s, and product %s is one of module %s: name a connection to that module", name, other.Name, m.Product, m.Name))
		break
	}
	return name
}

// connection renders a module Integration into doc.
func (r *renderer) connection(doc *integrationsDoc, in *v1alpha1.Integration) {
	m := &in.Spec.Module
	name := ConnectionName(m)
	out := connectionDoc{Approvers: r.approvers(in, "module", m.ApproverRefs), Spend: growthSpend(m.Spend)}
	switch {
	case m.Product != "":
		out.Base = r.base(in)
		if name != m.Product {
			out.Product = m.Product
		}
	case name != m.Name:
		out.Module = m.Name
	}
	for i := range m.Settings {
		s := &m.Settings[i]
		if out.Settings == nil {
			out.Settings = map[string]any{}
		}
		if s.SecretKeyRef.Name != "" {
			out.Settings[s.Name] = r.secretRef(s.SecretKeyRef)
			continue
		}
		out.Settings[s.Name] = r.answer(KindIntegration, in.Name, fmt.Sprintf("spec.module.settings[%d]", i), s)
	}
	if doc.Connections == nil {
		doc.Connections = map[string]connectionDoc{}
	}
	doc.Connections[name] = out
}

// roleConnections renders a Seat's part in the connected modules, and collects
// the credentials of its own there.
func (r *renderer) roleConnections(s *v1alpha1.Seat) map[string]roleConnectionDoc {
	var out map[string]roleConnectionDoc
	for i := range s.Spec.Integrations.Modules {
		m := &s.Spec.Integrations.Modules[i]
		at := fmt.Sprintf("spec.integrations.modules[%d]", i)
		if ownIntegrations[m.Connection] {
			r.errs.add(HarmsBeyond, KindSeat, s.Name, at+".connection", v1alpha1.ReasonConflict, ownName(m.Connection))
			continue
		}
		part := roleConnectionDoc{Enabled: m.Enabled != nil && *m.Enabled, Identity: moduleIdentity(m.Identity), Level: m.Level,
			Permissions: modulePermissions(m.Permissions), Scope: m.Scope}
		for j := range m.Settings {
			set := &m.Settings[j]
			field := fmt.Sprintf("%s.settings[%d]", at, j)
			if ref := set.SecretKeyRef; ref.Name != "" {
				// The engine forgets what an agent that is off signs in with.
				if part.Enabled {
					r.seatSecrets = append(r.seatSecrets, SeatSecret{
						Seat: s.Name, Handle: SeatHandle(s), Connection: m.Connection, Setting: set.Name,
						Key: secretref.Key{Namespace: r.namespace(), Name: ref.Name, Key: ref.Key}, Field: field + ".secretKeyRef",
					})
				}
				continue
			}
			if part.Settings == nil {
				part.Settings = map[string]any{}
			}
			part.Settings[set.Name] = r.answer(KindSeat, s.Name, field, set)
		}
		if out == nil {
			out = map[string]roleConnectionDoc{}
		}
		out[m.Connection] = part
	}
	return out
}

// modulePermissions is a list of permissions as the map Crewlet takes, nil for
// none.
func modulePermissions(held []v1alpha1.ModulePermission) map[string]string {
	if len(held) == 0 {
		return nil
	}
	out := make(map[string]string, len(held))
	for _, p := range held {
		out[p.Name] = modulePermissionLevel(p.Level)
	}
	return out
}

// answer is the value of a setting that is no credential. A Human seat named
// there is the engine's to refuse, which knows what the module asks for.
func (r *renderer) answer(kind, name, field string, s *v1alpha1.ModuleSetting) any {
	switch {
	case s.Toggle != nil:
		return *s.Toggle
	case len(s.List) > 0:
		return s.List
	case s.SeatRef.Name != "":
		seat := r.seats[s.SeatRef.Name]
		if seat == nil {
			r.errs.notFound(HarmsBeyond, kind, name, field+".seatRef.name", r.noSeat(s.SeatRef.Name))
			return ""
		}
		return SeatHandle(seat)
	}
	return s.Text
}

// ownName is the message of a connection called what the engine calls an
// integration of its own.
func ownName(name string) string {
	return fmt.Sprintf("%s is an integration of Crewlet's own, so no module's connection can be called that: choose another connection name", name)
}
