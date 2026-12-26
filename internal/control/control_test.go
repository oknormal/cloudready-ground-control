package control_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

const credential = "gc_0123456789012345678901234567890123456789012"

type trial struct {
	t      *testing.T
	server *fake.Server
	store  settings.Store
	person *fake.Person
	runner *fake.Runner
	folder string
	*control.Control
	quit func() // and waits until it ended
	// repositories is what Outpost finds in its folder, from the next run on.
	repositories func(context.Context, string) ([]string, error)
	// terminals is what finds agents in them. Without it, there are none.
	terminals func(server string) control.Terminals
	machine   control.Machine
	open      func(address string) error // in the browser
	show      func(protocol.Shown)
	pick      control.Picker
	together  func(ctx context.Context, folder, path string) ([]string, error)
	graphics  func() (there, closes bool)
	has       []protocol.ForProduct // what CloudReady knows, when that isn't what the settings say
}

func set(t *testing.T, change func(*settings.Settings)) *trial {
	r := &trial{}
	r.set(t, change)
	return r
}

func (r *trial) set(t *testing.T, change func(*settings.Settings)) {
	home := t.TempDir()
	if runtime.GOOS != "windows" { // where a link needs a permission, and the temporary folder has a short name in it on some computers
		// The home folder is behind a link, as the temporary folder of a Mac is
		link := filepath.Join(home, "link")
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal(err)
		}
		home = link
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	r.t, r.server, r.store, r.person = t, fake.NewServer(t), settings.Store{Folder: filepath.Join(home, "settings")}, fake.NewPerson()
	r.runner = &fake.Runner{}
	os.Mkdir(filepath.Join(home, "shop"), 0o700)
	var err error
	if r.folder, err = r.store.Usable(filepath.Join(home, "shop")); err != nil { // what is in the settings always comes from there
		t.Fatal(err)
	}
	r.server.Know(credential)
	r.change(func(s *settings.Settings) {
		s.Server = r.server.URL
		s.CommonFolder = r.folder
		s.Runner, s.Products = fake.Runs.ID, []settings.Product{{ID: fake.Product.ID, Name: fake.Product.Name, Others: protocol.No}}
		if change != nil {
			change(s)
		}
	})
	if err := r.store.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	if r.knows(); r.has != nil {
		r.server.Has(r.has...)
	}
	r.run()
}

// knows makes CloudReady know the products of the settings, all of them only for the runner.
func (r *trial) knows() {
	s, err := r.store.Load()
	if err != nil {
		r.t.Fatal(err)
	}
	var all []protocol.ForProduct
	for _, p := range s.Products {
		all = append(all, protocol.ForProduct{ID: p.ID, Name: p.Name, Others: protocol.Nobody})
	}
	if len(all) > 0 {
		r.server.Has(all...)
	}
}

func (r *trial) change(change func(*settings.Settings)) {
	r.t.Helper()
	if _, err := r.store.Change(func(s *settings.Settings) error { change(s); return nil }); err != nil {
		r.t.Fatal(err)
	}
}

