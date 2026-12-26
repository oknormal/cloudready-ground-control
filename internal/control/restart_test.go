package control_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// deploys changes what running agents may do.
func (r *trial) deploys(is protocol.Permission) {
	r.t.Helper()
	if err := r.Change("a test", func(s *settings.Settings) error { s.Permissions.Deploy = is; return nil }); err != nil {
		r.t.Fatal(err)
	}
}

func (r *trial) restarts(want int) {
	r.t.Helper()
	if n, err := r.Restart("in a test"); n != want || err != nil {
		r.t.Fatalf("%d restart, %v", n, err)
	}
}

// earlier are the starts of the agents that have earlier settings, and those that are being restarted with "+".
func earlier(s control.State) string {
	var all []string
	for _, a := range s.Agents {
		if a.Earlier {
			all = append(all, a.Start)
		}
		if a.Restarting {
			all = append(all, "+"+a.Start)
		}
	}
	return strings.Join(all, " ")
}

func (r *trial) earlier(want string) {
	r.t.Helper()
	fake.Eventually(r.t, "earlier settings or restarting: "+want+", not "+earlier(r.Look()), func() bool { return earlier(r.Look()) == want })
}

func TestRestart(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	a := running(t, r)
	a.Host.Working(true)
	r.restarts(0) // nothing is different
	if err := r.Change("a test", func(s *settings.Settings) error {
		s.AgentLimit = 1
		s.Permissions.NewChat = protocol.Ask // it has its approval
		s.AddWebsite("example.com")          // counts at once
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.earlier("")
	r.deploys(protocol.Never)
	r.earlier("start_1")
	r.deploys(protocol.Ask) // the change is taken back
	r.earlier("")
	r.deploys(protocol.Never)
	r.restarts(1)

	b := r.runner.Agent(t, 2)
	if a.Ctx.Err() == nil {
		t.Error("the program of before is still there")
	}
	if b.Job.Start != "start_1" || b.Job.Resume != "session-1" || b.Job.Settings.Permissions.Deploy != protocol.Never || b.Job.Address != r.server.URL+"/mcp/"+fake.KeyNumber(1) {
		t.Errorf("%+v", b.Job)
	}
	r.earlier("")
	s := r.Look()
	if one := s.Agents[0]; len(s.Agents) != 1 || one.State != protocol.Running || one.Working || len(s.Lost) != 0 {
		t.Errorf("%+v", s)
	}
	// To CloudReady it is the same agent all the time, and nobody was asked whether it may start.
	r.states("start_1", "starting running")
	if len(r.person.Asked()) != 0 {
		t.Error(r.person.Asked())
	}
	// What the one of before still says doesn't count.
	a.Host.Running("session-old")
	a.Host.Page(nil)
	r.deploys(protocol.Allow)
	r.restarts(1)
	if c := r.runner.Agent(t, 3); c.Job.Resume != "session-1" || c.Job.Address != r.server.URL+"/mcp/"+fake.KeyNumber(2) {
		t.Errorf("%+v", c.Job)
	}
	r.server.Send(protocol.Stop{Start: "start_1"})
	r.states("start_1", "starting running stopped")
}

func TestRestartTakesTheQuestionBack(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Permissions.Deploy = protocol.Ask })
	r.server.Connected(1)
	r.server.GiveKeys()
	a := running(t, r)
	said := make(chan error, 1)
	go func() {
		_, err := a.Host.Ask(context.Background(), protocol.AskedDeploy, "make deploy", r.folder)
		said <- err
	}()
	asked := func() (all []protocol.AskPerson) {
		for _, m := range r.server.Got() {
			if q, ok := m.(protocol.AskPerson); ok {
				all = append(all, q)
			}
		}
		return all
	}
	fake.Eventually(t, "the question", func() bool { return len(asked()) == 1 })
	r.deploys(protocol.Never)
	r.server.Connected(2) // it says hello again after a change, with the question
	r.restarts(1)
	if err := <-said; err == nil {
		t.Error("nobody answered")
	}
	first := asked()[0].Request
	fake.Eventually(t, "the question is taken back", func() bool { return count(r, protocol.Withdraw{Request: first}) == 1 })
	r.runner.Agent(t, 2)
	r.server.Send(protocol.Answer{Request: first, Allow: true}) // it was on its way
	r.earlier("")
	if s := r.Look(); s.Agents[0].Asks != 0 {
		t.Errorf("%+v", s.Agents)
	}
}

