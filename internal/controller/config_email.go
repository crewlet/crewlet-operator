package controller

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	ctrl "sigs.k8s.io/controller-runtime"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// emailResyncInterval is how soon a company whose email is on, and whose mail
// server takes none, is asked about again: the engine asks the tests that
// keep it shut every minute, and somebody who has just made the DNS entries is
// waiting for the answer.
const emailResyncInterval = time.Minute

// emailReadTimeout bounds the question whether a company has email. The engine
// waits up to five seconds for name servers that the company chose, and answers
// without them; a stalled one holds a worker for ten seconds rather than for the
// client's own thirty.
const emailReadTimeout = 10 * time.Second

// documentEngine is the image of the engine that is to take the company's
// document: the one the data pods were last ready with, and before any of them
// was, the one they start with, whose refusal of a key it does not have would
// keep them from ever being ready. "" where the class allows none, which the
// Company's RuntimeReady says.
func documentEngine(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) string {
	if ran := c.Status.Engine.Image; ran != "" {
		return ran
	}
	image, _ := engineImage(c, class, "")
	return image
}

// hasEmail reports whether the Company says anything about email that its
// pods can carry, on or off: what EmailOn is about.
func hasEmail(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) bool {
	return render.SetsEmail(c) && render.RunsMail(class, documentEngine(c, class))
}

// readEmail decides EmailOn from what the engine says of itself, and returns
// result, sooner while email is on and no mail server takes any.
func (run *configRun) readEmail(ctx context.Context, eng *engine.Client, result ctrl.Result) ctrl.Result {
	if !hasEmail(run.company, run.class) {
		return result
	}
	asked, cancel := context.WithTimeout(ctx, cmp.Or(run.EmailReadTimeout, emailReadTimeout))
	defer cancel()
	status, err := eng.EmailStatus(asked)
	if err != nil {
		run.emailUnread(err)
		return soonest(result, ctrl.Result{RequeueAfter: engineRetryInterval})
	}
	run.emailOn = emailOn(&status)
	if status.On && !status.Taken() {
		return soonest(result, ctrl.Result{RequeueAfter: emailResyncInterval})
	}
	return result
}

// emailUnread is EmailOn while the engine could not be asked, for err, which can
// be that the look's time was over first (engineLookTimeout). What the engine said
// before is not left standing: a mail server can stop taking email while nobody
// asks.
func (run *configRun) emailUnread(err error) {
	if hasEmail(run.company, run.class) {
		run.emailOn = emailCondition(metav1.ConditionUnknown, crewletaiv1alpha1.ReasonEmailNotReported,
			ended("The engine did not say whether the company's email is on: "+err.Error()))
	}
}

// emailSuspended is EmailOn of a suspended Company, whose mail server is
// stopped with its engine.
func (run *configRun) emailSuspended() {
	if run.class != nil && suspended(run.company) && hasEmail(run.company, run.class) {
		run.emailOn = emailCondition(metav1.ConditionFalse, crewletaiv1alpha1.ReasonSuspended,
			"The Company is suspended, and its mail server with it. Other mail servers try again for some days.")
	}
}

// emailOn is EmailOn as the engine's answer says it, in the engine's words.
func emailOn(status *engine.EmailStatus) *metav1.Condition {
	switch {
	case status.Taken():
		return emailCondition(metav1.ConditionTrue, crewletaiv1alpha1.ReasonEmailTaken, takesEmail(status.Nodes))
	case status.On:
		return emailCondition(metav1.ConditionFalse, crewletaiv1alpha1.ReasonEmailNotReady, notReady(status.Nodes))
	}
	// A stop says more than the switch it wins over, and any other reason more
	// than a switch that is off beside it.
	reasons := slices.Clone(status.Off)
	slices.SortStableFunc(reasons, func(a, b engine.EmailOff) int { return cmp.Compare(offRank(a.Why), offRank(b.Why)) })
	said := make([]string, 0, len(reasons))
	for _, off := range reasons {
		said = append(said, strings.TrimSpace(ended(capitalize(off.Said))+" "+off.Do))
	}
	reason, message := crewletaiv1alpha1.ReasonEmailOff, strings.Join(said, " ")
	if len(reasons) > 0 {
		switch reasons[0].Why {
		case engine.EmailOffStopped:
			reason = crewletaiv1alpha1.ReasonEmailStopped
		case engine.EmailOffSwitch:
			reason = crewletaiv1alpha1.ReasonEmailSwitchedOff
		}
	}
	return emailCondition(metav1.ConditionFalse, reason, cmp.Or(message, "The engine keeps email off, and does not say why."))
}

// offRank orders the engine's reasons for the one the condition is named by.
func offRank(why engine.EmailOffWhy) int {
	switch why {
	case engine.EmailOffStopped:
		return 0
	case engine.EmailOffSwitch:
		return 2
	default:
		return 1
	}
}

// takesEmail says that a mail server of the company takes email, and beside it
// what a test of that one says no to: email comes in, and what agents send can
// wait, as while its DNS entries or its way out are not in order. What a server
// says that takes none is left out, since another one stands in for it.
func takesEmail(nodes []engine.EmailNode) string {
	taking := slices.DeleteFunc(slices.Clone(nodes), func(n engine.EmailNode) bool { return !n.Takes })
	said := testsThatSay(taking, engine.EmailAnswerNo)
	if len(said) == 0 {
		return "The company's mail server takes email."
	}
	return "The company's mail server takes email. What agents send can wait until each of its tests says yes. " +
		strings.Join(said, " ")
}

// notReady says what keeps every mail server of the company from taking email:
// each test that says no, and then each that can't tell, which keeps a door shut
// as well.
func notReady(nodes []engine.EmailNode) string {
	said := slices.Concat(testsThatSay(nodes, engine.EmailAnswerNo), testsThatSay(nodes, engine.EmailAnswerCantTell))
	if len(said) == 0 {
		return "Email is on, and the company's mail server is still being tested before it takes any."
	}
	return "Email is on, and the company's mail server takes none now, since not every test of it says yes. " +
		strings.Join(said, " ")
}

// testsThatSay is what the nodes' tests with that answer found, in the engine's
// words, each once however many nodes say it.
func testsThatSay(nodes []engine.EmailNode, answer engine.EmailAnswer) []string {
	var said []string
	for i := range nodes {
		for _, test := range nodes[i].Tests {
			line := test.Name
			if answer == engine.EmailAnswerCantTell {
				line += " can't tell"
			}
			if test.Said != "" {
				line += ": " + test.Said
			}
			if line = ended(line); test.Answer == answer && !slices.Contains(said, line) {
				said = append(said, line)
			}
		}
	}
	return said
}

func emailCondition(status metav1.ConditionStatus, reason, message string) *metav1.Condition {
	return &metav1.Condition{Type: crewletaiv1alpha1.ConditionEmailOn, Status: status, Reason: reason, Message: message}
}
