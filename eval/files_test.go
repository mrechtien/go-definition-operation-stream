package eval

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mrechtien/go-defops/stream"
)

// files makes a folder with a.txt (3 bytes), b.txt, sub/c.log and a link
// to sub, and returns it.
func files(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"a.txt": "abc", "b.txt": "", "sub/c.log": "x"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("sub", filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFileFunctions(t *testing.T) {
	dir := files(t)
	ctx := WithDir(context.Background(), dir)
	cases := map[string]any{
		`exists("a.txt")`:                       true,
		`exists("sub")`:                         true,
		`exists("nope")`:                        false,
		`exists("a.txt/x")`:                     false,
		`isFile("a.txt")`:                       true,
		`isFile("sub")`:                         false,
		`isFile("nope")`:                        false,
		`isDir("sub")`:                          true,
		`isDir("link")`:                         true,
		`isDir("a.txt")`:                        false,
		`isFile(it)`:                            true,
		`exists(joinPath(dir, "c.log"))`:        true,
		`glob("*.txt")`:                         []any{"a.txt", "b.txt"},
		`glob("sub/*")`:                         []any{filepath.Join("sub", "c.log")},
		`glob("*.none")`:                        []any{},
		`stat("nope")`:                          nil,
		`stat("a.txt").size`:                    3,
		`stat("a.txt").name`:                    "a.txt",
		`stat("a.txt").mode`:                    "0640",
		`stat("sub").isDir`:                     true,
		`stat("a.txt").isFile`:                  true,
		`stat("nope")?.size ?? 0`:               0,
		`baseName("/x/y.txt")`:                  "y.txt",
		`dirName("/x/y.txt")`:                   "/x",
		`dirName("y.txt")`:                      ".",
		`joinPath("a", "b/", "c")`:              filepath.Join("a", "b", "c"),
		`len(glob(joinPath(ctx.dir, "*.txt")))`: 2,
	}
	c := WithCtx(ctx, NewContext(map[string]any{"dir": dir}))
	for src, want := range cases {
		e, err := Compile(src, "dir")
		if err != nil {
			t.Errorf("%s: %v", src, err)
			continue
		}
		got, err := e.run(c, stream.Of("a.txt"), CtxOf(c).Map(), map[string]any{"dir": "sub"})
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %#v, %v; want %#v", src, got, err, want)
		}
	}

	// an absolute pattern gives absolute paths
	got, err := MustCompile(`glob(ctx.dir + "/sub/*")`).Eval(c, stream.Of(nil))
	if err != nil || !reflect.DeepEqual(got, []any{filepath.Join(dir, "sub", "c.log")}) {
		t.Errorf("absolute glob: %v, %v", got, err)
	}
	// modified is a time date() reads
	got, err = MustCompile(`now() - date(stat("a.txt").modified) < duration("1h")`).Eval(c, stream.Of(nil))
	if err != nil || got != true {
		t.Errorf("modified: %v, %v", got, err)
	}
	// without a folder, the working directory
	wd, _ := os.Getwd()
	got, err = MustCompile(`isFile("files_test.go") && !isFile(joinPath("`+dir+`", "x"))`).Eval(context.Background(), stream.Of(nil))
	if err != nil || got != true {
		t.Errorf("in %s: %v, %v", wd, got, err)
	}

	for src, want := range map[string]string{
		`isFile(1)`:        "isFile expects a path, a string, got the number 1",
		`exists("")`:       "exists expects a path, got an empty string",
		`stat("a", "b")`:   "stat expects 1 argument, a path, got 2",
		`glob("[")`:        `glob: "[" is not a pattern`,
		`joinPath("a", 1)`: "joinPath joins strings",
		`baseName(nil)`:    "baseName expects a path",
	} {
		_, err := MustCompile(src).Eval(ctx, stream.Of(nil))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", src, err, want)
		}
	}
	if err := CheckParam("glob"); err == nil {
		t.Error("a param may not be named like a function: glob")
	}
}
