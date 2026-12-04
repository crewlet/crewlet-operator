package controller

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"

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

// TestBoxServiceTokensRotateWithAnOverlap walks a rotation: a first token at
// once, a new token's digest into the account a rotation later, the engine
// given it only boxServicePropagation after that, and the old digest out
// boxServiceOverlap after the engine has it, with each next step timed.
//
// Mutations, each red: give the engine the new token at once; remove the old
// digest when the new token reaches the engine.
func TestBoxServiceTokensRotateWithAnOverlap(t *testing.T) {
	var m tokenMinter
	const rotation = 24 * time.Hour
	start := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	ids := func(digests map[string]string) []string { return slices.Sorted(maps.Keys(digests)) }

	var r tokenRotation
	digests, due, err := r.step(nil, start, rotation, m.mint)
	if err != nil {
		t.Fatal(err)
	}
	first := r.active
	if len(digests) != 1 || digests[first.id] != boxaccount.Digest(first.value) {
		t.Fatalf("a first token is not given at once with its digest: %+v, digests %v", r, ids(digests))
	}
	if due != rotation {
		t.Errorf("a first token's rotation is due in %v, want %v", due, rotation)
	}

	digests, due, _ = r.step(digests, start.Add(rotation), rotation, m.mint)
	next := r.next
	if r.active != first || next.id == "" || len(digests) != 2 {
		t.Fatalf("a due rotation does not add the new token's digest alone: %+v, digests %v", r, ids(digests))
	}
	if due != boxServicePropagation {
		t.Errorf("the new token is given to the engine in %v, want %v", due, boxServicePropagation)
	}

	digests, _, _ = r.step(digests, start.Add(rotation+boxServicePropagation-time.Second), rotation, m.mint)
	if r.active != first {
		t.Errorf("the engine is given the new token before the service has had %v to load it", boxServicePropagation)
	}

	given := start.Add(rotation + boxServicePropagation)
	digests, due, _ = r.step(digests, given, rotation, m.mint)
	if r.active != next || r.next.id != "" || len(digests) != 2 {
		t.Fatalf("the new token is not given to the engine with the old digest kept: %+v, digests %v", r, ids(digests))
	}
	if due != boxServiceOverlap {
		t.Errorf("the old digest leaves in %v, want %v", due, boxServiceOverlap)
	}

	digests, due, _ = r.step(digests, given.Add(boxServiceOverlap-time.Second), rotation, m.mint)
	if len(digests) != 2 || due != time.Second {
		t.Errorf("the old digest left early, or is not timed to leave: digests %v, due %v", ids(digests), due)
	}
	digests, due, _ = r.step(digests, given.Add(boxServiceOverlap), rotation, m.mint)
	if !slices.Equal(ids(digests), []string{next.id}) {
		t.Errorf("the old digest did not leave after the overlap: digests %v", ids(digests))
	}
	if want := given.Add(rotation).Sub(given.Add(boxServiceOverlap)); due != want {
		t.Errorf("the next rotation is due in %v, want %v", due, want)
	}
	if m.minted != 2 {
		t.Errorf("%d tokens were minted for one rotation, want 2", m.minted)
	}

	var none tokenRotation
	_, due, _ = none.step(nil, start, 0, m.mint)
	if due != 0 {
		t.Errorf("a class that rotates no token has a step due in %v", due)
	}
	_, _, _ = none.step(digestsOf(none.active), start.Add(1000*rotation), 0, m.mint)
	if none.next.id != "" {
		t.Error("a class that rotates no token rotated one")
	}
}

