package controller

import (
	"strings"
	"testing"
)

// TestAPreflightNamesEveryMoveItJudges: what a preflight says it judges, and
// what it says to correct once the image refuses, name the class's field of
// each move that is judged and of no other.
//
// Mutation: leave a move out of before or of repair, and this fails.
func TestAPreflightNamesEveryMoveItJudges(t *testing.T) {
	t.Parallel()
	const class, settings, email = "roomy", "spec.engine.settings", "spec.email"
	for _, moves := range []preflightMoves{
		{image: true},
		{settingsOf: class},
		{emailOf: class},
		{settingsOf: class, emailOf: class},
		{image: true, settingsOf: class, emailOf: class},
	} {
		for of, words := range map[string]string{"before": moves.before(), "repair": moves.repair()} {
			for field, judged := range map[string]bool{settings: moves.settingsOf != "", email: moves.emailOf != ""} {
				if strings.Contains(words, field) != judged {
					t.Errorf("%s of %+v says %q, want %s named: %t", of, moves, words, field, judged)
				}
			}
		}
		if !strings.Contains(moves.repair(), "the configuration") {
			t.Errorf("repair of %+v says %q, want the company's configuration named", moves, moves.repair())
		}
	}
}
