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

	// a param's operation line passes the same gate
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

func TestDraftParallel(t *testing.T) {
	// built line by line, parallel does not fit its branches until the last
	s := newSession(t, "values: 1", `parallel: lanes = 3; receivers = "all"`)
	if got := s.Invalid(); !strings.Contains(got[1], `parallel: receivers = "all" gives every item to every branch, but there are no branches`) {
		t.Errorf("no branches yet: %v", got)
	}
	if _, err := s.Add("    map: it"); err != nil {
		t.Fatal(err)
	}
	if got := s.Invalid(); !strings.Contains(got[1], "has 1 branches indented below it, so it runs 1 lanes") {
		t.Errorf("one branch: %v", got)
	}
	if _, err := s.Run(); err == nil {
		t.Error("a draft does not run")
	}
	for _, l := range []string{"    map: it * 2", "    map: it * 3", "gather"} {
		if _, err := s.Add(l); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Invalid(); len(got) != 0 {
		t.Errorf("three branches: %v", got)
	}
	// an undeclared constant marks its line too
	if _, err := s.Add("map: def.nope"); err != nil {
		t.Fatal(err)
	}
	if got := s.Invalid(); got[6] != "def.nope is not declared" {
		t.Errorf("undeclared: %v", got)
	}
}
