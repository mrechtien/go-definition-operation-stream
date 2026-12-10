package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mrechtien/go-definition-operation-stream/eval"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// httpMethods are the methods http sends; GET and HEAD only read.
var httpMethods = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"}

func httpOps() []op.Def {
	return []op.Def{{
		Name: "http", Kind: op.Initiating, Effects: true, Input: op.Named,
		Usage: `url = "<url>"; <param> = <value> ...`,
		Doc:   "send an HTTP request per item and emit the response body as text (follow with fromjson); a status of 400 or more fails",
		Params: []op.Param{
			{Name: "url", Type: op.Text, Required: true, Doc: "the URL, with or without a query"},
			{Name: "method", Type: op.Text, Choices: httpMethods, Doc: "GET, or POST when there is a body"},
			{Name: "query", Type: op.Map, Doc: "query params, added to the URL's: {page: 2, tag: [\"a\", \"b\"]}"},
			{Name: "headers", Type: op.Map, Doc: "request headers: {authorization: \"Bearer {{def.token}}\"}"},
			{Name: "body", Type: op.Any, Doc: "a string is sent as it is; a map or list as JSON, with content-type: application/json unless given"},
			{Name: "fail", Type: op.Bool, Default: "true", Doc: "a status of 400 or more is an error"},
			{Name: "response", Type: op.Text, Default: `"body"`, Choices: []string{"body", "full"}, Doc: `body: the body as text; full: {status, headers, body}`},
			{Name: "timeout", Type: op.Duration, Default: `"30s"`, Doc: "how long a request may take, redirects included"},
			{Name: "cookies", Type: op.Text, Doc: "a cookie file (curl's format) to read and update; without it, the requests of a run share their cookies in memory"},
		},
		ReadOnly: httpReadOnly,
		Build:    buildHTTP,
	}}
}

// httpReadOnly reports whether a use of http only reads: its method is
// written as GET or HEAD, or it has neither a method nor a body.
func httpReadOnly(arg op.Arg) bool {
	p := arg.Params()
	m, ok := p["method"]
	if !ok {
		_, body := p["body"]
		return !body
	}
	v, literal := m.Literal()
	s, _ := v.(string)
	return literal && (strings.EqualFold(s, "GET") || strings.EqualFold(s, "HEAD"))
}

// request is an HTTP request worked out for an item.
type request struct {
	method, url string
	headers     http.Header
	body        []byte
	hasBody     bool
	fail, full  bool
	timeout     time.Duration
	cookies     string
}

func buildHTTP(arg op.Arg, env op.Env) (stream.Stage, error) {
	params := arg.Params()
	return stream.FlatMap(func(_ context.Context, it stream.Item) stream.Stream {
		return func(ctx context.Context, yield func(stream.Item) bool) error {
			r, err := httpRequest(ctx, it, params, env.Dir)
			if err != nil {
				return err
			}
			v, err := r.send(ctx)
			if err != nil {
				return err
			}
			yield(it.With(v))
			return nil
		}
	}), nil
}

func httpRequest(ctx context.Context, it stream.Item, params map[string]op.Value, dir string) (*request, error) {
	v := map[string]any{}
	for name, p := range params {
		x, err := p.Eval(ctx, it)
		if err != nil {
			return nil, err
		}
		v[name] = x
	}
	r := &request{headers: http.Header{}, fail: v["fail"] == true, full: v["response"] == "full"}
	r.timeout, _ = v["timeout"].(time.Duration)
	u, err := url.Parse(v["url"].(string))
	if err != nil {
		return nil, fmt.Errorf("param url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("param url: %q is not an http:// or https:// URL", v["url"])
	}
	if q, ok := v["query"].(map[string]any); ok {
		values := u.Query()
		for _, k := range sortedKeys(q) {
			for _, x := range valuesOf(q[k]) {
				values.Add(k, x)
			}
		}
		u.RawQuery = values.Encode()
	}
	r.url = u.String()
	if h, ok := v["headers"].(map[string]any); ok {
		for _, k := range sortedKeys(h) {
			for _, x := range valuesOf(h[k]) {
				r.headers.Add(k, x)
			}
		}
	}
	if body, ok := v["body"]; ok && body != nil {
		r.hasBody = true
		switch b := body.(type) {
		case string:
			r.body = []byte(b)
		case []byte:
			r.body = b
		default:
			if r.body, err = json.Marshal(b); err != nil {
				return nil, fmt.Errorf("param body: %w", err)
			}
			if r.headers.Get("Content-Type") == "" {
				r.headers.Set("Content-Type", "application/json")
			}
		}
	}
	r.method, _ = v["method"].(string)
	if r.method == "" {
		r.method = "GET"
		if r.hasBody {
			r.method = "POST"
		}
	}
	if path, ok := v["cookies"].(string); ok && path != "" {
		r.cookies = expandHome(path)
		if !filepath.IsAbs(r.cookies) {
			r.cookies = filepath.Join(dir, r.cookies)
		}
	}
	return r, nil
}

// send sends the request with the cookies of the run, or of the cookie
// file, and returns the response as the item's value.
func (r *request) send(ctx context.Context) (any, error) {
	jar, err := cookieJar(ctx, r.cookies)
	if err != nil {
		return nil, err
	}
	var body io.Reader
	if r.hasBody {
		body = bytes.NewReader(r.body)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, body)
	if err != nil {
		return nil, err
	}
	req.Header = r.headers
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "defops")
	}
	client := &http.Client{Jar: jar, Timeout: r.timeout}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s %s: reading the response: %w", r.method, r.url, err)
	}
	if err := jar.save(); err != nil {
		return nil, err
	}
	if r.fail && resp.StatusCode >= 400 {
		text := strings.TrimSpace(string(data))
		if len(text) > 200 {
			text = text[:200] + "..."
		}
		if text != "" {
			text = ": " + text
		}
		return nil, fmt.Errorf("%s %s: %s%s (fail = false to take it as a response)", r.method, r.url, resp.Status, text)
	}
	if !r.full {
		return string(data), nil
	}
	headers := map[string]any{}
	for k, vs := range resp.Header {
		headers[strings.ToLower(k)] = strings.Join(vs, ", ")
	}
	return map[string]any{"status": resp.StatusCode, "headers": headers, "body": string(data)}, nil
}

// valuesOf is the text of a query or header value: one per element of a
// list.
func valuesOf(v any) []string {
	if l, ok := v.([]any); ok {
		out := make([]string, len(l))
		for i, x := range l {
			out[i] = eval.Text(x)
		}
		return out
	}
	return []string{eval.Text(v)}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
