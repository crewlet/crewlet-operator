package controller

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"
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

// TestLinkHostAllowed holds the class's allowedLinkDomains to whole labels:
// a domain allows itself and the hosts under it, and nothing that only ends
// in its letters.
func TestLinkHostAllowed(t *testing.T) {
	domains := []string{linkDomain, "tenants.example.org"}
	for external, want := range map[string]bool{
		"https://example.com":                  true,
		"https://nimbus.example.com/dashboard": true,
		"https://NIMBUS.Example.com.":          true,
		"https://a.tenants.example.org:443":    true,
		"https://nimbusexample.com":            false,
		"https://example.com.evil.test":        false,
		"https://example.org":                  false,
		"https://other.example.org":            false,
		"http://localhost:8080":                false,
		"":                                     false,
	} {
		if got := linkHostAllowed(linkHost(external), domains); got != want {
			t.Errorf("%q allowed = %v, want %v", external, got, want)
		}
	}
}