// TestBoxServiceTokensThatLeaveTheAccountAreReplaced holds the operator to
// never giving the engine a token whose digest the account does not hold:
// one removed is replaced at once, by the next token where the account holds
// it, and a next token whose digest is gone is no longer planned.
//
// Mutation: keep the engine's token while its digest is gone, and the first
// case fails.
func TestBoxServiceTokensThatLeaveTheAccountAreReplaced(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var m tokenMinter
	removed := boxToken{id: "removed000000000", value: "leaked"}
	kept := boxToken{id: "kept000000000000", value: "kept"}

	r := tokenRotation{active: removed, activeSince: now.Add(-time.Hour)}
	digests, _, _ := r.step(map[string]string{}, now, 0, m.mint)
	if r.active == removed || r.active.id == "" || len(digests) != 1 || digests[r.active.id] == "" {
		t.Errorf("a token whose digest left the account is not replaced at once: %+v, digests %v", r, digests)
	}

	r = tokenRotation{active: removed, activeSince: now.Add(-time.Hour), next: kept, nextSince: now}
	_, _, _ = r.step(digestsOf(kept), now, 0, m.mint)
	if r.active != kept || r.next.id != "" {
		t.Errorf("a token whose digest left the account is not replaced by the next one it holds: %+v", r)
	}

	r = tokenRotation{active: kept, activeSince: now.Add(-time.Hour), next: removed, nextSince: now}
	_, _, _ = r.step(digestsOf(kept), now, 0, m.mint)
	if r.next.id != "" || r.active != kept {
		t.Errorf("a next token whose digest left the account is still planned: %+v", r)
	}

	r = tokenRotation{active: boxToken{id: kept.id, value: "another value"}, activeSince: now.Add(-time.Hour)}
	_, _, _ = r.step(digestsOf(kept), now, 0, m.mint)
	if r.active.id == kept.id {
		t.Errorf("a token whose value is not the one the account holds the digest of is kept: %+v", r)
	}

	r = tokenRotation{active: kept}
	_, due, _ := r.step(digestsOf(kept), now, time.Hour, m.mint)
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

// TestABoxServiceCertificateIsIssuedForItsNameAlone holds the service's
// certificate to its name: issued with an authority of its own, kept while
// it names the host and lapses no sooner than a month, issued again by the
// same authority after that, with a new authority for another host, and
// an authority that vouches for no other name, since every engine of the
// class trusts it.
//
// Mutation: drop the authority's name constraints, and a certificate it
// signs for another host verifies.
func TestABoxServiceCertificateIsIssuedForItsNameAlone(t *testing.T) {
	const host = "crewlet-sandboxd.crewlet-sandboxd.svc"
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	first, changed, err := issueBoxServiceCert(nil, host, now)
	if err != nil || !changed {
		t.Fatalf("no certificate was issued (%v)", err)
	}
	verify := func(data map[string][]byte, name string, at time.Time) error {
		ca, err := parseCert(data[tlsCAKey])
		if err != nil {
			return err
		}
		leaf, err := parseCert(data[tlsCertKey])
		if err != nil {
			return err
		}
		roots := x509.NewCertPool()
		roots.AddCert(ca)
		_, err = leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: roots, CurrentTime: at})
		return err
	}
	for _, name := range []string{host, host + ".cluster.local"} {
		if err := verify(first, name, now); err != nil {
			t.Errorf("the certificate does not verify for %s: %v", name, err)
		}
	}

	again, changed, _ := issueBoxServiceCert(first, host, now.Add(300*24*time.Hour))
	if changed || !bytes.Equal(again[tlsCertKey], first[tlsCertKey]) {
		t.Error("a certificate good for two more months was issued again")
	}
	renewed, changed, _ := issueBoxServiceCert(first, host, now.Add(340*24*time.Hour))
	if !changed || bytes.Equal(renewed[tlsCertKey], first[tlsCertKey]) || !bytes.Equal(renewed[tlsCAKey], first[tlsCAKey]) {
		t.Error("a certificate within a month of lapsing was not issued again by the same authority")
	}
	moved, _, _ := issueBoxServiceCert(first, "other.crewlet-sandboxd.svc", now)
	if bytes.Equal(moved[tlsCAKey], first[tlsCAKey]) {
		t.Error("an authority for one host was kept for another")
	}

	ca, _ := parseCert(first[tlsCAKey])
	caKey, _ := parseKey(first[caPrivateKey])
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	forged, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(7), DNSNames: []string{"api.example.com"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}, ca, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	other := map[string][]byte{tlsCAKey: first[tlsCAKey],
		tlsCertKey: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: forged})}
	if err := verify(other, "api.example.com", now); err == nil {
		t.Error("the service's authority vouches for a name not its own")
	}
}
