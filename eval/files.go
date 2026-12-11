package eval

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/expr-lang/expr"
)

// fileFunctions are the functions of expressions that look at files. A
// relative path is read against the folder of the run (WithDir): the
// document's, where exec runs its commands too. Each is made per run, for
// its folder, and given to the expressions that call it.
var fileFunctions = map[string]func(dir string) func(args ...any) (any, error){
	"exists": func(dir string) func(args ...any) (any, error) {
		return pathTest("exists", dir, func(fs.FileInfo) bool { return true })
	},
	"isFile": func(dir string) func(args ...any) (any, error) {
		return pathTest("isFile", dir, func(i fs.FileInfo) bool { return i.Mode().IsRegular() })
	},
	"isDir": func(dir string) func(args ...any) (any, error) {
		return pathTest("isDir", dir, func(i fs.FileInfo) bool { return i.IsDir() })
	},
	"glob": func(dir string) func(args ...any) (any, error) {
		return func(args ...any) (any, error) {
			pattern, err := pathArg("glob", args)
			if err != nil {
				return nil, err
			}
			matches, err := filepath.Glob(resolve(dir, pattern))
			if err != nil {
				return nil, fmt.Errorf("glob: %q is not a pattern: %w", pattern, err)
			}
			out := make([]any, len(matches))
			for i, m := range matches {
				out[i] = m
				if !filepath.IsAbs(pattern) && dir != "" {
					// as relative as the pattern
					if rel, err := filepath.Rel(dir, m); err == nil {
						out[i] = rel
					}
				}
			}
			return out, nil
		}
	},
	"stat": func(dir string) func(args ...any) (any, error) {
		return func(args ...any) (any, error) {
			path, err := pathArg("stat", args)
			if err != nil {
				return nil, err
			}
			info, err := os.Stat(resolve(dir, path))
			if missing(err) {
				return nil, nil
			}
			if err != nil {
				return nil, fmt.Errorf("stat: %w", err)
			}
			return map[string]any{
				"name":     info.Name(),
				"size":     int(info.Size()),
				"isDir":    info.IsDir(),
				"isFile":   info.Mode().IsRegular(),
				"mode":     fmt.Sprintf("%04o", info.Mode().Perm()),
				"modified": info.ModTime().Format(time.RFC3339),
			}, nil
		}
	},
}

// FileFunctions lists the functions of expressions that look at files.
func FileFunctions() []string {
	return []string{"exists", "isFile", "isDir", "glob", "stat"}
}

// pathFunctions work on paths as text, without looking at files.
var pathFunctions = []expr.Option{
	expr.Function("joinPath", func(args ...any) (any, error) {
		parts := make([]string, len(args))
		for i, a := range args {
			s, ok := a.(string)
			if !ok {
				return nil, fmt.Errorf("joinPath joins strings, got %s", Describe(a))
			}
			parts[i] = s
		}
		return filepath.Join(parts...), nil
	}, new(func(...any) string)),
	expr.Function("baseName", func(args ...any) (any, error) {
		p, err := pathArg("baseName", args)
		if err != nil {
			return nil, err
		}
		return filepath.Base(p), nil
	}, new(func(any) string)),
	expr.Function("dirName", func(args ...any) (any, error) {
		p, err := pathArg("dirName", args)
		if err != nil {
			return nil, err
		}
		return filepath.Dir(p), nil
	}, new(func(any) string)),
}

// pathTest is a function that reports whether a path is there and test
// holds for it.
func pathTest(name, dir string, test func(fs.FileInfo) bool) func(args ...any) (any, error) {
	return func(args ...any) (any, error) {
		path, err := pathArg(name, args)
		if err != nil {
			return nil, err
		}
		info, err := os.Stat(resolve(dir, path))
		if missing(err) {
			return false, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return test(info), nil
	}
}

// pathArg is the one argument of a function on a path: a string, not "".
func pathArg(name string, args []any) (string, error) {
	if len(args) != 1 {
		return "", fmt.Errorf("%s expects 1 argument, a path, got %d", name, len(args))
	}
	s, ok := args[0].(string)
	if !ok {
		return "", fmt.Errorf("%s expects a path, a string, got %s", name, Describe(args[0]))
	}
	if strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("%s expects a path, got an empty string", name)
	}
	return s, nil
}

// missing reports whether err says there is nothing at a path, also when
// a part of it is a file and not a folder.
func missing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// resolve reads path against dir, unless it is absolute or dir is "".
func resolve(dir, path string) string {
	if dir == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(dir, path)
}

type dirKey struct{}

// WithDir returns a context whose run reads relative paths against dir,
// the folder of its document; "" is the working directory.
func WithDir(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, dirKey{}, dir)
}

// DirOf returns the folder of the run in ctx, or "".
func DirOf(ctx context.Context) string {
	d, _ := ctx.Value(dirKey{}).(string)
	return d
}
