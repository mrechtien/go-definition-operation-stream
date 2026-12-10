package ops_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/ops"
)

func TestAssert(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"true passes the item on", "range: 1..3\nassert: predicate = it > 0; message = \"not positive\"\nmap: it * 10", "10|20|30"},
		{"params on - lines", "values: {\"status\": 200}\nassert:\n    - predicate = it.status == 200\n    - message = \"status {{it.status}}\"\nmap: it.status", "200"},
		{"reads ctx and constants", "def:\n    max=5\nset: ctx.n = 2\nrange: 1..3\nassert: predicate = it + ctx.n <= def.max; message = \"too big\"", "1|2|3"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}

	fails := []struct{ name, src, msg string }{
		{"stops with the message", "range: 1..5\nassert: predicate = it < 3; message = \"{{it}} is too big\"", "line 2: assert: 3 is too big"},
		{"in a sub-chain", "range: 1..2\n    assert: predicate = it == 1; message = \"not one: {{it}}\"", "line 2: assert: not one: 2"},
		{"in a lane", "range: 1..50\nparallel: lanes = 4\n    assert: predicate = it != 30; message = \"hit {{it}}\"", "line 3: assert: hit 30"},
		{"a predicate that is no boolean", "values: 1\nassert: predicate = it; message = \"x\"", "predicate"},
	}
	for _, c := range fails {
		_, err := run(t, ops.Registry(), c.src, nil)
		if err == nil || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.msg)
		}
	}

	_, err := run(t, ops.Registry(), "values: 1\nassert: predicate = false; message = \"never\"", nil)
	if err == nil || !strings.Contains(err.Error(), "would stop every run") {
		t.Errorf("a literal false: %v", err)
	}
	_, err = run(t, ops.Registry(), "values: 1\nassert: predicate = it == 2; message = \"one\"", nil)
	if a, ok := errors.AsType[*ops.AssertionError](err); !ok || a.Message != "one" {
		t.Errorf("the error is an AssertionError: %#v", err)
	}
	for _, src := range []string{
		"values: 1\nassert: predicate = it == 1",
		"values: 1\nassert: message = \"m\"",
		"values: 1\nassert: it == 1",
	} {
		if _, err := run(t, ops.Registry(), src, nil); err == nil {
			t.Errorf("%q: expected an error", src)
		}
	}
}
