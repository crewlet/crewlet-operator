package crd_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	v1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// emailContacts are contacts either side of each line Crewlet draws: an https
// address with a user, without a dotted name, at a port that doesn't exist, on an
// address of the network or with a broken escape, and an email address whose name
// or domain is none, each beside a neighbour that Crewlet takes.
var emailContacts = []string{
	mailHelp, "https://example.com", "https://EXAMPLE.com/Contact", "HTTPS://example.com/contact", "https://example.com?to=us",
	"https://example.com#contact", "https://example.com/a%20b?c=%zz#%C3%BC", "https://example.com/{a}|b\\^\"<>`",
	"http://example.com/contact", "ftp://example.com/contact", "//example.com/contact", "example.com/contact",
	"https://a:b@example.com/contact", "https://a@example.com/contact", "https://intranet/contact", "https:///contact",
	"https://192.0.2.7/contact", "https://[2001:db8::7]/contact", "https://example..com/contact", "https://example.com./contact",
	"https://-a.example.com/", "https://a_b.example.com/", "https://" + strings.Repeat("a", 63) + ".example.com/",
	"https://" + strings.Repeat("a", 64) + ".example.com/", "https://example.com:0/contact", "https://example.com:1/contact",
	"https://example.com:/contact", "https://example.com:08443/contact", "https://example.com:9999/contact",
	"https://example.com:59999/contact", "https://example.com:64999/contact", "https://example.com:65499/contact",
	"https://example.com:65529/contact", "https://example.com:65535/contact", "https://example.com:65536/contact",
	"https://example.com:70000/contact", "https://example.com:443:443/contact", "https://example.com/%zz",
	"https://example.com/#%zz", "https://example.com/a b", "https://example.com/bücher", "https://bücher.example/",
	"https://xn--bcher-kva.example/", "https://example.com/" + strings.Repeat("a", 234), "https://example.com/" + strings.Repeat("a", 235),
	"help@example.com", "Help.Desk+agents@Example.com", "a!#$%&'*+-/=?^_`{|}~b@example.com", "help@example..com",
	"help..desk@example.com", ".help@example.com", "help.@example.com", "help@intranet", "help@192.0.2.7", "@example.com",
	"help@", "a@b@example.com", "\"help desk\"@example.com", "help(desk)@example.com", "help:desk@example.com",
	"mailto:help@example.com", "Help <help@example.com>",
}

// contactsTheEngineAloneRefuses are contacts the API takes, since it holds only
// an address's shape, and Crewlet's dry run refuses, which the Company reports.
var contactsTheEngineAloneRefuses = map[string]string{
	"https://help.internal/contact": "an ending that the public DNS never answers for",
	"help@" + mailDomain:            "an address at the agents' own mail server, which is what doesn't work when somebody needs it",
}

// contactsTheAPIAloneRefuses are contacts Crewlet takes and the API doesn't.
var contactsTheAPIAloneRefuses = map[string]string{
	"https://example.1com/contact": "a last label that starts with a digit, which no name on the internet has",
}

// TestEmailContactsFollowTheEngine holds the API's rule on spec.email.contact to
// the engine every suite runs: a contact that the API takes and Crewlet refuses
// would hold the whole document of its company.
func TestEmailContactsFollowTheEngine(t *testing.T) {
	namespace := newNamespace(t)
	contacts := slices.Clone(emailContacts)
	for _, more := range []map[string]string{contactsTheEngineAloneRefuses, contactsTheAPIAloneRefuses} {
		for contact := range more {
			contacts = append(contacts, contact)
		}
	}
	for i, contact := range contacts {
		t.Run(fmt.Sprintf("%.60q", contact), func(t *testing.T) {
			mail := companyEmail(func(e *v1.CompanyEmail) {
				*e = v1.CompanyEmail{Domain: mailDomain, ServerName: mailServer, Contact: contact}
			})
			c := company(namespace, fmt.Sprintf("m%03d", i))
			mail(c)
			api := admitted(t, k8sClient, c)

			in := probeCompany()
			mail(in.Company)
			in.Class.Spec.Email = &v1.EmailSettings{}
			engine := true
			for _, p := range validateProblems(t, in) {
				if len(p.Segments) != 2 || p.Segments[1].Key != "contact" {
					t.Fatalf("crewlet validate refuses something else than the contact: %+v", p)
				}
				engine = false
			}
			_, engineAlone := contactsTheEngineAloneRefuses[contact]
			_, apiAlone := contactsTheAPIAloneRefuses[contact]
			switch {
			case engineAlone && (!api || engine), apiAlone && (api || !engine):
				t.Errorf("%q is listed as refused by one of the two alone; the API takes it: %v, crewlet validate: %v",
					contact, api, engine)
			case !engineAlone && !apiAlone && api != engine:
				t.Errorf("%q: the API takes it: %v, crewlet validate: %v", contact, api, engine)
			}
		})
	}
}
