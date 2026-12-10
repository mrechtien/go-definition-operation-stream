package ops_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/engine"
	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/ops"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// runPrompts runs src in mode, answering the questions asked with answers
// in order; it returns the output and the texts shown.
func runPrompts(t *testing.T, src string, mode op.PromptMode, answers ...string) (string, []string, error) {
	t.Helper()
	var asked []string
	env := op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Prompts: mode}
	env.Ask = func(_ context.Context, text string) (string, error) {
		asked = append(asked, text)
		if len(answers) == 0 {
			return "", errors.New("no more answers")
		}
		a := answers[0]
		answers = answers[1:]
		return a, nil
	}
	p, err := engine.New(ops.Registry(), env).Load(src)
	if err != nil {
		return "", nil, err
	}
	s, err := p.Stream(nil)
	if err != nil {
		return "", nil, err
	}
	items, err := stream.Collect(context.Background(), s)
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = eval.Text(it.Value)
	}
	return strings.Join(out, "|"), asked, err
}

func TestPromptAsks(t *testing.T) {
	const yesNo = "values: \"a\"; \"b\"; \"c\"\nprompt: ask = \"remove {{it}}?\"; type = \"yes/no/all/quit\"; into = \"rm\"; default = \"n\"\nfilter: ctx.rm\n"
	cases := []struct {
		name, src string
		answers   []string
		want      string
		asked     int
	}{
		{"yes and no", yesNo, []string{"y", "no", "Y"}, "a|c", 3},
		{"all answers the rest", yesNo, []string{"n", "a"}, "b|c", 2},
		{"quit answers the rest", yesNo, []string{"y", "q"}, "a", 2},
		{"enter takes the default", yesNo, []string{"", "", "y"}, "c", 3},
		{"a wrong answer asks again", yesNo, []string{"maybe", "y", "n", "n"}, "a", 4},
		{"integer", "values: 1\nprompt: ask = \"days?\"; type = \"integer\"; into = \"d\"\nmap: ctx.d * 2", []string{"x", "21"}, "42", 2},
		{"float", "values: 1\nprompt: ask = \"f?\"; type = \"float\"; into = \"f\"\nmap: ctx.f", []string{"1.5"}, "1.5", 1},
		{"string", "values: 1\nprompt: ask = \"name?\"; type = \"string\"; into = \"n\"\nmap: ctx.n", []string{" ada lovelace "}, "ada lovelace", 1},
		{"bool", "values: 1\nprompt: ask = \"ok?\"; type = \"bool\"; into = \"b\"\nmap: ctx.b", []string{"yes"}, "true", 1},
		{"valid", "values: 1\nprompt: ask = \"days?\"; type = \"integer\"; into = \"d\"\n    - valid = # > 0 && # <= 30\nmap: ctx.d", []string{"99", "0", "7"}, "7", 3},
		{"valid sees the item", "values: 5\nprompt: ask = \"more than {{it}}?\"; type = \"integer\"; into = \"d\"; valid = # > it\nmap: ctx.d", []string{"5", "6"}, "6", 2},
		{"list by number or text", "values: 1\nprompt: ask = \"env?\"; options = [\"staging\", \"production\"]; into = \"e\"\nmap: ctx.e", []string{"3", "PRODUCTION"}, "production", 2},
		{"list, multiple", "values: 1\nprompt: ask = \"envs?\"; options = [\"a\", \"b\", \"c\"]; multiple = true; into = \"e\"\nmap: ctx.e", []string{"1, c"}, `["a","c"]`, 1},
		{"map by key", "values: 1\nprompt: ask = \"do?\"; options = {\"r\": \"remove it\", \"k\": \"keep it\"}; into = \"a\"\nmap: ctx.a", []string{"k"}, "k", 1},
		{"map by text", "values: 1\nprompt: ask = \"do?\"; options = {\"r\": \"remove it\", \"k\": \"keep it\"}; into = \"a\"\nmap: ctx.a", []string{"remove it"}, "r", 1},
		{"the item passes on", "values: 7\nprompt: ask = \"?\"; type = \"string\"; into = \"s\"", []string{"x"}, "7", 1},
	}
	for _, c := range cases {
		got, asked, err := runPrompts(t, c.src, op.PromptAsk, c.answers...)
		if err != nil || got != c.want || len(asked) != c.asked {
			t.Errorf("%s: got %q, %v, asked %d times; want %q, %d times", c.name, got, err, len(asked), c.want, c.asked)
		}
	}

	// what is shown
	_, asked, _ := runPrompts(t, "values: \"a\"\nprompt: ask = \"remove {{it}}?\"; type = \"yes/no/all/quit\"; into = \"rm\"; default = \"n\"", op.PromptAsk, "maybe", "y")
	want := []string{"remove a? [y/N/a/q] ", "✗ \"maybe\" is not y, n, a or q\nremove a? [y/N/a/q] "}
	if strings.Join(asked, "|") != strings.Join(want, "|") {
		t.Errorf("shown: %q, want %q", asked, want)
	}
	_, asked, _ = runPrompts(t, "values: 1\nprompt: ask = \"do?\"; options = {\"2\": \"keep\", \"10\": \"later\", \"1\": \"remove\"}; into = \"a\"; default = \"2\"", op.PromptAsk, "1")
	if want := "do? (default: 2)\n  1) remove\n  2) keep\n  10) later\n> "; len(asked) != 1 || asked[0] != want {
		t.Errorf("options in the order of their keys: %q, want %q", asked, want)
	}

	// without retry, a wrong answer is an error
	_, _, err := runPrompts(t, "values: 1\nprompt: ask = \"?\"; type = \"integer\"; into = \"d\"; retry = false", op.PromptAsk, "x")
	if err == nil || !strings.Contains(err.Error(), `answer "x": "x" is not a whole number`) {
		t.Errorf("retry = false: %v", err)
	}
}

