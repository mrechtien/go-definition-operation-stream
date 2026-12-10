package ops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// The kinds of answer of prompt's type param.
const (
	promptYesNo    = "yes/no"
	promptYesNoAll = "yes/no/all/quit"
	promptString   = "string"
	promptInteger  = "integer"
	promptFloat    = "float"
	promptBool     = "bool"
)

// Operations that ask the user.
func prompts() []op.Def {
	return []op.Def{{
		Name: "prompt", Kind: op.Intermediate, Input: op.Named,
		Usage: `ask = "<question>"; type = "<kind>" | options = <list or map>; into = "<ctx name>" (default "answer")`,
		Doc:   "ask a question per item and put the answer into ctx; the item passes on unchanged. defops cli asks on the terminal; defops run and previews take the default",
		Params: []op.Param{
			{Name: "ask", Type: op.Text, Required: true, Doc: `the question, per item: "remove {{it.name}}?"`},
			{Name: "type", Type: op.Text, Choices: []string{promptYesNo, promptYesNoAll, promptString, promptInteger, promptFloat, promptBool}, Doc: "the kind of answer, a literal; yes/no and yes/no/all/quit give true or false (all and quit answer the rest too); or give options"},
			{Name: "options", Type: op.Any, Doc: `the answers to choose from instead of a type: a list, answered by number or text (["staging", "production"]), or a map, answered by key ({"1": "remove it", "2": "keep it"})`},
			{Name: "multiple", Type: op.Bool, Doc: "with a list of options, several answers at once, separated by commas; the answer is a list"},
			{Name: "into", Type: op.Text, Default: `"answer"`, Doc: `the ctx name that gets the answer, a literal: into = "remove" sets ctx.remove; by default ctx.answer`},
			{Name: "default", Type: op.Any, Doc: "the answer for a plain Enter, and wherever nothing is asked (defops run, previews), per item"},
			{Name: "valid", Type: op.Predicate, Doc: "a condition the answer must meet, with # as the answer: # > 0 && # <= 30"},
			{Name: "retry", Type: op.Bool, Default: "true", Doc: "ask again after a wrong answer; false makes it an error"},
		},
		Build: buildPrompt,
	}}
}

// prompter is one prompt step, built from its params.
type prompter struct {
	kind     string // a type, or "" with options
	multiple bool
	into     string
	params   map[string]op.Value
	env      op.Env
	// rest keys the run's answer for the rest of the items, after all or
	// quit
	rest *int
}

func buildPrompt(arg op.Arg, env op.Env) (stream.Stage, error) {
	params := arg.Params()
	kind, hasType, err := fixedParam(arg, "type")
	if err != nil {
		return nil, err
	}
	_, hasOptions := params["options"]
	switch {
	case hasType && hasOptions:
		return nil, errors.New("give type or options, not both")
	case !hasType && !hasOptions:
		return nil, fmt.Errorf("expects type = %q, ... or options = [...]", promptYesNo)
	}
	p := &prompter{params: params, env: env, rest: new(int)}
	if hasType {
		p.kind = kind.(string)
	}
	if v, ok, err := fixedParam(arg, "multiple"); err != nil {
		return nil, err
	} else if ok {
		p.multiple = v.(bool)
		if p.multiple && hasType {
			return nil, errors.New("multiple goes with a list of options, not with a type")
		}
	}
	into, given, err := fixedParam(arg, "into")
	if err != nil {
		return nil, err
	}
	p.into = "answer"
	if given {
		p.into = into.(string)
	}
	if err := eval.CheckName(p.into); err != nil {
		return nil, fmt.Errorf("param into: %w", err)
	}
	if _, ok := params["default"]; !ok && env.Prompts == op.PromptDefaults {
		return nil, errors.New("has no default, and defops run asks nothing: give default = <answer>, or run it with defops cli, which asks")
	}
	return stream.Map(func(ctx context.Context, it stream.Item) (stream.Item, error) {
		answer, err := p.answer(ctx, it)
		if err != nil {
			return it, err
		}
		eval.CtxOf(ctx).Set(p.into, answer)
		return it, nil
	}), nil
}