func TestRestartOneAfterTheOther(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	for n := range 3 {
		r.server.Send(start(n + 1))
		r.runner.Agent(t, n+1)
	}
	r.deploys(protocol.Never)
	goes, began := make(chan error), make(chan string, 10)
	r.runner.Before(func(ctx context.Context, job agents.Job) error {
		began <- job.Start
		select {
		case err := <-goes:
			return err
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	r.restarts(3)
	r.restarts(0) // the same press again
	if one := <-began; one != "start_1" {
		t.Error(one)
	}
	r.earlier("+start_1 +start_2 +start_3")
	fake.Never(t, "the second one ended before the first one was back", func() bool { return len(began) > 0 || r.runner.Agent(t, 2).Ctx.Err() != nil })

	// The first one doesn't come back, and says why. The second one goes on.
	goes <- &agents.Failure{Reason: protocol.NotLoggedIn, Err: errors.New("no login")}
	r.states("start_1", "starting running failed:not-logged-in")
	if one := <-began; one != "start_2" {
		t.Error(one)
	}
	if l := r.Look().Lost; len(l) != 1 || l[0].Start != "start_1" || l[0].Chat != "chat_1" || l[0].Name != "Why?" || l[0].Reason != protocol.NotLoggedIn {
		t.Errorf("%+v", l)
	}
	// The person stops the second one while it restarts.
	r.StopAgent("start_2")
	r.states("start_2", "starting running stopped")
	// A change while one restarts can come too late for it, so that is offered again.
	<-began
	r.deploys(protocol.Ask)
	goes <- nil
	r.earlier("start_3")
	r.runner.Before(nil)
	r.restarts(1)
	r.earlier("")
	if l := r.Look().Lost; len(l) != 1 {
		t.Errorf("%+v", l)
	}
	if !r.Seen("start_1") || r.Seen("start_1") || len(r.Look().Lost) != 0 {
		t.Error("it is still shown")
	}
}

func TestRestartThatIsTakenBack(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	for n := range 2 {
		r.server.Send(start(n + 1))
		r.runner.Agent(t, n+1)
	}
	r.deploys(protocol.Never)
	began, goes := make(chan struct{}, 1), make(chan struct{})
	r.runner.Before(func(context.Context, agents.Job) error { began <- struct{}{}; <-goes; return nil })
	r.restarts(2)
	<-began
	r.deploys(protocol.Ask)
	close(goes)
	r.earlier("start_1") // unlike the second one, which has the settings of now
	if r.runner.Agent(t, 2).Ctx.Err() != nil || r.runner.Count() != 3 {
		t.Error("the second one was restarted for nothing")
	}
}

func TestOutpostEndsWhileItRestarts(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	running(t, r)
	r.deploys(protocol.Never)
	began := make(chan struct{})
	r.runner.Before(func(ctx context.Context, _ agents.Job) error { close(began); <-ctx.Done(); return ctx.Err() })
	r.restarts(1)
	<-began
	r.quit()
	r.states("start_1", "starting running cut-off") // so CloudReady starts it again with the next Outpost
	if l := r.Look().Lost; len(l) != 0 {
		t.Errorf("%+v", l)
	}
	if n, err := r.Restart("in a test"); n != 0 || err == nil {
		t.Error("it restarts agents after its end")
	}
}

// Without a connection there is no new key, so it waits. It can be stopped all the same.
func TestRestartWithoutAConnection(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	a := running(t, r)
	r.deploys(protocol.Never)
	r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	r.server.Drop()
	r.restarts(1)
	fake.Eventually(t, "the program ended", func() bool { return a.Ctx.Err() != nil })
	fake.Never(t, "another one began", func() bool { return r.runner.Count() > 1 })
	r.earlier("+start_1")
	r.server.Refuse(nil)
	r.server.GiveKeys()
	r.runner.Agent(t, 2)
	r.earlier("")
}

// It is about to end by itself, and that is told first.
func TestRestartOfOneThatEnds(t *testing.T) {
	for range 20 {
		r := set(t, nil)
		r.server.Connected(1)
		r.server.GiveKeys()
		a := running(t, r)
		r.deploys(protocol.Never)
		go a.End(errors.New("something broke"))
		r.Restart("in a test")
		fake.Eventually(t, "it is back or gone", func() bool {
			s := r.Look()
			return len(s.Agents) == 0 || r.runner.Count() == 2 && earlier(s) == ""
		})
		r.deploys(protocol.Ask)
		r.Restart("in a test") // nothing holds up the next one
		r.earlier("")
		r.quit()
	}
}

func TestRestartOfAnAgentOfSomeoneElse(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.GiveKeys()
	r.server.Send(ofNora(1))
	r.runner.Agent(t, 1)
	if err := r.Change("a test", func(s *settings.Settings) error { s.BrowserLocalhost = protocol.Never; return nil }); err != nil {
		t.Fatal(err)
	}
	r.earlier("") // they have no window
	if err := r.Change("a test", func(s *settings.Settings) error { s.OthersPushMain = protocol.NeverMay; return nil }); err != nil {
		t.Fatal(err)
	}
	r.earlier("") // it counts already
	if err := r.Change("a test", func(s *settings.Settings) error { s.Permissions.Internet = protocol.Listed; return nil }); err != nil {
		t.Fatal(err)
	}
	r.earlier("start_1") // and this doesn't
	r.restarts(1)
	b := r.runner.Agent(t, 2)
	if b.Job.By != "Nora Lindqvist" || !b.Job.Only || b.Job.Sandbox != protocol.SandboxOn || b.Job.Settings.OthersPushMain != protocol.NeverMay || b.Job.Settings.Permissions.Internet != protocol.Listed {
		t.Errorf("%+v", b.Job)
	}
	r.earlier("")

	// Nobody else can be there any more, by the time that it starts.
	r.deploys(protocol.Never)
	r.change(func(s *settings.Settings) { s.Products[0].Others = protocol.No })
	r.Restart("in a test")
	r.states("start_1", "starting running stopped")
	if r.runner.Count() != 2 {
		t.Error("it was started again")
	}
}

func TestRestartInAnotherFolder(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	running(t, r)
	other := t.TempDir()
	other, err := r.store.Usable(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Change("a test", func(s *settings.Settings) error { s.CommonFolder = other; return nil }); err != nil {
		t.Fatal(err)
	}
	r.restarts(1)
	if b := r.runner.Agent(t, 2); b.Job.Folder != other || b.Job.Project != other || b.Job.Resume != "session-1" {
		t.Errorf("%+v", b.Job)
	}
	// One that is gone by then says so.
	r.earlier("")
	r.deploys(protocol.Never)
	os.Remove(other)
	r.restarts(1)
	r.states("start_1", "starting running failed:folder-gone")
	if l := r.Look().Lost; len(l) != 1 || l[0].Reason != protocol.FolderGone {
		t.Errorf("%+v", l)
	}
	// The next agent of that chat takes its place.
	os.Mkdir(other, 0o700)
	m := start(2)
	m.Chat = "chat_1"
	r.server.Send(m)
	r.states("start_2", "starting running")
	if l := r.Look().Lost; len(l) != 0 {
		t.Errorf("%+v", l)
	}
}

// One that takes over from an agent in a terminal still does after a restart.
func TestRestartOfOneThatTakesOver(t *testing.T) {
	r, f, _ := setTerminals(t, nil)
	r.server.Connected(1)
	r.server.GiveKeys()
	r.server.Send(taking(1, hashA))
	r.runner.Agent(t, 1)
	r.deploys(protocol.Never)
	r.restarts(1)
	r.runner.Agent(t, 2)
	r.earlier("")
	if s := r.Look(); s.Agents[0].State != protocol.Running || f.ended() != "" {
		t.Errorf("%+v", s)
	}
	r.server.Connected(2) // after the change. What is sent before that gets lost
	r.server.Send(protocol.End{Start: "start_1"})
	r.says(r.ended, "start_1:ended")
}
