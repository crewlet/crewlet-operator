package controller

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
	"github.com/crewlet/crewlet-operator/internal/render"
	"github.com/crewlet/crewlet-operator/internal/secretsync"
)

// An agent's own credential at a connected module is not in the company
// document: the engine takes it by itself, asks the app whose account it is,
// and keeps it sealed. So the operator hands it over once the engine runs the
// revision that connects the agent, and again when the Secret changes.
//
// What the engine answers is about the credential, never about the document:
// an app that refuses one, or gives no answer, is told on the Seat and asked
// again later (signInRetry), not at the pace of a failed write. What was
// answered is in the Seat's status, by the versions of the Secrets it was
// about, so a restart of the operator asks nobody again.

// How long an answer about a credential stands while neither the Seat nor the
// Secret changes. An app that gave no answer is usually back within minutes. A
// refusal mostly ends with a new Secret, which is acted on at once; an hour is
// for access somebody changes at the app alone, without a call to a vendor
// every few minutes for as long as a wrong key stands.
const (
	unansweredRetryInterval = 5 * time.Minute
	refusedRetryInterval    = time.Hour
)

// signInRetry is how long an answer given for reason stands.
func signInRetry(reason string) time.Duration {
	if reason == crewletaiv1alpha1.ReasonAppUnanswered {
		return unansweredRetryInterval
	}
	return refusedRetryInterval
}

// signIn is what a reconcile found about a seat's credentials at one module.
type signIn struct {
	// status is the engine's last answer, whose connection it is about.
	status crewletaiv1alpha1.ModuleSeatStatus
	// waiting says why the credentials are not handed over yet, and unread
	// which Secret or key is missing; at most one is set.
	waiting, unread string
	// left is whether the look learned nothing of them: the engine failed it
	// before it said which revision it runs, or its time was over first
	// (engineLookTimeout).
	left bool
}

// syncSignIns hands the engine the agents' own credentials at the connected
// modules, and returns result, sooner when one is to be asked about again.
//
// They go in an order of chance: the engine asks an app about each, and one that
// gives no answer takes its time every time, so a look cut short is not cut
// before the same Seats each time. A Seat with a credential the look learned
// nothing of keeps its SignedIn condition as it was.
func (run *configRun) syncSignIns(ctx context.Context, eng *engine.Client, result ctrl.Result) ctrl.Result {
	if run.doc == nil {
		// Refused before it was rendered: what the Seats said stands.
		return result
	}
	run.signInsRead = true
	if run.policy() != crewletaiv1alpha1.ManagementPolicyEnforce || len(run.doc.SeatSecrets) == 0 {
		return result
	}
	soon := func(d time.Duration) {
		if d > 0 && (result.RequeueAfter == 0 || d < result.RequeueAfter) {
			result.RequeueAfter = d
		}
	}
	waiting, left := "", run.applied.kind == appliedUnknown
	kept := map[string]string{}
	switch {
	case left:
	case run.applied.kind != appliedInRevision:
		waiting = "The engine does not run the revision that connects the seat yet."
	default:
		listed, err := eng.ListSecrets(ctx)
		if left = errors.Is(err, engine.ErrOutOfTime); !left && err != nil {
			waiting = ended("The engine did not say what it keeps: " + err.Error())
		}
		if err != nil {
			soon(engineRetryInterval)
		}
		for _, info := range listed {
			kept[info.Name] = info.OperatorID
		}
	}
	var ask []func()
	secrets := map[string]*corev1.Secret{}
	for _, group := range seatSecretGroups(run.doc.SeatSecrets) {
		p := run.part(render.ObjectRef{Kind: render.KindSeat, Name: group[0].Seat})
		if p == nil {
			continue
		}
		last := lastSignIn(p.obj.(*crewletaiv1alpha1.Seat), group[0].Connection)
		at := len(p.signIns)
		p.signIns = append(p.signIns, signIn{status: last, waiting: waiting, left: left})
		if waiting == "" && !left {
			// In its place, whatever its turn: the Seat's status says them
			// in one order.
			ask = append(ask, func() {
				var again time.Duration
				p.signIns[at], again = run.signInAt(ctx, eng, p, group, &last, kept, secrets)
				soon(again)
			})
		}
	}
	rand.Shuffle(len(ask), func(i, j int) { ask[i], ask[j] = ask[j], ask[i] }) //nolint:gosec // an order, not a secret
	for _, one := range ask {
		one()
	}
	return result
}

// seatSecretGroups is secrets by seat and connection, which the engine takes
// in one request each.
func seatSecretGroups(secrets []render.SeatSecret) [][]render.SeatSecret {
	var out [][]render.SeatSecret
	for k := range secrets {
		s := &secrets[k]
		i := slices.IndexFunc(out, func(g []render.SeatSecret) bool {
			return g[0].Seat == s.Seat && g[0].Connection == s.Connection
		})
		if i < 0 {
			out = append(out, []render.SeatSecret{*s})
			continue
		}
		out[i] = append(out[i], *s)
	}
	return out
}

