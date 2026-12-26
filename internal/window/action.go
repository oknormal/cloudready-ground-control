package window

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Do is what someone pressed. These are all the things that the window can ask for.
type Do string

const (
	OpenSite     Do = "open-site"     // CloudReady, in the browser of the person
	OpenSettings Do = "open-settings" // the window of the settings. The small one closes
	OpenChat     Do = "open-chat"     // ID is the agent
	OpenPage     Do = "open-page"     // ID is the agent
	Stop         Do = "stop"          // ID is the agent
	StopAll      Do = "stop-all"      //
	Restarts     Do = "restart"       // the agents of Settings.Restart
	Seen         Do = "seen"          // ID is an agent that is Lost
	Migrate      Do = "migrate"       // ID is the terminal
	TryAgain     Do = "try-again"     // connect now
	LogIn        Do = "log-in"        //
	LogOut       Do = "log-out"       //
	Quit         Do = "quit"          //
	Answer       Do = "answer"        // ID is the question, Value the answer, and Items what was chosen in it
	ChooseFolder Do = "choose-folder" // opens the question of the system for a folder. ID is the product, or the question with a Pick
	UndoMove     Do = "undo-move"     // ID is one of the moves
	FinishMove   Do = "finish-move"   // for projects that are only partly moved
	Set          Do = "set"           // ID is the setting, and Value what it is from now on
	SetFor       Do = "set-for"       // the same for the agents of the person Who
	AsOthers     Do = "as-others"     // the person Who has nothing of their own any more
	Limit        Do = "limit"         // Value is the number
	Rename       Do = "rename"        // opens where the site has the name
	AskProducts  Do = "ask-products"  // brings the questions of Joining back
	AddSite      Do = "add-site"      // ID is one of the refused websites
	ReadPrompt   Do = "read-prompt"   // brings Told, and keeps it as it is now until the window of the settings closes. ID is the product
	KeepPrompt   Do = "keep-prompt"   // Value is what the person types now, so that it isn't lost. What is saved already is nothing to keep
	SavePrompt   Do = "save-prompt"   // Value is the text
)

// Action is one press. It never has an address, a path or a command in it: it names something that the State has, and the program looks up what that is.
type Action struct {
	Do    Do       `json:"do"`
	ID    string   `json:"id,omitempty"`
	Value string   `json:"value,omitempty"`
	Items []string `json:"items,omitempty"`
	Who   string   `json:"who,omitempty"`
}

// has says which fields an action has, as "id", "value", "items" and "who". Only Items can be left out, and "text" is a Value that can be empty.
var has = map[Do]string{
	OpenSite: "", OpenSettings: "", OpenChat: "id", OpenPage: "id", Stop: "id", StopAll: "", Restarts: "", Seen: "id", Migrate: "id", TryAgain: "", LogIn: "", LogOut: "", Quit: "",
	Answer: "id value items", ChooseFolder: "id", UndoMove: "id", FinishMove: "", Set: "id value", SetFor: "id value who", AsOthers: "who", Limit: "value", Rename: "", AskProducts: "", AddSite: "id",
	ReadPrompt: "id", KeepPrompt: "text", SavePrompt: "text",
}

func (a Action) check() error {
	fields, known := has[a.Do]
	if !known {
		return fmt.Errorf("the window can't ask for %q", a.Do)
	}
	for _, f := range []struct {
		name string
		is   bool
	}{{"id", a.ID != ""}, {"value", a.Value != ""}, {"who", a.Who != ""}} {
		if f.is != strings.Contains(fields, f.name) && !(f.name == "value" && fields == "text") {
			return fmt.Errorf("the %s of %q is wrong", f.name, a.Do)
		}
	}
	if len(a.Items) > 0 && !strings.Contains(fields, "items") {
		return fmt.Errorf("%q has no items", a.Do)
	}
	return nil
}

var errGone = errors.New("it isn't in the window any more")

