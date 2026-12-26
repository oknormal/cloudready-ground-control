package settings

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Own is what was chosen for the agents of one other person. What nobody chose is empty, and is then as for everyone who has nothing of their own: as
// for the runner, and OthersPushMain and OthersDeploy. It is never what counts, see Settings.For.
type Own struct {
	// ID is who it is. The name is only for showing: people can change theirs, and two can have the same.
	ID          string              `json:"id"`
	Name        string              `json:"name"`
	NewChat     protocol.Permission `json:"newChat,omitzero"`
	Edit        protocol.Permission `json:"edit,omitzero"`
	Commands    protocol.Permission `json:"commands,omitzero"`
	Commit      protocol.Permission `json:"commit,omitzero"`
	PullRequest protocol.Permission `json:"pullRequest,omitzero"`
	PushMain    protocol.May        `json:"pushMain,omitzero"`
	Deploy      protocol.May        `json:"deploy,omitzero"`
}

// theirs are the choices that can be different for each person, and where Own has them.
var theirs = map[string]func(*Own) *protocol.Permission{
	"new-chat":         func(o *Own) *protocol.Permission { return &o.NewChat },
	"edit":             func(o *Own) *protocol.Permission { return &o.Edit },
	"commit":           func(o *Own) *protocol.Permission { return &o.Commit },
	"pull-request":     func(o *Own) *protocol.Permission { return &o.PullRequest },
	"commands":         func(o *Own) *protocol.Permission { return &o.Commands },
	"others-push-main": func(o *Own) *protocol.Permission { return (*protocol.Permission)(&o.PushMain) },
	"others-deploy":    func(o *Own) *protocol.Permission { return (*protocol.Permission)(&o.Deploy) },
}

// For are the settings for an agent of someone else, by the id of that person. Everything that says what such an agent may comes from here, each time that it
// counts. It never may more than an agent of the runner, and never pushes to main or deploys without being asked about it. Someone without permissions of
// their own, such as "", has what someone new has.
func (s Settings) For(person string) Settings {
	own := Own{}
	if i := s.own(person); i >= 0 {
		own = s.People[i]
	}
	p := &s.Permissions
	p.NewChat = Least(p.NewChat, own.NewChat)
	p.Edit = Least(p.Edit, own.Edit)
	p.Commands = Least(p.Commands, own.Commands)
	p.Commit = Least(p.Commit, own.Commit)
	p.PullRequest = Least(p.PullRequest, own.PullRequest)
	p.PushMain, s.OthersPushMain = asked(p.PushMain, cmp.Or(own.PushMain, s.OthersPushMain))
	p.Deploy, s.OthersDeploy = asked(p.Deploy, cmp.Or(own.Deploy, s.OthersDeploy))
	s.BrowserLocalhost, s.BrowserInternet = protocol.Never, protocol.Never // the window would be on the screen of the runner
	s.People = nil
	return s
}

// Within are these settings, with which an agent of someone else was started, and as `now` says what one may that starts now. What was taken away since counts at
// once, and so does who is asked. What was given isn't there before it is started again, because that agent and its sandbox don't know of it.
func (s Settings) Within(now Settings) Settings {
	p, n := &s.Permissions, now.Permissions
	p.Edit = Least(p.Edit, n.Edit)
	p.Commands = Least(p.Commands, n.Commands)
	p.Commit = Least(p.Commit, n.Commit)
	p.PullRequest = Least(p.PullRequest, n.PullRequest)
	p.PushMain, s.OthersPushMain = asked(Least(p.PushMain, n.PushMain), now.OthersPushMain)
	p.Deploy, s.OthersDeploy = asked(Least(p.Deploy, n.Deploy), now.OthersDeploy)
	return s
}

// Of is the permission that a question is about, as far as it is one of these.
func (s Settings) Of(asked protocol.Asked) protocol.Permission {
	p := s.Permissions
	return map[protocol.Asked]protocol.Permission{
		protocol.AskedEdit: p.Edit, protocol.AskedCommands: p.Commands, protocol.AskedCommit: p.Commit, protocol.AskedPullRequest: p.PullRequest,
		protocol.AskedPushMain: p.PushMain, protocol.AskedDeploy: p.Deploy,
	}[asked]
}

// Least gives the one that allows less. Empty is one that nobody chose. What it doesn't know allows nothing.
func Least(one, other protocol.Permission) protocol.Permission {
	order := []protocol.Permission{protocol.Never, protocol.Ask, protocol.Allow, ""}
	at := min(slices.Index(order, one), slices.Index(order, other))
	if at < 0 || at == len(order)-1 {
		return protocol.Never
	}
	return order[at]
}

// asked is what an agent of someone else may, and who is asked about it, when one of the runner may `is`.
func asked(is protocol.Permission, who protocol.May) (protocol.Permission, protocol.May) {
	if is != protocol.Allow && is != protocol.Ask || who != protocol.AskRunner && who != protocol.AskThem {
		return protocol.Never, protocol.NeverMay
	}
	return protocol.Ask, who
}

// own is where the permissions of a person are in People, or -1.
func (s Settings) own(person string) int {
	return slices.IndexFunc(s.People, func(o Own) bool { return o.ID == person })
}

