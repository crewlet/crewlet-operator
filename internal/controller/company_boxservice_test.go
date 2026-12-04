package controller

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"math"
	"math/big"
	"net"
	"net/url"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/boxaccount"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// tokenMinter mints numbered tokens and counts them.
type tokenMinter struct{ minted int }

func (m *tokenMinter) mint() (boxToken, error) {
	m.minted++
	return boxToken{id: fmt.Sprintf("tok%013d", m.minted), value: fmt.Sprintf("value-%d", m.minted)}, nil
}

// digestsOf are the digests an account holds for tokens.
func digestsOf(tokens ...boxToken) map[string]string {
	out := map[string]string{}
	for _, tok := range tokens {
		out[tok.id] = boxaccount.Digest(tok.value)
	}
	return out
}

// never is a service that has reported no token, always one that holds
// every token.
func never(string) bool  { return false }
func always(string) bool { return true }

// TestBoxServiceTokensRotateWithAnOverlap walks a rotation: a first token's
// digest into the account, the engine given it boxServicePropagation later,
// a new token's digest a rotation after that, the engine given it only
// boxServicePropagation later, and the old digest out boxServiceOverlap
// after the engine has it, with each next step timed, of a service that
// reports no token.
//
// Mutations, each red: give the engine the new token at once; remove the old
// digest when the new token reaches the engine.
func TestBoxServiceTokensRotateWithAnOverlap(t *testing.T) {
	var m tokenMinter
	const rotation = 24 * time.Hour
	begin := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ids := func(digests map[string]string) []string { return slices.Sorted(maps.Keys(digests)) }

	var r tokenRotation
	digests, due, err := r.step(nil, begin, rotation, m.mint, never)
	if err != nil {
		t.Fatal(err)
	}
	first := r.next
	if r.active.id != "" || len(digests) != 1 || digests[first.id] != boxaccount.Digest(first.value) {
		t.Fatalf("a first token is not in the account alone, waiting for the service: %+v, digests %v", r, ids(digests))
	}
	if due != boxServiceLoadPoll {
		t.Errorf("a first token's next step is due in %v, want %v", due, boxServiceLoadPoll)
	}
	start := begin.Add(boxServicePropagation)
	digests, due, _ = r.step(digests, start, rotation, m.mint, never)
	if r.active != first || r.next.id != "" {
		t.Fatalf("a first token is not given to the engine %v after its digest: %+v", boxServicePropagation, r)
	}
	if due != rotation {
		t.Errorf("a first token's rotation is due in %v, want %v", due, rotation)
	}

	digests, due, _ = r.step(digests, start.Add(rotation), rotation, m.mint, never)
	next := r.next
	if r.active != first || next.id == "" || len(digests) != 2 {
		t.Fatalf("a due rotation does not add the new token's digest alone: %+v, digests %v", r, ids(digests))
	}
	if due != boxServiceLoadPoll {
		t.Errorf("the service's report is read again in %v, want %v", due, boxServiceLoadPoll)
	}

	digests, _, _ = r.step(digests, start.Add(rotation+boxServicePropagation-time.Second), rotation, m.mint, never)
	if r.active != first {
		t.Errorf("the engine is given the new token before the service has had %v to load it", boxServicePropagation)
	}

	given := start.Add(rotation + boxServicePropagation)
	digests, due, _ = r.step(digests, given, rotation, m.mint, never)
	if r.active != next || r.next.id != "" || len(digests) != 2 {
		t.Fatalf("the new token is not given to the engine with the old digest kept: %+v, digests %v", r, ids(digests))
	}
	if due != boxServiceOverlap {
		t.Errorf("the old digest leaves in %v, want %v", due, boxServiceOverlap)
	}

	digests, due, _ = r.step(digests, given.Add(boxServiceOverlap-time.Second), rotation, m.mint, never)
	if len(digests) != 2 || due != time.Second {
		t.Errorf("the old digest left early, or is not timed to leave: digests %v, due %v", ids(digests), due)
	}
	digests, due, _ = r.step(digests, given.Add(boxServiceOverlap), rotation, m.mint, never)
	if !slices.Equal(ids(digests), []string{next.id}) {
		t.Errorf("the old digest did not leave after the overlap: digests %v", ids(digests))
	}
	if want := given.Add(rotation).Sub(given.Add(boxServiceOverlap)); due != want {
		t.Errorf("the next rotation is due in %v, want %v", due, want)
	}
	if m.minted != 2 {
		t.Errorf("%d tokens were minted for one rotation, want 2", m.minted)
	}

	none := tokenRotation{active: first, activeSince: start}
	_, due, _ = none.step(digestsOf(first), start, 0, m.mint, never)
	if due != 0 {
		t.Errorf("a rotation of none has a step due in %v", due)
	}
	_, _, _ = none.step(digestsOf(none.active), start.Add(1000*rotation), 0, m.mint, never)
	if none.next.id != "" {
		t.Error("a rotation of none rotated a token")
	}
}

