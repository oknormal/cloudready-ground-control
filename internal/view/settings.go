package view

import (
	"cmp"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// Settings are what the person can change in Outpost.
type Settings struct {
	// Limit is how many agents run at a time, and MostAgents is the highest that it can be.
	Limit      int
	MostAgents int
	// Permissions, Sandbox and Others are what agents may do. Others is only there while agents of others can start here.
	Permissions, Sandbox, Others Group
	// Users are those who can use the products here, as far as CloudReady names them, and Own is what each of them can have for themselves. It has no values:
	// those are in User.Is.
	Users []Users
	Own   []Setting
	// Restart is there while agents have earlier settings than these.
	Restart *Restart
	// Folders are where agents work, one for each product.
	Folders []Folder
	// Keep says that the person wants to leave them as they are for now.
	Keep bool
	// Moves are projects that moved into the folder of their product, and that UndoMove brings back. None while something moves.
	Moves []control.Moved
	// Refused are websites that agents couldn't open, and that the person can add to the list.
	Refused []string
	Account string
	// Update is the version of Outpost, and nil until something is known about that.
	Update *Update
	// Locked says that nothing here can be changed now, such as while the settings file is broken.
	Locked bool
	// Rules are all of the settings as they are, to see whether one of them is different.
	Rules settings.Settings
}

// Update is the version of Outpost and whether there is a newer one.
type Update struct {
	Version string
	// Text says how it is, such as "Out of date. Version 0.7.0 is installed when no agent works". Late says that there is a newer one.
	Text string
	Late bool
	// Offered says that Update can be pressed.
	Offered bool
	// Itself is the setting whether Outpost updates itself, or nil when it can't.
	Itself *Setting
}

// Restart offers to start those agents again, which is the Action Restarts. Label is for its button.
type Restart struct {
	Agents             int
	Title, Text, Label string
}

const (
	forAll   = "Agents that run get a change when you restart them"
	forCards = "What uses the graphics card can reach its driver, a large part of the system that the sandbox doesn’t protect"
	// mostUsers is how many of them are listed, for the same reason as mostAsks. The command line knows all.
	mostUsers = 300
)

// Users are those of one product. More is how many of them aren't listed.
type Users struct {
	Product string
	All     []User
	More    int
}

// User is one of them. What they can do is as Settings.Own has it.
type User struct {
	ID, Name string
	// Own says that they have permissions of their own, and Is are the values that count for them now, in the order of Settings.Own.
	Own bool
	Is  []string
}

// Group is some settings that belong together.
type Group struct {
	Settings []Setting
	// Notes are for below them, such as from when on a change counts.
	Notes []string
}

// Setting is one with some values to choose from. The Action to change it is Set, with its ID and the Value.
type Setting struct {
	// ID is the flag of a permission, or "sandbox".
	ID    string
	Label string
	// Value is the present one. Word is how people see it.
	Value, Word string
	Values      []Value
	// Gray says that it doesn't count now, such as one of the sandbox while that is off.
	Gray bool
}

// Folder is where the agents of a product work.
type Folder struct {
	// ID is that of the product, and what ChooseFolder names. It is empty, and so is Name, for the one of all products with a CloudReady that doesn't name them.
	ID, Name string
	// Path is how people see it, or empty while there is none.
	Path string
	// With is how many other products are in the same one.
	With int
	// Worked is where its agents worked last in that, or empty.
	Worked string
}

// Value is one that a setting can have.
type Value struct{ Value, Word string }

const (
	theSandbox = "sandbox"
	theUpdates = "updates"
)

func settingsOf(s control.State) Settings {
	v := Settings{
		Limit: s.Settings.AgentLimit, MostAgents: protocol.MaxAgentLimit, Account: s.Settings.Account, Rules: s.Settings,
		Keep: s.Settings.KeepFolders, Locked: s.Broken != "" || s.Ending, Update: updateOf(s),
	}
	if !s.Moving {
		v.Moves = s.Moves
	}
	for _, p := range s.Settings.Products {
		one := Folder{ID: p.ID, Name: p.Name}
		folder, own := s.Settings.FolderOf(p.ID)
		if folder != "" {
			one.Path = settings.Show(folder)
		}
		if !own {
			one.With, one.Worked = max(0, len(s.Settings.Common())-1), s.Worked[p.ID]
		}
		v.Folders = append(v.Folders, one)
	}
	if len(v.Folders) == 0 && s.Settings.CommonFolder != "" {
		v.Folders = []Folder{{Path: settings.Show(s.Settings.CommonFolder)}}
	}
	for _, name := range s.Refused {
		if name != "" {
			v.Refused = append(v.Refused, name)
		}
	}
	v.Sandbox.Settings = []Setting{sandbox(s)}
	if s.Sandbox == protocol.SandboxOff {
		v.Sandbox.Notes = []string{"Your agents can work and push in every project on this computer. Your permissions count there too"}
	}
	shared := slices.ContainsFunc(s.Settings.Products, func(p settings.Product) bool { return p.Others == protocol.Yes })
	for _, c := range settings.Choices {
		now, c := c.Get(s.Settings), c.With(s.Sandbox)
		one := settingOf(c)
		one.Value, one.Word = string(now), c.Word(now)
		switch {
		case c.Flag == settings.GraphicsCard && !s.Graphics && now != protocol.Allow: // there is none, or it is open anyway
		case c.InSandbox():
			one.Gray = s.Sandbox != protocol.SandboxOn
			v.Sandbox.Settings = append(v.Sandbox.Settings, one)
			if c.Flag == settings.GraphicsCard && !one.Gray {
				v.Sandbox.Notes = append(v.Sandbox.Notes, forCards)
			}
		case c.ForOthers():
			if shared {
				v.Others.Settings = append(v.Others.Settings, one)
			}
		case c.Flag == "chat-logins" && (!s.Settings.NeedsLogins() || s.Sandbox != protocol.SandboxOn): // there is nothing to open
		default:
			v.Permissions.Settings = append(v.Permissions.Settings, one)
		}
	}
	if v.Restart = restart(s.Agents); v.Restart == nil { // it says the same
		v.Permissions.Notes = append(v.Permissions.Notes, forAll)
	}
	if v.Others.Settings != nil {
		v.Others.Notes = []string{"They never get more than your own agents"}
	}
	if v.Users = usersOf(s); v.Users != nil {
		v.Others.Notes = append(v.Others.Notes, "In Users, you can give each of them permissions of their own")
		for _, c := range s.Settings.ChoicesFor() {
			v.Own = append(v.Own, settingOf(c))
		}
	}
	return v
}

// settingOf is a choice without its value.
func settingOf(c settings.Choice) Setting {
	one := Setting{ID: c.Flag, Label: c.Menu}
	for _, value := range c.Values {
		one.Values = append(one.Values, Value{string(value), c.Word(value)})
	}
	return one
}

// usersOf lists the users of each product by name. Those with permissions of their own come first.
func usersOf(s control.State) (list []Users) {
	choices := s.Settings.ChoicesFor()
	for _, u := range s.Users {
		one := Users{Product: u.Name}
		for _, p := range u.All {
			user, now := User{ID: p.ID, Name: p.Name, Own: s.Settings.HasOwn(p.ID)}, s.Settings.For(p.ID)
			for _, c := range choices {
				user.Is = append(user.Is, string(c.Get(now)))
			}
			one.All = append(one.All, user)
		}
		slices.SortStableFunc(one.All, func(a, b User) int {
			switch {
			case a.Own != b.Own && a.Own:
				return -1
			case a.Own != b.Own:
				return 1
			}
			return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.ID, b.ID))
		})
		one.All = one.All[:min(len(one.All), mostUsers/len(s.Users))]
		one.More = max(0, u.People-len(one.All))
		list = append(list, one)
	}
	return list
}