func (r *trial) run() {
	c, err := control.New(control.Config{Version: "0.1.0", Computer: "desk", System: protocol.Linux, Store: r.store, Journal: journal.Open(r.store.Log()),
		Runner: r.runner, Desktop: r.person, Times: fake.Quick, Repositories: r.repositories, Terminals: r.terminals, Machine: r.machine, Open: r.open, Pick: r.pick, Together: r.together, Show: r.show,
		Graphics: r.graphics})
	if err != nil {
		r.t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	over := make(chan struct{})
	go func() { defer close(over); c.Run(ctx) }()
	r.Control, r.quit = c, func() { stop(); <-over }
	r.t.Cleanup(r.quit)
}

func start(n int) protocol.Start {
	return protocol.Start{Start: fmt.Sprintf("start_%d", n), Chat: fmt.Sprintf("chat_%d", n), Name: "Why?", Product: fake.Product, Key: fake.Key, Lasts: 600_000}
}

func (r *trial) states(start, want string) {
	r.t.Helper()
	defer func() {
		if r.t.Failed() {
			r.t.Logf("%s is %q in the end, and the log says:\n%s", start, r.server.States(start), r.log())
		}
	}()
	fake.Eventually(r.t, start+" is "+want, func() bool { return r.server.States(start) == want })
}

func (r *trial) log() string {
	data, _ := os.ReadFile(r.store.Log())
	return string(data)
}

func waiting(s *settings.Settings) { s.Permissions.NewChat = protocol.Ask }

func TestAChatGetsAnAgent(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Permissions.Deploy = protocol.Ask })
	hello := r.server.Connected(1)
	if folderIn(hello) != filepath.Join("~", "shop") || hello.Permissions.Deploy != protocol.Ask || len(hello.Agents) != 0 {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	if a.Job.Address != r.server.URL+"/mcp/"+fake.Key || a.Job.Folder != r.folder || a.Job.Project != r.folder || a.Job.Product != fake.Product || a.Job.Settings.Permissions.Deploy != protocol.Ask ||
		a.Job.Sandbox != protocol.SandboxOn {
		t.Errorf("%+v", a.Job)
	}
	r.states("start_1", "starting running")
	r.server.Send(protocol.Name{Start: "start_1", Name: "Another name"})
	fake.Eventually(t, "the name", func() bool { s := r.Look(); return len(s.Agents) == 1 && s.Agents[0].Name == "Another name" })
	r.server.Send(protocol.Stop{Start: "start_1"})
	r.states("start_1", "starting running stopped")
	if len(r.person.Asked()) != 0 || len(r.Look().Agents) != 0 {
		t.Error("it asked, or the agent is still there")
	}
	if log := r.log(); strings.Contains(log, fake.Key) || strings.Contains(log, credential) || !strings.Contains(log, "chat_1") {
		t.Errorf("the log: %s", log)
	}
}

// What is new since an older CloudReady isn't said to it, and the fake one complains about what it doesn't know.
func TestWhatTheHelloSays(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Websites = []string{"example.com", "example.org"} })
	if hello := r.server.Connected(1); hello.Protocol != protocol.Version || hello.Websites != 2 || len(hello.People) != 0 {
		t.Errorf("%+v", hello)
	}
	r.server.Speaks(protocol.Sharing)
	r.server.Drop()
	if hello := r.server.Connected(2); hello.Protocol != protocol.Sharing || hello.Websites != 0 || len(hello.Products) != 1 {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(1))
	r.states("start_1", "starting running")
}

func TestLoginsForDeploying(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	home := filepath.Dir(r.folder)
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	login, gone := filepath.Join(home, ".deploy"), filepath.Join(home, ".gone")
	if err := os.WriteFile(login, []byte("MADE-UP-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.change(func(s *settings.Settings) {
		s.AddLogin(login)
		s.AddLogin(gone)
	})
	for i, is := range []protocol.Permission{protocol.Never, protocol.Ask, protocol.Allow} {
		r.change(func(s *settings.Settings) { s.Permissions.Deploy = is })
		r.server.Send(start(i + 1))
		got := r.runner.Agent(t, i+1).Job.Logins
		if is == protocol.Never && len(got) != 0 || is != protocol.Never && (len(got) != 1 || got[0] != login) {
			t.Errorf("%s: %v", is, got)
		}
	}
	if log := r.log(); !strings.Contains(log, filepath.Join("~", ".gone")+" stays closed") || strings.Contains(log, "MADE-UP-SECRET") {
		t.Error(log)
	}
	// An agent keeps what it started with, and the menu says so.
	earlier := func(want ...bool) {
		t.Helper()
		fake.Eventually(t, fmt.Sprint("earlier settings ", want), func() bool {
			agents := r.Look().Agents
			return len(agents) == 3 && agents[0].Earlier == want[0] && agents[1].Earlier == want[1] && agents[2].Earlier == want[2]
		})
	}
	r.Reload()
	earlier(true, true, false)
	r.change(func(s *settings.Settings) { s.RemoveLogin(login) })
	r.Reload()
	earlier(true, true, true)
	for _, h := range r.server.Hellos() {
		if strings.Contains(fmt.Sprintf("%+v", h), ".deploy") {
			t.Errorf("CloudReady was told: %+v", h)
		}
	}
}