// TestANewTokenReachesTheEngineOnceTheServiceHoldsIt holds every new token,
// a first one and a rotation's, to reaching the engine as soon as the
// service reports holding it, and never before, however long it waits.
//
// Mutation: give the engine a first token at once, and it presents a token
// the service has not loaded.
func TestANewTokenReachesTheEngineOnceTheServiceHoldsIt(t *testing.T) {
	var m tokenMinter
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	held := make([]string, 0, 2)
	holds := func(id string) bool { return slices.Contains(held, id) }

	var r tokenRotation
	digests, _, _ := r.step(nil, now, time.Hour, m.mint, holds)
	if r.active.id != "" {
		t.Fatalf("a first token reaches the engine before the service holds it: %+v", r)
	}
	digests, _, _ = r.step(digests, now.Add(10*time.Second), time.Hour, m.mint, holds)
	if r.active.id != "" {
		t.Fatalf("a first token reaches the engine before the service holds it: %+v", r)
	}
	held = append(held, r.next.id)
	first := r.next
	digests, _, _ = r.step(digests, now.Add(20*time.Second), time.Hour, m.mint, holds)
	if r.active != first {
		t.Fatalf("a first token the service holds does not reach the engine: %+v", r)
	}

	digests, _, _ = r.step(digests, now.Add(time.Hour+20*time.Second), time.Hour, m.mint, holds)
	next := r.next
	if next.id == "" || r.active != first {
		t.Fatalf("a due rotation does not wait for the service: %+v", r)
	}
	held = append(held, next.id)
	_, _, _ = r.step(digests, now.Add(time.Hour+25*time.Second), time.Hour, m.mint, holds)
	if r.active != next {
		t.Errorf("a rotation's token the service holds waits for the propagation still: %+v", r)
	}
}

// TestBoxServiceTokensThatLeaveTheAccountAreReplaced holds the operator to
// never giving the engine a token whose digest the account does not hold:
// one removed is replaced, once the service holds the new one, by the next
// token where the account holds it, and a next token whose digest is gone is
// no longer planned.
//
// Mutation: keep the engine's token while its digest is gone, and the first
// case fails.
func TestBoxServiceTokensThatLeaveTheAccountAreReplaced(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var m tokenMinter
	removed := boxToken{id: "removed000000000", value: "leaked"}
	kept := boxToken{id: "kept000000000000", value: "kept"}

	r := tokenRotation{active: removed, activeSince: now.Add(-time.Hour)}
	digests, _, _ := r.step(map[string]string{}, now, 0, m.mint, never)
	if r.next.id == "" || len(digests) != 1 || digests[r.next.id] == "" {
		t.Errorf("a token whose digest left the account has no replacement in the account: %+v, digests %v", r, digests)
	}
	_, _, _ = r.step(digests, now, 0, m.mint, always)
	if r.active == removed || r.active.id == "" || digests[r.active.id] == "" {
		t.Errorf("a token whose digest left the account is not replaced once the service holds another: %+v", r)
	}

	r = tokenRotation{active: removed, activeSince: now.Add(-time.Hour), next: kept, nextSince: now}
	_, _, _ = r.step(digestsOf(kept), now, 0, m.mint, always)
	if r.active != kept || r.next.id != "" {
		t.Errorf("a token whose digest left the account is not replaced by the next one it holds: %+v", r)
	}

	r = tokenRotation{active: kept, activeSince: now.Add(-time.Hour), next: removed, nextSince: now}
	_, _, _ = r.step(digestsOf(kept), now, 0, m.mint, always)
	if r.next.id != "" || r.active != kept {
		t.Errorf("a next token whose digest left the account is still planned: %+v", r)
	}

	r = tokenRotation{active: boxToken{id: kept.id, value: "another value"}, activeSince: now.Add(-time.Hour)}
	_, _, _ = r.step(digestsOf(kept), now, 0, m.mint, always)
	if r.active.id == kept.id {
		t.Errorf("a token whose value is not the one the account holds the digest of is kept: %+v", r)
	}

	r = tokenRotation{active: kept}
	_, due, _ := r.step(digestsOf(kept), now, time.Hour, m.mint, never)
	if r.active != kept || !r.activeSince.Equal(now) || due != time.Hour {
		t.Errorf("a token whose record lost its time is not kept and aged from now: %+v, due %v", r, due)
	}
}

