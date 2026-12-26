// Package example has a State for everything that the window can look like. The names are made up. They are for the tests and for trying the window.
package example

import (
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/window"
)

// Example is one of them.
type Example struct {
	Name  string
	Open  window.Open
	State window.State
}

// All gives them in the order of the product specs: "window", "connect" and "folders".
func All() []Example {
	return []Example{
		{"well", window.Open{}, Well()},
		{"needs-you", window.Open{}, NeedsYou()},
		{"joining", window.Open{}, with(Well(), func(s *window.State) {
			s.Status = window.Status{Text: "1 needs you", Tone: window.Bad}
			s.Joining = []window.Joining{{ID: "product_4", Title: "Connect this computer to Garden shop?"}}
		})},
		{"no-agents", window.Open{}, with(Well(), func(s *window.State) {
			s.Line, s.Products, s.Terminals = "No agents", nil, nil
		})},
		{"not-connected", window.Open{}, NotConnected()},
		{"logged-out", window.Open{}, LoggedOut()},
		{"broken", window.Open{}, with(Well(), func(s *window.State) {
			s.Status = window.Status{Text: "No agent can start", Tone: window.Bad}
			s.Trouble = &window.Trouble{Title: "The settings can’t be read", Text: "No new agent starts until that is fixed. “outpost status” in a terminal says what is wrong."}
			s.Settings.Locked = true
		})},
		{"ending", window.Open{}, with(Well(), func(s *window.State) { s.Status, s.Ending = window.Status{Text: "Stopping …"}, true })},
		{"settings", window.Open{Settings: true}, Well()},
		{"limit", window.Open{Limit: true}, Well()},
		{"earlier", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			s.Settings.Groups[0].Notes = nil
			s.Settings.Restart = &window.Restart{Agents: 3, Title: "3 agents still have the earlier permissions",
				Text: "Restart them to use the new ones. They pick up where they left off. A command that runs right now is stopped.", Label: "Restart 3 agents"}
		})},
		{"restarting", window.Open{}, with(Well(), func(s *window.State) {
			s.Status = window.Status{Text: "1 needs you", Tone: window.Bad}
			for _, p := range s.Products {
				for i := range p.Agents {
					p.Agents[i].Doing = window.Status{Text: "Restarting"}
				}
			}
			s.Needs = []window.Agent{{ID: "start_4", Name: "Prices", Chat: true, Lost: true,
				Doing: window.Status{Text: "Didn’t come back after the restart: Claude Code isn’t logged in", Tone: window.Bad}}}
		})},
		{"prompt", window.Open{Settings: true}, with(Well(), prompt)},
		{"prompt-long", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			prompt(s)
			s.Settings.Prompt.Text = strings.TrimSpace(strings.Repeat("This computer has an RTX 4090. Use it for training and for rendering videos.\n\tnvidia-smi says what is free\n\n", 36))
		})},
		{"prompt-refused", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			prompt(s)
			draft := s.Settings.Prompt.Text + "\nIts screen is \u001b[1mnever\u001b[0m off."
			s.Settings.Prompt.Draft, s.Settings.Prompt.Saves, s.Settings.Prompt.Wrong = &draft, 1, "line 3 has a control character in it (U+001B)"
		})},
		{"prompt-earlier", window.Open{Settings: true}, with(Well(), func(s *window.State) {
			prompt(s)
			s.Settings.Restart = &window.Restart{Agents: 3, Title: "3 agents still have the earlier prompt",
				Text: "Restart them to use the new one. They pick up where they left off. A command that runs right now is stopped.", Label: "Restart 3 agents"}
		})},
		{"connect", window.Open{}, asks(Connect())},
		{"folder", window.Open{}, asks(Folder())},
		{"folder-wrong", window.Open{}, asks(FolderWrong())},
		{"split", window.Open{}, asks(Split())},
		{"move", window.Open{}, asks(Move())},
		{"in-the-way", window.Open{}, asks(InTheWay())},
		{"settings-folder", window.Open{Settings: true}, with(Well(), func(s *window.State) { q := FolderWrong(); s.Settings.Question = &q })},
		{"settings-move", window.Open{Settings: true}, with(Well(), func(s *window.State) { q := Move(); s.Settings.Question = &q })},
		{"settings-off", window.Open{Settings: true}, with(LoggedOut(), func(s *window.State) {
			s.Settings.Folders, s.Settings.Shared, s.Settings.Moves, s.Settings.Refused = nil, "", nil, nil
		})},
		{"hostile", window.Open{}, Hostile()},
		{"settings-hostile", window.Open{Settings: true}, Hostile()},
	}
}

