package controller

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// TestPlatformMailKeysRotateWithAnOverlap walks a key through a rotation as
// the relay's contract orders it: the new key reaches the relay first, the
// engine platformMailPropagation later, and the old key leaves only
// platformMailOverlap after every data pod runs with the new one.
func TestPlatformMailKeysRotateWithAnOverlap(t *testing.T) {
	minted := 0
	mint := func() (string, []byte, error) {
		minted++
		return fmt.Sprintf("key%029d", minted), make([]byte, platformMailKeyBytes), nil
	}
	const rotation = 24 * time.Hour
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ids := func(keys map[string][]byte) []string { return slices.Sorted(maps.Keys(keys)) }

	var timeline keyTimeline
	keys, due, err := timeline.step(nil, start, rotation, mint)
	if err != nil {
		t.Fatal(err)
	}
	first := timeline.active
	if len(keys) != 1 || first == "" || keys[first] == nil {
		t.Fatalf("a first key is not given at once: %+v, keys %v", timeline, ids(keys))
	}
	if due != rotation {
		t.Errorf("a first key's rotation is due in %v, want %v", due, rotation)
	}

	keys, due, _ = timeline.step(keys, start.Add(rotation), rotation, mint)
	next := timeline.next
	if timeline.active != first || next == "" || len(keys) != 2 {
		t.Fatalf("a due rotation does not add the new key to the relay alone: %+v, keys %v", timeline, ids(keys))
	}
	if due != platformMailPropagation {
		t.Errorf("the new key is given to the engine in %v, want %v", due, platformMailPropagation)
	}

	keys, _, _ = timeline.step(keys, start.Add(rotation+platformMailPropagation-time.Second), rotation, mint)
	if timeline.active != first {
		t.Errorf("the engine is given the new key before the relay has had %v to load it", platformMailPropagation)
	}

	activated := start.Add(rotation + platformMailPropagation)
	keys, due, _ = timeline.step(keys, activated, rotation, mint)
	if timeline.active != next || timeline.next != "" || len(keys) != 2 {
		t.Fatalf("the new key is not given to the engine with the old one kept: %+v, keys %v", timeline, ids(keys))
	}
	if due != 0 {
		t.Errorf("the old key's removal is timed (in %v) before the data pods run the new one", due)
	}
	if !timeline.retiring(keys) {
		t.Error("the old key is not waiting to leave")
	}

	keys, _, _ = timeline.step(keys, activated.Add(3*platformMailOverlap), rotation, mint)
	if len(keys) != 2 {
		t.Errorf("the old key left before the data pods ran the new one: keys %v", ids(keys))
	}

	running := activated.Add(10 * time.Minute)
	timeline.runningSince = running
	keys, due, _ = timeline.step(keys, running.Add(platformMailOverlap-time.Second), rotation, mint)
	if len(keys) != 2 || due != time.Second {
		t.Errorf("the old key left early, or is not timed to leave: keys %v, due %v", ids(keys), due)
	}
	keys, due, _ = timeline.step(keys, running.Add(platformMailOverlap), rotation, mint)
	if !slices.Equal(ids(keys), []string{next}) || timeline.active != next {
		t.Fatalf("the old key did not leave the relay after the overlap: %+v, keys %v", timeline, ids(keys))
	}
	if want := activated.Add(rotation).Sub(running.Add(platformMailOverlap)); due != want {
		t.Errorf("the next rotation is due in %v, want %v", due, want)
	}

	if minted != 2 {
		t.Errorf("minted %d keys, want 2", minted)
	}
}

// The ids of the keys TestPlatformMailKeysThatLeaveTheRelayAreReplaced holds.
const (
	activeKeyID = "activekey0000000"
	nextKeyID   = "nextkey000000000"
)

