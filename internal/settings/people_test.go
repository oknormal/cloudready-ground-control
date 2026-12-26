package settings

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

var (
	nora = protocol.Person{ID: "person_nora", Name: "Nora Lindqvist"}
	omar = protocol.Person{ID: "person_omar", Name: "Omar Haddad"}
)

func set(t *testing.T, s *Settings, who protocol.Person, flag, value string) {
	t.Helper()
	if err := s.SetFor(who, flag, value); err != nil {
		t.Fatal(err)
	}
}

// A file as Outpost 0.5 writes it. Everyone may exactly what they could before.
func TestTakesOverVersion3(t *testing.T) {
	const before = `{
  "version": 3,
  "server": "https://cloudready.dev",
  "account": "sam@example.com",
  "runner": "person_sam",
  "products": [
    {
      "id": "prod_shop",
      "name": "Shop",
      "folder": "FOLDER",
      "others": "yes",
      "refused": false
    }
  ],
  "commonFolder": "",
  "keepFolders": false,
  "earlier": [],
  "permissions": {
    "newChat": "ask",
    "edit": "allow",
    "commands": "ask",
    "internet": "listed",
    "commit": "allow",
    "pullRequest": "never",
    "pushMain": "allow",
    "deploy": "ask"
  },
  "browserLocalhost": "own-ports",
  "browserInternet": "ask",
  "sandbox": "on",
  "othersPushMain": "person",
  "othersDeploy": "never",
  "chatLogins": "never",
  "websites": [
    "example.com"
  ],
  "agentLimit": 9,
  "logins": [],
  "prompt": "Use the RTX 4090."
}
`
	folder := filepath.ToSlash(t.TempDir())
	text := strings.Replace(before, "FOLDER", folder, 1)
	s := store(t)
	written(t, s, text)
	want := Defaults()
	want.Account, want.Runner, want.AgentLimit, want.Websites, want.Prompt = "sam@example.com", "person_sam", 9, []string{"example.com"}, "Use the RTX 4090."
	want.Products = []Product{{ID: "prod_shop", Name: "Shop", Folder: folder, Others: protocol.Yes}}
	want.Permissions = protocol.Permissions{NewChat: "ask", Edit: "allow", Commands: "ask", Internet: "listed", Commit: "allow", PullRequest: "never", PushMain: "allow", Deploy: "ask"}
	want.OthersPushMain, want.OthersDeploy, want.ChatLogins = protocol.AskThem, protocol.NeverMay, protocol.Never
	for range 2 {
		found, err := s.Load()
		if err != nil || !reflect.DeepEqual(found, want) {
			t.Fatalf("got  %+v, %v\nwant %+v", found, err, want)
		}
		if found.Graphics != protocol.Never || len(found.People) != 0 {
			t.Error("the update opened something")
		}
		theirs := found.For(nora.ID)
		if may := (protocol.Permissions{NewChat: "ask", Edit: "allow", Commands: "ask", Internet: "listed", Commit: "allow", PullRequest: "never", PushMain: "ask", Deploy: "never"}); theirs.Permissions != may ||
			theirs.OthersPushMain != protocol.AskThem {
			t.Errorf("someone else may %+v", theirs)
		}
	}
	if kept, err := os.ReadFile(s.before(3)); err != nil || string(kept) != text {
		t.Errorf("kept %q, %v", kept, err)
	}
	if now, err := os.ReadFile(s.File()); err != nil || !strings.Contains(string(now), `"version": 4`) {
		t.Errorf("wrote %s, %v", now, err)
	}
	// Once CloudReady keeps the starting prompt, it is nowhere here, and all else is still in both
	want.Prompt = ""
	if now, err := s.DropPrompt(); err != nil || !reflect.DeepEqual(now, want) {
		t.Errorf("%+v, %v", now, err)
	}
	for _, file := range []string{s.File(), s.before(3)} {
		if text, err := os.ReadFile(file); err != nil || strings.Contains(string(text), "4090") || !strings.Contains(string(text), `"othersPushMain": "person"`) {
			t.Errorf("%s has %s, %v", file, text, err)
		}
	}
	if err := s.Remove(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(s.Folder); err == nil {
		t.Error("something is left")
	}
}

// Whatever was chosen for someone, and whatever the runner changes after that.
func TestNobodyMayMoreThanTheRunner(t *testing.T) {
	less := map[protocol.Permission]int{protocol.Never: 0, protocol.Ask: 1, protocol.Allow: 2}
	flags := map[string]func(protocol.Permissions) protocol.Permission{
		"new-chat":     func(p protocol.Permissions) protocol.Permission { return p.NewChat },
		"edit":         func(p protocol.Permissions) protocol.Permission { return p.Edit },
		"commit":       func(p protocol.Permissions) protocol.Permission { return p.Commit },
		"pull-request": func(p protocol.Permissions) protocol.Permission { return p.PullRequest },
		"commands":     func(p protocol.Permissions) protocol.Permission { return p.Commands },
		"push-main":    func(p protocol.Permissions) protocol.Permission { return p.PushMain },
		"deploy":       func(p protocol.Permissions) protocol.Permission { return p.Deploy },
	}
	all := Defaults().ChoicesFor()
	if len(all) != len(flags) || len(all) != len(theirs) {
		t.Fatalf("%d choices for a person", len(all))
	}
	for _, choice := range all {
		get := flags[choice.Flag]
		var runner Choice
		for _, c := range Choices {
			if c.Flag == choice.Flag {
				runner = c
			}
		}
		for _, chosen := range choice.Values {
			for _, now := range runner.Values {
				s := Defaults()
				set(t, &s, nora, choice.Flag, string(chosen))
				if err := runner.Set(&s, string(now)); err != nil {
					t.Fatal(err)
				}
				if err := s.check(); err != nil {
					t.Error(err)
				}
				may := get(s.For(nora.ID).Permissions)
				want, most := now, chosen
				if chosen == protocol.Permission(protocol.AskRunner) || chosen == protocol.Permission(protocol.AskThem) {
					most = protocol.Ask
				}
				if less[most] < less[now] {
					want = most
				}
				if may != want {
					t.Errorf("%s: chosen %s, the runner has %s: %s", choice.Flag, chosen, now, may)
				}
				// And what can be chosen now is never more either
				for _, c := range s.ChoicesFor() {
					if c.Flag != choice.Flag {
						continue
					}
					if len(c.Values) == 0 {
						t.Errorf("%s: nothing can be chosen", c.Flag)
					}
					for _, v := range c.Values {
						again := s
						set(t, &again, omar, c.Flag, string(v))
						if may := get(again.For(omar.ID).Permissions); less[may] > less[now] {
							t.Errorf("%s: %s gives %s", c.Flag, v, may)
						}
					}
				}
			}
		}
	}
}

func TestTwoPeopleWithDifferentPermissions(t *testing.T) {
	s := Defaults()
	set(t, &s, nora, "commands", "ask")
	set(t, &s, nora, "push-main", "person")
	set(t, &s, omar, "edit", "never")
	set(t, &s, omar, "deploy", "never")
	before := s
	hers, his, new := s.For(nora.ID), s.For(omar.ID), s.For("person_kim")
	if hers.Permissions.Commands != protocol.Ask || hers.Permissions.Edit != protocol.Allow || hers.OthersPushMain != protocol.AskThem || hers.OthersDeploy != protocol.AskRunner {
		t.Errorf("Nora: %+v", hers)
	}
	if his.Permissions.Commands != protocol.Allow || his.Permissions.Edit != protocol.Never || his.OthersPushMain != protocol.AskRunner || his.Permissions.Deploy != protocol.Never {
		t.Errorf("Omar: %+v", his)
	}
	if !reflect.DeepEqual(new, s.For("")) || new.Permissions.Commands != protocol.Allow || new.OthersDeploy != protocol.AskRunner {
		t.Errorf("someone new: %+v", new)
	}
	// What the runner changes counts for both, and what was chosen comes back with it
	s.Permissions.Commands, s.Permissions.Edit, s.OthersPushMain = protocol.Never, protocol.Ask, protocol.NeverMay
	if hers, his := s.For(nora.ID), s.For(omar.ID); hers.Permissions.Commands != protocol.Never || his.Permissions.Commands != protocol.Never ||
		hers.Permissions.Edit != protocol.Ask || hers.OthersPushMain != protocol.AskThem || his.OthersPushMain != protocol.NeverMay || his.Permissions.PushMain != protocol.Never {
		t.Errorf("Nora %+v\nOmar %+v", hers, his)
	}
	s.Permissions.Commands = protocol.Allow
	if s.For(nora.ID).Permissions.Commands != protocol.Ask || s.For(omar.ID).Permissions.Commands != protocol.Allow {
		t.Error("what was chosen is lost")
	}
	// Whoever has a copy keeps it
	set(t, &s, nora, "commands", "never")
	s.LikeOthers(omar.ID)
	if before.For(nora.ID).Permissions.Commands != protocol.Ask || !before.HasOwn(omar.ID) || s.HasOwn(omar.ID) {
		t.Error("a change reached a copy")
	}
}

func TestSetFor(t *testing.T) {
	s := Defaults()
	s.Runner = "person_sam"
	s.Permissions.Edit, s.Permissions.Deploy = protocol.Ask, protocol.Never
	for _, c := range []struct {
		who               protocol.Person
		flag, value, want string
	}{
		{nora, "edit", "allow", "your own agents can’t do more"},
		{nora, "deploy", "runner", "your own agents can’t do more"},
		{nora, "push-main", "allow", "--push-main can be runner, person, never"},
		{nora, "push-main", "ask", "--push-main can be runner, person, never"},
		{nora, "new-chat", "never", "--new-chat can be allow, ask"},
		{nora, "edit", "", "--edit can be"},
		{nora, "internet", "never", "the same for everyone"},
		{nora, "sandbox", "off", "the same for everyone"},
		{nora, "others-deploy", "never", "the same for everyone"},
		{nora, GraphicsCard, "allow", "the same for everyone"},
		{protocol.Person{ID: "person_sam", Name: "Sam Rivera"}, "edit", "never", "this is you"},
		{protocol.Person{ID: "../sam", Name: "Sam"}, "edit", "never", "doesn't fit"},
		{protocol.Person{ID: "person_x", Name: "Sam\nRivera"}, "edit", "never", "one line"},
	} {
		if err := s.SetFor(c.who, c.flag, c.value); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("--%s %s: %v", c.flag, c.value, err)
		}
	}
	if len(s.People) != 0 {
		t.Errorf("something was saved: %+v", s.People)
	}
	// Who has all that others have, has nothing of their own
	set(t, &s, nora, "commands", "ask")
	set(t, &s, nora, "commands", "allow")
	if s.HasOwn(nora.ID) || s.People == nil {
		t.Errorf("%+v", s.People)
	}
	for i := range protocol.MaxPeople {
		set(t, &s, protocol.Person{ID: fmt.Sprint("person_", i), Name: "Kim"}, "commands", "ask")
	}
	if s.SetFor(nora, "commands", "ask") == nil || s.SetFor(protocol.Person{ID: "person_7", Name: "Kim"}, "commands", "never") != nil || s.check() != nil {
		t.Error("there are too many or too few")
	}
}

