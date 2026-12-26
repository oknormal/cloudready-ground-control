package view

import (
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/window"
)

func inTheWindow() control.State {
	s := state(runs("a", "Shop", func(a *control.Agent) { a.Asks = 1 }), runs("b", "Shop", nil), noras("Shop", func(a *control.Agent) {
		a.Yours = []control.Yours{{Request: "request_1", By: "Nora Lindqvist", Product: "Shop", Folder: "~/shop", Permission: protocol.AskedPushMain, Exact: "git push\u202e"}}
	}))
	common := filepath.Join(string(filepath.Separator), "dev")
	s.Settings.CommonFolder = common
	s.Settings.Products = []settings.Product{{ID: "prod_shop", Name: "Shop", Others: protocol.No}, {ID: "prod_blog", Name: "Blog", Others: protocol.No},
		{ID: "prod_notes", Name: "Notes", Folder: filepath.Join(string(filepath.Separator), "notes"), Others: protocol.Yes}}
	s.Worked = map[string]string{"prod_shop": "shop"}
	s.Terminals = []control.Terminal{{Hash: "hash", Folder: "~/dev/blog"}}
	s.Refused = [control.Refused]string{"fonts.example.com"}
	return s
}

// Whatever the window shows can be pressed, and means the same as in the menu.
func TestWindow(t *testing.T) {
	v := Of(inTheWindow())
	w := v.Window()
	if len(w.Asks) != 1 || w.Asks[0].Exact != "git push\u202e" || len(w.Needs) != 1 || len(w.Products) != 1 || len(w.Terminals) != 1 || w.Settings.Shared != "2 products share one" {
		t.Fatalf("%+v", w)
	}
	for _, one := range []struct {
		pressed window.Action
		means   Action
	}{
		{window.Action{Do: window.OpenSite}, Action{Do: OpenSite}},
		{window.Action{Do: window.OpenChat, ID: "start_a"}, Action{Do: OpenChat, ID: "start_a"}},
		{window.Action{Do: window.Stop, ID: "start_b"}, Action{Do: Stop, ID: "start_b"}},
		{window.Action{Do: window.Answer, ID: "request_1", Value: "yes"}, Action{Do: Answer, ID: "request_1", Value: Yes}},
		{window.Action{Do: window.Answer, ID: "request_1", Value: "no"}, Action{Do: Answer, ID: "request_1", Value: No}},
		{window.Action{Do: window.Answer, ID: "request_1", Value: "stop"}, Action{Do: Stop, ID: "start_nora"}},
		{window.Action{Do: window.Migrate, ID: "hash"}, Action{Do: Migrate, ID: "hash"}},
		{window.Action{Do: window.Set, ID: "others-deploy", Value: "never"}, Action{Do: Set, ID: "others-deploy", Value: "never"}},
		{window.Action{Do: window.Limit, Value: "7"}, Action{Do: Limit, Value: "7"}},
		{window.Action{Do: window.AddSite, ID: "fonts.example.com"}, Action{Do: AddSite, ID: "fonts.example.com"}},
		{window.Action{Do: window.ChooseFolder, ID: "prod_blog"}, Action{Do: ChooseFolder, ID: "prod_blog"}},
		{window.Action{Do: window.Rename}, Action{Do: Rename}},
		{window.Action{Do: window.StopAll}, Action{Do: StopAll}},
		{window.Action{Do: window.LogOut}, Action{Do: LogOut}},
		{window.Action{Do: window.Quit}, Action{Do: Quit}},
	} {
		if err := w.Allows(one.pressed); err != nil {
			t.Errorf("%+v: %v", one.pressed, err)
		}
		if got := v.Pressed(one.pressed); got != one.means {
			t.Errorf("%+v means %+v", one.pressed, got)
		}
	}
	if w.Allows(window.Action{Do: window.Answer, ID: "request_1", Value: openChat}) == nil {
		t.Error("the chat of someone else can be opened")
	}
	for name, change := range map[string]func(*control.State){
		"try-again":   func(s *control.State) { s.Link.State = link.Pausing },
		"log-in":      func(s *control.State) { s.Link.State = link.LoggedOut },
		"finish-move": func(s *control.State) { s.HalfMoved = "it was stopped in the middle" },
	} {
		s := inTheWindow()
		change(&s)
		if a := (window.Action{Do: window.Do(name)}); Of(s).Window().Allows(a) != nil || Of(s).Pressed(a) != (Action{Do: Do(name)}) {
			t.Errorf("%s can't be pressed", name)
		}
	}
	// The folder of all has no id
	s := state()
	s.Settings.Products, s.Settings.CommonFolder = nil, filepath.Join(string(filepath.Separator), "dev")
	v = Of(s)
	if a := (window.Action{Do: window.ChooseFolder, ID: v.Window().Settings.Folders[0].ID}); v.Window().Allows(a) != nil || v.Pressed(a) != (Action{Do: ChooseFolder}) {
		t.Error("the folder of all can't be chosen")
	}
}

