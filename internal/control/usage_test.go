package control_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

func (r *trial) usage() (all []protocol.Usage) {
	for _, m := range r.server.Got() {
		if u, ok := m.(protocol.Usage); ok {
			all = append(all, u)
		}
	}
	return all
}

// heard waits until CloudReady heard that many times how busy the computer is, and gives the last one.
func (r *trial) heard(n int) protocol.Usage {
	r.t.Helper()
	fake.Eventually(r.t, "how busy it is, again", func() bool { return len(r.usage()) >= n })
	if all := r.usage(); len(all) > n {
		r.t.Fatalf("it was said %d times, and not %d: %v", len(all), n, all)
	}
	return r.usage()[n-1]
}

func TestHowBusyTheComputerIs(t *testing.T) {
	m := fake.NewMachine()
	r := &trial{machine: m}
	r.set(t, nil)
	if hello := r.server.Connected(1); hello.Computer.CPU != "Ryzen 9 7950X" || hello.Computer.Cores != 16 || len(hello.Computer.Graphics) != 1 || !hello.Computer.Docker {
		t.Errorf("%+v", hello.Computer)
	}
	if got, want := r.heard(1), (protocol.Usage{CPU: 10, Memory: 200, Storage: 300}); got != want {
		t.Errorf("%+v", got)
	}
	m.Does(protocol.Usage{CPU: 14, Memory: 249, Storage: 251})
	time.Sleep(2 * fake.Quick.Usage)
	r.heard(1) // that is nearly the same
	for i, u := range []protocol.Usage{{CPU: 14, Memory: 250, Storage: 251}, {CPU: 14, Memory: 250, Storage: 301}, {CPU: 14, Memory: 200, Storage: 301}} {
		m.Does(u)
		if got := r.heard(2 + i); got != u {
			t.Errorf("%+v, and not %+v", got, u)
		}
	}
	m.Does(protocol.Usage{CPU: 90, Memory: 200, Storage: 301})
	if got := r.heard(5); got.CPU < 19 { // it is the mean, so not all of it at once
		t.Errorf("%+v", got)
	}
}

func TestHowBusyItIsComesAgainAfterEachHello(t *testing.T) {
	r := &trial{machine: fake.NewMachine()}
	r.set(t, nil)
	r.server.Connected(1)
	r.heard(1)
	r.server.Drop()
	r.server.Connected(2)
	r.heard(2)
	time.Sleep(2 * fake.Quick.Usage)
	r.heard(2)
}

func TestAnOlderCloudReadyDoesntHearHowBusyItIs(t *testing.T) {
	r := &trial{machine: fake.NewMachine()}
	r.set(t, nil)
	r.server.Connected(1)
	r.server.Speaks(protocol.Telling - 1)
	r.server.Drop()
	r.server.Connected(2)
	before := len(r.usage())
	fake.Never(t, "a message that it doesn't know", func() bool { return len(r.usage()) != before })
}

func TestNothingIsSaidThatCantBeMeasured(t *testing.T) {
	m := fake.NewMachine()
	m.Broken(errors.New("the system doesn't say what its processors do"))
	r := &trial{machine: m}
	r.set(t, nil)
	r.server.Connected(1)
	fake.Never(t, "something about how busy it is", func() bool { return len(r.usage()) > 0 })
	if n := strings.Count(r.log(), "can't be measured: the system doesn't say what its processors do"); n != 1 {
		t.Errorf("that is in the log %d times", n)
	}
	m.Does(protocol.Usage{CPU: 50, Memory: 100, Storage: 100})
	r.heard(1)
}

func TestTheProjectsAreOnAnotherDiskNow(t *testing.T) {
	m := fake.NewMachine()
	r := &trial{machine: m}
	r.set(t, nil)
	r.server.Connected(1)
	r.heard(1)
	if all := m.Folders(); len(all) == 0 || all[0] != r.folder {
		t.Errorf("it looked at %v", all)
	}
	other := protocol.Computer{System: "Ubuntu 24.04", Storage: 5000, Graphics: []protocol.Graphics{}}
	m.Has(other)
	r.server.Drop()
	r.server.Connected(2) // which can't know it yet
	fake.Eventually(t, "a look after the connection was back", func() bool { return len(m.Folders()) >= 3 })
	fake.Never(t, "another hello for that", func() bool { return len(r.server.Hellos()) > 2 })

	other.Storage = 7000
	m.Has(other)
	folder := filepath.Join(filepath.Dir(r.folder), "elsewhere")
	os.Mkdir(folder, 0o700)
	if err := r.Change("another folder", func(s *settings.Settings) error { s.CommonFolder = folder; return nil }); err != nil {
		t.Fatal(err)
	}
	fake.Eventually(t, "a hello with the other disk", func() bool {
		all := r.server.Hellos()
		return reflect.DeepEqual(all[len(all)-1].Computer, other)
	})
	if !slices.Contains(m.Folders(), folder) {
		t.Errorf("it looked at %v", m.Folders())
	}
}

func TestALookThatTakesLongHoldsNothingUp(t *testing.T) {
	m := fake.NewMachine()
	on := m.Hangs()
	r := &trial{machine: m}
	r.set(t, nil)
	if hello := r.server.Connected(1); hello.Computer.Cores != 0 || hello.Computer.Graphics == nil {
		t.Errorf("%+v", hello.Computer)
	}
	on()
	if hello := r.server.Connected(2); hello.Computer.Cores != 16 {
		t.Errorf("%+v", hello.Computer)
	}
}
