package control_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

var omar = protocol.Person{ID: "person_omar", Name: "Omar Haddad"}

func ofOmar(n int) protocol.Start {
	m := ofNora(n)
	m.By = omar
	return m
}

// used is the product of the tests, with these people in it.
func used(people int, users ...protocol.Person) protocol.ForProduct {
	p := fake.Shared
	p.People, p.Users = people, users
	return p
}

// lets changes one permission of one person, as the window does.
func (r *trial) lets(who protocol.Person, flag, value string) {
	r.t.Helper()
	if err := r.Change("a test", func(s *settings.Settings) error { return s.SetFor(who, flag, value) }); err != nil {
		r.t.Fatal(err)
	}
}

// with is a computer that is connected, whose product is used by these people.
func with(t *testing.T, product protocol.ForProduct, change func(*settings.Settings)) *trial {
	r := &trial{has: []protocol.ForProduct{product}}
	r.set(t, func(s *settings.Settings) {
		sharing(s)
		if change != nil {
			change(s)
		}
	})
	r.server.Connected(1)
	return r
}

// two has an agent of Nora and one of Omar, who both use the product.
func two(t *testing.T, change func(*settings.Settings)) (r *trial, hers, his *fake.Agent) {
	r = with(t, used(2, fake.Nora, omar), change)
	r.server.GiveKeys()
	r.server.Send(ofNora(1))
	hers = r.runner.Agent(t, 1)
	r.server.Send(ofOmar(2))
	return r, hers, r.runner.Agent(t, 2)
}

func TestTwoPeopleWithDifferentPermissions(t *testing.T) {
	r, hers, his := two(t, func(s *settings.Settings) {
		s.SetFor(fake.Nora, "commands", "ask")
		s.SetFor(fake.Nora, "deploy", "person")
		s.SetFor(omar, "push-main", "never")
	})
	if p := hers.Job.Settings.Permissions; p.Commands != protocol.Ask || p.PushMain != protocol.Ask || p.Edit != protocol.Allow {
		t.Errorf("Nora: %+v", p)
	}
	if p := his.Job.Settings.Permissions; p.Commands != protocol.Allow || p.PushMain != protocol.Never || p.Deploy != protocol.Ask {
		t.Errorf("Omar: %+v", p)
	}
	// Each question goes to whom that person's permission says
	if q, _ := r.wants(hers, t.Context(), protocol.AskedDeploy, "npm publish # hers"); q.To != protocol.ToPerson {
		t.Errorf("hers goes to %s", q.To)
	}
	if q, _ := r.wants(his, t.Context(), protocol.AskedDeploy, "npm publish # his"); q.To != protocol.ToRunner {
		t.Errorf("his goes to %s", q.To)
	}
	// And CloudReady hears what counts for each
	people := r.server.Hellos()[0].People
	want := []protocol.PersonMay{
		{ID: fake.Nora.ID, NewChat: "allow", Edit: "allow", Commands: "ask", Commit: "allow", PullRequest: "allow", PushMain: "runner", Deploy: "person"},
		{ID: omar.ID, NewChat: "allow", Edit: "allow", Commands: "allow", Commit: "allow", PullRequest: "allow", PushMain: "never", Deploy: "runner"},
	}
	if !reflect.DeepEqual(people, want) {
		t.Errorf("%+v", people)
	}
}