// TestPlatformMailKeysThatLeaveTheRelayAreReplaced holds the operator to the
// relay's Secret: a key no longer there is never given to the engine.
func TestPlatformMailKeysThatLeaveTheRelayAreReplaced(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	mint := func() (string, []byte, error) { return "replacementkey000", make([]byte, platformMailKeyBytes), nil }
	key := make([]byte, platformMailKeyBytes)

	timeline := keyTimeline{active: "removedkey000000", activeSince: now.Add(-time.Hour)}
	keys, _, _ := timeline.step(map[string][]byte{}, now, 0, mint)
	if timeline.active != "replacementkey000" || len(keys) != 1 {
		t.Errorf("an active key gone from the relay is not replaced: %+v", timeline)
	}

	timeline = keyTimeline{active: "removedkey000000", next: nextKeyID, nextSince: now, activeSince: now.Add(-time.Hour)}
	_, _, _ = timeline.step(map[string][]byte{nextKeyID: key}, now, 0, mint)
	if timeline.active != nextKeyID || timeline.next != "" {
		t.Errorf("an active key gone from the relay is not replaced by the next one it holds: %+v", timeline)
	}

	timeline = keyTimeline{active: activeKeyID, activeSince: now.Add(-time.Hour), next: "lostnextkey00000", nextSince: now}
	_, _, _ = timeline.step(map[string][]byte{activeKeyID: key}, now, 0, mint)
	if timeline.next != "" || timeline.active != activeKeyID {
		t.Errorf("a next key gone from the relay is still planned: %+v", timeline)
	}

	timeline = keyTimeline{active: activeKeyID}
	_, due, _ := timeline.step(map[string][]byte{activeKeyID: key}, now, time.Hour, mint)
	if timeline.active != activeKeyID || !timeline.activeSince.Equal(now) || due != time.Hour {
		t.Errorf("a key whose record lost its time is not kept and aged from now: %+v, due %v", timeline, due)
	}
}

// TestAPolicyThatRefusesThePlatformMailKeysHoldsThePods: a policy webhook that
// names no code refuses the keys' Secret as a missing right does, and the
// Company says so. A Secret that appeared meanwhile is read again instead.
//
// Mutation: go by the reason of the refusal (apierrors.IsForbidden and
// IsInvalid), and this fails.
func TestAPolicyThatRefusesThePlatformMailKeysHoldsThePods(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		held bool
	}{
		{answered(http.StatusBadRequest, ""), true},
		{answered(http.StatusForbidden, metav1.StatusReasonForbidden), true},
		{answered(http.StatusConflict, metav1.StatusReasonAlreadyExists), false},
	} {
		r := &CompanyReconciler{Client: fakeClient().WithInterceptorFuncs(interceptor.Funcs{
			Create: func(context.Context, client.WithWatch, client.Object, ...client.CreateOption) error { return c.err },
		}).Build()}
		held, err := r.writePlatformMailKeys(t.Context(), &crewletaiv1alpha1.Company{Namespace: testTenant, Name: companyName},
			&crewletaiv1alpha1.EngineClass{}, types.NamespacedName{Namespace: "relay", Name: "keys"}, nil, nil, nil)
		if (held != nil) != c.held || (err != nil) == c.held {
			t.Errorf("%v: the pods are held for %+v, and the reconcile ends with %v; want them held: %t", c.err, held, err, c.held)
		}
		if held != nil && held.reason != crewletaiv1alpha1.ReasonPlatformMailKeysNotPublished {
			t.Errorf("%v: the pods are held for %s", c.err, held.reason)
		}
	}
}

// TestPlatformMailRecordReadsBackWhatItWrites holds the Secret's record to a
// round trip, unset times left out.
func TestPlatformMailRecordReadsBackWhatItWrites(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, want := range []keyTimeline{
		{active: "a", activeSince: now},
		{active: "a", activeSince: now, runningSince: now.Add(time.Minute)},
		{active: "a", activeSince: now, next: "b", nextSince: now.Add(time.Hour)},
	} {
		annotations := want.annotations()
		if got := timelineOf(annotations); got != want {
			t.Errorf("%v reads back as %+v, want %+v", annotations, got, want)
		}
		for name, value := range annotations {
			if value == "" {
				t.Errorf("%s is written empty", name)
			}
		}
	}
}

// linkDomain is the domain the specs' classes allow platform mail links to.
const linkDomain = "example.com"

// The hosts the link host specs reach a company at, and an address of one
// written with a final dot.
const (
	nimbusHost      = "nimbus." + linkDomain
	acmeHost        = "acme." + linkDomain
	dottedDashboard = "https://" + nimbusHost + "."
)

// TestLinkHostAllowed holds the class's allowedLinkDomains to whole labels:
// a domain allows itself and the hosts under it, and nothing that only ends
// in its letters, sits in an address's user information, or is an address.
func TestLinkHostAllowed(t *testing.T) {
	domains := []string{linkDomain, "tenants.example.org"}
	for external, want := range map[string]bool{
		"https://example.com":                     true,
		"https://nimbus.example.com/dashboard":    true,
		"https://NIMBUS.Example.com":              true,
		"https://a.tenants.example.org:443":       true,
		"https://user@nimbus.example.com":         true,
		"https://nimbusexample.com":               false,
		"https://evil-example.com":                false,
		"https://example.com.evil.test":           false,
		"https://example.com@evil.test":           false,
		"https://nimbus.example.com:pw@evil.test": false,
		"https://example.org":                     false,
		"https://other.example.org":               false,
		dottedDashboard:                           false,
		"https://10.0.0.1":                        false,
		"https://[::1]":                           false,
		"https://[2001:db8::1]:443":               false,
		"http://localhost:8080":                   false,
		"":                                        false,
	} {
		if got := linkHostAllowed(linkHost(external), domains); got != want {
			t.Errorf("%q allowed = %v, want %v", external, got, want)
		}
	}
}

