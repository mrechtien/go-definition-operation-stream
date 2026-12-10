package eval

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// Unquote returns the text of a value: a "double-quoted" value without its
// quotes (Go escapes such as \n apply), anything else as written.
func Unquote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			return u
		}
	}
	return s
}

// number is how a number is written: digits, with an optional - before
// them and decimals and an exponent after them: 12, -1.5, 2e3.
var numberText = regexp.MustCompile(`^-?\d+(\.\d+)?([eE][+-]?\d+)?$`)

// IsNumber reports whether s is a number as a literal writes it.
func IsNumber(s string) bool { return numberText.MatchString(s) }

// ParseLiteral reads a literal, the one way a value is written wherever
// data is: a "double-quoted" string (Go escapes such as \n apply), a
// number, true or false, or a JSON list or object.
func ParseLiteral(s string) (any, error) {
	s = strings.TrimSpace(s)
	switch {
	case strings.HasPrefix(s, `"`):
		if u, err := strconv.Unquote(s); err == nil {
			return u, nil
		}
	case s == "true":
		return true, nil
	case s == "false":
		return false, nil
	case IsNumber(s):
		if n, err := strconv.Atoi(s); err == nil {
			return n, nil
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f, nil
		}
	case strings.HasPrefix(s, "{") || strings.HasPrefix(s, "["):
		v, err := JSON(s)
		if err == nil {
			return v, nil
		}
		return nil, fmt.Errorf("%s is not valid JSON: %w", s, err)
	}
	return nil, fmt.Errorf(`%s is not a value: a string is written in "quotes"; or write a number, true or false, or JSON`, s)
}

// FromText reads text that stands for a value of the same kind as like,
// such as an environment variable or a -def override: for a string, the
// text as written; for any other kind, a literal of that kind. A nil like
// takes any literal.
func FromText(like any, text string) (any, error) {
	if _, ok := like.(string); ok {
		return text, nil
	}
	v, err := ParseLiteral(text)
	if err != nil || like == nil {
		return v, err
	}
	if kindOf(v) != kindOf(like) {
		return nil, fmt.Errorf("%s is %s, but %s is wanted", strings.TrimSpace(text), Describe(v), kindOf(like))
	}
	return v, nil
}

// kindOf names the kind of a literal's value.
func kindOf(v any) string {
	switch v.(type) {
	case int, float64:
		return "a number"
	case bool:
		return "true or false"
	case []any:
		return "a list"
	case map[string]any:
		return "a map"
	}
	return "a string"
}

// JSON reads a JSON value. A comma before a closing ] or } is allowed, as
// a list or map written over several lines tends to end its last line with
// one.
func JSON(s string) (any, error) {
	var v any
	err := json.Unmarshal([]byte(s), &v)
	if err != nil {
		if t := dropTrailingCommas(s); t != s && json.Unmarshal([]byte(t), &v) == nil {
			return v, nil
		}
	}
	return v, err
}

// dropTrailingCommas removes the commas, outside of strings, that only
// blanks separate from a closing ] or }.
func dropTrailingCommas(s string) string {
	var b strings.Builder
	quoted := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quoted && c == '\\' && i+1 < len(s):
			b.WriteByte(c)
			i++
			c = s[i]
		case c == '"':
			quoted = !quoted
		case !quoted && c == ',':
			j := i + 1
			for j < len(s) && strings.IndexByte(" \t\r\n", s[j]) >= 0 {
				j++
			}
			if j < len(s) && (s[j] == ']' || s[j] == '}') {
				continue
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// Binding is a `name = expression` pair.
type Binding struct {
	Name string
	Expr *Expr
}

// ParseBinding reads `name = expression`.
func ParseBinding(s string) (Binding, error) {
	return parseBinding(s, "name = expression", func(name string) (string, error) {
		return name, CheckName(name)
	})
}

func parseBinding(s, form string, target func(string) (string, error)) (Binding, error) {
	name, src, ok := strings.Cut(s, "=")
	if !ok || strings.HasPrefix(src, "=") {
		return Binding{}, fmt.Errorf("expected %s, got %q", form, s)
	}
	name, err := target(strings.TrimSpace(name))
	if err != nil {
		return Binding{}, err
	}
	e, err := Compile(src)
	if err != nil {
		return Binding{}, err
	}
	return Binding{Name: name, Expr: e}, nil
}

// ParseOverride reads `name=value`, the value as written: what it means
// depends on the constant it overrides (see FromText).
func ParseOverride(s string) (string, string, error) {
	name, value, ok := strings.Cut(s, "=")
	name = strings.TrimSpace(name)
	if !ok {
		return "", "", fmt.Errorf("expected name=value, got %q", s)
	}
	if err := CheckName(name); err != nil {
		return "", "", err
	}
	return name, value, nil
}

// Text is the canonical text form of a value: strings as they are, numbers
// without exponent noise, nil as empty, everything else as compact JSON.
func Text(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case []byte:
		return string(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, bool:
		return fmt.Sprint(x)
	case fmt.Stringer:
		return x.String()
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// Describe names the kind of a value for messages: a string "x", a
// number, a map, ...
func Describe(x any) string {
	switch v := x.(type) {
	case nil:
		return "nil"
	case string:
		if len(v) > 30 {
			v = v[:27] + "..."
		}
		return fmt.Sprintf("the string %q", v)
	case bool:
		return fmt.Sprint(v)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprintf("the number %v", v)
	case map[string]any:
		return "a map"
	}
	if k := reflect.ValueOf(x).Kind(); k == reflect.Slice || k == reflect.Array {
		return "a list"
	}
	return fmt.Sprintf("a %T", x)
}
