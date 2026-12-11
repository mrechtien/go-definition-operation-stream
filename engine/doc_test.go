package engine_test

import (
	"context"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/engine"
	"github.com/mrechtien/go-defops/op"
	"github.com/mrechtien/go-defops/ops"
	"github.com/mrechtien/go-defops/stream"
)

// TestStepDocs checks that a failure tells what the comments say about the
// step: those right above it, and those of the nearest block around it
// that has some.
func TestStepDocs(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"its own", "values: 1\n# a step\nexec: exit 3", `line 3: exec: command "exit 3": exit status 3 (# a step)`},
		{"several lines", "values: 1\n# a step\n# of two lines\nexec: exit 3", "(# a step of two lines)"},
		{"and its block's", "values: 1\n# rotate\npeek\n    map: it\n    # move .1\n    exec: exit 3", "exit status 3 (# move .1; in line 3: # rotate)"},
		{"the block's alone", "values: 1\n# rotate\npeek\n    exec: exit 3", "exit status 3 (in line 3: # rotate)"},
		{"the nearest block with one", "values: 1\n# outer\npeek\n    peek\n        exec: exit 3", "exit status 3 (in line 3: # outer)"},
		{"a sub-chain's parent", "# the numbers\nvalues: 1\n    exec: exit 3", "exit status 3 (in line 2: # the numbers)"},
		{"a case and its switch", "values: 1\n# choose\nswitch\n    # the ones\n    case: it == 1\n        exec: exit 3", "exit status 3 (in line 5: # the ones)"},
		{"a switch around a case without one", "values: 1\n# choose\nswitch\n    case: it == 1\n        exec: exit 3", "exit status 3 (in line 3: # choose)"},
		{"a declared operation's", "ops:\n    # copy it\n    copy: f\n        exec: exit 3\nvalues: 1\n# not this\nops.copy: f = it", "line 4: exec: command \"exit 3\": exit status 3 (in line 3: # copy it)"},
		{"peek's line", "values: 1\n# make the folder\npeek: exec: exit 3", "line 3: exec: command \"exit 3\": exit status 3 (# make the folder)"},
		{"a param's operation line", "values: 1\n# check it\nassert: predicate = exec: exit 3; message = \"m\"", "(# check it)"},
		{"a list over lines", "values: 1\n# the list\nmap: [\n    nope,\n]", "(# the list)"},
		{"at compile time", "values: 1\n# a map\nmap: nope", `line 3: map: "nope": unknown name "nope": use it, ctx.<name> or def.<name> (# a map)`},
		{"a case's expression", "values: 1\n# choose\nswitch\n    # the big ones\n    case: nope", "case: \"nope\": unknown name \"nope\": use it, ctx.<name> or def.<name> (# the big ones; in line 3: # choose)"},
	}
	for _, c := range cases {
		err := runErr(t, c.src)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want %q", c.name, err, c.want)
		}
	}

	// no description: what is not one
	for name, src := range map[string]string{
		"none":                 "values: 1\nexec: exit 3",
		"a blank line between": "values: 1\n# far away\n\nexec: exit 3",
		"steps commented out":  "values: 1\n# map: it\n# count\n# - x\n# ops.f\nexec: exit 3",
		"only the def: above":  "def:\n    # about n\n    n=1\nexec: exit 3",
	} {
		err := runErr(t, src)
		if err == nil || strings.Contains(err.Error(), "(") && strings.Contains(err.Error(), "#") {
			t.Errorf("%s: got %v, want no description", name, err)
		}
	}
	// a description that names an operation in words stays one
	if err := runErr(t, "values: 1\n# sort the newest first\nexec: exit 3"); err == nil || !strings.Contains(err.Error(), "(# sort the newest first)") {
		t.Errorf("words: %v", err)
	}
	// it says it once, not again for the block that holds the step
	err := runErr(t, "values: 1\n# outer\npeek\n    # inner\n    map: nope")
	if err == nil || strings.Count(err.Error(), "# outer") != 1 || strings.Count(err.Error(), "# inner") != 1 {
		t.Errorf("once: %v", err)
	}
}

// runErr loads and runs src, and returns the error.
func runErr(t *testing.T, src string) error {
	t.Helper()
	p, err := engine.New(ops.Registry(), op.Env{}).Load(src)
	if err != nil {
		return err
	}
	s, err := p.Stream(nil)
	if err != nil {
		return err
	}
	_, err = stream.Collect(context.Background(), s)
	return err
}
