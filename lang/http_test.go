package lang_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestPreviewHTTP(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Write([]byte(r.Method))
	}))
	defer srv.Close()
	ctx := context.Background()

	get := newSession(t, `http: url = "`+srv.URL+`"`)
	for range 2 {
		pv, err := get.Preview(ctx)
		if err != nil || pv.Blocked != nil || len(pv.Items) != 1 || pv.Items[0].Value != "GET" {
			t.Fatalf("a GET runs without asking: %+v, %v", pv, err)
		}
	}
	if calls.Load() != 1 {
		t.Errorf("a GET is cached: %d calls", calls.Load())
	}

	post := newSession(t, `http: url = "`+srv.URL+`"; body = {a: 1}`)
	pv, err := post.Preview(ctx)
	if err != nil || pv.Blocked == nil || pv.Blocked.Op != "http" {
		t.Fatalf("a POST asks first: %+v, %v", pv, err)
	}
	post.Approve(pv.Blocked)
	if pv, err := post.Preview(ctx); err != nil || len(pv.Items) != 1 || pv.Items[0].Value != "POST" {
		t.Errorf("approved: %+v, %v", pv, err)
	}

	// a param's operator line passes the same gate
	cmd := newSession(t, `http: url = "`+srv.URL+`"; method = "GET"; body = exec: echo hi`)
	if pv, err := cmd.Preview(ctx); err != nil || pv.Blocked == nil || pv.Blocked.Op != "exec" {
		t.Errorf("an exec in a param asks first: %+v, %v", pv, err)
	}

	// a required param may still come on a line below
	lines := newSession(t, "http:")
	if p := lines.Problems(); p == nil || !strings.Contains(p.Error(), "line 1: http: missing param url") {
		t.Errorf("the missing param is a problem: %v", p)
	}
	if _, err := lines.Add(`    - url = "` + srv.URL + `"`); err != nil {
		t.Fatal(err)
	}
	if p := lines.Problems(); p != nil {
		t.Errorf("given below: %v", p)
	}
}