func TestPeopleAreForgotten(t *testing.T) {
	s := Defaults()
	set(t, &s, nora, "commands", "never")
	set(t, &s, omar, "commands", "ask")
	if s.Called(map[string]string{nora.ID: "Nora Lind", "person_kim": "Kim"}) != true || s.People[0].Name != "Nora Lind" || s.People[1].Name != omar.Name || s.Called(map[string]string{nora.ID: "Nora Lind"}) {
		t.Errorf("%+v", s.People)
	}
	if s.ForgetPeople(func(string) bool { return true }) || !s.ForgetPeople(func(person string) bool { return person == omar.ID }) {
		t.Error("it doesn't say whether someone was forgotten")
	}
	if s.HasOwn(nora.ID) || s.For(nora.ID).Permissions.Commands != protocol.Allow || s.For(omar.ID).Permissions.Commands != protocol.Ask {
		t.Errorf("%+v", s.People)
	}
}

func TestWhatNobodyKnowsAllowsNothing(t *testing.T) {
	for _, pair := range [][2]protocol.Permission{{"", ""}, {"yes", protocol.Allow}, {protocol.Allow, "listed"}} {
		if got := Least(pair[0], pair[1]); got != protocol.Never {
			t.Errorf("%v: %s", pair, got)
		}
	}
	if may, who := asked(protocol.Allow, "allow"); may != protocol.Never || who != protocol.NeverMay {
		t.Errorf("%s, %s", may, who)
	}
}
