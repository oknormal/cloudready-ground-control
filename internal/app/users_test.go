package app

import (
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// shared is Outpost that runs, with a product that these people can use.
func shared(t *testing.T, users ...protocol.Person) *trial {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	r.must("stop")
	if _, err := r.Store.Change(func(s *settings.Settings) error {
		s.Runner = fake.Runs.ID
		s.Products = []settings.Product{{ID: fake.Product.ID, Name: fake.Product.Name, Folder: s.Folders()[0], Others: protocol.Yes}}
		s.CommonFolder = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := fake.Shared
	p.People, p.Users = len(users), users
	r.server.Has(p)
	r.must("start")
	r.server.Connected(2)
	fake.Eventually(t, "the users", func() bool { return len(users) == 0 || strings.Contains(r.must("permissions", "--users"), users[0].ID) })
	return r
}

func TestPermissionsOfOnePerson(t *testing.T) {
	omar, other := protocol.Person{ID: "person_omar", Name: "Omar Haddad"}, protocol.Person{ID: "person_other", Name: "omar haddad"}
	r := shared(t, fake.Nora, omar, other)
	has(t, r.must("permissions", "--users"), "Shop:", "Nora Lindqvist", "person_nora", "person_omar", "person_other")
	has(t, r.must("permissions", "--user", "nora lindqvist"), "What agents of Nora Lindqvist may do (person_nora):", "You are asked", "have the same")
	has(t, r.must("permissions", "--deploy", "person", "--user", "Nora Lindqvist", "--commands", "never"), "They are asked", "permissions of their own", "This counts at once")
	has(t, r.must("permissions", "--users"), "person_nora  own permissions")
	if hello := r.server.Connected(3); len(hello.People) != 1 || hello.People[0].ID != fake.Nora.ID || hello.People[0].Deploy != protocol.AskThem || hello.People[0].Commands != protocol.Never {
		t.Errorf("%+v", hello.People)
	}
	r.must("permissions", "--user=person_other", "--commit", "ask")

	before, _ := r.Store.Load()
	for _, one := range []struct{ arguments, want string }{
		{"--user|Omar Haddad|--deploy|never", "2 people are called Omar Haddad. Say which one it is by the id:\n  --user person_omar\n  --user person_other"},
		{"--user|Kim|--deploy|never", `"Kim" isn't one of those`},
		{"--user||--deploy|never", `"" isn't one of those`},
		{"--user|person_sam|--deploy|never", `isn't one of those`},
		{"--user|person_nora|--deploy|allow", "--deploy can be runner, person, never"},
		{"--user|person_nora|--sandbox|off", "--sandbox is the same for everyone"},
		{"--user|person_nora|--agent-limit|3", "--agent-limit is the same for everyone"},
		{"--user|person_nora|--others-deploy|never", "it is called --deploy"},
		{"--user|person_nora|--edit|ask|--internet|never", "--internet is the same for everyone"}, // and then nothing of it is changed
		{"--as-others", "--as-others needs --user"},
		{"--user|person_nora|--as-others|--edit|ask", "no other change"},
		{"--users|--edit|ask", "goes with nothing else"},
		{"--deploy|person", "--deploy can be"},
	} {
		if _, err := r.do(append([]string{"permissions"}, strings.Split(one.arguments, "|")...)...); err == nil || !strings.Contains(err.Error(), one.want) {
			t.Errorf("%s: %v", one.arguments, err)
		}
	}
	if after, _ := r.Store.Load(); len(after.People) != 2 || after.People[0] != before.People[0] || after.Permissions != before.Permissions {
		t.Errorf("%+v", after.People)
	}

	// Never more than the runner allows their own agents
	r.must("permissions", "--edit", "ask")
	if _, err := r.do("permissions", "--user", "person_nora", "--edit", "allow"); err == nil || !strings.Contains(err.Error(), "can only be ask, never") {
		t.Error(err)
	}
	has(t, r.must("permissions", "--user", "person_nora", "--as-others"), "have the same")
	if s, _ := r.Store.Load(); s.HasOwn(fake.Nora.ID) || !s.HasOwn(other.ID) {
		t.Errorf("%+v", s.People)
	}

	// Without the Outpost that runs, only those are known that have something of their own
	r.must("stop")
	has(t, r.must("permissions", "--users"), "With permissions of their own", "person_other", "isn't running")
	r.must("permissions", "--user", "Omar Haddad", "--commit", "never")
	if _, err := r.do("permissions", "--user", "person_nora", "--commit", "never"); err == nil || !strings.Contains(err.Error(), "isn't running") {
		t.Error(err)
	}
}

// What the window has for one person, a command can do too.
func TestEachPermissionOfAPersonHasACommand(t *testing.T) {
	r, tried := shared(t, fake.Nora), 0
	see := func() view.Settings {
		s, err := r.Store.Load()
		if err != nil {
			t.Fatal(err)
		}
		return view.Of(control.State{Settings: s, Sandbox: s.Sandbox, Users: []control.Users{{Product: "prod_shop", Name: "Shop", All: []protocol.Person{fake.Nora}, People: 1}}}).Settings
	}
	for i, one := range see().Own {
		for _, value := range one.Values {
			r.must("permissions", "--user", fake.Nora.ID, "--"+one.ID, value.Value)
			if is := see().Users[0].All[0].Is[i]; is != value.Value {
				t.Errorf("%s is %s after %s", one.ID, is, value.Value)
			}
			tried++
		}
	}
	if r.must("permissions", "--user", fake.Nora.ID, "--as-others"); see().Users[0].All[0].Own || tried != 20 {
		t.Error("they still have permissions of their own, or not all were tried:", tried)
	}
}

// There are no permissions for one product, and Outpost says so before it saves them.
func TestPermissionsCountInAllProducts(t *testing.T) {
	r, all := shared(t, fake.Nora), "This counts in all products that use this Outpost: Shop, Blog\n"
	for _, two := range []bool{false, true} {
		if two {
			r.must("stop")
			if _, err := r.Store.Change(func(s *settings.Settings) error { s.Give("prod_blog", "Blog", t.TempDir()); return nil }); err != nil {
				t.Fatal(err)
			}
		}
		for _, arguments := range []string{"--deploy never", "--deploy ask --sandbox on", "--user person_nora --deploy never", "--user person_nora --as-others"} {
			if !two || !strings.Contains(arguments, "person_nora") { // only the Outpost that runs knows her, until she has something of her own
				if said := r.must(append([]string{"permissions"}, strings.Fields(arguments)...)...); strings.HasPrefix(said, all) != two || strings.Contains(said, "all products") != two {
					t.Errorf("%s with two products %v: %s", arguments, two, said)
				}
			}
		}
		if strings.Contains(r.must("permissions"), "all products") {
			t.Error("it says so when nothing is changed")
		}
	}
	if _, err := r.Store.Change(func(s *settings.Settings) error { return s.SetFor(fake.Nora, "deploy", "never") }); err != nil {
		t.Fatal(err)
	}
	for _, arguments := range []string{"--commit never", "--as-others"} {
		if said := r.must(append([]string{"permissions", "--user", fake.Nora.ID}, strings.Fields(arguments)...)...); !strings.HasPrefix(said, all) {
			t.Errorf("%s: %s", arguments, said)
		}
	}
	if said, err := r.do("permissions", "--user", fake.Nora.ID, "--sandbox", "off"); err == nil || strings.Contains(said, "all products") {
		t.Error("it says so when nothing is saved:", said)
	}
}

// Whoever may less goes on to may less, also when the computer is connected anew.
func TestPermissionsOfAPersonAfterANewInstall(t *testing.T) {
	r := shared(t, fake.Nora)
	r.must("permissions", "--user", fake.Nora.ID, "--deploy", "never")
	r.must("logout")
	r.person.Answers <- ask.Yes
	if _, err := r.install("--deploy", "ask"); err != nil {
		t.Fatal(err)
	}
	if s, err := r.Store.Load(); err != nil || s.For(fake.Nora.ID).OthersDeploy != protocol.NeverMay || s.For("").OthersDeploy != protocol.AskRunner {
		t.Errorf("%+v, %v", s.People, err)
	}
}

func TestTheGraphicsCardOnTheCommandLine(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if noSandbox() {
		t.Skip("nothing closes it here")
	}
	card := "Agents use the graphics card"
	for _, one := range []struct {
		there, closes bool
		want          string
	}{{false, true, "no graphics card was found"}, {true, false, "nothing to allow"}} {
		r.Graphics = func() (bool, bool) { return one.there, one.closes }
		if _, err := r.do("permissions", "--graphics", "allow"); err == nil || !strings.Contains(err.Error(), one.want) {
			t.Error(err)
		}
		if strings.Contains(r.must("permissions", "--graphics", "never"), card) {
			t.Error("it is shown where it changes nothing")
		}
	}
	r.Graphics = func() (bool, bool) { return true, true }
	has(t, r.must("permissions"), card)
	has(t, r.must("permissions", "--graphics", "allow"), card, "can reach its driver")
	if s, _ := r.Store.Load(); s.Graphics != protocol.Allow {
		t.Error("it isn't open")
	}
	r.Graphics = func() (bool, bool) { return false, true } // the card is gone, and it can still be closed
	has(t, r.must("permissions"), card)
	r.must("permissions", "--graphics", "never")
}
