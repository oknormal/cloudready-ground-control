package window_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/window"
	"github.com/oknormal/cloudready-outpost/internal/window/example"
)

func state(name string) window.State {
	for _, e := range example.All() {
		if e.Name == name {
			return e.State
		}
	}
	panic(name)
}

// What the window asks for only counts when it shows it.
func TestAllows(t *testing.T) {
	locked := state("well")
	locked.Settings.Locked = true
	none := state("well")
	none.Settings.Folders = nil
	gray := state("well")
	gray.Settings.Groups[0].Settings[0].Gray = true
	for _, one := range []struct {
		state window.State
		act   window.Action
		want  bool
	}{
		{state("well"), window.Action{Do: window.OpenSite}, true},
		{state("well"), window.Action{Do: window.OpenSite, ID: "https://example.com"}, false}, // never with an address
		{state("well"), window.Action{Do: "run", Value: "ls"}, false},
		{state("well"), window.Action{}, false},
		{state("well"), window.Action{Do: window.Stop, ID: "start_1"}, true},
		{state("well"), window.Action{Do: window.Stop, ID: "start_9"}, false},
		{state("well"), window.Action{Do: window.Stop}, false},
		{state("needs-you"), window.Action{Do: window.Stop, ID: "start_1"}, true},
		{state("needs-you"), window.Action{Do: window.Stop, ID: "start_2"}, false},
		{state("well"), window.Action{Do: window.OpenChat, ID: "start_1"}, true},
		{state("well"), window.Action{Do: window.OpenChat, ID: "start_2"}, false}, // the chat of someone else
		{state("well"), window.Action{Do: window.OpenPage, ID: "start_3"}, false}, // has none
		{state("well"), window.Action{Do: window.StopAll}, true},
		{state("logged-out"), window.Action{Do: window.StopAll}, false},
		{state("logged-out"), window.Action{Do: window.LogOut}, false},
		{state("logged-out"), window.Action{Do: window.LogIn}, true},
		{state("well"), window.Action{Do: window.LogIn}, false},
		{state("not-connected"), window.Action{Do: window.TryAgain}, true},
		{state("not-connected"), window.Action{Do: window.LogIn}, false},
		{state("well"), window.Action{Do: window.Migrate, ID: "terminal_1"}, true},
		{state("well"), window.Action{Do: window.Migrate, ID: "start_1"}, false},
		{state("ending"), window.Action{Do: window.Quit}, false},
		{state("out-of-date"), window.Action{Do: window.UpdateIt}, true},
		{state("well"), window.Action{Do: window.UpdateIt}, false},
		{state("no-updates"), window.Action{Do: window.UpdateIt}, false},
		{state("well"), window.Action{Do: window.Set, ID: "updates", Value: "off"}, true},
		{state("well"), window.Action{Do: window.Set, ID: "updates", Value: "sometimes"}, false},
		{state("no-updates"), window.Action{Do: window.Set, ID: "updates", Value: "on"}, false},
		{state("earlier"), window.Action{Do: window.Restarts}, true},
		{state("earlier"), window.Action{Do: window.Restarts, ID: "start_1"}, false},
		{state("well"), window.Action{Do: window.Restarts}, false},
		{state("restarting"), window.Action{Do: window.Seen, ID: "start_4"}, true},
		{state("restarting"), window.Action{Do: window.OpenChat, ID: "start_4"}, true},
		{state("restarting"), window.Action{Do: window.Stop, ID: "start_4"}, false},
		{state("restarting"), window.Action{Do: window.Seen, ID: "start_1"}, false},

		{state("needs-you"), window.Action{Do: window.Answer, ID: "request_1", Value: "yes"}, true},
		{state("needs-you"), window.Action{Do: window.Answer, ID: "request_2", Value: "yes"}, false},
		{state("needs-you"), window.Action{Do: window.Answer, ID: "request_1", Value: "always"}, false},
		{state("needs-you"), window.Action{Do: window.Answer, ID: "request_1", Value: "yes", Items: []string{"notes"}}, false},
		{state("well"), window.Action{Do: window.Answer, ID: "request_1", Value: "yes"}, false}, // answered elsewhere meanwhile
		{state("move"), window.Action{Do: window.Answer, ID: "move_1", Value: "move", Items: []string{"notes", "prints-api"}}, true},
		{state("move"), window.Action{Do: window.Answer, ID: "move_1", Value: "move"}, false},
		{state("move"), window.Action{Do: window.Answer, ID: "move_1", Value: "move", Items: []string{"notes", "notes"}}, false},
		{state("move"), window.Action{Do: window.Answer, ID: "move_1", Value: "move", Items: []string{"../orchard"}}, false},
		{state("move"), window.Action{Do: window.Answer, ID: "move_1", Value: "empty"}, true},

		{state("folder"), window.Action{Do: window.ChooseFolder, ID: "folder_1"}, true},
		{state("split"), window.Action{Do: window.ChooseFolder, ID: "product_2"}, true},
		{state("connect"), window.Action{Do: window.ChooseFolder, ID: "connection_1"}, false},
		{state("well"), window.Action{Do: window.ChooseFolder, ID: "product_2"}, true},
		{locked, window.Action{Do: window.ChooseFolder, ID: "product_2"}, false},

		{state("well"), window.Action{Do: window.UndoMove, ID: "moved_1"}, true},
		{state("well"), window.Action{Do: window.UndoMove, ID: "moved_2"}, false},
		{state("well"), window.Action{Do: window.UndoMove}, false},
		{locked, window.Action{Do: window.UndoMove, ID: "moved_1"}, false},
		{state("well"), window.Action{Do: window.FinishMove}, false},

		{state("well"), window.Action{Do: window.Set, ID: "deploy", Value: "never"}, true},
		{state("well"), window.Action{Do: window.Set, ID: "new-chat", Value: "never"}, false}, // isn't one of its values
		{state("well"), window.Action{Do: window.Set, ID: "folder", Value: "/"}, false},
		{gray, window.Action{Do: window.Set, ID: "new-chat", Value: "ask"}, false},
		{gray, window.Action{Do: window.Set, ID: "edit", Value: "ask"}, true},
		{locked, window.Action{Do: window.Set, ID: "deploy", Value: "never"}, false},
		{state("well"), window.Action{Do: window.Limit, Value: "50"}, true},
		{state("well"), window.Action{Do: window.Limit, Value: "51"}, false},
		{state("well"), window.Action{Do: window.Limit, Value: "0"}, false},
		{state("well"), window.Action{Do: window.Limit, Value: "6.5"}, false},
		{locked, window.Action{Do: window.Limit, Value: "7"}, false},
		{state("well"), window.Action{Do: window.Rename}, true},
		{state("well"), window.Action{Do: window.Rename, Value: "garden pc"}, false}, // only the site can do that
		{state("logged-out"), window.Action{Do: window.Rename}, false},
		{state("joining"), window.Action{Do: window.AskProducts}, true},
		{state("well"), window.Action{Do: window.AskProducts}, false},
		{state("well"), window.Action{Do: window.AddSite, ID: "fonts.example.com"}, true},
		{state("well"), window.Action{Do: window.AddSite, ID: "evil.example.com"}, false},
		{locked, window.Action{Do: window.AddSite, ID: "fonts.example.com"}, false},

		{state("well"), window.Action{Do: window.ReadPrompt, ID: "product_2"}, true},
		{state("well"), window.Action{Do: window.ReadPrompt, ID: "product_9"}, false},
		{state("well"), window.Action{Do: window.ReadPrompt}, false},
		{none, window.Action{Do: window.ReadPrompt, ID: "all"}, false},
	} {
		if err := one.state.Allows(one.act); (err == nil) != one.want {
			t.Errorf("%+v: %v", one.act, err)
		}
	}
}