func restart(agents []control.Agent) *Restart {
	earlier := 0
	for _, a := range agents {
		if a.Earlier {
			earlier++
		}
	}
	r := &Restart{Agents: earlier, Label: "Restart " + Number(earlier, "agent")}
	switch earlier {
	case 0:
		return nil
	case 1:
		r.Title = "1 agent still has the earlier permissions"
		r.Text = "Restart it to use the new ones. It picks up where it left off. A command that runs right now is stopped."
	default:
		r.Title = Number(earlier, "agent") + " still have the earlier permissions"
		r.Text = "Restart them to use the new ones. They pick up where they left off. A command that runs right now is stopped."
	}
	return r
}

func sandbox(s control.State) Setting {
	one := Setting{ID: theSandbox, Label: "Sandbox", Value: string(s.Sandbox), Word: "On", Values: []Value{{string(protocol.SandboxOn), "On"}, {string(protocol.SandboxOff), "Off"}}}
	switch s.Sandbox {
	case protocol.SandboxOff:
		one.Word = "Off"
	case protocol.SandboxNone:
		one.Word, one.Gray, one.Values = "None on this system", true, nil
	}
	return one
}

func updateOf(s control.State) *Update {
	is := s.Update
	if is.Kind == "" {
		return nil
	}
	u := &Update{Version: is.Version, Late: is.Latest != "", Offered: is.Latest != "" && is.Kind != update.Cannot, Text: UpdateText(is)}
	if is.Kind != update.Cannot {
		u.Itself = &Setting{ID: theUpdates, Label: "Update by itself", Value: cmp.Or(s.Settings.Updates, settings.Off), Word: "Off", Values: []Value{{settings.On, "On"}, {settings.Off, "Off"}}}
		if u.Itself.Value == settings.On {
			u.Itself.Word = "On"
		}
	}
	return u
}

// UpdateText says whether this version is out of date, and why the newer one isn't installed.
func UpdateText(is update.State) string {
	if is.Latest == "" {
		switch {
		case is.Why != "":
			return is.Why
		case is.Looked:
			return "Up to date"
		}
		return "Outpost looks once a day for a newer one"
	}
	text := "Out of date. "
	if is.Days > 0 {
		text = "Out of date for " + Number(is.Days, "day") + ". "
	}
	switch is.Kind {
	case update.Soon:
		return text + "Version " + is.Latest + " is installed soon, while no agent works"
	case update.Waiting:
		return text + "Version " + is.Latest + " is installed when no agent works"
	case update.Failed:
		return text + is.Why
	}
	return strings.TrimSpace(text + "Version " + is.Latest + " is there. " + is.Why)
}

// changeFor makes the change of a SetFor, or of an AsOthers when there is no id.
func changeFor(s *settings.Settings, who protocol.Person, id, value string) error {
	if id == "" {
		s.LikeOthers(who.ID)
		return nil
	}
	return s.SetFor(who, id, value)
}

// change makes the change of a Set.
func change(s *settings.Settings, id, value string) error {
	switch id {
	case theSandbox:
		return s.SetSandbox(value)
	case theUpdates:
		return s.SetUpdates(value)
	}
	for _, c := range settings.Choices {
		if c.Flag == id {
			return c.Set(s, value)
		}
	}
	return errUnknown
}
