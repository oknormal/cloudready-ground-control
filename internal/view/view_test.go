package view

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

func state(agents ...control.Agent) control.State {
	s := settings.Defaults()
	s.Account = "sam@example.com"
	return control.State{Called: "sam-desktop", Link: link.Status{State: link.Connected}, Settings: s, Sandbox: protocol.SandboxOn, Agents: agents}
}

func runs(name, product string, change func(*control.Agent)) control.Agent {
	a := control.Agent{Start: "start_" + name, Chat: "chat_" + name, Name: name, Product: product, State: protocol.Running}
	if change != nil {
		change(&a)
	}
	return a
}

func noras(product string, change func(*control.Agent)) control.Agent {
	a := runs("nora", product, change)
	a.By, a.Chat, a.Name = "Nora Lindqvist", "", ""
	return a
}

// text writes the agents as someone sees them: those that need the person, and then the products.
func text(v State) string {
	var lines []string
	agents := func(all []Agent) {
		for _, a := range all {
			lines = append(lines, fmt.Sprintf("  %s: %s", a.Name, a.Doing.Text))
		}
	}
	lines = append(lines, v.Name+": "+v.Count, v.Status.Text)
	agents(v.Needs)
	for _, p := range v.Products {
		lines = append(lines, p.Name)
		agents(p.Agents)
	}
	return strings.Join(lines, "\n")
}

func TestWhatNeedsThePersonComesFirstAndThenTheProducts(t *testing.T) {
	works := func(a *control.Agent) { a.Working = true }
	v := Of(state(
		runs("Console agent, Orchard", "Orchard", works),
		runs("Gift wrapping", "Shop", func(a *control.Agent) { a.Asks = 1 }),
		runs("Blog", "blog", nil),
		noras("Shop", func(a *control.Agent) { a.Yours = []control.Yours{{Request: "request_1", By: "Nora Lindqvist"}} }),
		runs("Console agent, Shop", "Shop", works),
		runs("Prices", "Orchard", nil),
	))
	want := `sam-desktop: 6 of 6 agents, 2 working
2 need you
  Nora Lindqvist’s agent: Asks you something
  Gift wrapping: Asks you something in its chat
blog
  Blog: Waits for you to write
Orchard
  Console agent, Orchard: Working
  Prices: Waits for you to write
Shop
  Console agent, Shop: Working`
	if got := text(v); got != want {
		t.Errorf("got\n%s\n\nwant\n%s", got, want)
	}
	if v := Of(state()); v.Count != "No agents" || v.Status != (Status{"Connected", Good}) || v.Trouble != nil || v.Products != nil {
		t.Errorf("%+v", v)
	}
}

func TestHowAnAgentIs(t *testing.T) {
	for _, c := range []struct {
		change       func(*control.Agent)
		mine, theirs string // the short words, with ! when it needs the person at this computer
	}{
		{nil, "waiting", "waiting"},
		{func(a *control.Agent) { a.State = protocol.Starting }, "starting", "starting"},
		{func(a *control.Agent) { a.State = protocol.Waiting }, "waits for you!", "waits for you!"},
		{func(a *control.Agent) { a.Working = true }, "working", "working"},
		{func(a *control.Agent) { a.Working, a.Asks = true, 1 }, "needs you!", "waits for an answer"},
		{func(a *control.Agent) { a.Needs = protocol.Safeguard }, "needs you!", "waits for an answer"},
		{func(a *control.Agent) { a.Needs = protocol.Unknown }, "needs you!", "waits for an answer"},
		{func(a *control.Agent) { a.Needs = protocol.UsageLimit }, "at the usage limit", "at the usage limit"},
		{func(a *control.Agent) { a.Needs, a.Asks = protocol.UsageLimit, 1 }, "needs you!", "waits for an answer"},
	} {
		for _, one := range []struct {
			agent control.Agent
			want  string
		}{{runs("a", "Shop", c.change), c.mine}, {noras("Shop", c.change), c.theirs}} {
			got, needs := agent(one.agent)
			if needs {
				got.Short += "!"
			}
			if got.Short != one.want {
				t.Errorf("%+v is %q, not %q", one.agent, got.Short, one.want)
			}
			if got.Chat != (one.agent.By == "") {
				t.Errorf("%s: a chat to open is %v", got.Name, got.Chat)
			}
		}
	}
}

