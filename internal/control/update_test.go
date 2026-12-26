package control_test

import (
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

func TestBusy(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	is := func(what string, busy bool, working, agents int) {
		t.Helper()
		fake.Eventually(t, what, func() bool { b, w, a := r.Busy(); return b == busy && w == working && a == agents })
	}
	is("no agent", false, 0, 0)
	a := running(t, r)
	is("one that listens", false, 0, 1)
	a.Host.Working(true)
	is("one that works", true, 1, 1)
	a.Host.Left(true)
	a.Host.Working(false)
	is("one that listens while its command runs", true, 1, 1)
	a.Host.Left(false)
	is("one whose command is over", false, 0, 1)
}

func TestAChatThatWaitsIsNotBusy(t *testing.T) {
	r := set(t, waiting)
	r.server.Connected(1)
	r.server.Send(start(1))
	r.states("start_1", "waiting")
	if busy, working, agents := r.Busy(); busy || working != 0 || agents != 0 {
		t.Errorf("%v, %d, %d", busy, working, agents)
	}
}

func TestCloudReadyHearsOfUpdates(t *testing.T) {
	r := set(t, nil)
	r.server.Connected(1)
	since := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	is := update.State{Version: "0.1.0", Kind: update.Waiting, Latest: "0.2.0", Since: since, Days: 1, Looked: true}
	told := protocol.Update{State: protocol.UpdateWaits, Latest: "0.2.0", Since: protocol.Moment(since)}
	r.SetUpdate(is)
	fake.Eventually(t, "it is told", func() bool { return count(r, told) == 1 })
	r.SetUpdate(is)
	is.Days = 2
	r.SetUpdate(is)
	fake.Eventually(t, "it is told each day", func() bool { return count(r, told) == 2 })
	r.server.Drop()
	r.server.Connected(2)
	fake.Eventually(t, "a new connection begins with it", func() bool { return count(r, told) == 3 })

	r.server.Speaks(protocol.Updating - 1) // the fake CloudReady complains about what it doesn't know
	r.server.Drop()
	r.server.Connected(3)
	is.Kind = update.Off
	r.SetUpdate(is)
	fake.Never(t, "an older CloudReady gets it", func() bool { return count(r, told) != 3 })
	if r.Look().Update != is {
		t.Error("the window doesn't have it")
	}
}