// TestBoxServiceRecordReadsBackWhatItWrites holds the two Secrets' record of a
// rotation to a round trip, unset times left out.
func TestBoxServiceRecordReadsBackWhatItWrites(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, want := range []tokenRotation{
		{active: boxToken{"a", "va"}, activeSince: now},
		{active: boxToken{"a", "va"}, activeSince: now, retiringSince: now.Add(time.Minute)},
		{active: boxToken{"a", "va"}, activeSince: now, next: boxToken{"b", "vb"}, nextSince: now.Add(time.Hour)},
	} {
		token := &corev1.Secret{
			Annotations: map[string]string{boxServiceTokenIDAnno: want.active.id},
			Data:        map[string][]byte{render.BoxServiceTokenKey: []byte(want.active.value)},
		}
		if want.next.id != "" {
			token.Annotations[boxServiceNextTokenIDAno] = want.next.id
			token.Data[boxServiceNextKey] = []byte(want.next.value)
		}
		annotations := want.annotations()
		account := &corev1.Secret{Annotations: annotations}
		if got := rotationOf(token, account); got != want {
			t.Errorf("%v reads back as %+v, want %+v", annotations, got, want)
		}
		for name, value := range annotations {
			if value == "" {
				t.Errorf("%s is written empty", name)
			}
		}
	}
}