func with(s window.State, change func(*window.State)) window.State { change(&s); return s }

func asks(q window.Question) window.State {
	return with(Well(), func(s *window.State) { s.Question = &q })
}

var (
	working = window.Status{Text: "Working", Tone: window.Good}
	waits   = window.Status{Text: "Waits for you to write"}
)

func Well() window.State {
	return window.State{
		Name: "sam-desktop", Line: "3 of 6 agents, 2 working", Status: window.Status{Text: "Connected", Tone: window.Good},
		Products: []window.Product{
			{Name: "Photo prints", Agents: []window.Agent{
				{ID: "start_1", Name: "Workstream agent, Gift wrapping", Doing: working, Chat: true, Page: true},
				{ID: "start_2", Name: "Nora Lindqvist’s agent", Doing: working},
			}},
			{Name: "Orchard", Agents: []window.Agent{{ID: "start_3", Name: "Console agent, Orchard", Doing: waits, Chat: true}}},
		},
		Terminals: []window.Terminal{{ID: "terminal_1", Folder: "~/dev/orchard"}, {ID: "terminal_2", Folder: "~/dev/prints-api", Asked: true}},
		Settings:  Settings(),
	}
}

func NeedsYou() window.State {
	s := Well()
	s.Line, s.Status, s.Terminals = "3 of 6 agents, 1 working", window.Status{Text: "2 need you", Tone: window.Bad}, nil
	s.Asks = []window.Question{{ID: "request_1", Title: "Nora Lindqvist’s agent wants to push to main", Exact: "git push origin main",
		Note:    "Photo prints, in ~/products/photo-prints",
		Answers: []window.Choice{{Value: "yes", Label: "Allow once", Main: true}, {Value: "no", Label: "Don’t allow"}}}}
	s.Needs = []window.Agent{{ID: "start_1", Name: "Workstream agent, Gift wrapping", Doing: window.Status{Text: "Asks you something in its chat", Tone: window.Bad}, Chat: true}}
	s.Products = []window.Product{{Name: "Orchard", Agents: []window.Agent{{ID: "start_3", Name: "Console agent, Orchard", Doing: working, Chat: true}}}}
	s.Asks[0].Answers = append(s.Asks[0].Answers, window.Choice{Value: "stop", Label: "Stop this agent", Link: true})
	return s
}

// prompt has a text of the person, and the part of Outpost as if it was asked for already.
func prompt(s *window.State) {
	s.Settings.Prompt.Text = "This computer has an RTX 4090.\nUse it for training and for rendering videos."
	s.Settings.Prompt.Told = &window.Told{ID: "product_1", Text: "You were started by CloudReady Outpost.\n\n# What you may do\n\n- Read and edit files in ~/dev: allowed\n- Push to main or master, and merge: the person is asked\n\n" +
		strings.Repeat("When something is refused, don't look for another way: say so in the chat, and what you would need it for.\n\n", 8)}
}

func NotConnected() window.State {
	s := Well()
	s.Line, s.Status = "", window.Status{Text: "Not connected", Tone: window.Held}
	s.Trouble = &window.Trouble{Title: "CloudReady can’t be reached", Text: "Outpost tries again by itself. No new agent can start until then.",
		Button: &window.Button{Do: window.TryAgain, Label: "Try again now"}}
	return s
}