// answer gets the answer for it: the one all or quit gave, the default, or
// one asked for.
func (p *prompter) answer(ctx context.Context, it stream.Item) (any, error) {
	if rest, ok := op.RunValue(ctx, p.rest, func() any { return new(any) }).(*any); ok && *rest != nil {
		return *rest, nil
	}
	question, err := p.params["ask"].Eval(ctx, it)
	if err != nil {
		return nil, err
	}
	choices, err := p.choices(ctx, it)
	if err != nil {
		return nil, err
	}
	def, hasDefault, err := p.optional(ctx, it, "default")
	if err != nil {
		return nil, err
	}
	if p.env.Prompts != op.PromptAsk {
		if !hasDefault {
			return nil, errors.New("waits for an answer, and has no default: defops cli asks")
		}
		v, _, err := p.check(ctx, it, eval.Text(def), choices)
		if err != nil {
			return nil, fmt.Errorf("param default: %w", err)
		}
		return v, nil
	}
	if p.env.Ask == nil {
		return nil, errors.New("cannot ask: no terminal")
	}
	retry := true
	if v, ok, err := p.optional(ctx, it, "retry"); err != nil {
		return nil, err
	} else if ok {
		retry = v.(bool)
	}
	text := p.format(question.(string), choices, def, hasDefault)
	for {
		line, err := p.env.Ask(ctx, text)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(line) == "" && hasDefault {
			line = eval.Text(def)
		}
		v, rest, err := p.check(ctx, it, line, choices)
		if err == nil {
			if rest {
				*op.RunValue(ctx, p.rest, func() any { return new(any) }).(*any) = v
			}
			return v, nil
		}
		if !retry {
			return nil, fmt.Errorf("answer %q: %w", line, err)
		}
		text = "✗ " + err.Error() + "\n" + p.format(question.(string), choices, def, hasDefault)
	}
}

// optional evaluates a param that may be left out.
func (p *prompter) optional(ctx context.Context, it stream.Item, name string) (any, bool, error) {
	v, ok := p.params[name]
	if !ok {
		return nil, false, nil
	}
	x, err := v.Eval(ctx, it)
	return x, true, err
}

// choice is one of the options: what is shown and what it answers.
type choice struct {
	key   string // what selects it: its number, or its key in a map
	label string
	value any
}

// choices returns the options of the item, or none for a type.
func (p *prompter) choices(ctx context.Context, it stream.Item) ([]choice, error) {
	if p.kind != "" {
		return nil, nil
	}
	v, err := p.params["options"].Eval(ctx, it)
	if err != nil {
		return nil, err
	}
	var out []choice
	switch o := v.(type) {
	case []any:
		for i, x := range o {
			out = append(out, choice{key: strconv.Itoa(i + 1), label: eval.Text(x), value: x})
		}
	case map[string]any:
		keys := make([]string, 0, len(o))
		for k := range o {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, compareKeys)
		for _, k := range keys {
			out = append(out, choice{key: k, label: eval.Text(o[k]), value: k})
		}
		if p.multiple {
			return nil, errors.New("multiple goes with a list of options, not a map")
		}
	default:
		return nil, fmt.Errorf("param options: expected a list or a map, got %s", eval.Describe(v))
	}
	if len(out) == 0 {
		return nil, errors.New("param options: there are no options to choose from")
	}
	return out, nil
}

// compareKeys orders map keys: numbers by value, before other keys, and
// those as text.
func compareKeys(a, b string) int {
	na, ea := strconv.Atoi(a)
	nb, eb := strconv.Atoi(b)
	switch {
	case ea == nil && eb == nil:
		return na - nb
	case ea == nil:
		return -1
	case eb == nil:
		return 1
	}
	return strings.Compare(a, b)
}

