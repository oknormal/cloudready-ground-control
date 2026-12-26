// Package newest asks GitHub for the version of the latest release of Outpost. The request has nothing in it about the person or the
// computer: no credential, no id and not even the version that runs here. What is done with a newer one is in package update.
package newest

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Releases is the page with all releases.
const Releases = "https://github.com/oknormal/cloudready-outpost/releases"

// wait is how long "status" can take longer for this, such as without a connection.
const wait = 3 * time.Second

// Release gives the version of the latest release, such as "1.2.3". releases is Releases, except in tests. GitHub sends "latest" on to the
// page of that release, so the version is in the address. That needs no login, and no answer has to be read.
func Release(ctx context.Context, releases string) (string, error) {
	ctx, done := context.WithTimeout(ctx, wait)
	defer done()
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, releases+"/latest", nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "outpost")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	answer, err := client.Do(request)
	if err != nil {
		return "", err
	}
	answer.Body.Close()
	_, version, found := strings.Cut(answer.Header.Get("Location"), "/releases/tag/v")
	if _, ok := read(version); !found || !ok {
		return "", errors.New("there is no release to compare with")
	}
	return version, nil
}

// List is where GitHub says which releases there are and since when.
const List = "https://api.github.com/repos/oknormal/cloudready-outpost/releases?per_page=30"

// Rests is how long a release has to be out before an Outpost takes it by itself, so that a bad one can be taken back before most have it.
const Rests = 24 * time.Hour

// Find gives the version of the newest release that is newer than own and has been out for Rests, or nothing. list is List, except in tests. A newer release
// that is still too young doesn't hide the one before it, and one that was taken back isn't there any more. Drafts and pre-releases don't count.
func Find(ctx context.Context, list, own string, now time.Time) (string, error) {
	ctx, done := context.WithTimeout(ctx, 30*time.Second)
	defer done()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, list, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("User-Agent", "outpost")
	request.Header.Set("Accept", "application/vnd.github+json")
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		return "", err
	}
	defer answer.Body.Close()
	if answer.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub answered with %s", answer.Status)
	}
	var all []struct {
		Tag   string    `json:"tag_name"`
		Draft bool      `json:"draft"`
		Early bool      `json:"prerelease"`
		Since time.Time `json:"published_at"`
	}
	if err := json.UnmarshalRead(io.LimitReader(answer.Body, 16<<20), &all); err != nil {
		return "", fmt.Errorf("the list of releases can't be read: %w", err)
	}
	best := ""
	for _, r := range all {
		name, tagged := strings.CutPrefix(r.Tag, "v")
		is, ok := read(name)
		if !tagged || !ok || is.early || r.Draft || r.Early || r.Since.IsZero() || now.Sub(r.Since) < Rests || !Newer(name, own) {
			continue
		}
		if best == "" || Newer(name, best) {
			best = name
		}
	}
	return best, nil
}

// pattern is a version as releases have it: three numbers, and for a release candidate something after a "-".
var pattern = regexp.MustCompile(`^([0-9]{1,9})\.([0-9]{1,9})\.([0-9]{1,9})(-[0-9A-Za-z.]+)?$`)

type version struct {
	numbers [3]int
	early   bool // a release candidate or a build from source, which comes before the release with the same numbers
}

func read(text string) (version, bool) {
	parts := pattern.FindStringSubmatch(text)
	if parts == nil {
		return version{}, false
	}
	v := version{early: parts[4] != ""}
	for i := range v.numbers {
		v.numbers[i], _ = strconv.Atoi(parts[i+1])
	}
	return v, true
}

// FromSource says that this version isn't one of a release, so there is nothing to compare it with.
func FromSource(own string) bool { return strings.HasSuffix(own, "-dev") }

// Newer says whether latest is a newer version than own.
func Newer(latest, own string) bool {
	l, ok := read(latest)
	o, fine := read(own)
	if !ok || !fine {
		return false
	}
	for i := range l.numbers {
		if l.numbers[i] != o.numbers[i] {
			return l.numbers[i] > o.numbers[i]
		}
	}
	return o.early && !l.early
}
