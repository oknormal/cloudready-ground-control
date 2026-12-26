package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// service runs Outpost in the test itself.
type service struct {
	app     App
	over    sync.WaitGroup
	removed bool
}

func (s *service) Install(string) error {
	s.over.Go(func() { s.app.Do(context.Background(), []string{"run"}) })
	return nil
}
func (s *service) Remove() error { s.removed = true; return nil }

// noIcon is a desktop without a tray.
type noIcon struct{}

func (noIcon) Show(over <-chan struct{}, _ *control.Control, _ func()) { <-over }
func (noIcon) Missing() string                                         { return "this is a test" }
func (noIcon) Front(string) error                                      { return errors.New("this is a test") }

type trial struct {
	App
	t       *testing.T
	server  *fake.Server
	person  *fake.Person
	service *service
	out     *bytes.Buffer
	opened  []string // in the browser
}

func set(t *testing.T) *trial {
	home, err := os.MkdirTemp("", "op") // t.TempDir can be too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	r := &trial{t: t, server: fake.NewServer(t), person: fake.NewPerson(), service: &service{}, out: &bytes.Buffer{}}
	r.App = App{Version: "0.1.0", Out: r.out, Store: settings.Store{Folder: filepath.Join(home, "settings")}, Folder: filepath.Join(home, "shop"),
		Program: "/opt/cloudready-outpost", Desktop: r.person, Terminal: noTerminal, Runner: &fake.Runner{}, Service: r.service, Icon: noIcon{}, Times: fake.Quick}
	r.Open = func(address string) error { r.opened = append(r.opened, address); return nil }
	os.Mkdir(r.Folder, 0o700)
	r.service.app = r.App
	r.service.app.Out = io.Discard
	t.Cleanup(func() { r.end(context.Background()); r.service.over.Wait() })
	return r
}

var noTerminal = ask.Terminal{Open: func() (io.ReadWriteCloser, error) { return nil, errors.New("no terminal") }}

func typing(text string) ask.Terminal {
	return ask.Terminal{Open: func() (io.ReadWriteCloser, error) {
		return struct {
			io.Reader
			io.Writer
			io.Closer
		}{strings.NewReader(text), io.Discard, io.NopCloser(nil)}, nil
	}}
}

// do runs a command, and gives what it said.
func (r *trial) do(arguments ...string) (string, error) {
	r.out.Reset()
	err := r.Do(r.t.Context(), arguments)
	return r.out.String(), err
}

func (r *trial) must(arguments ...string) string {
	r.t.Helper()
	said, err := r.do(arguments...)
	if err != nil {
		r.t.Fatalf("%v: %v", arguments, err)
	}
	return said
}

func (r *trial) install(more ...string) (string, error) {
	return r.do(append([]string{"install", "--key", fake.Key, "--server", r.server.URL}, more...)...)
}

// works is where agents work, as people see it.
func (r *trial) works() string {
	s, _ := r.Store.Load()
	return settings.Show(strings.Join(s.Folders(), " "))
}

func has(t *testing.T, text string, all ...string) {
	t.Helper()
	for _, one := range all {
		if !strings.Contains(text, one) {
			t.Errorf("%q isn't in:\n%s", one, text)
		}
	}
}