// TestLinkHostIsTheEnginesOwn holds the link host to the form the engine
// builds every link in, which the relay compares lowercased: a final dot
// stays, and is refused, since the relay takes no link host written with one.
func TestLinkHostIsTheEnginesOwn(t *testing.T) {
	domains := []string{linkDomain}
	for external, want := range map[string]string{
		"https://Nimbus.Example.com/":      nimbusHost,
		"https://nimbus.example.com:443/x": nimbusHost,
		dottedDashboard:                    nimbusHost + ".",
	} {
		if got := linkHost(external); got != want {
			t.Errorf("linkHost(%q) = %q, want %q", external, got, want)
		}
	}
	if refusal := linkHostRefusal(nimbusHost+".", domains); !strings.Contains(refusal, "final dot") {
		t.Errorf("a host with a final dot is refused with %q, which does not name the dot", refusal)
	}
	if refusal := linkHostRefusal("nimbus.example.org", domains); !strings.Contains(refusal, "allowedLinkDomains") {
		t.Errorf("a host outside the domains is refused with %q, which does not name allowedLinkDomains", refusal)
	}
	if refusal := linkHostRefusal(nimbusHost, domains); refusal != "" {
		t.Errorf("an allowed host is refused: %s", refusal)
	}
}

// TestLinkHostsKeepTheEarlierOnesTheClassAllows holds the overlap of a moved
// dashboard: the new host first, then the hosts named before that the class
// still allows, and no host it does not, until platformMailOverlap after every
// data pod runs with the new host; a further move restarts it.
func TestLinkHostsKeepTheEarlierOnesTheClassAllows(t *testing.T) {
	domains := []string{linkDomain}
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	earlier := &corev1.Secret{Annotations: map[string]string{
		LinkHostsAnnotation: "nimbus.example.com, old.example.org,acme.example.com,,stale.example.com.",
	}}
	got, running, due := linkHosts(earlier, acmeHost, domains, now)
	if want := []string{acmeHost, nimbusHost}; !slices.Equal(got, want) || !running.IsZero() || due != 0 {
		t.Errorf("link hosts %v (running since %v, due %v), want %v waiting on the data pods", got, running, due, want)
	}
	if got, _, _ := linkHosts(nil, acmeHost, domains, now); !slices.Equal(got, []string{acmeHost}) {
		t.Errorf("a first Secret names %v, want the host alone", got)
	}

	ran := now.Add(-platformMailOverlap + time.Minute)
	moved := &corev1.Secret{Annotations: map[string]string{
		LinkHostsAnnotation:         acmeHost + "," + nimbusHost,
		platformMailHostRunningAnno: ran.Format(time.RFC3339),
	}}
	if got, running, due := linkHosts(moved, acmeHost, domains, now); len(got) != 2 || !running.Equal(ran) ||
		due != time.Minute {
		t.Errorf("within the overlap: %v, running since %v, due %v; want both hosts, due in a minute", got, running, due)
	}
	if got, running, _ := linkHosts(moved, acmeHost, domains, now.Add(time.Minute)); !slices.Equal(got, []string{acmeHost}) ||
		!running.IsZero() {
		t.Errorf("after the overlap: %v, running since %v; want the host alone", got, running)
	}
	if got, running, _ := linkHosts(moved, "other."+linkDomain, domains, now.Add(time.Minute)); len(got) != 3 ||
		!running.IsZero() {
		t.Errorf("a further move: %v, running since %v; want all three hosts, waiting on the data pods again", got, running)
	}

	many := &corev1.Secret{Annotations: map[string]string{
		LinkHostsAnnotation: "h5.example.com,h4.example.com,h3.example.com,h2.example.com,h1.example.com",
	}}
	got, _, _ = linkHosts(many, "h6."+linkDomain, domains, now)
	want := []string{"h6.example.com", "h5.example.com", "h4.example.com", "h3.example.com", "h2.example.com"}
	if !slices.Equal(got, want) {
		t.Errorf("after many moves: %v, want the host and the %d newest earlier ones %v", got, platformMailEarlierHosts, want)
	}
}
