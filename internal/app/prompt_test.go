package app

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestPrompt(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	home, _ := filepath.EvalSymlinks(filepath.Dir(r.Folder)) // on macOS and Windows, temporary folders have another name too
	shop := filepath.Join(home, "shop")
	const told = "Outpost tells an agent for Shop in "
	has(t, r.must("prompt"), "YOUR PART", "you change it in CloudReady", "OUTPOST’S PART", told+shop)
	has(t, r.must("prompt", "--product", "Shop"), told+shop)
	if _, err := r.do("prompt", "--edit"); err == nil || !strings.Contains(err.Error(), "changed in CloudReady") {
		t.Error(err)
	}

	for _, wrong := range [][]string{{"--product", "Blog"}, {"It has an RTX 4090."}} {
		if _, err := r.do(append([]string{"prompt"}, wrong...)...); err == nil {
			t.Errorf("%q isn't refused", wrong)
		}
	}

	// One from before is of the computer, so it stays with another account, and is said before that
	if _, err := r.Store.Change(func(s *settings.Settings) error { s.Prompt = "It has an RTX 4090."; return nil }); err != nil {
		t.Fatal(err)
	}
	if said := r.must("prompt"); strings.Contains(said, "RTX") {
		t.Error(said)
	}
	r.must("logout")
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	now, err := r.Store.Load()
	if asked := r.person.Asked(); err != nil || now.Prompt != "It has an RTX 4090." || !strings.Contains(asked[len(asked)-1].Text, "Your starting prompt stays too, and everyone who can use this Outpost can read it") {
		t.Errorf("%q, %v, %+v", now.Prompt, err, asked)
	}

	// Folders in which an earlier version of Outpost had it edited go with it
	draft := filepath.Join(r.Store.Folder, settings.Drafts+"1")
	if err := os.Mkdir(draft, 0o700); err != nil {
		t.Fatal(err)
	}
	r.must("uninstall")
	if _, err := os.Stat(draft); !errors.Is(err, fs.ErrNotExist) {
		t.Error("a draft stays after Outpost is gone")
	}
}