// Both ends refuse everything that they don't know.
func TestHear(t *testing.T) {
	for text, want := range map[string]bool{
		`{"ready":true}`:                         true,
		`{"size":{"w":400,"h":467}}`:             true,
		`{"act":{"do":"stop","id":"start_1"}}`:   true,
		`{"close":true}`:                         true,
		``:                                       false,
		`{}`:                                     false,
		`null`:                                   false,
		`[]`:                                     false,
		`{"ready":true,"close":true}`:            false,
		`{"ready":true}{"close":true}`:           false,
		`{"ready":true} x`:                       false,
		`{"hello":{"version":"1"}}`:              false,
		`{"size":{"w":0,"h":467}}`:               false,
		`{"size":{"w":400,"h":1e9}}`:             false,
		`{"act":{"do":"stop"}}`:                  false,
		`{"act":{"do":"open-site","url":"x"}}`:   false,
		`{"act":{"do":"open-site","value":"x"}}`: false,
		`{"act":{"do":"quit","items":["a"]}}`:    false,
		`{"act":{"do":"exec","id":"a"}}`:         false,
		`{"close":true,"x":"` + strings.Repeat("a", 1<<20) + `"}`: false,
	} {
		if _, err := window.Hear(text); (err == nil) != want {
			t.Errorf("%.60s: %v", text, err)
		}
	}
}

func TestPipe(t *testing.T) {
	var pipe bytes.Buffer
	for _, e := range example.All() {
		if err := window.Write(&pipe, window.Order{State: &e.State}); err != nil {
			t.Fatal(err)
		}
	}
	n := 0
	if err := window.Read(&pipe, func(o window.Order) {
		if want := example.All()[n]; !same(*o.State, want.State) {
			t.Errorf("%s is different after the pipe", want.Name)
		}
		n++
	}); err != nil || n != len(example.All()) {
		t.Error(n, err)
	}

	n = 0
	if err := window.Read(strings.NewReader("{\"close\":true}\n{\"open\":{},\"more\":1}\n{\"close\":true}\n"), func(window.Order) { n++ }); err == nil || n != 1 {
		t.Errorf("it read on after something wrong: %d, %v", n, err)
	}
	if err := window.Write(&pipe, window.Order{}); err == nil {
		t.Error("wrote nothing as an order")
	}
	if err := window.Write(&pipe, window.Order{State: &window.State{Name: strings.Repeat("a", 1<<20)}}); err == nil {
		t.Error("wrote more than the other end reads")
	}
}

func same(a, b window.State) bool {
	one, _ := json.Marshal(a)
	other, _ := json.Marshal(b)
	return bytes.Equal(one, other) && reflect.DeepEqual(a.Asks, b.Asks)
}
