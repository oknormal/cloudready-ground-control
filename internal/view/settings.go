package view

import (
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Settings are what the person can change in Outpost.
type Settings struct {
	// Limit is how many agents run at a time, and MostAgents is the highest that it can be.
	Limit      int
	MostAgents int
	// Permissions, Sandbox and Others are what agents may do. Others is only there while agents of others can start here.
	Permissions, Sandbox, Others Group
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
	// Locked says that nothing here can be changed now, such as while the settings file is broken.
	Locked bool
	// Rules are all of the settings as they are, to see whether one of them is different.
	Rules settings.Settings
}

// Restart offers to start those agents again, which is the Action Restarts. Label is for its button.
type Restart struct {
	Agents             int
	Title, Text, Label string
}

const forAll = "Agents that run get a change when you restart them"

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

const theSandbox = "sandbox"

func settingsOf(s control.State) Settings {
	v := Settings{
		Limit: s.Settings.AgentLimit, MostAgents: protocol.MaxAgentLimit, Account: s.Settings.Account, Rules: s.Settings,
		Keep: s.Settings.KeepFolders, Locked: s.Broken != "" || s.Ending,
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
		one := Setting{ID: c.Flag, Label: c.Menu, Value: string(now), Word: c.Word(now)}
		for _, value := range c.Values {
			one.Values = append(one.Values, Value{string(value), c.Word(value)})
		}
		switch {
		case c.InSandbox():
			one.Gray = s.Sandbox != protocol.SandboxOn
			v.Sandbox.Settings = append(v.Sandbox.Settings, one)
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
	return v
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

// change makes the change of a Set.
func change(s *settings.Settings, id, value string) error {
	if id == theSandbox {
		return s.SetSandbox(value)
	}
	for _, c := range settings.Choices {
		if c.Flag == id {
			return c.Set(s, value)
		}
	}
	return errUnknown
}
