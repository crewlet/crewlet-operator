package engine

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"sync"

	"sigs.k8s.io/yaml"
)

// What this client reads of one answer. An answer past any of these is an
// error that names the limit, and nothing of it is used. They are fixed, and
// sized for a company of 4,096 seats, about the largest whose document the
// engine checks within DefaultTimeout.
const (
	// maxHeaderBytes bounds an answer's headers. The engine's own are under
	// 1 KiB.
	maxHeaderBytes = 64 << 10

	// maxAnswerBytes bounds the body of every answer but the two that carry
	// a company document. The largest are the roster, the secret store's
	// listing and a refused document's problems, each a few hundred bytes a
	// seat.
	maxAnswerBytes = 4 << 20

	// maxDocumentBytes bounds the body of an answer that carries a company
	// document. The engine stores a document only where the activation's body
	// that carries it to every node holds it, sealed a third larger, in one
	// value of the coordination store (crewlet's coord.MaxValueBytes,
	// 6,290,346 bytes; a refusal is a *DocumentTooLargeError): about 4.5 MiB
	// of document at most. The margin covers the settings the engine fills in,
	// what a revision's answer says beside its document, and a mask written for
	// every literal credential: "__redacted__" is up to 11 bytes longer than
	// what it stands for, and a document holds at most maxAnswerValues of them.
	maxDocumentBytes = 8 << 20

	// maxAnswerValues bounds how many JSON values an answer holds, each
	// object, array, string, number, boolean and null being one: 64 for each
	// of 4,096 seats, and one for every 18 bytes of the largest document the
	// engine stores. It is sized for one company document unpacked at a time
	// (OneDocument).
	maxAnswerValues = 256 << 10

	// filledValues is the room ApplyConfig leaves under maxAnswerValues for the
	// settings the engine fills in to the document it is sent.
	filledValues = 4 << 10

	// maxListEntries bounds one list of an answer, one object's members, and
	// the invitations read over all their pages: four for each of 4,096
	// seats.
	maxListEntries = 16 << 10

	// maxDocumentReferences bounds the ${NAME} references a company document
	// holds: 16 for each of 4,096 seats.
	maxDocumentReferences = 64 << 10

	// maxAnswerDepth bounds how deep an answer nests. A company document
	// nests as deep as its units do.
	maxAnswerDepth = 1000

	// maxToolAnswerBytes bounds the body of one answer in a tool call's
	// session: a pause's reason is the longest text the engine puts in one,
	// at most MaxPauseReasonRunes characters.
	maxToolAnswerBytes = 64 << 10

	// maxToolRequests bounds the requests of one tool call's session. A call
	// takes five at most: one that asks what the engine speaks, two that start
	// the session, the call, and one that ends the session.
	maxToolRequests = 8
)

// OneDocument is held while a company document is rendered, unpacked or
// compared, since a large one takes many times its size in memory meanwhile: the
// operator works on one at a time, however many Companies it looks at at once.
//
// Only a function that waits for nothing holds it, from its first line to its
// return, and it calls no other that does. Held over a request, an answer still
// being read or a call of the API server, it would have every Company wait for
// one Company's engine. So whoever calls such a function need not know of it. The
// text of a document is read, kept, hashed, copied and held against another's byte
// by byte without it, which takes no more than its size.
var OneDocument sync.Mutex

// limitError is an answer, or a document, past one of the limits.
type limitError struct{ past string }

func (e *limitError) Error() string { return e.past }

func pastLimit(format string, args ...any) error {
	return &limitError{past: fmt.Sprintf(format, args...)}
}

// readAnswer reads body, one answer's, whole, and holds it to the limits before
// anything decodes it. document is whether the answer carries a company
// document, which may be larger than any other.
func readAnswer(body io.Reader, document bool) ([]byte, error) {
	most := int64(maxAnswerBytes)
	if document {
		most = maxDocumentBytes
	}
	data, err := readBody(body, most)
	if err != nil {
		return nil, err
	}
	if err := checkValues(data, maxAnswerValues); err != nil {
		return nil, err
	}
	if document {
		if err := checkReferences(data); err != nil {
			return nil, err
		}
	}
	return data, nil
}

// readBody reads body to its end, and fails where it is larger than most.
func readBody(body io.Reader, most int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, most+1))
	if err != nil {
		return nil, fmt.Errorf("reading it: %w", err)
	}
	if int64(len(data)) > most {
		return nil, pastLimit("it is larger than %d bytes, the most this client reads of one", most)
	}
	return data, nil
}

// checkSent holds document, a whole company document about to be sent, to what
// this client reads back of one, since the operator reads the document the
// engine runs before it sends another: one it could not read, it could not
// replace either. One that is not YAML passes, and the engine says what is
// wrong with it. So does one that is too large to store.
func checkSent(document []byte) error {
	OneDocument.Lock()
	defer OneDocument.Unlock()
	data, notYAML := yaml.YAMLToJSON(document)
	if notYAML == nil {
		if err := checkValues(data, maxAnswerValues-filledValues); err != nil {
			return err
		}
	}
	return checkReferences(document)
}

// checkValues holds an answer to most values, and to maxListEntries and
// maxAnswerDepth. It reads the bytes alone, before anything is decoded.
//
// It counts right for JSON. What is not JSON, such as the page of a proxy, it
// may count wrong, and nothing reads that but for its status.
func checkValues(data []byte, most int) error {
	values := 1
	// entries are the entries so far of each list or object the reading is
	// inside, the innermost last.
	var entries []int
	opened := false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch c {
		case ' ', '\t', '\r', '\n':
			continue
		case ']', '}':
			opened = false
			if len(entries) > 0 {
				entries = entries[:len(entries)-1]
			}
			continue
		}
		if opened || c == ',' && len(entries) > 0 {
			// The first entry of a list or an object, or the next one.
			opened = false
			values++
			entries[len(entries)-1]++
			switch {
			case values > most:
				return pastLimit("it holds more than %d JSON values, the most this client reads of one", most)
			case entries[len(entries)-1] > maxListEntries:
				return pastLimit("it holds a list or an object of more than %d entries, the most this client reads in one",
					maxListEntries)
			}
		}
		switch c {
		case '[', '{':
			if len(entries) == maxAnswerDepth {
				return pastLimit("it nests deeper than %d levels, the most this client reads", maxAnswerDepth)
			}
			entries = append(entries, 0)
			opened = true
		case '"':
			i = stringEnd(data, i)
		}
	}
	return nil
}

// checkReferences holds an answer that carries a company document to
// maxDocumentReferences.
func checkReferences(data []byte) error {
	if bytes.Count(data, []byte("${")) > maxDocumentReferences {
		return pastLimit("it holds more than %d ${NAME} references, the most this client reads in one document",
			maxDocumentReferences)
	}
	return nil
}

// stringEnd is the index of the quote that ends the JSON string starting at
// data[start], or the last index of data where none does.
func stringEnd(data []byte, start int) int {
	for i := start + 1; i < len(data); i++ {
		switch data[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return len(data) - 1
}

// readToolAnswer reads the body of resp, an answer in a tool call's session,
// whole, holding it to maxToolAnswerBytes, and gives resp what it read. The MCP
// client reads an answer in a way of its own for each status and content type,
// so the limit is kept here, before any of them.
func readToolAnswer(resp *http.Response) error {
	data, err := readBody(resp.Body, maxToolAnswerBytes)
	_ = resp.Body.Close()
	if err != nil {
		return fmt.Errorf("the engine's %d answer: %w", resp.StatusCode, err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return nil
}