func TestQuestions(t *testing.T) {
	waits := noras("Shop", func(a *control.Agent) { a.State, a.Folder = protocol.Waiting, "~/shop" })
	one, _ := agent(waits)
	if want := (Question{ID: "start_nora", Title: "Start an agent for Nora Lindqvist?", Text: "Shop, in ~/shop", Yes: "Start", No: "Not now"}); len(one.Questions) != 1 || one.Questions[0] != want || !one.Waits {
		t.Errorf("%+v", one)
	}
	pushes := noras("Shop", func(a *control.Agent) {
		y := control.Yours{Request: "request_1", By: "Nora Lindqvist", Product: "Shop", Folder: "~/shop", Permission: protocol.AskedPushMain, Exact: "git push origin main"}
		d := y
		d.Request, d.Permission, d.Exact, d.Logins = "request_2", protocol.AskedDeploy, "make deploy\u202e", []string{"AWS"}
		// What set it off is said when the title doesn't say all of it
		n := d
		n.Request, n.Logins, n.Exact = "request_3", []string{}, "npm publish --tag next"
		n.Why = []protocol.Why{{Permission: protocol.AskedDeploy, Found: []string{"npm publish"}}}
		y.Why = []protocol.Why{{Permission: protocol.AskedPushMain, Found: []string{}}}
		a.Yours = []control.Yours{y, d, n}
	})
	one, _ = agent(pushes)
	for i, want := range []Question{
		{"request_1", "Nora Lindqvist’s agent wants to push to main, or merge", "Shop, in ~/shop. It uses your login for Git.", "git push origin main", "Allow once", "Don’t allow"},
		{"request_2", "Nora Lindqvist’s agent wants to deploy", "Shop, in ~/shop. The command, and all code of the project that it runs, can read your logins: AWS.", "make deploy\u202e", "Allow once", "Don’t allow"},
		{"request_3", "Nora Lindqvist’s agent wants to deploy", "Shop, in ~/shop. The command gets none of your logins for deploying.\nIt asks because of npm publish (“Deploy or publish”).",
			"npm publish --tag next", "Allow once", "Don’t allow"},
	} {
		if one.Questions[i] != want {
			t.Errorf("%+v", one.Questions[i])
		}
	}
}

func TestTrouble(t *testing.T) {
	at := func(change func(*control.State)) State { s := state(); change(&s); return Of(s) }
	for _, c := range []struct {
		v             State
		status, title string
		do            Do
	}{
		{at(func(s *control.State) { s.Link.State = link.Pausing }), "Not connected", "CloudReady can’t be reached", TryAgain},
		{at(func(s *control.State) { s.Link.State = link.TooOld }), "Not connected", "There is a newer version of Outpost", ""},
		{at(func(s *control.State) { s.Link.State = link.LoggedOut }), "Logged out", "Logged out", LogIn},
		{at(func(s *control.State) { s.Broken = "a comma is missing" }), "No agent can start", "The settings are broken, so no agent starts", ""},
		{at(func(s *control.State) { s.HalfMoved, s.Agents = "it was stopped in the middle", nil }), "1 needs you", "Projects are only partly moved", FinishMove},
	} {
		if c.v.Trouble == nil || c.v.Status.Text != c.status || c.v.Trouble.Title != c.title || c.v.Trouble.Do != c.do || (c.do == "") != (c.v.Trouble.Label == "") {
			t.Errorf("%+v: %+v", c.v.Status, c.v.Trouble)
		}
	}
	if v := at(func(s *control.State) { s.Link.State, s.Notice = link.LoggedOut, "The code is KDRT-4821" }); v.Trouble.Text != "The code is KDRT-4821" || !v.Off {
		t.Errorf("%+v", v.Trouble)
	}
	if v := at(func(s *control.State) {
		s.HalfMoved, s.Moving, s.Moves = "it was stopped in the middle", true, []control.Moved{{ID: "moved_1"}}
	}); v.Status.Text != "Moving projects" ||
		v.Trouble != nil || v.Settings.Moves != nil {
		t.Errorf("%+v", v)
	}
	if v := at(func(s *control.State) { s.Ending = true }); v.Status.Text != "Stopping…" || !v.Settings.Locked || v.Trouble != nil {
		t.Errorf("%+v", v)
	}
}