func TestAStartTwiceStartsOne(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(2))
	r.server.Send(start(2))
	r.server.Send(protocol.Stop{Start: "start_2"})
	fake.Eventually(t, "it stopped", func() bool { return strings.HasSuffix(r.server.States("start_2"), "stopped") })
	before := r.runner.Count()
	if before > 1 {
		t.Errorf("%d agents", before)
	}
	r.server.Send(start(1))
	r.states("start_1", "starting running")
	r.server.Send(start(1))
	r.states("start_1", "starting running running")
	r.runner.Agent(t, before+1).End(&agents.Failure{Reason: protocol.NotLoggedIn})
	r.states("start_1", "starting running running failed:not-logged-in")
	r.server.Send(start(1))
	r.states("start_1", "starting running running failed:not-logged-in failed:not-logged-in")

	// Also after Outpost was started again.
	r.quit()
	r.run()
	r.server.Connected(2)
	r.server.Send(start(1))
	r.states("start_1", "starting running running failed:not-logged-in failed:not-logged-in failed:not-logged-in")
	if n := r.runner.Count(); n != before+1 {
		t.Errorf("%d agents", n)
	}
}

func TestWhatDoesNotStart(t *testing.T) {
	r := set(t, func(s *settings.Settings) {
		s.AgentLimit = 2
		s.CommonFolder = ""
	})
	if hello := r.server.Connected(1); folderIn(hello) != "" {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(1))
	r.states("start_1", "failed:no-folder")
	r.change(func(s *settings.Settings) { s.CommonFolder = filepath.Join(os.TempDir(), "this-is-nowhere") })
	r.server.Send(start(2))
	r.states("start_2", "starting failed:folder-gone")
	r.change(func(s *settings.Settings) { s.CommonFolder = r.folder })
	r.server.Send(start(3))
	r.states("start_3", "starting running")
	same := start(4)
	same.Chat = "chat_3"
	r.server.Send(same)
	r.states("start_4", "failed:other")
	r.server.Send(start(5))
	r.states("start_5", "starting running")
	r.server.Send(start(6))
	r.states("start_6", "failed:too-many")
	r.server.Send(protocol.Stop{Start: "start_7"})
	r.states("start_7", "stopped")
	r.runner.Agent(t, 1).End(nil)
	r.states("start_3", "starting running failed:crashed")
	r.runner.Agent(t, 2).End(errors.New("something with a secret"))
	r.states("start_5", "starting running failed:other")
	if r.runner.Count() != 2 {
		t.Errorf("%d agents", r.runner.Count())
	}
}

func TestSettingsCountForTheNextAgent(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.states("start_1", "starting running")
	// By hand, without telling anyone.
	r.change(func(s *settings.Settings) { s.Permissions.Commands = protocol.Never })
	r.server.Send(start(2))
	if a, b := r.runner.Agent(t, 1).Job, r.runner.Agent(t, 2).Job; a.Settings.Permissions.Commands != protocol.Allow ||
		b.Settings.Permissions.Commands != protocol.Never {
		t.Error("the change counts for the wrong ones")
	}
	// The runner has to make the filter for "Only these websites", so it has to be told.
	r.change(func(s *settings.Settings) { s.Permissions.Internet = protocol.Listed })
	r.server.Send(start(3))
	r.states("start_3", "starting running")
	if got := r.runner.Agent(t, 3).Job.Settings.Permissions.Internet; got != protocol.Listed {
		t.Error("the runner was told", got)
	}
	r.Reload()
	if hello := r.server.Connected(2); hello.Permissions.Internet != protocol.Listed || len(hello.Agents) != 3 {
		t.Errorf("%+v", hello)
	}
	// Broken settings start nothing, and end nothing.
	private.Write(r.store.File(), []byte(`{"version":2,"permissions":{"commands":"nevr"}}`))
	r.server.Send(start(4))
	r.states("start_4", "failed:other")
	r.Reload()
	r.server.Connected(3)
	if s := r.Look(); s.Broken == "" || len(s.Agents) != 3 || s.Settings.Permissions.Commands != protocol.Never {
		t.Errorf("%+v", s)
	}
}