func LoggedOut() window.State {
	s := Well()
	s.Line, s.Status, s.Products, s.Terminals = "", window.Status{Text: "Not connected", Tone: window.Held}, nil, nil
	s.Trouble = &window.Trouble{Title: "Logged out", Text: "This computer isn’t connected to an account any more. Log in to run agents here.",
		Button: &window.Button{Do: window.LogIn, Label: "Log in", Main: true}}
	s.Settings.Off = true
	return s
}

func Settings() window.Settings {
	all := []window.Value{{Value: "allow", Label: "Allow"}, {Value: "ask", Label: "Ask"}, {Value: "never", Label: "Never"}}
	others := []window.Value{{Value: "you", Label: "You are asked"}, {Value: "they", Label: "They are asked"}, {Value: "never", Label: "Never"}}
	return window.Settings{
		Limit: 6, MostAgents: 50, Prompt: window.Prompt{Most: 4000},
		Groups: []window.Group{
			{Name: "Permissions", Settings: []window.Setting{
				{ID: "new-chat", Label: "Start an agent for a new chat", Value: "allow", Values: all[:2]},
				{ID: "edit", Label: "Read and edit files in the folder", Value: "allow", Values: all},
				{ID: "commands", Label: "Run commands", Value: "allow", Values: all},
				{ID: "push-main", Label: "Push to main or master, and merge", Value: "ask", Values: all},
				{ID: "deploy", Label: "Deploy or publish", Value: "ask", Values: all},
			}, Notes: []string{"Agents that run get a change when you restart them"}},
			{Name: "Agents of others", Settings: []window.Setting{
				{ID: "others-push-main", Label: "Push to main, and merge", Value: "you", Values: others},
				{ID: "others-deploy", Label: "Deploy or publish", Value: "you", Values: others},
			}},
			{Name: "Sandbox", Settings: []window.Setting{
				{ID: "sandbox", Label: "Sandbox", Value: "on", Values: []window.Value{{Value: "on", Label: "On"}, {Value: "off", Label: "Off"}}},
				{ID: "internet", Label: "Agent’s internet", Value: "allow",
					Values: []window.Value{{Value: "allow", Label: "Allow"}, {Value: "listed", Label: "Only these websites"}, {Value: "never", Label: "Never"}}},
			}},
		},
		Users: []window.Users{{Product: "Photo prints", All: []window.User{
			{ID: "person_1", Name: "Nora Lindqvist", Own: true, Is: []string{"allow", "allow", "ask", "never", "they"}},
			{ID: "person_2", Name: "Omar Haddad", Is: []string{"allow", "allow", "allow", "you", "you"}},
			{ID: "person_3", Name: "Omar Haddad", Is: []string{"allow", "allow", "allow", "you", "you"}},
		}, More: "And 2 other users. In a terminal: outpost permissions --users"}, {Product: "Orchard", All: []window.User{
			{ID: "person_1", Name: "Nora Lindqvist", Own: true, Is: []string{"allow", "allow", "ask", "never", "they"}},
		}}},
		Own: []window.Setting{
			{ID: "new-chat", Label: "Start an agent for a new chat", Values: all[:2]},
			{ID: "edit", Label: "Read and edit files in the folder", Values: all},
			{ID: "commands", Label: "Run commands", Values: all},
			{ID: "push-main", Label: "Push to main, and merge", Values: others},
			{ID: "deploy", Label: "Deploy or publish", Values: others},
		},
		Folders: Split().Folders, Shared: "2 products share one", Account: "sam@example.com",
		Moves:   []window.Moved{{ID: "moved_1", Name: "Photo prints", About: "2 projects, from ~/dev to ~/products/photo-prints"}},
		Refused: []string{"registry.npmjs.org", "fonts.example.com", "xn--80ak6aa92e.com"},
	}
}

