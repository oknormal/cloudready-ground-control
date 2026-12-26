package control_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func TestTheAgentLimitCountsAtOnceAndStopsNobody(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.AgentLimit = 3 })
	r.server.Connected(1)
	for n := range 3 {
		r.server.Send(start(n + 1))
		r.runner.Agent(t, n+1)
	}
	if err := r.SetLimit(1, "in a test"); err != nil {
		t.Fatal(err)
	}
	if hello := r.server.Connected(2); hello.AgentLimit != 1 || len(hello.Agents) != 3 {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(4))
	r.states("start_4", "failed:too-many")
	for _, limit := range []int{0, -1, protocol.MaxAgentLimit + 1} {
		if r.SetLimit(limit, "in a test") == nil {
			t.Errorf("%d can be set", limit)
		}
	}
	if s := r.Look(); s.Settings.AgentLimit != 1 || len(s.Agents) != 3 {
		t.Errorf("%d of %d", len(s.Agents), s.Settings.AgentLimit)
	}
	r.SetLimit(4, "in a test")
	r.server.Connected(3)
	r.server.Send(start(5))
	r.states("start_5", "starting running")
	if !strings.Contains(r.log(), "Changed the settings: the agent limit is 4, in a test") {
		t.Error("it isn't in the log")
	}
}

func TestChooseLimit(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.AgentLimit = 12 })
	r.server.Connected(1)
	chosen, asked := make(chan int), make(chan struct{}, 10)
	pick := func(_ context.Context, now int, choices []int) (int, error) {
		if now != r.Look().Settings.AgentLimit || !slices.Contains(choices, now) {
			t.Errorf("%d of %v", now, choices)
		}
		asked <- struct{}{}
		if n := <-chosen; n >= 0 {
			return n, nil
		}
		return 0, errors.New("there is no screen")
	}
	r.ChooseLimit(pick)
	<-asked
	r.ChooseLimit(pick) // it is open already
	chosen <- 0         // closed
	next := func() {
		t.Helper()
		fake.Eventually(t, "it is asked again", func() bool { r.ChooseLimit(pick); return len(asked) > 0 })
		<-asked
	}
	next()
	if len(asked) != 0 || r.Look().Settings.AgentLimit != 12 {
		t.Error("closing it changed something, or it was there twice")
	}
	chosen <- 20
	if hello := r.server.Connected(2); hello.AgentLimit != 20 {
		t.Errorf("%+v", hello)
	}
	next()
	chosen <- 51 // no question offers that
	next()
	chosen <- -1
	fake.Eventually(t, "both are in the log", func() bool {
		return strings.Contains(r.log(), "can be from 1 to 50") && strings.Contains(r.log(), "there is no screen. Run \"outpost limit <number>\"")
	})
	if got := r.Look().Settings.AgentLimit; got != 20 {
		t.Error(got)
	}
}

// An older CloudReady can only open it, and not again and again.
func TestShow(t *testing.T) {
	shown := make(chan protocol.Shown, 10)
	r := &trial{show: func(what protocol.Shown) { shown <- what }}
	r.set(t, nil)
	r.server.Connected(1)
	r.server.Speaks(protocol.Sharing) // the last one that asks for it
	r.server.Drop()
	r.server.Connected(2)
	for range 5 {
		r.server.Send(protocol.Show{What: protocol.AgentLimit})
	}
	fake.Eventually(t, "it is shown", func() bool { return len(shown) == 1 })
	r.server.Send(protocol.Called{Name: "after it"})
	fake.Eventually(t, "all arrived", func() bool { return r.Look().Called == "after it" })
	if len(shown) != 1 || r.Look().Settings.AgentLimit != 6 {
		t.Errorf("shown %d times", len(shown))
	}
}

func TestWhatThisComputerIsCalled(t *testing.T) {
	r := set(t, nil)
	fake.Eventually(t, "the name in CloudReady", func() bool { return r.Look().Called == "office-desktop" })
	r.server.Send(protocol.Called{Name: "Sam’s old laptop"})
	fake.Eventually(t, "the new name", func() bool { return r.Look().Called == "Sam’s old laptop" })
	r.server.Send(start(1))
	r.states("start_1", "starting running")
	r.server.Send(protocol.Name{Start: "start_1", Name: "Gift wrapping"})
	fake.Eventually(t, "the new name of the chat", func() bool { return r.Look().Agents[0].Name == "Gift wrapping" })
	renamed := fake.Shared
	renamed.Name = "Shop and more"
	r.server.Has(renamed)
	fake.Eventually(t, "the new name of its product", func() bool { return r.Look().Agents[0].Product == "Shop and more" })
}
