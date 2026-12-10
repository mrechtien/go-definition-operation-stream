package ops

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mrechtien/go-definition-operation-stream/op"
)

// jarKey keeps the cookie jars of a run, one per cookie file ("" is the
// one in memory).
type jarKey string

// cookieJar returns the jar the requests of the run share for file, read
// from file the first time.
func cookieJar(ctx context.Context, file string) (*jar, error) {
	var err error
	j := op.RunValue(ctx, jarKey(file), func() any {
		j := &jar{file: file}
		err = j.load()
		return j
	}).(*jar)
	return j, err
}

// jar is an http.CookieJar that keeps cookies in memory, and saves them
// to its file, if it has one, in the format of curl's cookie jar
// (Netscape's).
type jar struct {
	mu      sync.Mutex
	file    string
	cookies []*cookie
	changed bool
}

type cookie struct {
	domain, path, name, value string
	// hostOnly cookies go to their host only, not its subdomains
	hostOnly, secure, httpOnly bool
	// expires is zero for a session cookie
	expires time.Time
}

func (c *cookie) expired(now time.Time) bool {
	return !c.expires.IsZero() && !c.expires.After(now)
}

func (j *jar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	host := u.Hostname()
	for _, hc := range cookies {
		c := &cookie{name: hc.Name, value: hc.Value, secure: hc.Secure, httpOnly: hc.HttpOnly}
		c.domain = strings.TrimPrefix(strings.ToLower(hc.Domain), ".")
		if c.domain == "" {
			c.domain, c.hostOnly = host, true
		} else if !domainMatch(host, c.domain) {
			continue // a cookie for another site
		}
		c.path = hc.Path
		if !strings.HasPrefix(c.path, "/") {
			c.path = defaultPath(u.Path)
		}
		switch {
		case hc.MaxAge < 0:
			c.expires = now.Add(-time.Second)
		case hc.MaxAge > 0:
			c.expires = now.Add(time.Duration(hc.MaxAge) * time.Second)
		case !hc.Expires.IsZero():
			c.expires = hc.Expires
		}
		j.cookies = slices.DeleteFunc(j.cookies, func(o *cookie) bool {
			return o.domain == c.domain && o.path == c.path && o.name == c.name
		})
		if !c.expired(now) {
			j.cookies = append(j.cookies, c)
		}
		j.changed = true
	}
}

func (j *jar) Cookies(u *url.URL) []*http.Cookie {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now()
	host := u.Hostname()
	var out []*http.Cookie
	for _, c := range j.cookies {
		switch {
		case c.expired(now):
		case c.hostOnly && host != c.domain:
		case !c.hostOnly && !domainMatch(host, c.domain):
		case !pathMatch(u.Path, c.path):
		case c.secure && u.Scheme != "https":
		default:
			out = append(out, &http.Cookie{Name: c.name, Value: c.value})
		}
	}
	return out
}

func domainMatch(host, domain string) bool {
	host = strings.ToLower(host)
	return host == domain || strings.HasSuffix(host, "."+domain)
}

func pathMatch(reqPath, cookiePath string) bool {
	if reqPath == "" {
		reqPath = "/"
	}
	if !strings.HasPrefix(reqPath, cookiePath) {
		return false
	}
	return len(reqPath) == len(cookiePath) || strings.HasSuffix(cookiePath, "/") || reqPath[len(cookiePath)] == '/'
}

// defaultPath is the path of a cookie that names none: the directory of
// the request's path.
func defaultPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.Count(p, "/") == 1 {
		return "/"
	}
	return path.Dir(p)
}

const httpOnlyPrefix = "#HttpOnly_"

// load reads the jar's file; a file that does not exist yet is empty.
func (j *jar) load() error {
	if j.file == "" {
		return nil
	}
	f, err := os.Open(j.file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cookies: %w", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		httpOnly := strings.HasPrefix(line, httpOnlyPrefix)
		line = strings.TrimPrefix(line, httpOnlyPrefix)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 7 {
			return fmt.Errorf("cookies: %s, line %d: expected 7 fields separated by tabs, got %d", j.file, n, len(f))
		}
		secs, err := strconv.ParseInt(f[4], 10, 64)
		if err != nil {
			return fmt.Errorf("cookies: %s, line %d: %q is not an expiry time", j.file, n, f[4])
		}
		c := &cookie{
			domain:   strings.TrimPrefix(strings.ToLower(f[0]), "."),
			hostOnly: f[1] != "TRUE",
			path:     f[2],
			secure:   f[3] == "TRUE",
			name:     f[5],
			value:    f[6],
			httpOnly: httpOnly,
		}
		if secs > 0 {
			c.expires = time.Unix(secs, 0)
		}
		j.cookies = append(j.cookies, c)
	}
	return sc.Err()
}

// save writes the cookies to the jar's file, if they changed.
func (j *jar) save() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.file == "" || !j.changed {
		return nil
	}
	var b strings.Builder
	b.WriteString("# Netscape HTTP Cookie File\n# written by defops\n\n")
	now := time.Now()
	tf := map[bool]string{true: "TRUE", false: "FALSE"}
	for _, c := range j.cookies {
		if c.expired(now) {
			continue
		}
		domain := c.domain
		if !c.hostOnly {
			domain = "." + domain
		}
		if c.httpOnly {
			domain = httpOnlyPrefix + domain
		}
		var secs int64
		if !c.expires.IsZero() {
			secs = c.expires.Unix()
		}
		fmt.Fprintf(&b, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", domain, tf[!c.hostOnly], c.path, tf[c.secure], secs, c.name, c.value)
	}
	if err := os.WriteFile(j.file, []byte(b.String()), 0o600); err != nil {
		return fmt.Errorf("cookies: %w", err)
	}
	j.changed = false
	return nil
}

// expandHome replaces a leading ~/ with the home directory.
func expandHome(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return home + "/" + rest
		}
	}
	return p
}