func TestARefusalThatGotLostComesAgain(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.CommonFolder = "" })
	r.server.Connected(1)
	r.server.Refuse(func(q *http.Request) int { // no message arrives on this connection
		if strings.HasPrefix(q.URL.Path, "/api/outpost/connection/") {
			return http.StatusBadGateway
		}
		return 0
	})
	r.server.Send(start(1))
	fake.Eventually(t, "it is refused", func() bool { return strings.Contains(r.log(), "Didn't start") })
	r.server.Drop()
	if hello := r.server.Connected(2); !slices.Equal(hello.Agents, []protocol.AgentState{{Start: "start_1", State: protocol.Failed, Reason: protocol.NoFolder}}) {
		t.Errorf("%+v", hello.Agents)
	}
	r.server.Refuse(nil)
	r.states("start_1", "failed:no-folder")
}

func TestANewChatWaitsForThePerson(t *testing.T) {
	r := set(t, waiting)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.states("start_1", "waiting")
	fake.Eventually(t, "a question", func() bool { return r.person.Open() == 1 })
	want := ask.Question{Listed: true, ID: "start_1", Title: "Start an agent for a new chat?", Text: "Shop, in " + filepath.Join("~", "shop"), Yes: "Start", No: "Not now"}
	if got := r.person.Asked()[0]; got != want {
		t.Errorf("%+v", got)
	}
	fake.Never(t, "an agent without an answer", func() bool { return r.runner.Count() > 0 })
	r.person.Answers <- ask.Yes
	r.states("start_1", "waiting starting running")

	r.server.Send(start(2))
	r.states("start_2", "waiting")
	r.person.Answers <- ask.No
	r.states("start_2", "waiting declined")

	// Closing the question isn't an answer. It can still be answered in another place, once.
	r.server.Send(start(3))
	r.person.Answers <- ask.None
	fake.Eventually(t, "no question", func() bool { return len(r.person.Asked()) == 3 && r.person.Open() == 0 })
	r.states("start_3", "waiting")
	if !r.Decide("start_3", true) {
		t.Error("the answer didn't count")
	}
	r.states("start_3", "waiting starting running")
	if r.Decide("start_3", false) || r.Decide("start_9", true) {
		t.Error("an answer to nothing counted")
	}

	// An answer in another place takes the question away, and so does a stop.
	r.server.Send(start(4))
	fake.Eventually(t, "a question", func() bool { return r.person.Open() == 1 })
	r.Decide("start_4", false)
	r.states("start_4", "waiting declined")
	fake.Eventually(t, "no question", func() bool { return r.person.Open() == 0 })
	r.server.Send(start(5))
	fake.Eventually(t, "a question", func() bool { return r.person.Open() == 1 })
	r.server.Send(protocol.Stop{Start: "start_5"})
	r.states("start_5", "waiting stopped")
	fake.Eventually(t, "no question", func() bool { return r.person.Open() == 0 })
	if r.runner.Count() != 2 {
		t.Errorf("%d agents", r.runner.Count())
	}
}

