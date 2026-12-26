package view

import (
	"fmt"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/window"
)

// The window has a State and an Action of its own, because on Linux it is another program, which has nothing else of Outpost in it. This is what is what.

const (
	everything = "all"     // the folder of all products, and an agent in it, which have no id
	split      = "folders" // the id of Split
	// What can also be pressed below the question of an agent, besides Yes and No
	stopIt   = "stop"
	openChat = "chat"
	// mostAsks is how many questions of agents are in the window at a time. An agent of someone else says how long they are and how many, and what is more than
	// window.Write takes would end the window.
	mostAsks = 8
)

// Window gives what the window shows.
func (s State) Window() window.State {
	w := window.State{Name: s.Name, Line: s.Count, Status: s.Status.window(), Settings: s.Settings.window(), Ending: s.Ending}
	w.Settings.Off = s.Off
	if t := s.Trouble; t != nil {
		w.Trouble = &window.Trouble{Title: t.Title, Text: t.Text}
		if t.Do != "" {
			w.Trouble.Button = &window.Button{Do: window.Do(t.Do), Label: t.Label, Main: t.Do == LogIn}
		}
		if s.Agents == 0 {
			w.Line = ""
		}
	}
	if s.Held != "" && !s.Off {
		w.Line = strings.TrimPrefix(w.Line+". "+s.Held, ". ")
	}
	for _, j := range s.Joining {
		w.Joining = append(w.Joining, window.Joining(j))
	}
	for _, a := range s.Needs {
		if len(a.Questions) == 0 || len(w.Asks) == mostAsks {
			w.Needs = append(w.Needs, a.window())
		} else {
			q := a.Questions[0] // the next one comes after its answer
			one := window.Question{ID: q.ID, Title: q.Title, Exact: q.Exact, Note: q.Text, Answers: []window.Choice{{Value: Yes, Label: q.Yes, Main: true}, {Value: No, Label: q.No}}}
			if a.Chat {
				one.Texts = []string{a.Name}
				one.Answers = append(one.Answers, window.Choice{Value: openChat, Label: "Open chat", Link: true})
			}
			if !a.Waits {
				one.Answers = append(one.Answers, window.Choice{Value: stopIt, Label: "Stop this agent", Link: true})
			}
			w.Asks = append(w.Asks, one)
		}
	}
	for _, p := range s.Products {
		one := window.Product{Name: p.Name}
		for _, a := range p.Agents {
			one.Agents = append(one.Agents, a.window())
		}
		w.Products = append(w.Products, one)
	}
	for _, t := range s.Terminals {
		w.Terminals = append(w.Terminals, window.Terminal(t))
	}
	return w
}

func (s Status) window() window.Status { return window.Status{Text: s.Text, Tone: window.Tone(s.Tone)} }

func (a Agent) window() window.Agent {
	return window.Agent{ID: a.ID, Name: a.Name, Doing: a.Doing.window(), Chat: a.Chat, Page: a.Page, Lost: a.Lost}
}

func (s Settings) window() window.Settings {
	w := window.Settings{Limit: s.Limit, MostAgents: s.MostAgents, Refused: s.Refused, Account: s.Account, Locked: s.Locked}
	for _, g := range []struct {
		name string
		Group
	}{{"Permissions", s.Permissions}, {"Agents of others", s.Others}, {"Sandbox", s.Sandbox}} {
		if len(g.Settings) == 0 {
			continue
		}
		one := window.Group{Name: g.name, Notes: g.Notes}
		for _, set := range g.Settings {
			if len(set.Values) == 0 { // it can only be read
				set.Value, set.Values = "", []Value{{"", set.Word}}
			}
			one.Settings = append(one.Settings, set.window())
		}
		w.Groups = append(w.Groups, one)
	}
	for _, u := range s.Users {
		one := window.Users{Product: u.Product}
		if u.More > 0 {
			one.More = "And " + Number(u.More, "other user") + ". In a terminal: outpost permissions --users"
		}
		for _, p := range u.All {
			one.All = append(one.All, window.User(p))
		}
		w.Users = append(w.Users, one)
	}
	for _, set := range s.Own {
		w.Own = append(w.Own, set.window())
	}
	if u := s.Update; u != nil {
		w.Update = &window.Update{Version: u.Version, Text: u.Text, Late: u.Late, Offered: u.Offered}
		if u.Itself != nil {
			one := u.Itself.window()
			w.Update.Itself = &one
		}
	}
	if r := s.Restart; r != nil {
		w.Restart = &window.Restart{Agents: r.Agents, Title: r.Title, Text: r.Text, Label: r.Label}
	}
	for _, f := range s.Folders {
		one := window.Folder{ID: f.ID, Name: f.Name, About: f.Path, Own: f.Path != "" && f.With == 0 && f.ID != ""}
		if f.ID == "" {
			one.ID, one.Name = everything, "All products"
		}
		switch {
		case f.Path == "":
			one.About, one.None = "No folder yet", true
		case f.With > 0:
			w.Shared = Number(f.With+1, "product") + " share one"
			one.About += ", with " + Number(f.With, "other product")
		}
		w.Folders = append(w.Folders, one)
	}
	for _, m := range s.Moves {
		w.Moves = append(w.Moves, window.Moved{ID: m.ID, Name: m.Name, About: fmt.Sprintf("%s, from %s to %s", Number(len(m.Projects), "project"), m.From, m.To)})
	}
	return w
}

func (s Setting) window() window.Setting {
	one := window.Setting{ID: s.ID, Label: s.Label, Value: s.Value, Gray: s.Gray}
	for _, v := range s.Values {
		one.Values = append(one.Values, window.Value{Value: v.Value, Label: v.Word})
	}
	return one
}

// Split offers each product a folder of its own, for as long as some share one and the person didn't say "Later". Otherwise it is nil.
func (s Settings) Split() *window.Question {
	i := slices.IndexFunc(s.Folders, func(f Folder) bool { return f.With > 0 })
	if i < 0 || s.Keep || s.Locked {
		return nil
	}
	q := &window.Question{ID: split, Title: fmt.Sprintf("%s are in %s", Number(s.Folders[i].With+1, "product"), s.Folders[i].Path),
		Texts:   []string{"Your own agents go on like that. Give a product a folder of its own, so that its agents see nothing else and others can use it."},
		Folders: s.window().Folders, Answers: []window.Choice{{Value: No, Label: "Later", Link: true}}}
	for i, f := range s.Folders {
		if f.Worked != "" {
			q.Folders[i].About = "Worked last in " + f.Worked
		}
	}
	return q
}

// Pressed gives what something that was pressed in the window means.
func (s State) Pressed(a window.Action) Action {
	is := Action{Do: Do(a.Do), ID: a.ID, Value: a.Value, Who: a.Who}
	switch {
	case (a.Do == window.ChooseFolder || a.Do == window.ReadPrompt) && a.ID == everything:
		is.ID = ""
	case a.Do == window.Answer && a.ID == split:
		is = Action{Do: KeepFolders}
	case a.Do == window.Answer && (a.Value == stopIt || a.Value == openChat):
		for _, one := range s.Needs {
			if slices.ContainsFunc(one.Questions, func(q Question) bool { return q.ID == a.ID }) {
				is = Action{Do: Stop, ID: one.ID}
				if a.Value == openChat {
					is.Do = OpenChat
				}
			}
		}
	}
	return is
}
