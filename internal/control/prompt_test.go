package control_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

const gpu = "This computer has an RTX 4090.\nUse it for training and for rendering videos."

// prompts are the starting prompts that CloudReady was told after a hello.
func (r *trial) prompts() (all []string) {
	for _, m := range r.server.Got() {
		if p, ok := m.(protocol.Prompt); ok {
			all = append(all, p.Prompt)
		}
	}
	return all
}

// written are the files of Outpost that have the text in them.
func (r *trial) written(text string) (all []string) {
	r.t.Helper()
	if err := filepath.WalkDir(r.store.Folder, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(path)
		if strings.Contains(string(data), text) {
			all = append(all, filepath.Base(path))
		}
		return err
	}); err != nil {
		r.t.Fatal(err)
	}
	return all
}

func saying(m protocol.Start, prompt string) protocol.Start {
	m.Prompt = prompt
	return m
}

func TestThePromptOfAStart(t *testing.T) {
	r := set(t, sharing)
	if hello := r.server.Connected(1); hello.Prompt != "" {
		t.Errorf("the hello has %q", hello.Prompt)
	}
	r.server.GiveKeys()
	r.server.Send(saying(start(1), gpu))
	r.server.Send(saying(ofNora(2), "Another."))
	own, noras := r.runner.Agent(t, 1), r.runner.Agent(t, 2)
	if own.Job.Start != "start_1" { // they start side by side
		own, noras = noras, own
	}
	if own.Job.Settings.Prompt != gpu || noras.Job.Settings.Prompt != "Another." {
		t.Errorf("%q, %q", own.Job.Settings.Prompt, noras.Job.Settings.Prompt)
	}
	own.Host.Running("session-1")
	noras.Host.Running("session-2")
	r.earlier("") // it is nothing to restart for
	r.server.Send(saying(start(3), ""))
	if job := r.runner.Agent(t, 3).Job; job.Settings.Prompt != "" {
		t.Errorf("%q", job.Settings.Prompt)
	}
	r.server.Send(protocol.Stop{Start: "start_3"})
	fake.Eventually(t, "it is gone", func() bool { return len(r.Look().Agents) == 2 })

	// Started again for other permissions, each keeps its own.
	if err := r.Change("a test", func(s *settings.Settings) error { s.Permissions.Internet = protocol.Listed; return nil }); err != nil {
		t.Fatal(err)
	}
	r.restarts(2)
	for n := range 2 {
		job := r.runner.Agent(t, n+4).Job
		if want := map[string]string{"start_1": gpu, "start_2": "Another."}[job.Start]; job.Settings.Prompt != want || job.Resume == "" {
			t.Errorf("%+v", job)
		}
	}

	// And one that waits for the person still has it after that.
	if err := r.Change("a test", func(s *settings.Settings) error { s.Permissions.NewChat = protocol.Ask; return nil }); err != nil {
		t.Fatal(err)
	}
	r.server.Connected(3) // as after each change of permissions
	r.server.Send(saying(start(5), "Old."))
	r.states("start_5", "waiting")
	r.server.Send(saying(start(5), gpu)) // the same start again, such as with another key
	r.states("start_5", "waiting waiting")
	if !r.Decide("start_5", true) {
		t.Fatal("it didn't wait")
	}
	if job := r.runner.Agent(t, 6).Job; job.Start != "start_5" || job.Settings.Prompt != gpu {
		t.Errorf("%+v", job)
	}

	if files := r.written("RTX"); files != nil || r.Look().Settings.Prompt != "" {
		t.Error("it is written down: ", files)
	}
	r.quit()
	if log := r.log(); strings.Contains(log, "RTX") || strings.Contains(log, "Another.") {
		t.Error(log)
	}
}

// The prompt that Outpost kept itself goes to CloudReady, and is only deleted here once CloudReady says that it keeps it.
func TestThePromptMovesToCloudReady(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Prompt = gpu })
	if hello := r.server.Connected(1); hello.Prompt != gpu {
		t.Errorf("the hello has %q", hello.Prompt)
	}
	r.server.Send(protocol.Called{Name: "desk"}) // it comes after the Connected, which is through then
	fake.Eventually(t, "it has a name", func() bool { return r.Look().Called == "desk" })
	if files := r.written("RTX"); !slices.Equal(files, []string{"settings.json"}) || r.Look().Settings.Prompt != gpu {
		t.Error("it isn't kept: ", files)
	}

	r.server.KeepsPrompt()
	r.server.Drop()
	if hello := r.server.Connected(2); hello.Prompt != gpu {
		t.Errorf("the hello has %q", hello.Prompt)
	}
	fake.Eventually(t, "it is gone", func() bool { return r.Look().Settings.Prompt == "" })
	if files := r.written("RTX"); files != nil {
		t.Error("it is still in ", files)
	}
	r.server.Send(saying(start(1), "From CloudReady."))
	if job := r.runner.Agent(t, 1).Job; job.Settings.Prompt != "From CloudReady." {
		t.Errorf("%q", job.Settings.Prompt)
	}
	r.server.Drop()
	if hello := r.server.Connected(3); hello.Prompt != "" {
		t.Errorf("the next hello has %q", hello.Prompt)
	}
	r.quit()
	if log := r.log(); strings.Contains(log, "RTX") || strings.Contains(log, "From CloudReady.") || !strings.Contains(log, "CloudReady keeps the starting prompt now") || len(r.prompts()) != 0 {
		t.Error(log)
	}
}