func words(g Group) string {
	var all []string
	for _, s := range g.Settings {
		all = append(all, s.Label+": "+s.Word)
	}
	return strings.Join(all, "\n")
}

func TestSettings(t *testing.T) {
	s := state()
	home, _ := os.UserHomeDir()
	s.Settings.CommonFolder = filepath.Join(home, "dev")
	s.Refused = [control.Refused]string{1: "a.example", 3: "b.example"}
	v := Of(s).Settings
	if v.Limit != 6 || v.MostAgents != 50 || v.Locked {
		t.Errorf("%+v", v)
	}
	if !slices.Equal(v.Folders, []Folder{{Path: filepath.Join("~", "dev")}}) || !slices.Equal(v.Refused, []string{"a.example", "b.example"}) || v.Others.Settings != nil {
		t.Errorf("%+v", v)
	}
	if got := words(v.Sandbox); got != "Sandbox: On\nAgent’s internet: Allow\nBrowser, localhost: Restricted ports\nBrowser, public internet: Ask" {
		t.Error(got)
	}
	s.Settings.AgentLimit = 12
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Others: protocol.Yes}}
	v = Of(s).Settings
	if v.Limit != 12 || words(v.Others) != "Push to main, and merge: You are asked\nDeploy or publish: You are asked" {
		t.Errorf("%+v", v)
	}
	if strings.Contains(words(v.Permissions), "main, and merge: You") {
		t.Errorf("those of others are there twice: %s", words(v.Permissions))
	}
	for sandbox, want := range map[protocol.Sandbox]string{protocol.SandboxOff: "Off", protocol.SandboxNone: "None on this system"} {
		s.Sandbox = sandbox
		all := Of(s).Settings.Sandbox.Settings
		if all[0].Word != want || all[0].Gray != (sandbox == protocol.SandboxNone) || !all[1].Gray || !all[2].Gray || !all[3].Gray {
			t.Errorf("%s: %+v", sandbox, all)
		}
		if notes := Of(s).Settings.Sandbox.Notes; (len(notes) == 1 && strings.Contains(notes[0], "every project")) != (sandbox == protocol.SandboxOff) {
			t.Errorf("%s: %q", sandbox, notes)
		}
	}
}

func TestEverySettingCanBeSet(t *testing.T) {
	s := state()
	s.Graphics = true
	s.Settings.Products, s.Settings.Logins = []settings.Product{{ID: "prod_shop", Others: protocol.Yes}}, []string{"/home/sam/.aws"}
	v := Of(s).Settings
	seen := 0
	for _, g := range []Group{v.Permissions, v.Sandbox, v.Others} {
		for _, one := range g.Settings {
			seen++
			for _, value := range one.Values {
				now := s.Settings
				if err := change(&now, one.ID, value.Value); err != nil {
					t.Errorf("%s %s: %v", one.ID, value.Value, err)
				}
				after := s
				after.Settings, after.Sandbox = now, now.Sandbox
				w := Of(after).Settings
				if !slices.ContainsFunc(slices.Concat(w.Permissions.Settings, w.Sandbox.Settings, w.Others.Settings), func(is Setting) bool {
					return is.ID == one.ID && is.Value == value.Value && is.Word == value.Word
				}) {
					t.Errorf("%s isn't %s", one.ID, value.Value)
				}
			}
		}
	}
	// And those of one person
	s.Users = []control.Users{{Product: "prod_shop", Name: "Shop", All: []protocol.Person{fake.Nora}, People: 1}}
	for i, one := range Of(s).Settings.Own {
		for _, value := range one.Values {
			after := s
			if err := changeFor(&after.Settings, fake.Nora, one.ID, value.Value); err != nil {
				t.Errorf("%s %s: %v", one.ID, value.Value, err)
			}
			if is := Of(after).Settings.Users[0].All[0].Is[i]; is != value.Value {
				t.Errorf("%s is %s and not %s", one.ID, is, value.Value)
			}
		}
	}
	if seen != len(settings.Choices)+1 {
		t.Errorf("%d settings", seen)
	}
	if change(&s.Settings, "server", "x") == nil {
		t.Error("something else can be set")
	}
}

