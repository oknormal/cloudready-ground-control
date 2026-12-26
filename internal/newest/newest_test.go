package newest

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, own string
		newer       bool
	}{
		{"1.2.4", "1.2.3", true},
		{"1.10.0", "1.9.9", true},
		{"2.0.0", "1.9.9", true},
		{"1.2.3", "1.2.3", false},
		{"1.2.3", "1.3.0", false},
		{"1.2.3", "1.2.3-rc.1", true},
		{"1.2.3-rc.2", "1.2.3", false},
		{"1.2.3", "something", false},
		{"something", "1.2.3", false},
	} {
		if got := Newer(c.latest, c.own); got != c.newer {
			t.Errorf("Newer(%q, %q) is %v", c.latest, c.own, got)
		}
	}
}

// The address and the answers are as GitHub has them, with and without a release.
func TestRelease(t *testing.T) {
	to := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/releases/latest" {
			if r.Method != http.MethodHead || r.URL.RawQuery != "" || r.Header.Get("User-Agent") != "outpost" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
				t.Errorf("the request says more than it has to: %s %s %v", r.Method, r.URL, r.Header)
			}
			http.Redirect(w, r, to, http.StatusFound)
			return
		}
		t.Errorf("went on to %s", r.URL.Path)
	}))
	defer server.Close()
	releases := server.URL + "/releases"

	to = releases + "/tag/v1.4.0"
	if got, err := Release(t.Context(), releases); err != nil || got != "1.4.0" {
		t.Errorf("got %q, %v", got, err)
	}
	for _, other := range []string{releases, releases + "/tag/nightly", releases + "/tag/v1.0.0%1b[2J"} {
		to = other
		if got, err := Release(t.Context(), releases); err == nil {
			t.Errorf("%s gave %q", other, got)
		}
	}
	server.Close()
	if _, err := Release(t.Context(), releases); err == nil {
		t.Error("no error without a connection")
	}
}

func TestFind(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	list, status := "", http.StatusOK
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != "outpost" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("the request says more than it has to: %v", r.Header)
		}
		w.WriteHeader(status)
		w.Write([]byte(list))
	}))
	defer server.Close()
	one := func(tag, at, more string) string {
		return `{"tag_name":"` + tag + `","published_at":"` + at + `","draft":false,"prerelease":false,"assets":[]` + more + `}`
	}
	for name, c := range map[string]struct{ list, want string }{
		"the newest":                 {one("v0.6.0", "2027-01-05T00:00:00Z", "") + "," + one("v0.7.0", "2027-01-08T00:00:00Z", ""), "0.7.0"},
		"one that is a day old":      {one("v0.6.0", "2027-01-09T12:00:00Z", ""), "0.6.0"},
		"one that is too young":      {one("v0.6.0", "2027-01-09T12:00:01Z", ""), ""},
		"the one before a young one": {one("v0.7.0", "2027-01-10T11:00:00Z", "") + "," + one("v0.6.0", "2027-01-05T00:00:00Z", ""), "0.6.0"},
		"a pre-release":              {`{"tag_name":"v0.6.0","published_at":"2027-01-05T00:00:00Z","prerelease":true}`, ""},
		"a candidate":                {one("v0.6.0-rc.1", "2027-01-05T00:00:00Z", ""), ""},
		"a draft":                    {`{"tag_name":"v0.6.0","published_at":null,"draft":true}`, ""},
		"no time":                    {`{"tag_name":"v0.6.0"}`, ""},
		"the same and an older one":  {one("v0.5.1", "2027-01-05T00:00:00Z", "") + "," + one("v0.4.0", "2027-01-01T00:00:00Z", ""), ""},
		"another tag":                {one("0.6.0", "2027-01-05T00:00:00Z", "") + "," + one("v9.9.9/../x", "2027-01-05T00:00:00Z", ""), ""},
		"none":                       {"", ""},
	} {
		list = "[" + c.list + "]"
		if got, err := Find(t.Context(), server.URL, "0.5.1", now); err != nil || got != c.want {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	list = "<html>"
	if _, err := Find(t.Context(), server.URL, "0.5.1", now); err == nil {
		t.Error("no error for a page")
	}
	list, status = "[]", http.StatusForbidden
	if _, err := Find(t.Context(), server.URL, "0.5.1", now); err == nil {
		t.Error("no error when GitHub refuses")
	}
}
