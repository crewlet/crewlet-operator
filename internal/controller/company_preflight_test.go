package controller

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/engine"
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

// The preflight's Secret holds the crewlet.yaml and the company document, and
// the API server refuses one over corev1.MaxSecretSize, all its values together.
//
// Mutation: hold the document alone to that size, or as the engine sent it and
// not as it is written, and one of these fails.
var _ = Describe("A preflight's company document", func() {
	config := []byte("node:\n  id: nimbus-data-0\n")
	const open, end = `{"name":"Nimbus","mission":"`, `"}`
	// of is a document of size bytes as the preflight writes it, whose mission is
	// text, each written as wide bytes, filled up with one-byte letters.
	of := func(size int, text string, wide int) string {
		room := size - len(open) - len(end)
		return open + strings.Repeat(text, room/wide) + strings.Repeat("a", room%wide) + end
	}
	room := corev1.MaxSecretSize - len(config)

	DescribeTable("is checked where it fits into one Secret with the crewlet.yaml",
		func(document string, fits bool) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("ETag", `"r1"`)
				_, _ = w.Write([]byte(document))
			}))
			DeferCleanup(server.Close)
			ns := &corev1.Namespace{GenerateName: "preflight-"}
			Expect(k8sClient.Create(ctx, ns)).To(Succeed())
			company := &crewletaiv1alpha1.Company{Namespace: ns.Name, Name: companyName, Spec: crewletaiv1alpha1.CompanySpec{
				CompanyName: companyDisplayName, EngineClassName: ns.Name}}
			Expect(k8sClient.Create(ctx, company)).To(Succeed())
			r := newReconciler()
			r.Engines = fixedEngine{client: engine.New(server.URL, "token")}

			Expect(r.startPreflight(ctx, company, &crewletaiv1alpha1.EngineClass{}, "nimbus-preflight-1", engineImageV110, config)).To(Succeed())

			secret, job := &corev1.Secret{}, &batchv1.Job{}
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: preflightSecretName(company)}, secret)).To(Succeed())
			Expect(k8sClient.Get(ctx, client.ObjectKey{Namespace: ns.Name, Name: "nimbus-preflight-1"}, job)).To(Succeed())
			Expect(secret.Data).To(HaveKeyWithValue(configFile, config))
			args := job.Spec.Template.Spec.Containers[0].Args
			if !fits {
				Expect(secret.Data).To(HaveLen(1), "the document is in the Secret")
				Expect(args).NotTo(ContainElement("-company"))
				return
			}
			Expect(len(secret.Data[preflightDocument])+len(config)).To(Equal(corev1.MaxSecretSize), "the Secret is not full; the test proves nothing")
			Expect(args).To(ContainElements("-company", preflightDir+"/"+preflightDocument))
		},
		Entry("the largest", of(room, "a", 1), true),
		Entry("one byte more", of(room+1, "a", 1), false),
		Entry("the largest, in letters of two bytes", of(room, "é", 2), true),
		Entry("the largest, in a character written as an escape", of(room, "\u007f", 6), true),
		Entry("one byte more, in that character", of(room+1, "\u007f", 6), false),
	)
})