// lastSignIn is what the Seat's status holds of its credentials at the
// connection.
func lastSignIn(seat *crewletaiv1alpha1.Seat, connection string) crewletaiv1alpha1.ModuleSeatStatus {
	for _, m := range seat.Status.Integrations.Modules {
		if m.Connection == connection {
			return m
		}
	}
	return crewletaiv1alpha1.ModuleSeatStatus{Connection: connection}
}

// signInAt settles one seat's credentials at one connection. again is how soon
// to look once more, zero for the reconcile's own interval.
func (run *configRun) signInAt(
	ctx context.Context, eng *engine.Client, p *part, group []render.SeatSecret, last *crewletaiv1alpha1.ModuleSeatStatus,
	kept map[string]string, secrets map[string]*corev1.Secret,
) (s signIn, again time.Duration) {
	seat := p.obj.(*crewletaiv1alpha1.Seat)
	s.status = *last

	values := map[string][]byte{}
	versions := sha256.New()
	refused := ""
	for i := range group {
		g := &group[i]
		secret, ok := secrets[g.Key.Name]
		if !ok {
			secret = &corev1.Secret{}
			err := run.APIReader.Get(ctx, types.NamespacedName{Namespace: g.Key.Namespace, Name: g.Key.Name}, secret)
			if err != nil && !apierrors.IsNotFound(err) {
				s.waiting = fmt.Sprintf("Secret %s could not be read.", g.Key.Name)
				logf.FromContext(ctx).Error(err, "Failed to read a Secret a Seat signs in with", "seat", seat.Name)
				return s, engineRetryInterval
			}
			if err != nil {
				secret = nil
			}
			secrets[g.Key.Name] = secret
		}
		if secret == nil {
			s.unread = fmt.Sprintf("%s: Secret %s does not exist.", g.Field, g.Key.Name)
			return s, 0
		}
		value, held := secret.Data[g.Key.Key]
		if !held {
			s.unread = fmt.Sprintf("%s: Secret %s has no key %s.", g.Field, g.Key.Name, g.Key.Key)
			return s, 0
		}
		if refused == "" {
			refused = unusable(g, value)
		}
		values[g.Setting] = value
		_, _ = fmt.Fprintf(versions, "%q %q %q %q %q\n", g.Setting, g.Key.Name, g.Key.Key, secret.UID, secret.ResourceVersion)
	}
	observed := hex.EncodeToString(versions.Sum(nil))
	now := metav1.NewTime(run.clock())
	answered := crewletaiv1alpha1.ModuleSeatStatus{
		Connection: last.Connection, Observed: observed, ObservedGeneration: seat.Generation, AskedAt: &now,
	}
	if refused != "" {
		answered.Reason, answered.Message = crewletaiv1alpha1.ReasonCredentialRefused, refused
		if last.Observed == observed && last.Message == refused {
			// Said already: a new time alone would be a write per reconcile.
			answered.AskedAt = last.AskedAt
		}
		s.status = answered
		return s, 0
	}
	if stands, left := run.signInStands(last, observed, seat.Generation, kept); stands {
		return s, left
	}

	names, err := eng.SaveSeatCredentials(ctx, last.Connection, group[0].Handle, values)
	var answer *engine.APIError
	switch {
	case errors.Is(err, engine.ErrOutOfTime):
		// Whether or not the engine took them meanwhile: the next look hands
		// them over again.
		s.left = true
		return s, engineRetryInterval
	case err == nil:
		slices.Sort(names)
		answered.StoredAs = names
	case errors.As(err, &answer) && answer.StatusCode == http.StatusBadGateway && answer.Code == engine.CodeInvalidInput:
		answered.Reason, answered.Message = crewletaiv1alpha1.ReasonAppUnanswered, bounded(ended(answer.Message))
	case errors.As(err, &answer) && (answer.StatusCode == http.StatusBadRequest || answer.Code == engine.CodeInvalidInput):
		answered.Reason, answered.Message = crewletaiv1alpha1.ReasonCredentialRefused, bounded(ended(answer.Message))
	default:
		// Not about the credential: the engine did not answer, or does not
		// run the connection yet.
		s.waiting = ended("The engine did not take the credentials: " + err.Error())
		return s, engineRetryInterval
	}
	s.status = answered
	if answered.Reason != "" {
		recordEvent(run.Recorder, seat, corev1.EventTypeWarning, answered.Reason, "SignIn", "%s: %s", s.status.Connection, answered.Message)
		return s, signInRetry(answered.Reason)
	}
	return s, 0
}