// May is what CloudReady hears about those with permissions of their own: what counts now, for each of them.
func (s Settings) May() []protocol.PersonMay {
	list := []protocol.PersonMay{}
	for _, o := range s.People {
		if o.ID == s.Runner {
			continue
		}
		now := s.For(o.ID)
		p := now.Permissions
		list = append(list, protocol.PersonMay{ID: o.ID, NewChat: p.NewChat, Edit: p.Edit, Commands: p.Commands, Commit: p.Commit, PullRequest: p.PullRequest,
			PushMain: now.OthersPushMain, Deploy: now.OthersDeploy})
	}
	return list
}

// HasOwn says that something was chosen for this person.
func (s Settings) HasOwn(person string) bool { return s.own(person) >= 0 }

// ChoicesFor are those that can be different for each person, only with the values that the runner allows their own agents. Get on Settings.For says what
// one is, and SetFor changes it.
func (s Settings) ChoicesFor() (list []Choice) {
	for _, c := range Choices {
		if theirs[c.Flag] == nil {
			continue
		}
		c = c.With(s.Sandbox)
		most := c.Get(s)
		if c.ForOthers() {
			c.Label = c.Menu
			most = s.Permissions.PushMain
			if c.Flag == "others-deploy" {
				most = s.Permissions.Deploy
			}
		}
		c.Values = slices.DeleteFunc(slices.Clone(c.Values), func(v protocol.Permission) bool {
			if c.ForOthers() {
				return most == protocol.Never && v != protocol.Never
			}
			return Least(v, most) != v
		})
		c.Flag = strings.TrimPrefix(c.Flag, "others-")
		list = append(list, c)
	}
	return list
}

// SetFor changes one of ChoicesFor for one person. More than the runner allows their own agents is refused, and never saved for later.
func (s *Settings) SetFor(person protocol.Person, flag, value string) error {
	if err := person.Check(); err != nil {
		return err
	}
	if person.ID == s.Runner {
		return errors.New("this is you: your agents have the permissions for all agents")
	}
	at := slices.IndexFunc(s.ChoicesFor(), func(c Choice) bool { return c.Flag == flag })
	if at < 0 {
		return fmt.Errorf("--%s is the same for everyone", flag)
	}
	now, any := s.ChoicesFor()[at], Defaults().ChoicesFor()[at]
	switch {
	case !slices.Contains(any.Values, protocol.Permission(value)):
		return fmt.Errorf("--%s can be %s", flag, any.Words())
	case !slices.Contains(now.Values, protocol.Permission(value)):
		return fmt.Errorf("--%s can only be %s for %s, because your own agents can’t do more", flag, now.Words(), person.Name)
	}
	at = s.own(person.ID)
	if at < 0 {
		if len(s.People) == protocol.MaxPeople {
			return fmt.Errorf("no more than %d people can have permissions of their own", protocol.MaxPeople)
		}
		at = len(s.People)
	}
	// A list of its own: who has a copy of the settings keeps what is in it
	s.People = append(slices.Clone(s.People), Own{})[:max(at+1, len(s.People))]
	o := &s.People[at]
	o.ID, o.Name = person.ID, person.Name
	if value == string(protocol.Allow) {
		value = "" // is as the runner, now and later
	}
	of := theirs[flag]
	if of == nil {
		of = theirs["others-"+flag]
	}
	*of(o) = protocol.Permission(value)
	if *o == (Own{ID: o.ID, Name: o.Name}) {
		s.LikeOthers(person.ID)
	}
	return nil
}

// LikeOthers takes away what was chosen for one person.
func (s *Settings) LikeOthers(person string) {
	s.keep(func(o Own) bool { return o.ID != person })
}

// ForgetPeople takes away what was chosen for those who aren't there any more, and says whether there were any. Who comes back later starts as someone new.
func (s *Settings) ForgetPeople(there func(person string) bool) bool {
	before := len(s.People)
	s.keep(func(o Own) bool { return there(o.ID) })
	return len(s.People) != before
}

func (s *Settings) keep(stays func(Own) bool) {
	s.People = slices.DeleteFunc(slices.Clone(s.People), func(o Own) bool { return !stays(o) })
	if s.People == nil {
		s.People = []Own{}
	}
}

// Called gives those with permissions of their own the names that they have now, and says whether one was different.
func (s *Settings) Called(names map[string]string) (changed bool) {
	s.People = slices.Clone(s.People)
	for i, o := range s.People {
		if name := names[o.ID]; name != "" && name != o.Name {
			s.People[i].Name, changed = name, true
		}
	}
	return changed
}

func (s Settings) checkPeople() error {
	if len(s.People) > protocol.MaxPeople {
		return errors.New("there are too many people with permissions of their own")
	}
	for i, o := range s.People {
		if err := (protocol.Person{ID: o.ID, Name: o.Name}).Check(); err != nil {
			return err
		}
		if s.own(o.ID) != i {
			return errors.New("each person needs an id of their own")
		}
		for flag, of := range theirs {
			c := Choices[slices.IndexFunc(Choices, func(c Choice) bool { return c.Flag == flag })]
			if value := *of(&o); value != "" && !slices.Contains(c.Values, value) {
				return fmt.Errorf("%q has to be %s, also for one person", c.Label, c.Words())
			}
		}
	}
	return nil
}