// Allows says whether an action is about something that this State has, and that can be pressed in it. The program asks before it does anything, so the
// window can't do more than what it shows.
func (s State) Allows(a Action) error {
	if err := a.check(); err != nil {
		return err
	}
	if s.Ending {
		return errGone
	}
	ok := false
	switch a.Do {
	case OpenSite, OpenSettings, Quit:
		ok = true
	case OpenChat, OpenPage, Stop:
		one := s.agent(a.ID)
		ok = one != nil && (a.Do != OpenChat || one.Chat) && (a.Do != OpenPage || one.Page) && (a.Do != Stop || !one.Lost)
	case Seen:
		one := s.agent(a.ID)
		ok = one != nil && one.Lost
	case Restarts:
		ok = s.Settings.Restart != nil && !s.Settings.Locked
	case AskProducts:
		ok = len(s.Joining) > 0
	case StopAll, LogOut, Rename:
		ok = !s.Settings.Off
	case Migrate:
		ok = slices.ContainsFunc(s.Terminals, func(t Terminal) bool { return t.ID == a.ID })
	case TryAgain, LogIn, FinishMove:
		ok = s.Trouble != nil && s.Trouble.Button != nil && s.Trouble.Button.Do == a.Do
	case Answer:
		q := s.question(a.ID)
		ok = q != nil && q.takes(a)
	case ChooseFolder:
		for _, q := range []*Question{s.Question, s.Settings.Question} {
			ok = ok || q != nil && (q.ID == a.ID && q.Pick != nil || in(q.Folders, a.ID))
		}
		ok = ok || in(s.Settings.Folders, a.ID) && !s.Settings.Locked
	case UndoMove:
		ok = slices.ContainsFunc(s.Settings.Moves, func(m Moved) bool { return m.ID == a.ID }) && !s.Settings.Locked
	case Set:
		for _, g := range s.Settings.Groups {
			ok = ok || takes(g.Settings, a) && !s.Settings.Locked
		}
	case SetFor:
		ok = s.user(a.Who) != nil && takes(s.Settings.Own, a) && !s.Settings.Locked
	case AsOthers:
		one := s.user(a.Who)
		ok = one != nil && one.Own && !s.Settings.Locked
	case Limit:
		n, err := strconv.Atoi(a.Value)
		ok = err == nil && n >= 1 && n <= s.Settings.MostAgents && !s.Settings.Locked
	case AddSite:
		ok = slices.Contains(s.Settings.Refused, a.ID) && !s.Settings.Locked
	case ReadPrompt:
		ok = in(s.Settings.Folders, a.ID)
	case KeepPrompt:
		ok = true
	case SavePrompt:
		ok = !s.Settings.Locked
	}
	if !ok {
		return errGone
	}
	return nil
}

func in(folders []Folder, id string) bool {
	return slices.ContainsFunc(folders, func(f Folder) bool { return f.ID == id })
}

// takes says whether one of these settings can get that value.
func takes(all []Setting, a Action) bool {
	return slices.ContainsFunc(all, func(one Setting) bool {
		return one.ID == a.ID && !one.Gray && slices.ContainsFunc(one.Values, func(v Value) bool { return v.Value == a.Value })
	})
}

func (s State) user(id string) *User {
	for _, u := range s.Settings.Users {
		if i := slices.IndexFunc(u.All, func(one User) bool { return one.ID == id }); i >= 0 {
			return &u.All[i]
		}
	}
	return nil
}

func (s State) agent(id string) *Agent {
	all := s.Needs
	for _, p := range s.Products {
		all = append(all[:len(all):len(all)], p.Agents...)
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i]
		}
	}
	return nil
}

func (s State) question(id string) *Question {
	for _, q := range []*Question{s.Question, s.Settings.Question} {
		if q != nil && q.ID == id {
			return q
		}
	}
	for i := range s.Asks {
		if s.Asks[i].ID == id {
			return &s.Asks[i]
		}
	}
	return nil
}

// takes says whether this can be an answer: one that is offered, with items that are there, each once.
func (q Question) takes(a Action) bool {
	seen := map[string]bool{}
	for _, id := range a.Items {
		if seen[id] || !slices.ContainsFunc(q.Items, func(i Item) bool { return i.ID == id }) {
			return false
		}
		seen[id] = true
	}
	return slices.ContainsFunc(q.Answers, func(c Choice) bool { return c.Value == a.Value && (!c.Counts || len(a.Items) > 0) })
}
