package control

import (
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// What agents of someone else may is worked out in settings.Settings.For, each time that it counts. Here is what that means for those that run, and who these
// people are.

// Users are those who use one product, without who runs this computer.
type Users struct {
	Product string            `json:"product"` // its id
	Name    string            `json:"name"`
	All     []protocol.Person `json:"all"`
	// People is how many there are. With very many, not all of them are in All.
	People int `json:"people"`
}

// People are all that can have permissions of their own here: those that CloudReady named, and those who have some already. Each is there once.
func (s State) People() (all []protocol.Person) {
	seen := map[string]bool{s.Settings.Runner: true}
	add := func(p protocol.Person) {
		if !seen[p.ID] {
			seen[p.ID] = true
			all = append(all, p)
		}
	}
	for _, u := range s.Users {
		for _, p := range u.All {
			add(p)
		}
	}
	for _, o := range s.Settings.People {
		add(protocol.Person{ID: o.ID, Name: o.Name})
	}
	return all
}

// users are those that CloudReady named last, of the products that others can use here. One before protocol.Telling names nobody.
func (c *Control) users() []Users {
	list := []Users{}
	for _, one := range c.wanted {
		if all := c.others(one); len(all) > 0 && slices.ContainsFunc(c.settings.Products, func(p settings.Product) bool { return p.ID == one.ID && p.Others == protocol.Yes }) {
			list = append(list, Users{Product: one.ID, Name: one.Name, All: all, People: max(one.People, len(all))})
		}
	}
	return list
}

// others are the users of a product, each once, without who runs this computer.
func (c *Control) others(of protocol.ForProduct) (all []protocol.Person) {
	seen := map[string]bool{c.settings.Runner: true, c.runner: true}
	for _, p := range of.Users {
		if !seen[p.ID] {
			seen[p.ID] = true
			all = append(all, p)
		}
	}
	return all
}

// peopleOf gives what these products say about those with permissions of their own: how they are called now, and who isn't there any more. Those are forgotten,
// and start as someone new when they get access again. Nobody is while a list isn't complete, because they can be among those that it leaves out.
func (c *Control) peopleOf(products []protocol.ForProduct) func(*settings.Settings) {
	names, all := map[string]string{}, true
	for _, one := range products {
		users := c.others(one)
		all = all && len(users) >= one.People
		for _, p := range users {
			names[p.ID] = p.Name
		}
	}
	return func(s *settings.Settings) {
		if c.speaks < protocol.Telling {
			return
		}
		s.Called(names)
		if all && s.ForgetPeople(func(person string) bool { return names[person] != "" }) {
			c.log("Somebody who had permissions of their own here has no access any more. They were forgotten")
		}
	}
}

// settingsFor are those that an agent starts with. With `by`, it is one of the person with the id `whose`.
func (c *Control) settingsFor(by, whose string) settings.Settings {
	if by != "" {
		return c.settings.For(whose)
	}
	return c.settings
}

// may is what counts for an agent right now. One of the runner keeps what it started with. For one of someone else, what was taken away since counts at once.
func (c *Control) may(a *agent) settings.Settings {
	if a.by == "" {
		return a.settings
	}
	return a.settings.Within(c.settings.For(a.whose))
}

// neverMay says that a question of someone else's agent is over, because something that it needs is Never by now.
func (c *Control) neverMay(a *agent, q *request) bool {
	if a.by == "" {
		return false
	}
	may := c.may(a)
	return may.Of(q.message.Permission) == protocol.Never || slices.ContainsFunc(q.message.Why, func(w protocol.Why) bool { return may.Of(w.Permission) == protocol.Never })
}

// asksWho says who answers a question.
func (c *Control) asksWho(a *agent, q *request) protocol.To {
	if agents.AsksRunner(a.by, c.may(a), q.message.Permission) || q.logins != nil && a.by != "" { // it is a login of who runs this computer
		return protocol.ToRunner
	}
	return protocol.ToPerson
}

// askAgain looks at the open questions of agents of others after the settings changed. One that is about something they may not any more goes away with a no, and
// one that somebody else has to answer now is asked anew.
func (c *Control) askAgain() {
	for _, a := range c.live {
		for _, q := range slices.Clone(a.asks) {
			never := c.neverMay(a, q)
			if !never && (a.by == "" || c.asksWho(a, q) == q.message.To) {
				continue
			}
			a.asks = slices.DeleteFunc(a.asks, func(one *request) bool { return one == q })
			c.out.Put(protocol.Withdraw{Request: q.message.Request})
			if never {
				c.log("%s can't do that any more, so nobody has to answer %s", a.called(), q.message.Request)
				q.over <- agents.ErrNotAllowed
			} else {
				c.log("Somebody else has to answer %s now", q.message.Request)
				q.over <- nil
			}
			c.tell()
		}
	}
}

// offersGraphics says whether the setting for the graphics card changes something here.
func (config Config) offersGraphics() bool {
	if config.Graphics == nil || config.NoSandbox {
		return false
	}
	there, closes := config.Graphics()
	return there && closes
}

// graphics says whether agents with these settings can use the graphics card. Without the sandbox, nothing closes it.
func (c *Control) graphics(s settings.Settings) bool {
	if c.config.Graphics == nil {
		return false
	}
	there, closes := c.config.Graphics()
	return there && (!closes || s.Graphics == protocol.Allow || c.sandbox(s) != protocol.SandboxOn)
}
