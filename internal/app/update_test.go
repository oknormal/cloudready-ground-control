package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// updates has the Outpost of a test find a newer version, which can't be fetched.
func updates(t *testing.T) *trial {
	r := set(t)
	r.Program = filepath.Join(filepath.Dir(r.Folder), "bin", "outpost")
	os.Mkdir(filepath.Dir(r.Program), 0o700)
	os.WriteFile(r.Program, nil, 0o755)
	times := update.Usual
	times.Tick, times.First = 20*time.Millisecond, time.Millisecond
	r.Updates = &Updates{Times: times, Find: func(context.Context, string, time.Time) (string, error) { return "0.2.0", nil },
		Get: func(context.Context, string, string, bool) (map[string]string, error) { return nil, update.ErrRefused }}
	r.service.app = r.App
	r.service.app.Out = r.out
	return r
}

func (r *trial) may(want string) {
	r.t.Helper()
	fake.Eventually(r.t, "updates are "+want, func() bool { s, _ := r.Store.Load(); return s.Updates == want })
}

func TestInstallAsksAboutUpdates(t *testing.T) {
	for answer, want := range map[ask.Answer]string{ask.Yes: settings.On, ask.No: settings.Off} {
		r := updates(t)
		r.person.Answers <- ask.Yes
		r.person.Answers <- answer
		if _, err := r.install(); err != nil {
			t.Fatal(err)
		}
		r.may(want)
		if asked := r.person.Asked(); len(asked) != 2 || asked[1].Title != update.MayIt.Title {
			t.Errorf("asked %+v", asked)
		}
	}
}

func TestInstallIsToldAboutUpdates(t *testing.T) { // the person chose on the page of CloudReady
	for value, text := range map[string]string{"on": "Outpost updates itself while no agent works.", "off": "Outpost doesn’t update itself."} {
		r := updates(t)
		r.person.Answers <- ask.Yes
		if _, err := r.install("--updates", value); err != nil {
			t.Fatal(err)
		}
		r.may(value)
		if asked := r.person.Asked(); len(asked) != 1 || !strings.Contains(asked[0].Text, text) {
			t.Errorf("asked %+v", asked)
		}
	}
	if _, err := updates(t).install("--updates", "sometimes"); err == nil {
		t.Error("another value")
	}
}

func TestUpdateCommand(t *testing.T) {
	r := updates(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install("--updates", "off"); err != nil {
		t.Fatal(err)
	}
	fake.Eventually(t, "it knows of a newer one", func() bool { return strings.Contains(r.must("status"), "Version 0.2.0 is there") })
	has(t, r.must("status"), "Out of date", "outpost update")

	// The person has to agree, whoever typed it
	r.person.Answers <- ask.No
	if _, err := r.do("update", "--by-itself", "on"); err == nil {
		t.Error("it was changed without a yes")
	}
	r.may(settings.Off)
	r.person.Answers <- ask.No
	if _, err := r.do("update"); err == nil {
		t.Error("it was updated without a yes")
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("update"), "0.2.0")
	fake.Eventually(t, "it says why not", func() bool { return strings.Contains(r.must("status"), "didn’t pass the check") })
	r.person.Answers <- ask.Yes
	r.must("update", "--by-itself", "on")
	r.may(settings.On)
}

func TestUpdateOfABuildFromSource(t *testing.T) {
	r := updates(t)
	r.Version, r.service.app.Version = "0.1.0-dev", "0.1.0-dev"
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	fake.Eventually(t, "it says why", func() bool { return strings.Contains(r.must("status"), "built from its source") })
	if _, err := r.do("update"); err == nil || !strings.Contains(err.Error(), "built from its source") {
		t.Error(err)
	}
	if asked := r.person.Asked(); len(asked) != 1 {
		t.Errorf("asked %+v", asked)
	}
}
