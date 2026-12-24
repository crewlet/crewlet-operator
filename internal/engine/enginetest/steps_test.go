package enginetest

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

const startSource = `package engine

func (e *Engine) start(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if err := kv.Open(ctx, e.js); err != nil { // the store
		e.backends.Close(ctx)
		return e.abandon(ctx, err)
	}
	e.size(1)
	e.listen(ctx)
	log.InfoContext(ctx, "recovered", "node", e.id)
	e.serve(ctx)
	return nil
}
`

// TestStepsListsWhatAFunctionCanWaitFor holds Steps to the calls that take the
// context, in order and up to the line named: a step more or one moved changes
// the list, and a comment or another argument doesn't.
func TestStepsListsWhatAFunctionCanWaitFor(t *testing.T) {
	t.Parallel()
	const name = "(*Engine).start"
	for what, c := range map[string]struct {
		old, now string
		until    string
		want     []string
	}{
		"up to the line":     {"", "", "recovered", []string{"kv.Open", "e.listen"}},
		"the whole function": {"", "", "", []string{"kv.Open", "e.listen", "e.serve"}},
		"a step more": {"\te.size(1)\n", "\te.size(1)\n\te.answer(ctx)\n", "recovered",
			[]string{"kv.Open", "e.answer", "e.listen"}},
		"a comment and an argument": {"kv.Open(ctx, e.js); err != nil { // the store",
			"kv.Open(ctx, e.js, 3); err != nil {", "recovered", []string{"kv.Open", "e.listen"}},
	} {
		src := startSource
		if c.old != "" {
			if src = strings.Replace(src, c.old, c.now, 1); src == startSource {
				t.Fatalf("%s: the source doesn't hold %q", what, c.old)
			}
		}
		got, err := Steps("start.go", []byte(src), name, c.until)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: Steps = (%v, %v), want %v", what, got, err, c.want)
		}
	}

	for _, c := range [][2]string{{"(*Engine).stop", "recovered"}, {name, "gone"}} {
		if got, err := Steps("start.go", []byte(startSource), c[0], c[1]); !errors.Is(err, ErrNoDeclaration) {
			t.Errorf("Steps of %s until %q = (%v, %v), want ErrNoDeclaration", c[0], c[1], got, err)
		}
	}
}