func TestApprovedAfterItsKeyWasOver(t *testing.T) {
	r := set(t, waiting)
	r.server.Connected(1)
	late := start(1)
	late.Lasts = 1
	r.server.Send(late)
	r.states("start_1", "waiting")
	r.change(func(s *settings.Settings) { s.Permissions.Deploy = protocol.Ask }) // while it waits
	r.Decide("start_1", true)
	fake.Eventually(t, "a request for a key", func() bool {
		got := r.server.Got()
		return got[len(got)-1] == protocol.NewKey{Start: "start_1"}
	})
	if r.runner.Count() != 0 {
		t.Error("started with the old key")
	}
	// The request gets lost with the connection, and comes again.
	r.server.Drop()
	r.server.Connected(2)
	fake.Eventually(t, "the request again", func() bool { return count(r, protocol.NewKey{Start: "start_1"}) == 2 })
	fresh := strings.Repeat("f", 32)
	r.server.Send(protocol.Key{Start: "start_1", Key: fresh, Lasts: 600_000})
	a := r.runner.Agent(t, 1)
	if !strings.HasSuffix(a.Job.Address, "/mcp/"+fresh) || a.Job.Settings.Permissions.Deploy != protocol.Ask {
		t.Errorf("%+v", a.Job)
	}
	// One that nobody asked for doesn't count. One that the agent asks for does.
	r.server.Send(protocol.Key{Start: "start_1", Key: strings.Repeat("0", 32), Lasts: 600_000})
	r.server.Send(protocol.Name{Start: "start_1", Name: "after it"})
	fake.Eventually(t, "the name", func() bool { return r.Look().Agents[0].Name == "after it" })
	if a.Job.Address != r.server.URL+"/mcp/"+fresh {
		t.Error("the job changed")
	}
	got := make(chan string)
	go func() { address, _ := a.Host.NewKey(t.Context()); got <- address }()
	fake.Eventually(t, "the third request", func() bool { return count(r, protocol.NewKey{Start: "start_1"}) == 3 })
	r.server.Send(protocol.Key{Start: "start_1", Key: strings.Repeat("e", 32), Lasts: 600_000})
	if address := <-got; !strings.HasSuffix(address, strings.Repeat("e", 32)) {
		t.Error("the wrong key")
	}
}

// count says how often a message arrived.
func count(r *trial, m protocol.FromComputer) int {
	n := 0
	for _, one := range r.server.Got() {
		if reflect.DeepEqual(one, m) {
			n++
		}
	}
	return n
}

type answer struct {
	allow bool
	err   error
}

func request(r *trial, a *fake.Agent, ctx context.Context, exact string) (protocol.AskPerson, chan answer) {
	r.t.Helper()
	before := len(r.server.Got())
	got := make(chan answer, 1)
	go func() {
		said, err := a.Host.Ask(ctx, protocol.AskedDeploy, exact, r.folder)
		got <- answer{said.Allow, err}
	}()
	var asked protocol.AskPerson
	fake.Eventually(r.t, "a request", func() bool {
		for _, m := range r.server.Got()[before:] {
			if q, ok := m.(protocol.AskPerson); ok {
				asked = q
				return true
			}
		}
		return false
	})
	return asked, got
}

func TestAskingForMoreThanCloudReadyTakes(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.states("start_1", "starting running")
	got := make(chan bool, protocol.MaxAsks+5)
	for range cap(got) {
		go func() {
			said, _ := a.Host.Ask(t.Context(), protocol.AskedCommands, "make", r.folder)
			got <- said.Allow
		}()
	}
	asked := func() (all []protocol.AskPerson) {
		for _, m := range r.server.Got() {
			if q, ok := m.(protocol.AskPerson); ok {
				all = append(all, q)
			}
		}
		return all
	}
	most := protocol.MaxAsks - 3 // the others are for a usage limit, a failed turn and something unknown
	fake.Eventually(t, "as many as it takes", func() bool { return len(asked()) == most })
	fake.Never(t, "more than that", func() bool { return len(asked()) > most })
	for i := range cap(got) {
		fake.Eventually(t, "the next one", func() bool { return len(asked()) > i })
		r.server.Send(protocol.Answer{Request: asked()[i].Request, Allow: true})
		if !<-got {
			t.Error("it wasn't allowed")
		}
	}
}

