package app

import (
	"context"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// Where the window can't open, there is only a menu, without the settings. So whatever the window can set, a command can too.
func TestEachSettingOfTheWindowHasACommand(t *testing.T) {
	r := set(t)
	r.Graphics = func() (bool, bool) { return true, true }
	r.person.Answers <- ask.Yes
	if _, err := r.install(); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(1)
	see := func() view.Settings {
		s, err := r.Store.Load()
		if err != nil {
			t.Fatal(err)
		}
		if len(s.Products) == 0 {
			s.Products = []settings.Product{{ID: "prod_shop"}}
		}
		s.Products[0].Others = protocol.Yes // so that those for agents of others are there
		return view.Of(control.State{Settings: s, Sandbox: s.Sandbox, Graphics: true}).Settings
	}
	now, tried := see(), 0
	for _, g := range []view.Group{now.Permissions, now.Sandbox, now.Others} {
		for _, one := range g.Settings {
			for _, value := range one.Values {
				if _, err := r.do("permissions", "--"+one.ID, value.Value); err != nil {
					t.Errorf("%s %s: %v", one.ID, value.Value, err)
					continue
				}
				tried++
				is := see()
				for _, all := range []view.Group{is.Permissions, is.Sandbox, is.Others} {
					for _, other := range all.Settings {
						if other.ID == one.ID && other.Value != value.Value {
							t.Errorf("%s is %s after %s", one.ID, other.Value, value.Value)
						}
					}
				}
			}
			r.must("permissions", "--"+one.ID, one.Value)
		}
	}
	if tried < 30 {
		t.Error("only", tried, "were tried")
	}
	for _, limit := range []int{1, 12, now.MostAgents} {
		if r.must("limit", strconv.Itoa(limit)); see().Limit != limit {
			t.Error("the limit isn't", limit)
		}
	}
	r.Edit = func(_ context.Context, file string) error {
		return os.WriteFile(file, []byte("It has an RTX 4090."), 0o600)
	}
	if r.must("prompt", "--edit"); see().Prompt != "It has an RTX 4090." {
		t.Error("the starting prompt is", see().Prompt)
	}
	// The rest of what the window has beside agents
	help := r.must("help")
	for what, command := range map[string]string{
		"folders, and moving projects back": "folders", "refused websites": "websites", "the starting prompt": "prompt", "products that wait": "connect", "what agents of others ask": "approve",
		"logging in": "login", "logging out": "logout", "ending it": "stop",
	} {
		if !strings.Contains(help, "\n  "+command+" ") {
			t.Errorf("there is no command for %s", what)
		}
	}
}
