package app

import (
	"errors"
	"fmt"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// ---- permissions --user

// known are the settings, with the people that CloudReady named to the Outpost that runs. Without that one, only those with permissions of their own are known.
func (a App) known() (s control.State, running bool, err error) {
	if said, err := local.Ask(a.Store.Socket(), local.Look, "", false); err == nil {
		s, running = said.State, true
	}
	s.Settings, err = a.Store.Load()
	return s, running, err
}

// userOf finds a person by their id, or by a name that nobody else has.
func userOf(s control.State, running bool, named string) (protocol.Person, error) {
	var found []protocol.Person
	for _, p := range s.People() {
		if p.ID == named {
			return p, nil
		}
		if strings.EqualFold(p.Name, named) {
			found = append(found, p)
		}
	}
	switch {
	case len(found) == 1:
		return found[0], nil
	case len(found) > 1:
		ids := ""
		for _, p := range found {
			ids += "\n  --user " + p.ID
		}
		return protocol.Person{}, fmt.Errorf("%d people are called %s. Say which one it is by the id:%s", len(found), found[0].Name, ids)
	case !running:
		return protocol.Person{}, fmt.Errorf("Outpost isn't running, and %q has no permissions of their own yet. Start it with: outpost start", named)
	}
	return protocol.Person{}, fmt.Errorf("%q isn't one of those who can use this Outpost. To see them, run: outpost permissions --users", named)
}

// users shows who else can use this Outpost. The ids are there too, because two people can have the same name.
func (a App) users() error {
	s, running, err := a.known()
	if err != nil {
		return err
	}
	line := func(p protocol.Person) {
		own := ""
		if s.Settings.HasOwn(p.ID) {
			own = "  own permissions"
		}
		fmt.Fprintf(a.Out, "  %-30s %s%s\n", p.Name, p.ID, own)
	}
	for _, u := range s.Users {
		fmt.Fprintln(a.Out, u.Name+":")
		for _, p := range u.All {
			line(p)
		}
		if more := u.People - len(u.All); more > 0 {
			fmt.Fprintf(a.Out, "  and %d more, whom CloudReady didn't name\n", more)
		}
	}
	if len(s.Users) == 0 {
		if people := s.People(); len(people) > 0 {
			fmt.Fprintln(a.Out, "With permissions of their own:")
			for _, p := range people {
				line(p)
			}
		}
		if running {
			fmt.Fprintln(a.Out, "CloudReady names nobody else who can use this Outpost now.")
		} else {
			fmt.Fprintln(a.Out, "Outpost isn't running, so it isn't known who else can use it. Start it with: outpost start")
		}
	}
	return nil
}

// permissionsOf shows or changes what the agents of one other person may.
func (a App) permissionsOf(named string, changes []change, asOthers, restart bool) error {
	s, running, err := a.known()
	if err != nil {
		return err
	}
	who, err := userOf(s, running, named)
	if err != nil {
		return err
	}
	now := s.Settings
	if len(changes) > 0 || asOthers {
		said := []string{"--user " + who.ID}
		if asOthers {
			said = append(said, "--as-others")
		}
		if now, err = a.Store.Change(func(s *settings.Settings) error {
			if asOthers {
				s.LikeOthers(who.ID)
			}
			for _, one := range changes {
				if flag, others := strings.CutPrefix(one.flag, "others-"); others {
					return errors.New("with --user, it is called --" + flag)
				}
				if err := s.SetFor(who, one.flag, one.value); err != nil {
					return err
				}
				said = append(said, "--"+one.flag+" "+one.value)
			}
			return a.counts(*s, nil)
		}); err != nil {
			return err
		}
		a.journal().Write("Changed the permissions: %s", strings.Join(said, " "))
	}
	fmt.Fprintf(a.Out, "What agents of %s may do (%s):\n", who.Name, who.ID)
	theirs := now.For(who.ID)
	for _, c := range now.ChoicesFor() {
		fmt.Fprintf(a.Out, "  %-50s %s\n", c.Label, c.Word(c.Get(theirs)))
	}
	if now.HasOwn(who.ID) {
		fmt.Fprintln(a.Out, "These are permissions of their own. To take them back: --as-others")
	} else {
		fmt.Fprintln(a.Out, "All others without permissions of their own have the same.")
	}
	fmt.Fprintln(a.Out, "They never get more than your own agents.")
	switch {
	case restart:
		return a.restart()
	case len(changes) == 0 && !asOthers:
		return nil
	}
	after, err := a.poked()
	if after == nil {
		return err
	}
	if !a.sayEarlier(*after) {
		fmt.Fprintln(a.Out, "\nThis counts at once, also for agents that run.")
	}
	return nil
}