func TestAskingInTheChat(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.states("start_1", "starting running")

	q, got := request(r, a, t.Context(), "npm run deploy")
	if q.Exact != "npm run deploy" || q.Folder != filepath.Join("~", "shop") || q.Start != "start_1" || r.Look().Agents[0].Asks != 1 {
		t.Errorf("%+v", q)
	}
	r.server.Send(protocol.Answer{Request: "request_other", Allow: true})
	r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
	if one := <-got; !one.allow || one.err != nil {
		t.Errorf("%+v", one)
	}
	// The same answer again is for nothing.
	next, got := request(r, a, t.Context(), "npm run deploy")
	r.server.Send(protocol.Answer{Request: q.Request, Allow: true})
	select {
	case one := <-got:
		t.Errorf("an old answer counted: %+v", one)
	case <-time.After(50 * time.Millisecond):
	}
	// It is asked again on the next connection, with the same id.
	r.server.Drop()
	r.server.Connected(2)
	fake.Eventually(t, "the request again", func() bool { return count(r, next) == 2 })
	r.server.Send(protocol.Answer{Request: next.Request, Allow: false})
	if one := <-got; one.allow || one.err != nil {
		t.Errorf("%+v", one)
	}

	// An interrupted turn takes it back.
	turn, interrupt := context.WithCancel(t.Context())
	third, got := request(r, a, turn, "npm run deploy")
	interrupt()
	if one := <-got; one.allow || one.err == nil {
		t.Errorf("%+v", one)
	}
	fake.Eventually(t, "withdrawn", func() bool { return count(r, protocol.Withdraw{Request: third.Request}) == 1 })

	if _, err := a.Host.Ask(t.Context(), protocol.AskedDeploy, strings.Repeat("ä", protocol.MaxExact+1), r.folder); !errors.Is(err, agents.ErrTooLong) {
		t.Errorf("asked about something too long: %v", err)
	}
	// So does the end of the agent.
	last, got := request(r, a, t.Context(), "npm run deploy")
	r.server.Send(protocol.Stop{Start: "start_1"})
	if one := <-got; one.allow || one.err == nil {
		t.Errorf("%+v", one)
	}
	r.states("start_1", "starting running stopped")
	if n := count(r, protocol.Withdraw{Request: last.Request}); n != 1 {
		t.Errorf("withdrawn %d times", n)
	}
}

func TestALostConnection(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.server.Send(start(2))
	a := r.runner.Agent(t, 1)
	r.runner.Agent(t, 2)
	r.states("start_1", "starting running")
	r.states("start_2", "starting running")
	back := a.Host.Reconnected()

	r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	r.server.Drop()
	fake.Eventually(t, "a pause", func() bool { return r.Look().Link.State == link.Pausing })
	one := a
	if one.Job.Start != "start_1" {
		one = r.runner.Agent(t, 2)
	}
	one.End(&agents.Failure{Reason: protocol.Crashed})
	fake.Eventually(t, "one agent", func() bool { return len(r.Look().Agents) == 1 })
	select {
	case <-back:
		t.Error("says that it is connected")
	default:
	}
	r.server.Refuse(nil)
	hello := r.server.Connected(2)
	<-back
	want := []protocol.AgentState{{Start: "start_2", State: protocol.Running}, {Start: "start_1", State: protocol.Failed, Reason: protocol.Crashed}}
	if fmt.Sprint(hello.Agents) != fmt.Sprint(want) {
		t.Errorf("%+v", hello.Agents)
	}
	// It was heard, so it isn't said once more.
	r.server.Drop()
	if hello := r.server.Connected(3); len(hello.Agents) != 1 {
		t.Errorf("%+v", hello.Agents)
	}
}

func TestDisconnected(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.states("start_1", "starting running")
	r.server.Know("")
	r.server.Drop()
	fake.Eventually(t, "logged out", func() bool { s := r.Look(); return s.Link.State == link.LoggedOut && len(s.Agents) == 0 })
	if a.Ctx.Err() == nil {
		t.Error("the agent goes on")
	}
	fake.Eventually(t, "no credential", func() bool { found, _ := r.store.Credential(); return found == "" })
	if s, err := r.store.Load(); err != nil || s.CommonFolder != r.folder {
		t.Error("the folder is gone")
	}
	fake.Never(t, "another try", func() bool { return len(r.server.Hellos()) > 1 })

	// Logged in again, with nothing from before.
	fresh := strings.Replace(credential, "0", "1", 1)
	r.server.Know(fresh)
	r.store.LogIn(fresh)
	r.Reload()
	if hello := r.server.Connected(2); len(hello.Agents) != 0 {
		t.Errorf("%+v", hello.Agents)
	}
}