func TestFromInstallToUninstall(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	said, err := r.install("--sandbox", "on", "--new-chat", "ask", "--edit", "allow", "--commands", "allow", "--internet", "allow", "--browser-localhost", "own-ports", "--browser-internet", "never",
		"--commit", "allow", "--pull-request", "allow", "--push-main", "never", "--deploy", "ask")
	if err != nil {
		t.Fatal(err)
	}
	sandbox := "isn't a guarantee"
	if noSandbox() {
		sandbox = "Without the sandbox"
	}
	has(t, said, "sam@example.com", "including keys", sandbox, "Connected to CloudReady")
	want := ask.Question{Title: "Connect this computer?", Yes: "Connect", No: "Cancel", Text: "The CloudReady account sam@example.com at " + r.server.URL +
		" can then start agents here, with the permissions you chose. They can open everything in " + filepath.Join("~", "shop") + "."}
	if noSandbox() {
		want.Text += " There is no sandbox on this system, so they can open whatever you can."
	}
	if got := r.person.Asked()[0]; got != want {
		t.Errorf("asked %+v", got)
	}
	hello := r.server.Connected(1)
	if hello.Permissions.NewChat != protocol.Ask || hello.Permissions.Deploy != protocol.Ask || hello.Permissions.PushMain != protocol.Never {
		t.Errorf("%+v", hello.Permissions)
	}
	if _, err := r.do("run"); err == nil {
		t.Error("it runs twice")
	}
	if _, err := r.install("--push-main", "allow"); err == nil {
		t.Error("a second install changed the settings")
	}

	// Another folder.
	os.Mkdir(filepath.Join(filepath.Dir(r.Folder), "blog"), 0o700)
	r.person.Answers <- ask.Yes
	has(t, r.must("folder", "~/blog"), "Agents of Shop work in "+filepath.Join("~", "blog"), "Agents of others", "This counts for all agents")
	if r.works() != filepath.Join("~", "blog") {
		t.Error(r.works())
	}

	has(t, r.must("permissions", "--deploy", "never"), "This counts for all agents")
	has(t, r.must("websites", "--add", "https://docs.example.com/x", "--remove", "gitlab.com"), "Added docs.example.com", "Removed gitlab.com")
	if got := r.must("websites"); !strings.Contains(got, "docs.example.com\n") || strings.Contains(got, "gitlab.com") {
		t.Error(got)
	}
	if hello := r.server.Connected(2); hello.Permissions.Deploy != protocol.Never || hello.Permissions.NewChat != protocol.Ask {
		t.Errorf("%+v", hello.Permissions)
	}

	// A new chat, answered in the terminal.
	r.server.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Name: "Why?", Product: fake.Product, Key: fake.Key, Lasts: 600_000})
	fake.Eventually(t, "it waits", func() bool { return r.server.States("start_1") == "waiting" })
	has(t, r.must("status"), "Connected to CloudReady as sam@example.com", "No icon in the taskbar: this is a test", "Agents: 1 of 6", "Why?", "outpost approve", "Shop: "+filepath.Join("~", "blog"), "Never", "Restricted ports")
	if _, err := r.do("approve"); err == nil || r.server.States("start_1") != "waiting" {
		t.Error("approved without a terminal")
	}
	r.Terminal = typing("start\n")
	r.must("approve")
	fake.Eventually(t, "it runs", func() bool { return r.server.States("start_1") == "waiting starting running" })
	has(t, r.must("approve"), "Nothing waits for you")

	// One that runs has what was before, until it is started again.
	const how = "Run: outpost permissions --restart"
	has(t, r.must("permissions", "--deploy", "ask"), "1 agent still has the earlier permissions. Restart it", how)
	has(t, r.must("permissions"), how)
	has(t, r.must("status"), how)
	r.server.GiveKeys()
	has(t, r.must("permissions", "--restart"), "Restarting 1 agent")
	if job := r.Runner.(*fake.Runner).Agent(t, 2).Job; job.Settings.Permissions.Deploy != protocol.Ask || job.Resume != "session-1" {
		t.Errorf("%+v", job)
	}
	has(t, r.must("permissions", "--restart"), "All agents have these settings")
	if got := r.must("status"); strings.Contains(got, how) {
		t.Error(got)
	}
	has(t, r.must("permissions", "--deploy", "never", "--restart"), "Never", "Restarting 1 agent")
	r.Runner.(*fake.Runner).Agent(t, 3)

	has(t, r.must("stop"), "stopped")
	r.service.over.Wait()
	if got := r.server.States("start_1"); got != "waiting starting running cut-off" {
		t.Error(got)
	}
	has(t, r.must("stop"), "isn't running")
	has(t, r.must("status"), "Not running")
	r.must("start")
	r.server.Connected(5)

	has(t, r.must("uninstall"), "/opt/cloudready-outpost")
	r.service.over.Wait()
	if r.server.Known() != "" || !r.service.removed {
		t.Error("still known to CloudReady, or still started at login")
	}
	if _, err := os.Stat(r.Store.Folder); err == nil {
		all, _ := os.ReadDir(r.Store.Folder)
		t.Errorf("left: %v", all)
	}
	r.must("uninstall") // there is nothing any more
	has(t, r.must("status"), "Not set up")
	if _, err := os.Stat(r.Store.Folder); err == nil {
		t.Error("a command made the folder again")
	}
}

