package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// Updates is what finds and checks new versions.
type Updates struct {
	Find  func(ctx context.Context, own string, now time.Time) (string, error)
	Get   func(ctx context.Context, version, folder string, window bool) (map[string]string, error)
	Times update.Times
	// Patience and Settles are those of update.Keeper.
	Patience, Settles time.Duration
	// Kept says that a Keeper started this one, and that it tries a new version when this one ends with update.Again.
	Kept bool
}

// Ended is a code to end with, without another word.
type Ended int

func (e Ended) Error() string { return fmt.Sprintf("Outpost ended with the code %d", int(e)) }

func code(is int) error {
	if is == 0 {
		return nil
	}
	return Ended(is)
}

// installed is where the program of Outpost is, behind all links.
func (a App) installed() string {
	if to, err := filepath.EvalSymlinks(a.Program); err == nil {
		return to
	}
	return a.Program
}

func (a App) keeper() update.Keeper {
	return update.Keeper{Program: a.installed(), File: a.Store.Update(), Settings: a.Store.File(), Socket: a.Store.Socket(), Log: a.journal().Write,
		Patience: a.Updates.Patience, Settles: a.Updates.Settles}
}

// tries says whether a new version has to be tried before anything else runs. It is there after this program ended for that, and when the last try was cut off.
// When it was cut off and this is the new one already, it simply goes on.
func (a App) tries() bool {
	if a.Updates == nil || a.Updates.Kept {
		return false
	}
	r := update.Read(a.Store.Update())
	return r.Try && r.Own == a.Version
}

// again is how Outpost goes on after it ended for a new version. Whoever started it sees one program all the time, or one that failed and is started again.
func (a App) again(ctx context.Context) error {
	if a.Updates.Kept {
		return Ended(update.Again)
	}
	if runtime.GOOS == "darwin" && os.Getenv("XPC_SERVICE_NAME") == "dev.cloudready.outpost" { // launchd does it
		return Ended(update.Again)
	}
	err := update.Replace(a.installed(), []string{"run"})
	if !errors.Is(err, errors.ErrUnsupported) {
		a.journal().Write("Outpost goes on without a new start: %v", err)
	}
	return code(a.keeper().Keep(ctx))
}

// updater keeps the Outpost of c up to date. restart ends it for a new version.
func (a App) updater(c *control.Control, restart func()) *update.Updater {
	return update.New(update.Updater{
		Version: a.Version, Program: a.installed(), File: a.Store.Update(), Host: updated{c, a, restart}, Times: a.Updates.Times, Find: a.Updates.Find, Get: a.Updates.Get,
		Cannot: update.Why(a.Version, a.installed()),
	})
}

// updated is the Outpost that runs, for the Updater.
type updated struct {
	*control.Control
	a       App
	restart func()
}

func (u updated) Connected() bool {
	switch u.Look().Link.State {
	case link.Connected, link.LoggedOut, link.TooOld: // the last two can only get better
		return true
	}
	return false
}

func (u updated) May() (may, said bool) {
	s := u.Look().Settings
	return s.Updates == settings.On, s.Updates != ""
}

func (u updated) SetMay(may bool) error {
	value := settings.Off
	if may {
		value = settings.On
	}
	return u.Change("--updates "+value+", in a question", func(s *settings.Settings) error { return s.SetUpdates(value) })
}

func (u updated) Changed() <-chan struct{} { return u.Watch() }
func (u updated) Show(s update.State)      { u.SetUpdate(s) }

func (u updated) Ask(ctx context.Context, q ask.Question) (ask.Answer, error) {
	return u.a.Desktop.Ask(ctx, q)
}

func (u updated) Tell(title, text string) {
	if u.a.Tell != nil {
		go u.a.Tell(title, text)
	}
}

func (u updated) Restart() { u.restart() }

// update shows whether there is a newer version, installs it, and changes whether Outpost does that by itself. An agent can type this, so a person has to
// say yes on the desktop or in a terminal, always.
func (a App) update(ctx context.Context, arguments []string) error {
	itself := ""
	if _, err := a.flags("update", arguments, func(set *flag.FlagSet) {
		set.Func("by-itself", "Whether Outpost updates itself while no agent works: on, off", func(value string) error {
			itself = value
			return new(settings.Settings).SetUpdates(value)
		})
	}); err != nil {
		return err
	}
	if _, err := a.Store.Load(); err != nil {
		return err
	}
	if itself != "" {
		q := ask.Question{Title: "Let Outpost update itself?", Text: update.MayIt.Text, Yes: "Update itself", No: "Cancel"}
		if itself == settings.Off {
			q = ask.Question{Title: "Stop updates of Outpost?", Text: "It doesn’t update itself any more. The settings still show when it is out of date.", Yes: "Turn off", No: "Cancel"}
		}
		if yes, err := a.decide(ctx, q); err != nil {
			return err
		} else if !yes {
			return errors.New("cancelled, so nothing was changed")
		}
		if _, err := a.Store.Change(func(s *settings.Settings) error { return s.SetUpdates(itself) }); err != nil {
			return err
		}
		a.journal().Write("Changed the settings: --updates %s", itself)
		if _, err := local.Ask(a.Store.Socket(), local.Reload, "", false); err != nil && !errors.Is(err, local.ErrNotRunning) {
			return err
		}
		fmt.Fprintln(a.Out, map[string]string{settings.On: "Outpost updates itself while no agent works.", settings.Off: "Outpost doesn't update itself."}[itself])
		return nil
	}
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err != nil {
		return fmt.Errorf("%w. Start it with: outpost start", err)
	}
	is := said.State.Update
	if is.Kind == "" || is.Kind == update.Cannot {
		why := is.Why
		if why == "" {
			why = "This Outpost doesn't update itself."
		}
		return fmt.Errorf("%s See docs/installing.md to update it by hand", why)
	}
	if is.Latest == "" {
		fmt.Fprintf(a.Out, "Outpost %s. There is no newer version that has been out for a day.\n", is.Version)
		return nil
	}
	_, working, agents := busyIn(said.State)
	if yes, err := a.decide(ctx, update.Question("Update Outpost?", is.Version, is.Latest, working, agents)); err != nil {
		return err
	} else if !yes {
		return errors.New("cancelled, so nothing was changed")
	}
	if _, err := local.Ask(a.Store.Socket(), local.Update, "", true); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "Version %s is fetched and checked, and then it runs. See: outpost status\n", is.Latest)
	return nil
}

// busyIn is Control.Busy for a command, which only has the State.
func busyIn(s control.State) (busy bool, working, agents int) {
	for _, one := range s.Agents {
		if one.Working {
			working++
		}
	}
	return working > 0, working, len(s.Agents)
}

// free says that no other Outpost runs.
func (a App) free() bool {
	unlock, err := private.TryLock(a.Store.Running())
	if err != nil {
		return false
	}
	unlock()
	return true
}