// An answer in a chat opens logins that nobody opened here before, so that can be switched off whenever deploying takes logins.
func TestLoginsByChat(t *testing.T) {
	for _, c := range []struct {
		deploy  protocol.Permission
		sandbox protocol.Sandbox
		logins  []string
		want    bool
	}{
		{protocol.Never, protocol.SandboxOn, nil, false},
		{protocol.Ask, protocol.SandboxOn, nil, true},
		{protocol.Allow, protocol.SandboxOn, nil, true},
		{protocol.Ask, protocol.SandboxOn, []string{"/home/sam/.aws"}, true},
	} {
		s := state()
		s.Settings.Permissions.Deploy, s.Sandbox, s.Settings.Logins = c.deploy, c.sandbox, c.logins
		if got := slices.ContainsFunc(Of(s).Settings.Permissions.Settings, func(one Setting) bool { return one.ID == "chat-logins" }); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

func TestUsers(t *testing.T) {
	s := state()
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Others: protocol.Yes}, {ID: "prod_blog", Others: protocol.Yes}}
	if v := Of(s).Settings; v.Users != nil || v.Own != nil || len(v.Others.Notes) != 1 {
		t.Errorf("nobody is named, and there are %+v", v.Users)
	}
	kim, omar, other := protocol.Person{ID: "person_kim", Name: "kim"}, protocol.Person{ID: "person_omar", Name: "Omar"}, protocol.Person{ID: "person_anna", Name: "Omar"}
	s.Users = []control.Users{{Product: "prod_shop", Name: "Shop", All: []protocol.Person{omar, fake.Nora, other, kim}, People: 6}, {Product: "prod_blog", Name: "Blog", All: []protocol.Person{fake.Nora}, People: 1}}
	if err := s.Settings.SetFor(fake.Nora, "deploy", "never"); err != nil {
		t.Fatal(err)
	}
	s.Settings.Permissions.Commands = protocol.Ask
	v := Of(s)
	got := ""
	for _, u := range v.Settings.Users {
		got += fmt.Sprintf("%s, %d more\n", u.Product, u.More)
		for _, p := range u.All {
			got += fmt.Sprintf("  %s %s %v %v\n", p.Name, p.ID, p.Own, p.Is)
		}
	}
	if want := `Shop, 2 more
  Nora Lindqvist person_nora true [allow allow allow allow ask runner never]
  kim person_kim false [allow allow allow allow ask runner runner]
  Omar person_anna false [allow allow allow allow ask runner runner]
  Omar person_omar false [allow allow allow allow ask runner runner]
Blog, 0 more
  Nora Lindqvist person_nora true [allow allow allow allow ask runner never]
`; got != want {
		t.Error(got)
	}
	w := v.Window()
	for _, one := range []struct {
		act  window.Action
		want bool
	}{
		{window.Action{Do: window.SetFor, Who: "person_kim", ID: "deploy", Value: "person"}, true},
		{window.Action{Do: window.SetFor, Who: "person_kim", ID: "deploy", Value: "allow"}, false},
		{window.Action{Do: window.SetFor, Who: "person_kim", ID: "commands", Value: "never"}, true},
		{window.Action{Do: window.SetFor, Who: "person_kim", ID: "commands", Value: "allow"}, false}, // more than the runner
		{window.Action{Do: window.SetFor, Who: "person_kim", ID: "sandbox", Value: "off"}, false},
		{window.Action{Do: window.SetFor, Who: "person_else", ID: "deploy", Value: "never"}, false},
		{window.Action{Do: window.SetFor, ID: "deploy", Value: "never"}, false},
		{window.Action{Do: window.AsOthers, Who: "person_nora"}, true},
		{window.Action{Do: window.AsOthers, Who: "person_kim"}, false}, // has nothing of their own
		{window.Action{Do: window.AsOthers}, false},
	} {
		if got := w.Allows(one.act) == nil; got != one.want {
			t.Errorf("%+v: %v", one.act, got)
		}
		if is := v.Pressed(one.act); is != (Action{Do: Do(one.act.Do), ID: one.act.ID, Value: one.act.Value, Who: one.act.Who}) {
			t.Errorf("%+v", is)
		}
	}
}

