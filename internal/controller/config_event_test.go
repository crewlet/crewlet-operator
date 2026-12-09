package controller

import (
	"strings"
	"testing"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// TestAnEventsNoteFitsWhatTheAPIServerTakes: a note past maxEventNote bytes,
// which the API server refuses and the recorder then drops, is cut to it on a
// rune boundary and marked as cut; a note within it is recorded as it is.
//
// Mutation: record the note as formatted, or cut it inside a rune, and this
// fails.
func TestAnEventsNoteFitsWhatTheAPIServerTakes(t *testing.T) {
	t.Parallel()
	company := &crewletaiv1alpha1.Company{Namespace: "ns", Name: fleetCompany}
	for _, tc := range []struct {
		name, note string
		cut        bool
	}{
		{"short", "Activated revision 3.", false},
		{"at the limit", strings.Repeat("a", maxEventNote), false},
		{"past the limit", strings.Repeat("a", maxEventNote+1), true},
		// Three bytes a rune, so the limit falls inside one.
		{"past the limit in runes", strings.Repeat("€", maxEventNote), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			log := &eventLog{}
			recordEvent(log, company, corev1.EventTypeWarning, "ApplyFailed", "ApplyConfig", "%s", tc.note)
			got := log.of(company.Name)
			if len(got) != 1 {
				t.Fatalf("recorded %d events, want 1", len(got))
			}
			note := strings.TrimPrefix(got[0], corev1.EventTypeWarning+" ApplyFailed ")
			switch {
			case len(note) > maxEventNote || !utf8.ValidString(note):
				t.Errorf("the note is %d bytes, valid UTF-8 %t; want at most %d, valid", len(note),
					utf8.ValidString(note), maxEventNote)
			case !tc.cut && note != tc.note:
				t.Errorf("a note within the limit was changed to %q", note)
			case tc.cut && (!strings.HasSuffix(note, "…") || !strings.HasPrefix(tc.note, strings.TrimSuffix(note, "…"))):
				t.Errorf("a note past the limit was not cut to a marked prefix of itself: %q", note)
			}
		})
	}
}