func TestPromptDefaults(t *testing.T) {
	const noDefault = "values: 1\nprompt: ask = \"?\"; type = \"integer\"; into = \"d\"\nmap: ctx.d"
	// defops run: nothing is asked, and a prompt without default is refused
	// before anything runs
	got, asked, err := runPrompts(t, "values: 1; 2\nprompt: ask = \"?\"; type = \"integer\"; into = \"d\"; default = it * 10\nmap: ctx.d", op.PromptDefaults)
	if err != nil || got != "10|20" || len(asked) != 0 {
		t.Errorf("defaults, per item: %q, %v, asked %d", got, err, len(asked))
	}
	got, _, err = runPrompts(t, "values: 1\nprompt: ask = \"?\"; type = \"yes/no\"; default = \"y\"\nmap: ctx.answer", op.PromptDefaults)
	if err != nil || got != "true" {
		t.Errorf("without into, the answer goes to ctx.answer: %q, %v", got, err)
	}
	if _, _, err := runPrompts(t, noDefault, op.PromptDefaults); err == nil || !strings.Contains(err.Error(), "has no default, and defops run asks nothing") {
		t.Errorf("no default in defops run: %v", err)
	}
	// previews and defops check: the document loads; a run stops at the prompt
	if _, err := engine.New(ops.Registry(), op.Env{Prompts: op.PromptPreview}).Load(noDefault); err != nil {
		t.Errorf("no default loads for previews: %v", err)
	}
	if _, _, err := runPrompts(t, noDefault, op.PromptPreview); err == nil || !strings.Contains(err.Error(), "waits for an answer, and has no default: defops cli asks") {
		t.Errorf("no default in a preview: %v", err)
	}
	// a default is checked like an answer
	if _, _, err := runPrompts(t, "values: 1\nprompt: ask = \"?\"; type = \"integer\"; into = \"d\"; default = 99\n    - valid = # < 10", op.PromptDefaults); err == nil || !strings.Contains(err.Error(), "param default: 99 does not meet # < 10") {
		t.Errorf("an invalid default: %v", err)
	}

	errs := map[string]string{
		"type and options":   "values: 1\nprompt: ask = \"?\"; type = \"bool\"; options = [1]; into = \"a\"; default = 1",
		"neither":            "values: 1\nprompt: ask = \"?\"; into = \"a\"; default = 1",
		"into is a name":     "values: 1\nprompt: ask = \"?\"; type = \"bool\"; into = \"it\"; default = true",
		"multiple with type": "values: 1\nprompt: ask = \"?\"; type = \"string\"; multiple = true; into = \"a\"; default = \"x\"",
		"unknown type":       "values: 1\nprompt: ask = \"?\"; type = \"date\"; into = \"a\"; default = \"x\"",
		"valid is checked":   "values: 1\nprompt: ask = \"?\"; type = \"integer\"; into = \"a\"; default = 1; valid = # > nope",
	}
	want := map[string]string{
		"type and options":   "give type or options, not both",
		"neither":            "expects type",
		"into is a name":     "param into:",
		"multiple with type": "multiple goes with a list of options",
		"unknown type":       `"date" is not one of`,
		"valid is checked":   `unknown name "nope"`,
	}
	for name, src := range errs {
		_, _, err := runPrompts(t, src, op.PromptDefaults)
		if err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: got %v, want %q", name, err, want[name])
		}
	}
}