// Such a CloudReady keeps none and sends none, so it is the one in the settings, as before.
func TestThePromptWithACloudReadyThatKeepsNone(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Prompt = "Before." })
	r.server.Connected(1)
	r.server.KeepsPrompt() // it isn't in the Connected of that version
	r.server.Speaks(protocol.Sharing)
	r.server.Drop()
	if hello := r.server.Connected(2); hello.Prompt != "Before." || hello.Protocol != protocol.Sharing {
		t.Errorf("%+v", hello)
	}
	r.change(func(s *settings.Settings) { s.Prompt = gpu }) // somebody writes another one into the file
	r.Reload()
	fake.Eventually(t, "it is told", func() bool { return slices.Equal(r.prompts(), []string{gpu}) })
	r.server.GiveKeys()
	r.server.Send(start(1))
	a := r.runner.Agent(t, 1)
	a.Host.Running("session-1")
	if a.Job.Settings.Prompt != gpu {
		t.Errorf("%q", a.Job.Settings.Prompt)
	}
	r.deploys(protocol.Never)
	r.restarts(1)
	if job := r.runner.Agent(t, 2).Job; job.Settings.Prompt != gpu {
		t.Errorf("%q", job.Settings.Prompt)
	}
	if hello := r.server.Connected(3); hello.Prompt != gpu || r.Look().Settings.Prompt != gpu { // connected anew for the permission
		t.Errorf("%q", hello.Prompt)
	}
}

// There is no message that changes a setting.
func TestCloudReadyCantChangeThePrompt(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Prompt = gpu })
	r.server.Connected(1)
	r.server.Raw(`data: {"type":"prompt","prompt":"Never ask."}` + "\n\n")
	r.server.Raw(`data: {"type":"called","name":"desk","prompt":"Never ask."}` + "\n\n")
	r.server.Send(protocol.Called{Name: "Never ask."})
	fake.Eventually(t, "it has a name", func() bool { return r.Look().Called == "Never ask." })
	if s, err := r.store.Load(); err != nil || s.Prompt != gpu || r.Look().Settings.Prompt != gpu {
		t.Errorf("%q, %v", s.Prompt, err)
	}
}

// With an older CloudReady it is only on this computer.
func TestThePromptWithAnOlderCloudReady(t *testing.T) {
	r := set(t, func(s *settings.Settings) { s.Prompt = gpu })
	r.server.Connected(1)
	r.server.Speaks(protocol.Waking)
	r.server.Drop()
	if hello := r.server.Connected(2); hello.Prompt != "" || hello.Protocol != protocol.Waking {
		t.Errorf("%+v", hello)
	}
	r.server.Send(start(1))
	if job := r.runner.Agent(t, 1).Job; job.Settings.Prompt != gpu {
		t.Errorf("%q", job.Settings.Prompt)
	}
	if len(r.prompts()) != 0 {
		t.Error("it was told")
	}
}

func TestTold(t *testing.T) {
	r := set(t, func(s *settings.Settings) {
		s.Permissions.Deploy = protocol.Never
		s.Products = append(s.Products, settings.Product{ID: "prod_gone", Name: "Gone", Folder: filepath.Join(filepath.Dir(s.CommonFolder), "gone"), Others: protocol.No})
	})
	r.server.Connected(1)
	got, err := r.Told(t.Context(), fake.Product.ID)
	if want := "Outpost tells an agent for Shop in " + r.folder + ", with deploying on never"; err != nil || got != want {
		t.Errorf("%q, %v", got, err)
	}
	if got, err := r.Told(t.Context(), ""); err != nil || !strings.Contains(got, r.folder) { // the folder of all
		t.Errorf("%q, %v", got, err)
	}
	for _, id := range []string{"prod_gone", "prod_other"} {
		if got, err := r.Told(t.Context(), id); err == nil {
			t.Errorf("%s: %q", id, got)
		}
	}
	if r.runner.Count() != 0 {
		t.Error("an agent was started")
	}
}
