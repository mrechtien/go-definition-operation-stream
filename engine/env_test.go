package engine_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/engine"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/ops"
)

// TestEnvDefaults checks that a constant read from an environment variable
// takes its default when the variable is unset or empty.
func TestEnvDefaults(t *testing.T) {
	env := map[string]string{"PORT": "9000", "EMPTY": ""}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	src := "def:\n    port=${PORT:8080}\n    host=${HOST:\"localhost\"}\n    big=${BIG:1,000}\n    empty=${EMPTY:7}\n    plain=$PORT\nvalues: 1"
	p, err := engine.New(ops.Registry(), op.Env{LookupEnv: lookup}).Load(src)
	if err != nil {
		t.Fatal(err)
	}
	defs, err := p.Defs(context.Background(), nil)
	want := map[string]any{"port": 9000, "host": "localhost", "big": 1000, "empty": 7, "plain": 9000}
	if err != nil || !reflect.DeepEqual(defs, want) {
		t.Errorf("got %v, %v; want %v", defs, err, want)
	}

	p, err = engine.New(ops.Registry(), op.Env{LookupEnv: lookup}).Load("def:\n    host=$HOST\nvalues: 1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Defs(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "HOST is not set; ${HOST:<default>}") {
		t.Errorf("unset without default: %v", err)
	}
}