// An agent that waits to be started has nothing to stop yet, and an own one has a chat.
func TestWaitingInTheWindow(t *testing.T) {
	v := Of(state(runs("a", "Shop", func(a *control.Agent) { a.State = protocol.Waiting })))
	w := v.Window()
	if len(w.Asks) != 1 || len(w.Asks[0].Answers) != 3 || w.Asks[0].Texts[0] != "a" || v.Pressed(window.Action{Do: window.Answer, ID: "start_a", Value: openChat}) != (Action{Do: OpenChat, ID: "start_a"}) {
		t.Errorf("%+v", w.Asks)
	}
}

func TestMovesInTheWindow(t *testing.T) {
	s := inTheWindow()
	s.Moves = []control.Moved{{ID: "moved_1", Name: "Shop", From: "~/dev", To: "~/products/shop", Projects: []string{"shop"}}}
	v := Of(s)
	if got := v.Window().Settings.Moves; len(got) != 1 || got[0] != (window.Moved{ID: "moved_1", Name: "Shop", About: "1 project, from ~/dev to ~/products/shop"}) {
		t.Errorf("%+v", got)
	}
	if a := (window.Action{Do: window.UndoMove, ID: "moved_1"}); v.Window().Allows(a) != nil || v.Pressed(a) != (Action{Do: UndoMove, ID: "moved_1"}) {
		t.Error("it can't be undone")
	}
}

func TestSplit(t *testing.T) {
	s := inTheWindow()
	q := Of(s).Settings.Split()
	if q == nil {
		t.Fatal("nobody is asked")
	}
	if !strings.HasPrefix(q.Title, "2 products are in ") || len(q.Folders) != 3 || q.Folders[0].About != "Worked last in shop" || q.Folders[0].Own || !q.Folders[2].Own {
		t.Errorf("%+v", q)
	}
	if got := Of(s).Pressed(window.Action{Do: window.Answer, ID: q.ID, Value: No}); got != (Action{Do: KeepFolders}) {
		t.Errorf("%+v", got)
	}
	s.Settings.KeepFolders = true
	if Of(s).Settings.Split() != nil {
		t.Error("it is asked again after “Later”")
	}
	s = inTheWindow()
	s.Settings.Products = s.Settings.Products[1:] // one alone shares with nobody
	if Of(s).Settings.Split() != nil {
		t.Error("one product shares a folder")
	}
}

// The other end of the pipe refuses what is too long, so all of it has to fit with the most that there can be.
func TestAllOfItFits(t *testing.T) {
	s := inTheWindow()
	long := strings.Repeat("<", protocol.MaxExact)
	for range protocol.MaxAgentLimit {
		s.Agents = append(s.Agents, noras("Shop", func(a *control.Agent) {
			for range protocol.MaxAsks {
				a.Yours = append(a.Yours, control.Yours{Request: "request_2", By: "Nora Lindqvist", Permission: protocol.AskedDeploy, Exact: long})
			}
		}))
	}
	for i := range protocol.MaxProducts {
		one := control.Users{Product: fmt.Sprint("prod_", i), Name: strings.Repeat("𝕊", 200), People: 100_000}
		for n := range protocol.MaxUsers {
			one.All = append(one.All, protocol.Person{ID: fmt.Sprintf("person_%057d", n), Name: strings.Repeat("𝕊", 200)})
		}
		s.Users = append(s.Users, one)
	}
	w := Of(s).Window()
	if len(w.Settings.Users) != protocol.MaxProducts || len(w.Settings.Users[0].All) != mostUsers/protocol.MaxProducts || w.Settings.Users[0].More == "" {
		t.Errorf("%d", len(w.Settings.Users))
	}
	if err := window.Write(io.Discard, window.Order{State: &w}); err != nil || len(w.Asks)+len(w.Needs) != protocol.MaxAgentLimit+2 {
		t.Errorf("%d and %d, %v", len(w.Asks), len(w.Needs), err)
	}
}