// unusable says why value can't be handed over for g, empty when it can.
func unusable(g *render.SeatSecret, value []byte) string {
	where := fmt.Sprintf("%s: key %s of Secret %s ", g.Field, g.Key.Key, g.Key.Name)
	switch {
	case strings.TrimSpace(string(value)) == "":
		return where + "holds nothing."
	case len(value) > secretsync.MaxValueBytes:
		return where + fmt.Sprintf("holds more than the %d bytes the engine keeps.", secretsync.MaxValueBytes)
	case !utf8.Valid(value):
		return where + "is not text."
	case render.WholeReference(string(value)):
		// The engine would send the app whatever it keeps under that name.
		return where + "holds a ${NAME} reference, which would hand the app another credential: put the credential itself there."
	}
	return ""
}

// signInStands reports whether the engine's last answer still holds, and for
// how much longer; zero is until something changes.
func (run *configRun) signInStands(
	last *crewletaiv1alpha1.ModuleSeatStatus, observed string, generation int64, kept map[string]string,
) (bool, time.Duration) {
	if last.Observed != observed {
		return false, 0
	}
	if last.Reason != "" {
		// Another level or scope can make the engine take what it refused.
		if last.ObservedGeneration != generation || last.AskedAt == nil {
			return false, 0
		}
		left := signInRetry(last.Reason) - run.clock().Sub(last.AskedAt.Time)
		return left > 0, max(left, 0)
	}
	// Taken, and kept as the operator gave it: not deleted since, nor
	// replaced by anybody else.
	return len(last.StoredAs) > 0 && !slices.ContainsFunc(last.StoredAs, func(name string) bool {
		return kept[name] != engine.TokenLogin(render.TokenOperator)
	}), 0
}

// decideSignIns sets a Seat's SignedIn condition and what its status says of
// each connected module it gives a credential, whose last answers were modules.
// A reconcile that read none leaves both as they were.
func (run *configRun) decideSignIns(p *part, seat *crewletaiv1alpha1.Seat, modules []crewletaiv1alpha1.ModuleSeatStatus) {
	if !run.signInsRead {
		seat.Status.Integrations.Modules = modules
		return
	}
	for i := range p.signIns {
		s := &p.signIns[i]
		if s.status.Observed != "" {
			seat.Status.Integrations.Modules = append(seat.Status.Integrations.Modules, s.status)
		}
	}
	run.setSignedIn(p, seat)
}

// setSignedIn sets a Seat's SignedIn condition from what the reconcile found, or
// leaves it as it was where that is not all of it: the condition is about every
// credential of the Seat. A Seat that has none yet is told that they wait, since
// having none says that it gives no credential.
func (run *configRun) setSignedIn(p *part, seat *crewletaiv1alpha1.Seat) {
	if len(p.signIns) == 0 {
		meta.RemoveStatusCondition(&seat.Status.Conditions, crewletaiv1alpha1.ConditionSignedIn)
		return
	}
	if slices.ContainsFunc(p.signIns, func(s signIn) bool { return s.left }) &&
		meta.FindStatusCondition(seat.Status.Conditions, crewletaiv1alpha1.ConditionSignedIn) != nil {
		return
	}
	var failed, waiting, taken []string
	reason := ""
	for i := range p.signIns {
		s := &p.signIns[i]
		switch {
		case s.left:
			waiting = append(waiting, s.status.Connection+": The operator's look at the engine ended before it had an answer about them.")
		case s.unread != "":
			reason = cmp.Or(reason, crewletaiv1alpha1.ReasonSecretNotFound)
			failed = append(failed, s.status.Connection+": "+s.unread)
		case s.waiting != "":
			waiting = append(waiting, s.status.Connection+": "+s.waiting)
		case s.status.Reason != "":
			reason = cmp.Or(reason, s.status.Reason)
			failed = append(failed, s.status.Connection+": "+s.status.Message)
		default:
			taken = append(taken, s.status.Connection)
		}
	}
	condition := metav1.Condition{
		Type: crewletaiv1alpha1.ConditionSignedIn, ObservedGeneration: seat.Generation,
		Status: metav1.ConditionTrue, Reason: crewletaiv1alpha1.ReasonCredentialsTaken,
		Message: ended("The engine keeps the seat's credentials for " + strings.Join(taken, ", ")),
	}
	switch {
	case len(failed) > 0:
		condition.Status, condition.Reason, condition.Message = metav1.ConditionFalse, reason, strings.Join(failed, " ")
	case len(waiting) > 0:
		condition.Status, condition.Reason = metav1.ConditionUnknown, crewletaiv1alpha1.ReasonCredentialsWaiting
		condition.Message = strings.Join(waiting, " ")
	}
	condition.Message = bounded(condition.Message)
	meta.SetStatusCondition(&seat.Status.Conditions, condition)
}
