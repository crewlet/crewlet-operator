package engine

import (
	"context"
	"net/http"
)

// EmailStatus is whether a company's agents have email at this moment and, if
// not, why, as the engine says it at GET /email/status. What the route answers
// beside it, the DNS entries and the words of a stop, is for the people of the
// company, who read them there.
type EmailStatus struct {
	// Enabled is the switch in the settings the engine runs, and On whether
	// there is email, which says nothing of a server: On, there may be none that
	// takes any yet.
	Enabled bool `json:"enabled"`
	On      bool `json:"on"`
	// Off is every reason why there is none, and Nodes each engine node's part.
	Off   []EmailOff  `json:"off"`
	Nodes []EmailNode `json:"nodes"`
}

// EmailOff is a reason why a company has no email. Said is the reason in the
// engine's own words, Do what to do about it, where it says so.
type EmailOff struct {
	Why  EmailOffWhy `json:"why"`
	Said string      `json:"said"`
	Do   string      `json:"do"`
}

// EmailOffWhy names an EmailOff.
type EmailOffWhy string

// The reasons the operator tells apart: the switch is off, and an
// administrator has stopped the company's email in the engine.
const (
	EmailOffSwitch  EmailOffWhy = "switch"
	EmailOffStopped EmailOffWhy = "stopped"
)

// EmailNode is one engine node's part in the company's email.
type EmailNode struct {
	Node  string        `json:"node"`
	State EmailDoor     `json:"state"`
	Tests []EmailTested `json:"tests"`
}

// EmailDoor is how a node's mail server stands.
type EmailDoor string

// EmailDoorOpen is a mail server that takes email.
const EmailDoorOpen EmailDoor = "open"

// EmailTested is what one test of a mail server found: Said is that, and for a
// no what to do about it, in the engine's own words and nobody else's. A test
// that can't tell may say nothing.
type EmailTested struct {
	Name   string      `json:"name"`
	Answer EmailAnswer `json:"answer"`
	Said   string      `json:"said"`
}

// EmailAnswer is a test's answer: yes, no, or that it can't tell.
type EmailAnswer string

// The answers that keep a mail server from opening: one that is shut opens once
// every test says yes.
const (
	EmailAnswerNo       EmailAnswer = "no"
	EmailAnswerCantTell EmailAnswer = "cant_tell"
)

// Open reports whether a mail server of the company takes email.
func (s *EmailStatus) Open() bool {
	for i := range s.Nodes {
		if s.On && s.Nodes[i].State == EmailDoorOpen {
			return true
		}
	}
	return false
}

// EmailStatus returns whether the company's agents have email, GET
// /email/status, which every engine that has email answers, with it off too.
func (c *Client) EmailStatus(ctx context.Context) (EmailStatus, error) {
	var out EmailStatus
	if err := c.call(ctx, request{method: http.MethodGet, path: "/email/status"}, http.StatusOK, &out); err != nil {
		return EmailStatus{}, err
	}
	return out, nil
}