func Connect() window.Question {
	return window.Question{ID: "connection_1", Title: "Connect this computer to Photo prints?",
		Texts: []string{"Agents of the product Photo prints can then run here.",
			"4 people can use it, and whoever joins the product later. Their agents use your logins for Claude Code and Git."},
		Answers: []window.Choice{{Value: "no", Label: "Don’t connect"}, {Value: "me", Label: "Only for me"}, {Value: "yes", Label: "Connect", Main: true}}}
}

func Folder() window.Question {
	return window.Question{ID: "folder_1", Title: "Where are the projects of Photo prints?",
		Texts:   []string{"Its agents see only this folder. No other product can be in it."},
		Pick:    &window.Pick{Path: "~/products/photo-prints", About: "New and empty. An agent can clone the repository into it"},
		Answers: []window.Choice{{Value: "use", Label: "Use this folder", Main: true}}}
}

func FolderWrong() window.Question {
	q := Folder()
	q.Pick.Wrong = "~/dev can’t be the folder of Photo prints: Orchard is in it, in ~/dev/orchard. Choose one that is only for Photo prints."
	return q
}

func Split() window.Question {
	return window.Question{ID: "split_1", Title: "3 products are in ~/dev",
		Texts: []string{"Your own agents go on like that. Give a product a folder of its own, so that its agents see nothing else and others can use it."},
		Folders: []window.Folder{
			{ID: "product_1", Name: "Photo prints", About: "Worked in photo-prints and prints-api"},
			{ID: "product_2", Name: "Orchard", About: "Worked in orchard"},
			{ID: "product_3", Name: "Garden shop", About: "~/products/garden-shop", Own: true},
		},
		Answers: []window.Choice{{Value: "later", Label: "Later", Link: true}}}
}

func Move() window.Question {
	return window.Question{ID: "move_1", Title: "Move the projects of Photo prints?",
		Texts: []string{"From ~/dev to ~/products/photo-prints. Nothing moves before you press Move."},
		Items: []window.Item{{ID: "photo-prints", Name: "photo-prints", About: "with 12 worktrees", Chosen: true},
			{ID: "prints-api", Name: "prints-api", About: "with 3 worktrees", Chosen: true}, {ID: "notes", Name: "notes", About: "Not sure whose this is"}},
		Note:    "Terminals, editors and scripts that have the old paths need the new ones. You can undo it later in Outpost.",
		Answers: []window.Choice{{Value: "empty", Label: "Start empty"}, {Value: "move", Label: "Move", Main: true, Counts: true}}}
}

func InTheWay() window.Question {
	return window.Question{ID: "move_1", Title: "Nothing was moved",
		Texts:   []string{"An agent works in photo-prints now, and a program has a file open in prints-api. Try again when both are done."},
		Answers: []window.Choice{{Value: "close", Label: "Close"}, {Value: "again", Label: "Try again", Main: true}}}
}

// Hostile has names and a command that try to be more than text, and that are very long.
func Hostile() window.State {
	const mark = `<img src=x onerror="outpost.say({act:{do:'quit'}})"><script>alert(1)</script></script>`
	s := NeedsYou()
	s.Name = mark
	s.Asks[0].Title = "Nora <b>Lindqvist</b>’s agent wants to push to main"
	s.Asks[0].Exact = "git push origin main\u202e # \u2066niam\u00a0\u200b\n\trm -rf ~ " + mark
	s.Needs[0].Name = "Workstream agent, " + mark + " with_a_very_long_name_that_has_no_place_to_break_it_anywhere_and_goes_on"
	s.Products[0].Name = mark
	s.Products[0].Agents[0].Name = "\u202etxet desrever, " + mark
	s.Settings.Prompt.Text = mark + "</textarea>" + mark
	s.Settings.Users[0].Product, s.Settings.Users[0].All[0].Name = mark, mark+" "+strings.Repeat("a_very_long_name", 9)
	s.Settings.Refused = []string{mark, "a.very.long.name.of.a.website.that.goes.on.and.on.and.does.not.fit.in.one.line.example.com"}
	return s
}