// verifyLeaf verifies the leaf certificate der against the authorities in
// trusted as of at, for name where it is not "".
func verifyLeaf(trusted, der []byte, name string, at time.Time) error {
	block, _ := pem.Decode(der)
	if block != nil {
		der = block.Bytes
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(trusted) {
		return errors.New("no authority to trust")
	}
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots, CurrentTime: at,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}

// TestABoxServiceCertificateIsIssuedForItsNameAlone holds the service's
// certificate to its name: issued by an authority of its own, kept while it
// names the host and lapses no sooner than a month, issued again by the same
// authority after that, with a new authority for another host; and the
// authority to vouching for no other name, IP address, URI or mailbox, since
// every engine of the class trusts it.
//
// Mutation: drop the authority's exclusions, and a certificate it signs for
// an IP address verifies.
func TestABoxServiceCertificateIsIssuedForItsNameAlone(t *testing.T) {
	const host = "crewlet-sandboxd.crewlet-sandboxd.svc"
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	cas, err := rotateBoxServiceAuthorities(nil, boxServiceNames(host), now)
	if err != nil {
		t.Fatal(err)
	}
	first, err := issueBoxServiceCert(nil, cas, host, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := first[caKeyKey]; ok {
		t.Error("the service's TLS data holds the authority's key")
	}
	for _, name := range []string{host, host + ".cluster.local"} {
		if err := verifyLeaf(first[tlsCAKey], first[tlsCertKey], name, now); err != nil {
			t.Errorf("the certificate does not verify for %s: %v", name, err)
		}
	}
	leaf, _ := parseCert(first[tlsCertKey])
	if got := leaf.NotAfter.Sub(now); got != boxServiceCertValidity {
		t.Errorf("the certificate is valid for %s, want %s", got, boxServiceCertValidity)
	}

	later := now.Add(50 * 24 * time.Hour)
	if again, _ := issueBoxServiceCert(first, cas, host, later); !bytes.Equal(again[tlsCertKey], first[tlsCertKey]) {
		t.Error("a certificate good for more than a month was issued again")
	}
	renewedAt := now.Add(65 * 24 * time.Hour)
	if kept, _ := rotateBoxServiceAuthorities(cas, boxServiceNames(host), renewedAt); !maps.EqualFunc(kept, cas, bytes.Equal) {
		t.Error("an authority with most of its two years left was replaced")
	}
	renewed, _ := issueBoxServiceCert(first, cas, host, renewedAt)
	if bytes.Equal(renewed[tlsCertKey], first[tlsCertKey]) || !bytes.Equal(renewed[tlsCAKey], first[tlsCAKey]) {
		t.Error("a certificate within a month of lapsing was not issued again by the same authority")
	}
	moved, _ := rotateBoxServiceAuthorities(cas, boxServiceNames("other.crewlet-sandboxd.svc"), now)
	if bytes.Equal(moved[caCertKey], cas[caCertKey]) {
		t.Error("an authority for one host was kept for another")
	}

	ca, _ := parseCert(cas[caCertKey])
	caKey, _ := parseKey(cas[caKeyKey])
	for name, template := range map[string]*x509.Certificate{
		"another DNS name": {DNSNames: []string{"api.example.com"}},
		"an IP address":    {IPAddresses: []net.IP{net.ParseIP("10.0.0.1")}},
		"an IPv6 address":  {IPAddresses: []net.IP{net.ParseIP("fd00::1")}},
		"its name and an IP address": {DNSNames: []string{host},
			IPAddresses: []net.IP{net.ParseIP("192.168.1.10")}},
		"a URI":     {URIs: []*url.URL{{Scheme: "spiffe", Host: "cluster.local", Path: "/ns/x/sa/y"}}},
		"a mailbox": {EmailAddresses: []string{"ops@example.com"}},
	} {
		key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		template.SerialNumber = big.NewInt(7)
		template.NotBefore, template.NotAfter = now.Add(-time.Hour), now.Add(time.Hour)
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		forged, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		if err := verifyLeaf(first[tlsCAKey], forged, "", now); err == nil {
			t.Errorf("the service's authority vouches for %s", name)
		}
	}
}

// TestABoxServiceAuthorityHandsOverAheadOfItsEnd walks an authority to its
// end: the next one is made half a year ahead and given to the engines
// beside it, while the current one still issues, and issues once the current
// one cannot cover a whole certificate, so every certificate the service is
// given verifies against the authorities the engines were given before it.
//
// Mutation: make the next authority only once the current one cannot issue,
// and the engines' authorities from before the switch refuse the service's
// new certificate.
func TestABoxServiceAuthorityHandsOverAheadOfItsEnd(t *testing.T) {
	const host = "crewlet-sandboxd.crewlet-sandboxd.svc"
	names := boxServiceNames(host)
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	cas, err := rotateBoxServiceAuthorities(nil, names, start)
	if err != nil {
		t.Fatal(err)
	}
	tls, err := issueBoxServiceCert(nil, cas, host, start)
	if err != nil {
		t.Fatal(err)
	}
	given := tls[tlsCAKey]
	first, _ := parseCert(cas[caCertKey])
	sawNext, switched := false, false
	// A reconcile every week for three years: every authority's end and the
	// next one's middle.
	for at := start; at.Before(start.Add(3 * 365 * 24 * time.Hour)); at = at.Add(7 * 24 * time.Hour) {
		cas, err = rotateBoxServiceAuthorities(cas, names, at)
		if err != nil {
			t.Fatal(err)
		}
		tls, err = issueBoxServiceCert(tls, cas, host, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := verifyLeaf(given, tls[tlsCertKey], host, at); err != nil {
			t.Fatalf("at %s the service's certificate does not verify against what the engines were given: %v",
				at.Format(time.DateOnly), err)
		}
		if err := verifyLeaf(tls[tlsCAKey], tls[tlsCertKey], host, at); err != nil {
			t.Fatalf("at %s the service's certificate does not verify against its own authorities: %v",
				at.Format(time.DateOnly), err)
		}
		sawNext = sawNext || len(cas[nextCertKey]) > 0
		if issuing, _ := parseCert(cas[caCertKey]); !issuing.Equal(first) {
			switched = true
		}
		// The engines roll to read new authorities within the week.
		given = tls[tlsCAKey]
	}
	if !sawNext || !switched {
		t.Errorf("in three years a next authority was made %v and took over %v, want both", sawNext, switched)
	}
}

// TestABoxServiceReportIsCopiedWithinTheStatusBounds holds the counts copied
// from the service's report to what the status fields admit: a negative
// count is 0 and one past an int32 is the most an int32 holds, so a report
// the service got wrong never fails the write of the Company's status.
//
// Mutation: copy the counts as the report holds them, and boxes is -3 and
// paused wraps to a negative int32.
func TestABoxServiceReportIsCopiedWithinTheStatusBounds(t *testing.T) {
	c := &crewletaiv1alpha1.Company{}
	class := &crewletaiv1alpha1.EngineClass{Spec: crewletaiv1alpha1.EngineClassSpec{
		BoxService: crewletaiv1alpha1.BoxServiceSettings{Namespace: "box-service", ServiceName: "box-runner"},
	}}
	report := &boxaccount.Report{ReportedAt: time.Now(), Boxes: -3, Paused: math.MaxInt32 + 7, MaxBoxes: -1,
		BoxesMade: -9, AtCapacity: 4, BoxSeconds: math.MaxInt64}
	reportBoxService(c, class, types.NamespacedName{Namespace: "box-service", Name: "co.atlas"}, "", report, true)
	got := c.Status.BoxService
	for field, v := range map[string]struct{ got, want int64 }{
		"Boxes":      {int64(*got.Boxes), 0},
		"Paused":     {int64(*got.Paused), math.MaxInt32},
		"MaxBoxes":   {int64(*got.MaxBoxes), 0},
		"BoxesMade":  {*got.BoxesMade, 0},
		"AtCapacity": {*got.AtCapacity, 4},
		"BoxSeconds": {*got.BoxSeconds, math.MaxInt64},
	} {
		if v.got != v.want {
			t.Errorf("status.boxService's %s is %d, want %d", field, v.got, v.want)
		}
	}
}

// TestABoxServiceAuthorityStaysTrustedARenewalPeriodPastItsHandOver walks an
// authority past its hand-over: an engine that restarts on the new
// authorities still trusts the certificate the service serves until it
// reads the one issued with them, and the authority handed over from leaves
// the engines' trust a renewal period later, its key never kept.
//
// Mutation: give the engines the issuing and next authorities alone, and at
// the hand-over the certificate the service still serves does not verify.
func TestABoxServiceAuthorityStaysTrustedARenewalPeriodPastItsHandOver(t *testing.T) {
	const host = "crewlet-sandboxd.crewlet-sandboxd.svc"
	names := boxServiceNames(host)
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	cas, err := rotateBoxServiceAuthorities(nil, names, start)
	if err != nil {
		t.Fatal(err)
	}
	tls, err := issueBoxServiceCert(nil, cas, host, start)
	if err != nil {
		t.Fatal(err)
	}
	first := slices.Clone(cas[caCertKey])
	var handedOver time.Time
	for at := start; at.Before(start.Add(3 * 365 * 24 * time.Hour)); at = at.Add(24 * time.Hour) {
		served := tls[tlsCertKey]
		if cas, err = rotateBoxServiceAuthorities(cas, names, at); err != nil {
			t.Fatal(err)
		}
		if tls, err = issueBoxServiceCert(tls, cas, host, at); err != nil {
			t.Fatal(err)
		}
		if err := verifyLeaf(tls[tlsCAKey], served, host, at); err != nil {
			t.Fatalf("at %s an engine restarted on the new authorities refuses the certificate the service still serves: %v",
				at.Format(time.DateOnly), err)
		}
		if _, ok := cas["previous.key"]; ok {
			t.Fatal("the authority handed over from keeps its key")
		}
		trustsFirst := bytes.Contains(tls[tlsCAKey], first)
		if handedOver.IsZero() && !bytes.Equal(cas[caCertKey], first) {
			handedOver = at
		}
		switch {
		case handedOver.IsZero() && !trustsFirst:
			t.Fatalf("at %s the engines no longer trust the issuing authority", at.Format(time.DateOnly))
		case !handedOver.IsZero() && at.Before(handedOver.Add(boxServiceCertRenew)) && !trustsFirst:
			t.Fatalf("at %s, %s after the hand-over, the engines no longer trust the authority handed over from",
				at.Format(time.DateOnly), at.Sub(handedOver))
		case !handedOver.IsZero() && !at.Before(handedOver.Add(boxServiceCertRenew)) && trustsFirst:
			t.Fatalf("at %s, %s after the hand-over, the engines still trust the authority handed over from",
				at.Format(time.DateOnly), at.Sub(handedOver))
		}
	}
	if handedOver.IsZero() {
		t.Error("in three years the first authority never handed over")
	}
}