func TestTheEnd(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.server.Send(start(2))
	r.states("start_1", "starting running")
	r.states("start_2", "starting running")
	r.StopAgent("start_2")
	r.quit()
	if got := r.server.States("start_1"); got != "starting running cut-off" {
		t.Errorf("CloudReady heard: %s", got)
	}
	if got := r.server.States("start_2"); got != "starting running stopped" {
		t.Errorf("CloudReady heard of the one that the person stopped: %s", got)
	}
	if found, _ := r.store.Credential(); found == "" {
		t.Error("it logged out")
	}
}

func TestAfterACrash(t *testing.T) {
	r := set(t, waiting)
	r.server.Connected(1)
	r.quit()
	// As a program leaves it that ended in the middle.
	private.Write(r.store.Starts(), []byte(fmt.Sprintf(`[{"start":"start_1","state":"running","at":%q,"told":false}]`, time.Now().Format(time.RFC3339))))
	r.run()
	if hello := r.server.Connected(2); fmt.Sprint(hello.Agents) != "[{start_1 cut-off }]" {
		t.Errorf("%+v", hello.Agents)
	}
	r.server.Send(start(1))
	r.states("start_1", "cut-off")
	// A list that is broken doesn't keep it from working.
	r.quit()
	private.Write(r.store.Starts(), []byte(`[{`))
	r.run()
	r.server.Connected(3)
}

func TestAClosedStartStillWaits(t *testing.T) {
	r := set(t, waiting)
	r.server.Connected(1)
	r.server.Send(start(1))
	asked := func(n int) {
		t.Helper()
		fake.Eventually(t, fmt.Sprintf("question %d", n), func() bool { return len(r.person.Asked()) == n && r.person.Open() == 1 })
	}
	asked(1)
	r.person.Answers <- ask.None // closed
	fake.Eventually(t, "it is closed", func() bool { return r.person.Open() == 0 })
	fake.Never(t, "it asks by itself", func() bool { return len(r.person.Asked()) > 1 })
	r.states("start_1", "waiting")
	if !r.Decide("start_1", true) {
		t.Error("it can't be answered any more")
	}
	r.states("start_1", "waiting starting running")
}

func TestWhatTheMenuNeeds(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	if one := r.Look().Agents[0]; one.Working || one.Earlier {
		t.Errorf("%+v", one)
	}
	changed := r.Watch()
	a.Host.Working(true)
	<-changed
	if !r.Look().Agents[0].Working {
		t.Error("it doesn't work")
	}
	if err := r.Change("a test", func(s *settings.Settings) error { s.BrowserInternet = protocol.Never; return nil }); err != nil {
		t.Fatal(err)
	}
	if s := r.Look(); s.Settings.BrowserInternet != protocol.Never || !s.Agents[0].Earlier || !strings.Contains(r.log(), "Changed the settings: a test") {
		t.Errorf("%+v", s)
	}
	if saved, err := r.store.Load(); err != nil || saved.BrowserInternet != protocol.Never {
		t.Errorf("%+v, %v", saved, err)
	}
	if r.Change("nothing", func(s *settings.Settings) error { return s.SetSandbox("maybe") }) == nil {
		t.Error("a value that doesn't fit was taken")
	}
	r.quit()
	if s := r.Look(); !s.Ending || len(s.Agents) != 0 {
		t.Errorf("%+v", s)
	}
}

func TestThePageOfAnAgent(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	r.OpenPage("start_1") // there is none yet
	if r.Look().Agents[0].Page {
		t.Error("it has a page")
	}
	opened := make(chan struct{}, 2)
	a.Host.Page(func() error { opened <- struct{}{}; return nil })
	if !r.Look().Agents[0].Page {
		t.Error("it has no page")
	}
	r.OpenPage("start_7")
	r.OpenPage("start_1")
	<-opened
	a.Host.Page(nil)
	if r.OpenPage("start_1"); r.Look().Agents[0].Page || len(opened) > 0 {
		t.Error("it still has a page")
	}
}

