package render

import (
	"reflect"
	"slices"
	"testing"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// withApprovers connects a module to the sample company, whose agents' held
// calls go to the Seats named first.
func withApprovers(in *Input, approvers ...string) {
	withModule(in, &v1alpha1.ModuleSetting{Name: "rotation", Text: "platform"})
	in.Integrations[len(in.Integrations)-1].Spec.Module.ApproverRefs = localRefs(approvers...)
}

// approvedBy writes into a sample company's document the block the render
// writes for withApprovers, with handle as the one approver, as the operator
// would write a reference it did not refuse.
func approvedBy(handle string) func(*testing.T, map[string]any) {
	return func(t *testing.T, doc map[string]any) {
		t.Helper()
		block := integrationBlock(t, func(in *Input) { withApprovers(in, seatJane) }, connectionPager)
		block[keyApprovers] = []any{handle}
		into, _ := doc[keyIntegrations].(map[string]any)
		into[connectionPager] = block
	}
}

// TestAModulesApproversAreHumanSeatsInOrder holds a module Integration's
// approverRefs to each Human Seat by its handle, in the order named, and a
// Seat that does not exist or an Agent seat refused at its own field, as
// Crewlet refuses an approver that is no person's seat.
func TestAModulesApproversAreHumanSeatsInOrder(t *testing.T) {
	in := companyCaseNamed(t, sampleCompany).input(t)
	lead := seat(in, seatJane).DeepCopy()
	lead.Name, lead.Spec.Handle, lead.Spec.DisplayName = "lead", "growth-lead", "Growth Lead"
	lead.Spec.Contact, lead.Spec.Manages, lead.Spec.Availability = v1alpha1.SeatContact{}, nil, ""
	in.Seats = append(in.Seats, *lead)
	withApprovers(in, lead.Name, seatJane)
	integrations, _ := renderTree(t, in)[keyIntegrations].(map[string]any)
	block, _ := integrations[connectionPager].(map[string]any)
	if got, want := block[keyApprovers], []any{"growth-lead", seatJane}; !reflect.DeepEqual(got, want) {
		t.Errorf("approvers are %v, want the Human seats' handles in the order named, %v", got, want)
	}

	for _, c := range []struct {
		name, reason string
	}{{"growth", v1alpha1.ReasonRefNotFound}, {seatAna, v1alpha1.ReasonAgentSeat}} {
		in := companyCaseNamed(t, sampleCompany).input(t)
		withApprovers(in, seatJane, c.name)
		_, err := Company(in)
		if !slices.ContainsFunc(RefErrors(err), func(r *RefError) bool {
			return r.Kind == KindIntegration && r.Name == connectionPager &&
				r.Field == "spec.module.approverRefs[1].name" && r.Reason == c.reason
		}) {
			t.Errorf("an approver naming %s is not refused with %s: %v", c.name, c.reason, err)
		}
	}
}