// The setting for the graphics card is only there where it does something, or did.
func TestGraphicsCard(t *testing.T) {
	for _, c := range []struct {
		offered bool
		is      protocol.Permission
		sandbox protocol.Sandbox
		want    string
	}{
		{false, protocol.Never, protocol.SandboxOn, ""}, {false, protocol.Allow, protocol.SandboxOn, "Allow"}, {true, protocol.Never, protocol.SandboxOn, "Never"},
		{true, protocol.Allow, protocol.SandboxOn, "Allow"}, {true, protocol.Never, protocol.SandboxOff, "Never, gray"},
	} {
		s := state()
		s.Graphics, s.Settings.Graphics, s.Sandbox = c.offered, c.is, c.sandbox
		v, got := Of(s).Settings.Sandbox, ""
		for _, one := range v.Settings {
			if one.ID == settings.GraphicsCard {
				if got = one.Word; one.Gray {
					got += ", gray"
				}
			}
		}
		if got != c.want || slices.Contains(v.Notes, forCards) != (c.want != "" && c.sandbox == protocol.SandboxOn) {
			t.Errorf("%+v: %q, %q", c, got, v.Notes)
		}
	}
}

func TestRestart(t *testing.T) {
	early := func(a *control.Agent) { a.Earlier = true }
	for want, s := range map[string]control.State{
		"": state(runs("a", "Shop", nil), runs("b", "Shop", func(a *control.Agent) { a.Restarting = true })),
		"1 agent still has the earlier permissions, Restart 1 agent":    state(runs("a", "Shop", early), runs("b", "Shop", nil)),
		"2 agents still have the earlier permissions, Restart 2 agents": state(runs("a", "Shop", early), noras("Shop", early)),
	} {
		v := Of(s).Settings
		got := ""
		if r := v.Restart; r != nil {
			got = r.Title + ", " + r.Label
		}
		if notes := v.window().Groups[0].Notes; got != want || slices.Contains(notes, forAll) != (want == "") {
			t.Errorf("%q, %q", got, notes)
		}
	}

	s := state(runs("Prices", "Shop", func(a *control.Agent) { a.Restarting, a.Asks, a.Needs = true, 1, protocol.UsageLimit }))
	s.Lost = []control.Lost{
		{Start: "start_1", Chat: "chat_1", Name: "Blog", Product: "Shop", Reason: protocol.NotLoggedIn},
		{Start: "start_2", By: "Nora Lindqvist", Product: "Shop", Reason: protocol.Other},
	}
	v := Of(s)
	if got := text(v); got != `sam-desktop: 1 of 6 agents, none working
2 need you
  Blog: Didn’t come back after the restart: Claude Code isn’t logged in
  Nora Lindqvist’s agent: Didn’t come back after the restart: the log says why
Shop
  Prices: Restarting` {
		t.Error(got)
	}
	w := v.Window()
	for _, one := range []struct {
		act  window.Action
		want bool
	}{
		{window.Action{Do: window.Seen, ID: "start_1"}, true}, {window.Action{Do: window.OpenChat, ID: "start_1"}, true}, {window.Action{Do: window.OpenChat, ID: "start_2"}, false},
		{window.Action{Do: window.Stop, ID: "start_1"}, false}, {window.Action{Do: window.Seen, ID: "start_Prices"}, false}, {window.Action{Do: window.Stop, ID: "start_Prices"}, true}, {window.Action{Do: window.Restarts}, false},
	} {
		if got := w.Allows(one.act) == nil; got != one.want {
			t.Errorf("%+v: %v", one.act, got)
		}
	}
}

// What is paused or stopped in CloudReady is below the name, and says of which product when there are several.
func TestWhatIsHeld(t *testing.T) {
	s := control.State{Link: link.Status{State: link.Connected}, Settings: settings.Defaults()}
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Name: "Shop"}}
	line := func() string { return Of(s).Window().Line }
	if got := line(); got != "No agents" {
		t.Error(got)
	}
	s.Held = []control.Held{{Name: "Shop", Work: protocol.Paused}}
	if got := line(); got != "No agents. Paused in CloudReady" {
		t.Error(got)
	}
	s.Settings.Products = append(s.Settings.Products, settings.Product{ID: "prod_blog", Name: "Blog"}, settings.Product{ID: "prod_mail", Name: "Mail"})
	s.Held = append(s.Held, control.Held{Name: "Mail", Work: protocol.Halted}, control.Held{Name: "Blog", Work: protocol.Paused})
	if got := line(); got != "No agents. Paused in CloudReady: Blog, Shop. Stopped in CloudReady: Mail" {
		t.Error(got)
	}
}