// format is the text shown when asking.
func (p *prompter) format(question string, choices []choice, def any, hasDefault bool) string {
	var b strings.Builder
	b.WriteString(question)
	switch p.kind {
	case promptYesNo, promptYesNoAll:
		keys := []string{"y", "n"}
		if p.kind == promptYesNoAll {
			keys = append(keys, "a", "q")
		}
		if hasDefault {
			if yes, _, err := yesNo(eval.Text(def), false); err == nil {
				i := 1
				if yes.(bool) {
					i = 0
				}
				keys[i] = strings.ToUpper(keys[i])
			}
		}
		b.WriteString(" [" + strings.Join(keys, "/") + "] ")
		return b.String()
	case "":
		if hasDefault {
			b.WriteString(" (default: " + eval.Text(def) + ")")
		}
		if p.multiple {
			b.WriteString(" (one or more, separated by commas)")
		}
		for _, c := range choices {
			b.WriteString("\n  " + c.key + ") " + c.label)
		}
		b.WriteString("\n> ")
		return b.String()
	}
	b.WriteString(" (" + p.kind)
	if hasDefault {
		b.WriteString(", default: " + eval.Text(def))
	}
	b.WriteString(") ")
	return b.String()
}

// check reads an answer as written, and checks it against valid. rest
// reports an answer for the rest of the items: all or quit.
func (p *prompter) check(ctx context.Context, it stream.Item, line string, choices []choice) (v any, rest bool, err error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return nil, false, errors.New("an answer is needed")
	}
	switch p.kind {
	case promptYesNo, promptYesNoAll:
		v, rest, err = yesNo(line, p.kind == promptYesNoAll)
	case promptString:
		v = line
	case promptInteger:
		n, perr := strconv.Atoi(line)
		v, err = n, perr
		if perr != nil {
			err = fmt.Errorf("%q is not a whole number", line)
		}
	case promptFloat:
		f, perr := strconv.ParseFloat(line, 64)
		v, err = f, perr
		if perr != nil {
			err = fmt.Errorf("%q is not a number", line)
		}
	case promptBool:
		var yes any
		yes, _, err = yesNo(line, false)
		v = yes
	default:
		v, err = p.pick(line, choices)
	}
	if err != nil {
		return nil, false, err
	}
	if valid, ok := p.params["valid"]; ok {
		pred, err := valid.Eval(ctx, it)
		if err != nil {
			return nil, false, err
		}
		ok, err := pred.(*eval.Expr).EvalOn(ctx, it, v)
		if err != nil {
			return nil, false, fmt.Errorf("param valid: %w", err)
		}
		if b, isBool := ok.(bool); !isBool {
			return nil, false, fmt.Errorf("param valid: expected true or false, got %s", eval.Describe(ok))
		} else if !b {
			return nil, false, fmt.Errorf("%s does not meet %s", eval.Text(v), valid.String())
		}
	}
	return v, rest, nil
}

// yesNo reads y, yes, n, no, true or false; with all, also a, all, q and
// quit, which answer the rest too.
func yesNo(line string, all bool) (any, bool, error) {
	switch strings.ToLower(line) {
	case "y", "yes", "true":
		return true, false, nil
	case "n", "no", "false":
		return false, false, nil
	}
	if all {
		switch strings.ToLower(line) {
		case "a", "all":
			return true, true, nil
		case "q", "quit":
			return false, true, nil
		}
		return nil, false, fmt.Errorf("%q is not y, n, a or q", line)
	}
	return nil, false, fmt.Errorf("%q is not y or n", line)
}

// pick finds the options an answer selects, by key (number) or text.
func (p *prompter) pick(line string, choices []choice) (any, error) {
	one := func(s string) (any, error) {
		s = strings.TrimSpace(s)
		for _, c := range choices {
			if strings.EqualFold(c.key, s) || strings.EqualFold(c.label, s) {
				return c.value, nil
			}
		}
		keys := make([]string, len(choices))
		for i, c := range choices {
			keys[i] = c.key
		}
		return nil, fmt.Errorf("%q is not one of the options (%s)", s, strings.Join(keys, ", "))
	}
	if !p.multiple {
		return one(line)
	}
	var out []any
	for _, part := range strings.Split(line, ",") {
		if strings.TrimSpace(part) == "" {
			continue
		}
		v, err := one(part)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	if len(out) == 0 {
		return nil, errors.New("an answer is needed")
	}
	return out, nil
}
