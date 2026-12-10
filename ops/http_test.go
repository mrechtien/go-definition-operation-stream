package ops_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mrechtien/go-definition-operation-stream/engine"
	"github.com/mrechtien/go-definition-operation-stream/op"
	"github.com/mrechtien/go-definition-operation-stream/ops"
	"github.com/mrechtien/go-definition-operation-stream/spec"
	"github.com/mrechtien/go-definition-operation-stream/stream"
)

// echoServer answers with what it got, as JSON; /login sets a cookie,
// /missing is a 404.
func echoServer(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "s3cr3t", Path: "/"})
			w.Write([]byte("ok"))
			return
		case "/missing":
			http.Error(w, "no such thing", http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		session := ""
		if c, err := r.Cookie("session"); err == nil {
			session = c.Value
		}
		w.Header().Set("X-Seen", "yes")
		json.NewEncoder(w).Encode(map[string]any{
			"method":  r.Method,
			"path":    r.URL.Path,
			"query":   r.URL.RawQuery,
			"type":    r.Header.Get("Content-Type"),
			"auth":    r.Header.Get("Authorization"),
			"body":    string(body),
			"session": session,
		})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestHTTP(t *testing.T) {
	srv := echoServer(t)
	head := "def:\n    base=\"" + srv.URL + "\"\n    token=\"t0k\"\n"
	cases := []struct{ name, src, want string }{
		{"get", head + "http: url = def.base + \"/items\"\nfromJSON\nmap: [it.method, it.path, it.body]\ntoJSON", `["GET","/items",""]`},
		{"query and template", head + "http: url = \"{{def.base}}/q?a=1\"; query = {b: [2, 3], c: \"x y\"}\nfromJSON\nmap: it.query", "a=1&b=2&b=3&c=x+y"},
		{"headers with merge", head + "http:\n    - url = def.base\n    - headers = merge: {accept: \"text/plain\"}; {authorization: \"Bearer {{def.token}}\"}\nfromJSON\nmap: it.auth", "Bearer t0k"},
		{"map body is JSON, POST", head + "http: url = def.base; body = {a: 1}\nfromJSON\nmap: [it.method, it.type, it.body]\ntoJSON", `["POST","application/json","{\"a\":1}"]`},
		{"string body as it is", head + "http: url = def.base; method = \"put\"; body = \"raw\"; headers = {\"content-type\": \"text/plain\"}\nfromJSON\nmap: [it.method, it.type, it.body]\ntoJSON", `["PUT","text/plain","raw"]`},
		{"per item", head + "values: 1; 2\nhttp: url = def.base + \"/n/\" + str(it)\nfromJSON\nmap: it.path", "/n/1|/n/2"},
		{"full", head + "http: url = def.base; response = \"full\"\nmap: [it.status, it.headers[\"x-seen\"]]\ntoJSON", `[200,"yes"]`},
		{"fail = false", head + "http: url = def.base + \"/missing\"; fail = false; response = \"full\"\nmap: it.status", "404"},
		{"cookies of a run", head + "http: url = def.base + \"/login\"\nhttp: url = def.base\nfromJSON\nmap: it.session", "s3cr3t"},
		{"cookies from a constant", head + "    login=http: url = def.base + \"/login\"\nhttp: url = def.base\nfromJSON\nmap: it.session", "s3cr3t"},
	}
	for _, c := range cases {
		got, err := run(t, ops.Registry(), c.src, nil)
		if err != nil || got != c.want {
			t.Errorf("%s: got %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	// a new run starts without the cookies of the last one
	p, err := engine.New(ops.Registry(), op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}}).Load(head + "http: url = def.base\nfromJSON\nmap: it.session")
	if err != nil {
		t.Fatal(err)
	}
	s, _ := p.Stream(nil)
	if items, err := stream.Collect(context.Background(), s); err != nil || items[0].Value != "" {
		t.Errorf("a new run has no cookies: %v, %v", items, err)
	}

	errs := map[string]string{
		"404":           head + "http: url = def.base + \"/missing\"",
		"no url":        "http: method = \"GET\"",
		"bad method":    "http: url = \"http://x\"; method = \"FETCH\"",
		"bad duration":  "http: url = \"http://x\"; timeout = 5",
		"bad response":  "http: url = \"http://x\"; response = \"all\"",
		"bad type":      "http: url = \"http://x\"; headers = \"a: b\"",
		"not http":      "http: url = \"ftp://x\"",
		"positional":    "http: \"http://x\"",
		"runtime type":  "values: 1\nhttp: url = it",
		"unknown param": "http: url = \"http://x\"; verb = \"GET\"",
	}
	want := map[string]string{
		"404":           "404 Not Found: no such thing (fail = false to take it as a response)",
		"no url":        `missing param url = <value>`,
		"bad method":    `param method: "FETCH" is not one of GET, HEAD, POST`,
		"bad duration":  `param timeout: expected a duration such as "30s", got the number 5`,
		"bad response":  `param response: "all" is not one of body, full`,
		"bad type":      `param headers: expected a map, got the string "a: b"`,
		"not http":      `is not an http:// or https:// URL`,
		"positional":    `expected <param> = <value>, got "\"http://x\""`,
		"runtime type":  `line 2: http: param url: expected a string, got the number 1`,
		"unknown param": `http has no param "verb" (params: url; method; query; headers; body; fail = true;`,
	}
	for name, src := range errs {
		_, err := run(t, ops.Registry(), src, nil)
		if err == nil || !strings.Contains(err.Error(), want[name]) {
			t.Errorf("%s: got %v, want %q", name, err, want[name])
		}
	}
}

func TestHTTPCookieFile(t *testing.T) {
	srv := echoServer(t)
	dir := t.TempDir()
	file := filepath.Join(dir, "jar.txt")
	env := op.Env{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Dir: dir}
	runIn := func(src string) string {
		t.Helper()
		p, err := engine.New(ops.Registry(), env).Load("def:\n    base=\"" + srv.URL + "\"\n" + src)
		if err != nil {
			t.Fatal(err)
		}
		s, _ := p.Stream(nil)
		items, err := stream.Collect(context.Background(), s)
		if err != nil {
			t.Fatal(err)
		}
		return items[len(items)-1].Value.(string)
	}
	runIn("http: url = def.base + \"/login\"; cookies = \"jar.txt\"")
	data, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(data), "\tsession\ts3cr3t") || !strings.HasPrefix(string(data), "# Netscape HTTP Cookie File") {
		t.Fatalf("the cookie file: %q, %v", data, err)
	}
	// a later run reads the file
	if got := runIn("http: url = def.base; cookies = \"jar.txt\"\nfromJSON\nmap: it.session"); got != "s3cr3t" {
		t.Errorf("a later run reads the file: %q", got)
	}
	// without the file, a run has none
	if got := runIn("http: url = def.base\nfromJSON\nmap: it.session"); got != "" {
		t.Errorf("in memory, a run starts empty: %q", got)
	}
}

func TestHTTPReadOnly(t *testing.T) {
	cases := map[string]bool{
		`http: url = "http://x"`:                                true,
		`http: url = "http://x"; method = "head"`:               true,
		`http: url = "http://x"; body = "a"`:                    false,
		`http: url = "http://x"; method = "DELETE"`:             false,
		`http: url = "http://x"; method = ctx.m ?? "GET"`:       false,
		`http: url = "http://x"; method = "GET"; body = {a: 1}`: true,
	}
	for src, want := range cases {
		var got *bool
		hook := func(def op.Def, _ spec.Step, readOnly bool, st stream.Stage) stream.Stage {
			if def.Name == "http" {
				got = &readOnly
			}
			return st
		}
		if _, err := engine.New(ops.Registry(), op.Env{}).WithHook(hook).Load(src); err != nil {
			t.Fatalf("%s: %v", src, err)
		}
		if got == nil || *got != want {
			t.Errorf("%s: read-only %v, want %v", src, got, want)
		}
	}
}