// The runner takes something away from their own agents, so nobody else has it either: also not the agents that run.
func TestAChangeOfTheRunnerCountsForEveryone(t *testing.T) {
	r, hers, his := two(t, func(s *settings.Settings) { s.SetFor(fake.Nora, "push-main", "person") })
	r.server.Send(start(3))
	mine := r.runner.Agent(t, 3)
	if err := r.Change("a test", func(s *settings.Settings) error {
		s.Permissions.Commands, s.Permissions.PushMain = protocol.Never, protocol.Never
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for who, a := range map[string]*fake.Agent{"Nora": hers, "Omar": his} {
		if s := a.Host.May(); s.Permissions.Commands != protocol.Never || s.Permissions.PushMain != protocol.Never || s.OthersPushMain != protocol.NeverMay || s.Permissions.Edit != protocol.Allow {
			t.Errorf("%s may %+v", who, s.Permissions)
		}
		if _, err := a.Host.Ask(t.Context(), protocol.AskedPushMain, "git push origin main", r.folder); !errors.Is(err, agents.ErrNotAllowed) {
			t.Errorf("%s was asked about: %v", who, err)
		}
	}
	if s := mine.Host.May(); s.Permissions != mine.Job.Settings.Permissions {
		t.Errorf("one of the runner may %+v", s.Permissions)
	}
	r.earlier("start_1 start_2 start_3")
	hello := r.server.Connected(2)
	if len(hello.People) != 1 || hello.People[0].Commands != protocol.Never || hello.People[0].PushMain != protocol.NeverMay {
		t.Errorf("%+v", hello.People)
	}
	// Taken back: what was given is only there for an agent that starts again
	if err := r.Change("a test", func(s *settings.Settings) error {
		s.Permissions.Commands, s.Permissions.PushMain = protocol.Allow, protocol.Ask
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.earlier("")
	if s := hers.Host.May(); s.Permissions.Commands != protocol.Allow || s.OthersPushMain != protocol.AskThem {
		t.Errorf("Nora may %+v", s)
	}
	r.server.Connected(3)
	r.server.Send(protocol.Stop{Start: "start_1"})
	r.states("start_1", "starting running stopped")
	r.lets(fake.Nora, "commands", "never")
	r.server.Connected(4)
	r.server.Send(ofNora(4))
	again := r.runner.Agent(t, 4)
	r.lets(fake.Nora, "commands", "allow")
	if s := again.Host.May(); s.Permissions.Commands != protocol.Never {
		t.Error("it got more than it started with")
	}
	r.earlier("start_4")
	r.restarts(1)
	if b := r.runner.Agent(t, 5); b.Host.May().Permissions.Commands != protocol.Allow || b.Job.By != fake.Nora.Name {
		t.Errorf("%+v", b.Job)
	}
}

func withdrawn(r *trial, request string) bool {
	return slices.ContainsFunc(r.server.Got(), func(m protocol.FromComputer) bool {
		return m == protocol.FromComputer(protocol.Withdraw{Request: request})
	})
}

func TestOpenQuestionsWhenPermissionsChange(t *testing.T) {
	r, hers, his := two(t, nil)
	// It goes to somebody else, and is another question for that
	q, got := r.wants(hers, t.Context(), protocol.AskedDeploy, "npm publish # hers")
	other, theirs := r.wants(his, t.Context(), protocol.AskedDeploy, "npm publish # his")
	if q.To != protocol.ToRunner {
		t.Fatalf("%+v", q)
	}
	r.lets(fake.Nora, "deploy", "person")
	r.server.Connected(2)
	var again protocol.AskPerson
	fake.Eventually(t, "the next question", func() bool {
		for _, m := range r.server.Got() {
			if one, ok := m.(protocol.AskPerson); ok && one.Exact == q.Exact && one.Request != q.Request {
				again = one
			}
		}
		return again.Request != ""
	})
	if again.To != protocol.ToPerson {
		t.Errorf("%+v", again)
	}
	if r.Answer(q.Request, true) {
		t.Error("the runner could still answer the first one")
	}
	r.server.Send(protocol.Answer{Request: q.Request, Allow: true}) // too late
	r.server.Send(protocol.Answer{Request: again.Request, Allow: true})
	if one := <-got; !one.Allow || one.err != nil {
		t.Errorf("%+v", one)
	}
	// That of the other person goes on
	if yours := r.Look().Agents[1].Yours; len(yours) != 1 || yours[0].Request != other.Request {
		t.Errorf("%+v", yours)
	}
	// Never is a no, whoever was asked, and also for what is only one of the reasons
	r.lets(omar, "deploy", "never")
	if one := <-theirs; one.Allow || !errors.Is(one.err, agents.ErrNotAllowed) {
		t.Errorf("%+v", one)
	}
	r.server.Connected(3)
	why, over := r.asked("make && git commit", func() (agents.Answer, error) {
		return hers.Host.Ask(t.Context(), protocol.AskedCommands, "make && git commit", r.folder, protocol.Why{Permission: protocol.AskedCommands}, protocol.Why{Permission: protocol.AskedCommit})
	})
	r.lets(fake.Nora, "commit", "never")
	if one := <-over; one.Allow || !errors.Is(one.err, agents.ErrNotAllowed) {
		t.Errorf("%+v", one)
	}
	if r.Look().Agents[0].Asks != 0 || r.Answer(why.Request, true) {
		t.Error("the question is still there")
	}
}

func TestANewChatOfSomeoneWhoHasToAsk(t *testing.T) {
	r := with(t, used(2, fake.Nora, omar), func(s *settings.Settings) { s.SetFor(fake.Nora, "new-chat", "ask") })
	r.server.Send(ofNora(1))
	r.states("start_1", "waiting")
	r.server.Send(ofOmar(2))
	r.states("start_2", "starting running")
	if !r.Decide("start_1", true) {
		t.Error("nobody could decide")
	}
	r.states("start_1", "waiting starting running")
}

func (r *trial) own(want ...protocol.Person) {
	r.t.Helper()
	ids := func(s settings.Settings) (list []string) {
		for _, o := range s.People {
			list = append(list, o.ID+" "+o.Name)
		}
		return list
	}
	var all []string
	for _, p := range want {
		all = append(all, p.ID+" "+p.Name)
	}
	fake.Eventually(r.t, "those with their own are "+strings.Join(all, ", "), func() bool {
		saved, err := r.store.Load()
		return err == nil && slices.Equal(ids(saved), all) && slices.Equal(ids(r.Look().Settings), all)
	})
}

func TestForgottenPeople(t *testing.T) {
	// Nobody is named yet, or not all of them
	r := with(t, used(4), func(s *settings.Settings) {
		s.SetFor(fake.Nora, "commands", "never")
		s.SetFor(omar, "commands", "never")
	})
	r.server.Has(used(3, omar, protocol.Person{ID: "person_kim", Name: "Kim"}))
	// The same person twice, and who runs the computer, don't make a list complete
	r.server.Has(used(3, omar, omar, fake.Runs))
	fake.Eventually(t, "the users", func() bool { u := r.Look().Users; return len(u) == 1 && len(u[0].All) == 1 && u[0].People == 3 })
	r.own(fake.Nora, omar)
	// An incomplete list of another product counts too: she can be in that
	more := protocol.ForProduct{ID: "prod_more", Name: "More", Others: protocol.Everyone, People: 300, Users: []protocol.Person{omar}}
	r.server.Has(used(1, omar), more)
	fake.Eventually(t, "the users", func() bool { u := r.Look().Users; return len(u) == 1 && u[0].People == 1 })
	r.own(fake.Nora, omar)
	// Now everyone is named, and he is called something else
	renamed := protocol.Person{ID: omar.ID, Name: "Omar H."}
	r.server.Has(used(1, renamed))
	r.own(renamed)
	if hello := r.server.Connected(2); len(hello.People) != 1 || hello.People[0].ID != omar.ID {
		t.Errorf("%+v", hello.People)
	}
	// She comes back, and is someone new
	r.server.Has(used(2, renamed, fake.Nora))
	r.server.Send(ofNora(1))
	if a := r.runner.Agent(t, 1); a.Job.Settings.Permissions.Commands != protocol.Allow {
		t.Errorf("%+v", a.Job.Settings.Permissions)
	}
	// No list says anything on a connection before that, and neither does no connection
	r.server.Speaks(protocol.Sharing)
	r.server.Drop()
	r.server.Connected(3)
	fake.Eventually(t, "no users", func() bool { return len(r.Look().Users) == 0 })
	r.server.Has(used(0))
	r.own(renamed)
	r.quit()
	r.own(renamed)
}

// What CloudReady says about people opens nothing, however wrong it is.
func TestNonsenseAboutPeople(t *testing.T) {
	r := with(t, used(1, fake.Nora), func(s *settings.Settings) { s.SetFor(fake.Nora, "commands", "never") })
	for _, users := range []string{
		`[{"id":"person_nora","name":"Nora","commands":"allow"}]`, `[{"id":"person_nora","name":"Nora\nLindqvist"}]`, `[{"id":"../nora","name":"Nora"}]`, `[{"id":"person_nora","name":""}]`,
		`[{"id":"person_nora"}]`, `{"person_nora":"Nora"}`, `null`,
	} {
		r.server.Raw(`{"type":"products","products":[{"id":"prod_shop","name":"Shop","others":"everyone","people":0,"work":"open","users":` + users + `}]}`)
	}
	r.server.Has(used(1, fake.Nora))
	r.server.Send(ofNora(1))
	if a := r.runner.Agent(t, 1); a.Job.Settings.Permissions.Commands != protocol.Never {
		t.Errorf("%+v", a.Job.Settings.Permissions)
	}
	r.own(fake.Nora)
	// One who says to be someone else by name is still who they are
	m := ofOmar(2)
	m.By.Name = "Kim"
	same := ofNora(3)
	same.By.ID = "person_other"
	r.server.Send(m)
	r.server.Send(same)
	if a := r.runner.Agent(t, 3); a.Job.Settings.Permissions.Commands != protocol.Allow {
		t.Errorf("someone with the name of Nora: %+v", a.Job.Settings.Permissions)
	}
}

func TestTheGraphicsCardInTheHello(t *testing.T) {
	for _, c := range []struct {
		there, closes bool
		sandbox       protocol.Sandbox
		is            protocol.Permission
		want, offered bool
	}{
		{false, true, protocol.SandboxOn, protocol.Allow, false, false},
		{true, true, protocol.SandboxOn, protocol.Never, false, true},
		{true, true, protocol.SandboxOn, protocol.Allow, true, true},
		{true, true, protocol.SandboxOff, protocol.Never, true, true},
		{true, false, protocol.SandboxOn, protocol.Never, true, false},
	} {
		r := &trial{graphics: func() (bool, bool) { return c.there, c.closes }}
		r.set(t, func(s *settings.Settings) { s.Sandbox, s.Graphics = c.sandbox, c.is })
		if hello := r.server.Connected(1); hello.GraphicsForAgents != c.want || r.Look().Graphics != c.offered {
			t.Errorf("%+v: %v, %v", c, hello.GraphicsForAgents, r.Look().Graphics)
		}
		if !c.offered {
			continue
		}
		r.server.GiveKeys()
		r.server.Send(start(1))
		r.runner.Agent(t, 1)
		other := map[protocol.Permission]protocol.Permission{protocol.Allow: protocol.Never, protocol.Never: protocol.Allow}[c.is]
		if err := r.Change("a test", func(s *settings.Settings) error { s.Graphics = other; return nil }); err != nil {
			t.Fatal(err)
		}
		r.earlier("start_1") // it keeps what it started with
	}
}