func TestApproveForAnAgentOfSomeoneElse(t *testing.T) {
	r := set(t)
	if noSandbox() {
		t.Skip("no agent of someone else without the sandbox")
	}
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	if _, err := r.Store.Change(func(s *settings.Settings) error {
		s.Sandbox, s.Products[0].Others, s.Products[0].Folder = protocol.SandboxOn, protocol.Yes, s.CommonFolder
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.server.Send(protocol.Start{Start: "start_1", Chat: "chat_1", Product: fake.Product, By: fake.Nora, Key: fake.Key, Lasts: 600_000})
	a := r.Runner.(*fake.Runner).Agent(t, 1)
	long := "echo " + strings.Repeat("a ", 300) + "&& make deploy"
	got := make(chan agents.Answer, 1)
	go func() {
		answer, _ := a.Host.Ask(t.Context(), protocol.AskedDeploy, long, r.Folder)
		got <- answer
	}()
	fake.Eventually(t, "it asks", func() bool { return strings.Contains(r.must("status"), "asks you something. Run: outpost approve") })
	if said := r.must("status"); strings.Contains(said, "chat_1") || !strings.Contains(said, "Nora Lindqvist's agent") {
		t.Error(said)
	}
	if _, err := r.do("approve"); err == nil || len(got) > 0 {
		t.Error("approved without a terminal")
	}
	r.Terminal = typing("\n")
	if _, err := r.do("approve"); err == nil || len(got) > 0 {
		t.Error("no answer counted")
	}
	shown := &bytes.Buffer{}
	r.Terminal = ask.Terminal{Open: func() (io.ReadWriteCloser, error) {
		return struct {
			io.Reader
			io.Writer
			io.Closer
		}{strings.NewReader("allow\n"), shown, io.NopCloser(nil)}, nil
	}}
	r.must("approve")
	if !(<-got).Allow {
		t.Error("it wasn't allowed")
	}
	has(t, strings.Join(strings.Fields(shown.String()), " "), "Nora Lindqvist’s agent", strings.Repeat("a ", 300)+"&& make deploy") // all of it, however long
	has(t, r.must("approve"), "Nothing waits for you")
}

func TestWhatTheSandboxLacks(t *testing.T) {
	if noSandbox() {
		t.Skip("there is no sandbox here")
	}
	r := set(t)
	r.Problems = func(context.Context) []sandbox.Problem {
		return []sandbox.Problem{{What: "bwrap missing", Fix: "sudo apt install bubblewrap"}}
	}
	r.person.Answers <- ask.Yes
	said, err := r.install()
	if err != nil {
		t.Fatal(err)
	}
	const why = "No agent can start yet"
	has(t, said, why, "bwrap missing", "\nsudo apt install bubblewrap\n")
	has(t, r.must("status"), why)
	if said := r.must("permissions", "--sandbox", "off"); strings.Contains(said, why) {
		t.Errorf("the sandbox is off, and it says:\n%s", said)
	} else if !noSandbox() {
		has(t, said, "work and push in every project on this computer")
	}
	has(t, r.must("permissions", "--sandbox", "on"), why)
	r.Problems = func(context.Context) []sandbox.Problem { return nil }
	if said := r.must("status"); strings.Contains(said, why) {
		t.Errorf("nothing is missing, and it says:\n%s", said)
	}
	r.PageProblems = func() []sandbox.Problem {
		return []sandbox.Problem{{What: "xauth missing", Fix: "sudo apt install xauth"}}
	}
	said = r.must("status")
	if has(t, said, "Agents can't show you pages", "\nsudo apt install xauth\n"); strings.Contains(said, why) {
		t.Errorf("only the window lacks something, and it says:\n%s", said)
	}
	r.PageProblems = nil
	r.WindowProblems = func() []sandbox.Problem {
		return []sandbox.Problem{{What: "WebKitGTK 4.1 is missing", Fix: "sudo apt install libwebkit2gtk-4.1-0"}}
	}
	said = r.must("status")
	if has(t, said, "The window of Outpost can't open yet", "\nsudo apt install libwebkit2gtk-4.1-0\n"); strings.Contains(said, why) {
		t.Errorf("only the window of Outpost lacks something, and it says:\n%s", said)
	}
	has(t, r.must("permissions", "--sandbox", "off"), "The window of Outpost can't open yet") // that has nothing to do with the sandbox
}

// Such as a Windows that is too old for the sandbox
func TestAComputerWithoutASandbox(t *testing.T) {
	real := noSandbox
	noSandbox = func() bool { return true }
	t.Cleanup(func() { noSandbox = real })
	r := set(t)
	r.Problems = func(context.Context) []sandbox.Problem {
		return []sandbox.Problem{{What: "This Windows has no sandbox"}}
	}
	r.person.Answers <- ask.Yes
	said, err := r.install("--sandbox", "on")
	if err != nil {
		t.Fatal(err)
	}
	const why = "This Windows has no sandbox. Agents start here without a sandbox."
	has(t, said, why, "Without the sandbox, an agent can open whatever you can")
	has(t, r.must("status"), why, "No sandbox on this system")
}

func TestInstallThatDoesNotGoOn(t *testing.T) {
	r := set(t)
	nothing := func(what string) {
		t.Helper()
		if _, err := os.Stat(r.Store.Folder); err == nil {
			t.Errorf("%s: something was written", what)
		}
		if r.server.Known() != "" {
			t.Errorf("%s: connected", what)
		}
	}
	bad := func(what string, arguments ...string) {
		t.Helper()
		if _, err := r.install(arguments...); err == nil {
			t.Errorf("%s: no error", what)
		}
		nothing(what)
	}
	bad("an unknown value", "--deploy", "sometimes")
	bad("ask for the internet", "--internet", "ask")
	bad("never for new chats", "--new-chat", "never")
	bad("an unknown flag", "--skip-permissions")
	bad("something extra", "now")
	bad("a folder that isn't there", "--folder", "nowhere")
	bad("the home folder as --folder", "--folder", "~")
	bad("no path", "--folder", "")
	r.Administrator = true
	bad("as root")
	r.Administrator = false
	bad("another key", "--key", strings.Repeat("0", 32))
	bad("a server without https", "--server", "http://example.com")
	if len(r.person.Asked()) != 0 {
		t.Error("asked about something that can't be done")
	}
	r.person.Answers <- ask.No
	bad("cancelled")
	r.person.Answers <- ask.No
	bad("cancelled without a sandbox", "--sandbox", "off")
	if asked := r.person.Asked(); !noSandbox() && !strings.HasSuffix(asked[len(asked)-1].Text, " These agents have no sandbox, so they can open whatever you can.") {
		t.Error("the question doesn't say that there is no sandbox:", asked)
	}
	r.person.Answers <- ask.None
	bad("no answer")
	r.Desktop = ask.Nobody{}
	bad("nobody there")
	r.Terminal = typing("")
	bad("a terminal without an answer")
	r.Terminal = typing("connect\n")
	project := r.Folder
	r.Folder, _ = os.UserHomeDir()
	bad("the home folder")
	r.Folder = project

	// The answer to the terminal counts, and a flag that is missing gets its default.
	if _, err := r.install("--deploy", "ask"); err != nil {
		t.Fatal(err)
	}
	now, err := r.Store.Load()
	want := settings.Defaults().Permissions
	want.Deploy = protocol.Ask
	if err != nil || now.Permissions != want || now.Sandbox != protocol.SandboxOn {
		t.Errorf("%+v, %v", now, err)
	}
}

func TestTheAnswerToTheSetupGetsLost(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	lost := false
	r.server.Refuse(func(q *http.Request) int {
		if q.URL.Path == "/api/outpost/setup" && !lost {
			lost = true
			return http.StatusBadGateway
		}
		return 0
	})
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
}

func TestLoggedInAgain(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install("--deploy", "ask"); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	r.server.Know("")
	r.server.Drop()
	fake.Eventually(t, "logged out", func() bool { found, _ := r.Store.Credential(); return found == "" })
	has(t, r.must("status"), "Not logged in", "Shop: "+filepath.Join("~", "shop"))
	// Set up again, from another folder. The one that runs takes the new login.
	r.Folder = filepath.Join(filepath.Dir(r.Folder), "second")
	os.Mkdir(r.Folder, 0o700)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	if hello := r.server.Connected(2); r.works() != filepath.Join("~", "second") || hello.Permissions.Deploy != protocol.Ask {
		t.Errorf("%+v", hello)
	}
	// Logins are of the computer, so another account finds them too, and is told about them.
	r.secret(".npmrc")
	r.person.Answers <- ask.Yes
	r.must("logins", "--add", "~/.npmrc")
	r.server.Know("")
	r.server.Drop()
	fake.Eventually(t, "logged out", func() bool { found, _ := r.Store.Credential(); return found == "" })
	r.Store.Change(func(s *settings.Settings) error { s.Account = "someone@example.com"; return nil })
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(3)
	if asked := r.person.Asked(); !noSandbox() && !strings.Contains(asked[len(asked)-1].Text, "stay open: "+filepath.Join("~", ".npmrc")) {
		t.Error("the question doesn't say which logins are open:", asked[len(asked)-1].Text)
	}
	r.opens(".npmrc")
}

func TestInstallWithAFolder(t *testing.T) {
	r := set(t)
	home, _ := os.UserHomeDir()
	os.MkdirAll(filepath.Join(home, "dev", "app"), 0o700)
	var asked []string
	r.Repositories = func(_ context.Context, folder string) ([]string, error) {
		asked = append(asked, folder)
		return []string{filepath.Join(folder, "app")}, nil
	}
	r.person.Answers <- ask.Yes
	said, err := r.install("--folder", "~/dev")
	if err != nil {
		t.Fatal(err)
	}
	has(t, said, "Agents work in "+filepath.Join("~", "dev")+". There is 1 Git repository in it.")
	has(t, r.person.Asked()[0].Text, "everything in "+filepath.Join("~", "dev")+".")
	if hello := r.server.Connected(1); r.works() != filepath.Join("~", "dev") {
		t.Errorf("%q", hello.Folder)
	}
	if now, _ := r.Store.Load(); len(asked) == 0 || now.CommonFolder != asked[0] {
		t.Errorf("%q, %v", now.CommonFolder, asked)
	}

	// A folder that can't be used is refused before the key is used up.
	r = set(t)
	r.Repositories = func(context.Context, string) ([]string, error) {
		return nil, errors.New("there are too many repositories in it")
	}
	if _, err := r.install(); err == nil || !strings.Contains(err.Error(), "too many") || r.server.Known() != "" || len(r.person.Asked()) != 0 {
		t.Error(err)
	}
}

func TestFolder(t *testing.T) {
	r := set(t)
	home, _ := os.UserHomeDir()
	dev := filepath.Join(home, "dev")
	os.MkdirAll(filepath.Join(dev, "app"), 0o700)
	if _, err := r.do("folder"); err == nil {
		t.Error("there are no settings yet")
	}
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	shop := filepath.Join("~", "shop")
	kept := func(want string) {
		t.Helper()
		has(t, r.must("folder"), "Shop: "+want)
	}
	kept(shop)

	// Nothing changes without a yes: an agent can run this.
	for _, answer := range []ask.Answer{ask.No, ask.None} {
		r.person.Answers <- answer
		if _, err := r.do("folder", "~/dev"); err == nil {
			t.Error("changed after", answer)
		}
	}
	desktop := r.Desktop
	r.Desktop = ask.Nobody{}
	if _, err := r.do("folder", "~/dev"); err == nil {
		t.Error("changed with nobody there")
	}
	r.Terminal = typing("")
	if _, err := r.do("folder", "~/dev"); err == nil {
		t.Error("changed without an answer in the terminal")
	}
	r.Desktop, r.Terminal = desktop, noTerminal
	kept(shop)

	asked := len(r.person.Asked())
	for _, bad := range [][]string{{"~"}, {""}, {"nowhere"}, {"~/settings"}, {dev, "more"}, {"--all"}} {
		if _, err := r.do(append([]string{"folder"}, bad...)...); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	r.person.Answers <- ask.Yes
	has(t, r.must("folder", "."), "Agents of Shop work in "+shop) // the folder of all becomes its own
	asked++
	has(t, r.must("folder", "."), "already")
	if len(r.person.Asked()) != asked {
		t.Error("asked about something that can't be done, or that is so")
	}
	kept(shop)

	r.Repositories = func(context.Context, string) ([]string, error) { return []string{"a", "b"}, nil }
	r.person.Answers <- ask.Yes
	has(t, r.must("folder", "../dev"), "Agents of Shop work in "+filepath.Join("~", "dev"), "There are 2 Git repositories in it.")
	q := r.person.Asked()[asked]
	want := ask.Question{Title: "Change the folder?", Yes: "Change", No: "Cancel", Text: "Agents of Shop can then open everything in " +
		filepath.Join("~", "dev") + ", including keys in files such as .env."}
	if noSandbox() {
		want.Text += " There is no sandbox on this system, so they can open whatever you can."
	}
	if q != want {
		t.Errorf("asked %+v", q)
	}
	kept(filepath.Join("~", "dev"))
	if r.works() != filepath.Join("~", "dev") {
		t.Error(r.works())
	}

	// Gone
	os.RemoveAll(dev)
	has(t, r.must("folder"), "isn't there any more")

	// Without a folder, such as after an update from a version with several of them, no agent starts.
	r.Store.Change(func(s *settings.Settings) error { s.Products[0].Folder = ""; return nil })
	has(t, r.must("folder"), "Shop: no folder yet")
	has(t, r.must("status"), "Shop: no folder yet")
	r.server.Send(protocol.Start{Start: "start_9", Chat: "chat_9", Name: "", Product: fake.Product, Key: fake.Key, Lasts: 600_000})
	fake.Eventually(t, "no folder", func() bool { return r.server.States("start_9") == "failed:no-folder" })
}

func TestUninstallWithoutAConnection(t *testing.T) {
	r := set(t)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Refuse(func(*http.Request) int { return http.StatusBadGateway })
	has(t, r.must("uninstall"), "Disconnect")
	if _, err := os.Stat(r.Store.Folder); err == nil {
		t.Error("the folder is still there")
	}
}

// Without a set up computer, without a connection to GitHub and in a build from source, "status" is as before.
func TestStatusSaysWhenThereIsANewerVersion(t *testing.T) {
	r := set(t)
	asked, latest, broken := 0, "0.2.0", error(nil)
	r.App.Newest = func(context.Context) (string, error) { asked++; return latest, broken }
	has(t, r.must("status"), "Not set up", "There is a newer version: 0.2.0", "/releases/tag/v0.2.0")

	for _, one := range []struct {
		latest string
		broken error
	}{{"0.1.0", nil}, {"0.0.9", nil}, {"0.2.0", errors.New("no connection")}} {
		latest, broken = one.latest, one.broken
		if said := r.must("status"); strings.Contains(said, "newer") {
			t.Errorf("latest %s, %v: %s", one.latest, one.broken, said)
		}
	}

	asked, latest, broken = 0, "0.2.0", nil
	r.App.Version = "0.1.0-dev"
	if said := r.must("status"); strings.Contains(said, "newer") || asked != 0 {
		t.Errorf("a build from source asked %d times: %s", asked, said)
	}
}

func TestLimit(t *testing.T) {
	r := set(t)
	if _, err := r.do("limit"); err == nil {
		t.Error("there is a limit before the installation")
	}
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.must("stop")
	r.service.over.Wait()
	has(t, r.must("limit"), "Agent limit: 6")
	has(t, r.must("limit", "10"), "Agent limit: 10", "counts at once", "outpost start")
	for _, wrong := range []string{"0", "51", "many", "1.5"} {
		if said, err := r.do("limit", wrong); err == nil {
			t.Errorf("%s: %s", wrong, said)
		}
	}
	if _, err := r.do("limit", "3", "4"); err == nil {
		t.Error("two limits")
	}
	if s, err := r.Store.Load(); err != nil || s.AgentLimit != 10 {
		t.Errorf("%d, %v", s.AgentLimit, err)
	}
	has(t, r.must("help"), "limit 10")
}

func TestLimitWhileOutpostRuns(t *testing.T) {
	r := set(t)
	asked := make(chan int, 10)
	r.ChooseLimit = func(_ context.Context, now int, _ []int) (int, error) { asked <- now; return 7, nil }
	r.service.app.ChooseLimit = r.ChooseLimit
	r.server.Speaks(protocol.Sharing)
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	r.must("limit", "9")
	if hello := r.server.Connected(2); hello.AgentLimit != 9 {
		t.Errorf("%+v", hello)
	}
	// The page of an older CloudReady can open the question of the system, and only the person changes it there
	r.server.Send(protocol.Show{What: protocol.AgentLimit})
	if now := <-asked; now != 9 {
		t.Error(now)
	}
	if hello := r.server.Connected(3); hello.AgentLimit != 7 {
		t.Errorf("%+v", hello)
	}
}
