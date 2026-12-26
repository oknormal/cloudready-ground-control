package view

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func start(id string) protocol.Start {
	return protocol.Start{Start: id, Chat: "chat_" + id, Name: "Gift wrapping", Product: fake.Product, Key: fake.Key, Lasts: 600_000}
}

func TestWhatIsPressed(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	server := fake.NewServer(t)
	folder := filepath.Join(home, "shop")
	os.Mkdir(folder, 0o700)
	store := settings.Store{Folder: filepath.Join(home, "settings")}
	if _, err := store.Change(func(s *settings.Settings) error {
		s.Server, s.Account, s.Runner = server.URL, "sam@example.com", fake.Runs.ID
		s.Products = []settings.Product{{ID: fake.Product.ID, Name: fake.Product.Name, Folder: folder, Others: protocol.Yes}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	credential := protocol.NewCredential()
	server.Know(credential)
	if err := store.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	runner := &fake.Runner{}
	c, err := control.New(control.Config{Version: "0.4.0", Computer: "desk", System: protocol.Linux, Store: store, Journal: journal.Open(store.Log()),
		Runner: runner, Desktop: fake.NewPerson(), Times: fake.Quick})
	if err != nil {
		t.Fatal(err)
	}
	ctx, quit := context.WithCancel(t.Context())
	over := make(chan struct{})
	go func() { defer close(over); c.Run(ctx) }()
	defer func() { quit(); <-over }()
	var opened []string
	quits := 0
	h := Hands{Control: c, Browse: func(address string) error { opened = append(opened, address); return nil }, Quit: func() { quits++ }, Where: "in the menu"}
	must := func(a Action) {
		t.Helper()
		if err := h.Do(a); err != nil {
			t.Errorf("%+v: %v", a, err)
		}
	}
	cant := func(a Action) {
		t.Helper()
		if h.Do(a) == nil {
			t.Errorf("%+v was done", a)
		}
	}
	server.Connected(1)

	server.Send(start("start_1"))
	runner.Agent(t, 1)
	noras := start("start_2")
	noras.Chat, noras.Name, noras.By = "other_2", "", fake.Nora
	server.Send(noras)
	other := runner.Agent(t, 2)
	must(Action{Do: OpenSite})
	must(Action{Do: OpenSite, ID: fake.Product.ID})
	cant(Action{Do: OpenSite, ID: "prod_other"})
	cant(Action{Do: OpenSite, ID: "../evil"})
	must(Action{Do: OpenChat, ID: "start_1"})
	cant(Action{Do: OpenChat, ID: "start_2"}) // that chat is nobody's business here
	cant(Action{Do: OpenChat, ID: "start_3"})
	cant(Action{Do: OpenPage, ID: "start_3"})

	answer := make(chan agents.Answer, 1)
	go func() {
		said, _ := other.Host.Ask(t.Context(), protocol.AskedPushMain, "git push origin main", folder)
		answer <- said
	}()
	var question Question
	fake.Eventually(t, "it asks", func() bool {
		needs := Of(c.Look()).Needs
		if len(needs) == 1 && len(needs[0].Questions) == 1 {
			question = needs[0].Questions[0]
		}
		return question.ID != ""
	})
	must(Action{Do: OpenAsks, ID: question.ID})
	cant(Action{Do: Answer, ID: question.ID, Value: "maybe"})
	cant(Action{Do: Answer, ID: "request_other", Value: Yes})
	must(Action{Do: Answer, ID: question.ID, Value: Yes})
	if said := <-answer; !said.Allow {
		t.Errorf("%+v", said)
	}
	cant(Action{Do: Answer, ID: question.ID, Value: No}) // the first one counted
	cant(Action{Do: OpenAsks, ID: question.ID})
	if want := []string{server.URL + "/app", server.URL + "/app/" + fake.Product.ID + "/settings/outposts", server.URL + "/app/chats/chat_start_1",
		server.URL + "/app/" + fake.Product.ID + "/settings/outposts"}; !slices.Equal(opened, want) {
		t.Errorf("opened %q", opened)
	}

	// The limit counts at once: CloudReady gets a new hello, and nobody is stopped
	must(Action{Do: Limit, Value: "1"})
	if hello := server.Connected(2); hello.AgentLimit != 1 || len(hello.Agents) != 2 {
		t.Errorf("%+v", hello)
	}
	server.Send(start("start_4"))
	fake.Eventually(t, "there is no room", func() bool { return server.States("start_4") == "failed:too-many" })
	for _, value := range []string{"0", "51", "many", ""} {
		cant(Action{Do: Limit, Value: value})
	}
	must(Action{Do: Limit, Value: "3"})
	server.Connected(3)
	server.Send(start("start_5"))
	runner.Agent(t, 3)

	must(Action{Do: Set, ID: "others-deploy", Value: "never"})
	server.Connected(4) // an agent that stops before that is only in the hello
	cant(Action{Do: Set, ID: "others-deploy", Value: "allow"})
	cant(Action{Do: Set, ID: "server", Value: "https://evil.example"})
	if s, _ := store.Load(); s.OthersDeploy != protocol.NeverMay || s.AgentLimit != 3 || s.Server != server.URL {
		t.Errorf("%+v", s)
	}

	// For one person, who has to be one of those that CloudReady named
	nora := Action{Do: SetFor, ID: "commit", Value: "ask", Who: fake.Nora.ID}
	cant(nora)
	shop := fake.Shared
	shop.People, shop.Users = 1, []protocol.Person{fake.Nora}
	server.Has(shop)
	fake.Eventually(t, "she is named", func() bool { return len(Of(c.Look()).Settings.Users) == 1 })
	must(nora)
	if hello := server.Connected(5); len(hello.People) != 1 || hello.People[0].Commit != protocol.Ask || hello.People[0].Deploy != protocol.NeverMay {
		t.Errorf("%+v", hello.People)
	}
	cant(Action{Do: SetFor, ID: "deploy", Value: "runner", Who: fake.Runs.ID})
	cant(Action{Do: SetFor, ID: "internet", Value: "never", Who: fake.Nora.ID})
	cant(Action{Do: SetFor, ID: "commit", Value: "allow", Who: fake.Nora.Name})
	must(Action{Do: AsOthers, Who: fake.Nora.ID})
	if s, _ := store.Load(); len(s.People) != 0 {
		t.Errorf("%+v", s.People)
	}
	server.Connected(6)

	server.GiveKeys()
	cant(Action{Do: Restarts}) // what was taken away counts already
	must(Action{Do: Set, ID: "internet", Value: "listed"})
	must(Action{Do: Restarts})
	for n := range 3 {
		if job := runner.Agent(t, n+4).Job; job.Settings.OthersDeploy != protocol.NeverMay || job.Settings.Permissions.Internet != protocol.Listed {
			t.Errorf("%+v", job)
		}
	}
	cant(Action{Do: Restarts})
	cant(Action{Do: Seen, ID: "start_1"})
	must(Action{Do: Stop, ID: "start_2"})
	fake.Eventually(t, "only that one stopped", func() bool {
		return strings.HasSuffix(server.States("start_2"), " stopped") && len(c.Look().Agents) == 2
	})
	cant(Action{Do: Stop, ID: "start_2"})
	cant(Action{Do: ChooseFolder, ID: "prod_other"})
	cant(Action{Do: UndoMove, ID: "moved_1"})
	must(Action{Do: AskProducts})
	cant(Action{Do: AddSite, ID: "evil.example"}) // it wasn't refused to anyone
	cant(Action{Do: Migrate, ID: strings.Repeat("a", 64)})
	cant(Action{Do: "run", Value: "rm"})
	must(Action{Do: StopAll})
	fake.Eventually(t, "all stopped", func() bool { return len(c.Look().Agents) == 0 })
	must(Action{Do: Quit})
	if quits != 1 {
		t.Errorf("quit %d times", quits)
	}
}