// Nobody is offered to open a website for all agents because the agent of someone else wanted it.
func TestWebsitesThatOthersWanted(t *testing.T) {
	r := set(t, sharing)
	r.server.Connected(1)
	r.server.Send(ofNora(1))
	r.runner.Agent(t, 1).Host.Refused("a.example")
	if got := r.Look().Refused; got != [control.Refused]string{} {
		t.Errorf("%q", got)
	}
}

func TestRefusedWebsites(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Send(start(1))
	one := r.runner.Agent(t, 1)
	r.server.Send(start(2))
	two := r.runner.Agent(t, 2)
	for _, bad := range []string{"", "*.com", "*", "https://a.example", "a.example/x", "EXAMPLE.com", "10.0.0.1", strings.Repeat("a", 40) + "." + strings.Repeat("b", 40) + ".example"} {
		one.Host.Refused(bad)
	}
	if got := r.Look().Refused; got != [control.Refused]string{} {
		t.Errorf("%q", got)
	}
	one.Host.Refused("a.example")
	two.Host.Refused("b.example")
	one.Host.Refused("a.example")
	for i := range 20 { // the others keep their places
		two.Host.Refused(fmt.Sprintf("n%d.example", i))
	}
	got := r.Look().Refused
	if got[0] != "a.example" || got[1] != "b.example" || got[7] != "n5.example" {
		t.Errorf("%q", got)
	}
	if r.AddWebsite("n19.example") == nil || r.AddWebsite("") == nil {
		t.Error("something was added that isn't shown")
	}
	if err := r.AddWebsite("b.example"); err != nil {
		t.Fatal(err)
	}
	if saved, _ := r.store.Load(); !slices.Contains(saved.Websites, "b.example") || slices.Contains(saved.Websites, "a.example") {
		t.Errorf("%q", saved.Websites)
	}
	if now := r.Look().Refused; now[1] != "" || now[0] != got[0] || now[2] != got[2] {
		t.Errorf("%q", now)
	}
	r.StopAgent("start_2")
	fake.Eventually(t, "only those of the other agent are left", func() bool { return r.Look().Refused == [control.Refused]string{"a.example"} })
}

func TestAMessageToReadNow(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	a := running(t, r)
	r.server.Send(protocol.Interrupt{Start: "start_9"}) // nobody
	for range 3 {
		r.server.Send(protocol.Interrupt{Start: "start_1"})
	}
	hears(t, a.Host.Interrupted())
	if a.Ctx.Err() != nil {
		t.Error("it was stopped")
	}
}

func hears(t *testing.T, of <-chan struct{}) {
	t.Helper()
	select {
	case <-of:
	case <-time.After(10 * time.Second):
		t.Fatal("the agent doesn't hear of it")
	}
}

func TestAnyOtherMessage(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	a := running(t, r)
	r.server.Send(protocol.Notify{Start: "start_9"}) // nobody
	for range 3 {
		r.server.Send(protocol.Notify{Start: "start_1"})
	}
	hears(t, a.Host.Notified())
	select {
	case <-a.Host.Interrupted():
		t.Error("it was interrupted")
	default:
	}
	if a.Ctx.Err() != nil {
		t.Error("it was stopped")
	}
}

func TestSomethingInTheBackgroundIsOver(t *testing.T) { // the fake CloudReady complains about what it doesn't know
	r := set(t, nil)
	r.server.Connected(1)
	r.server.Speaks(protocol.Waking - 1)
	r.server.Drop()
	r.server.Connected(2)
	a := running(t, r)
	a.Host.Wake()
	r.server.Speaks(protocol.Version)
	r.server.Drop()
	r.server.Connected(3)
	if n := count(r, protocol.Wake{Start: "start_1"}); n != 0 {
		t.Errorf("an older CloudReady got it %d times", n)
	}
	a.Host.Wake()
	fake.Eventually(t, "CloudReady hears it", func() bool { return count(r, protocol.Wake{Start: "start_1"}) == 1 })
}

// folderIn is what a hello says about the folder of the product.
func folderIn(hello protocol.Hello) string {
	if len(hello.Products) == 0 {
		return hello.Folder
	}
	return hello.Products[0].Folder
}
