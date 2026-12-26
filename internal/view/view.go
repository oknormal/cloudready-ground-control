// Package view works out what Outpost shows of itself, and does what is pressed there. The window shows all of it, and the menu of the icon the most
// important. They only draw it, each in its own way. So there are no sizes, colours or places in here, and it can be tested without a desktop.
//
//	view.go       what there is to see: Of makes a State of what Control says
//	settings.go   the settings in it
//	action.go     what can be pressed: Hands does it
//
// Names and commands in a State come from outside. Whoever draws them only ever shows them as text.
package view

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// State is all that there is to see, at one moment.
type State struct {
	// Name is that of this Outpost, as the site has it.
	Name string
	// Count says how many agents are here, such as "3 of 6 agents, 2 working".
	Count string
	// Held says which products start no new agents here, such as "Paused in CloudReady". It is empty when all do.
	Held string
	// Agents is that number alone.
	Agents int
	// Status is how all of it is, such as "Connected" or "2 need you".
	Status Status
	// Trouble is why no agent can start, or nil.
	Trouble *Trouble
	// Site is the address of CloudReady without what is before it, such as "cloudready.dev".
	Site string
	// Here are the products that this computer is connected to, by their names. OpenSite takes the ID of one.
	Here []Place
	// Joining are products that the person has to answer something about. AskProducts brings the questions to the desktop.
	Joining []Joining
	// Needs are the agents that wait for the person, of all products. They aren't in Products.
	Needs []Agent
	// Products have all other agents. One without agents isn't there.
	Products []Product
	// Terminals are the agents of the person in terminals that can be migrated.
	Terminals []Terminal
	Settings  Settings
	// Off says that nobody is logged in, so there is nothing to stop and nothing to log out from.
	Off bool
	// Ending says that Outpost stops its agents and then ends. Nothing can be pressed any more.
	Ending bool
}

// Tone is what a Status means, for a colour. The words always say the same.
type Tone string

const (
	Quiet Tone = ""
	Good  Tone = "good" // connected, working
	Held  Tone = "held" // not connected
	Bad   Tone = "bad"  // needs the person
)

// Status is how something is.
type Status struct {
	Text string
	Tone Tone
}

// Trouble is why no agent can start.
type Trouble struct {
	Title, Text string
	// Do is what helps, with Label for its button: TryAgain, LogIn or FinishMove, or nothing.
	Do    Do
	Label string
}

// Place is a product as OpenSite takes it.
type Place struct{ ID, Name string }

// Product is one that agents work on here now.
type Product struct {
	Name   string
	Agents []Agent
}

// Agent is one that is here.
type Agent struct {
	// ID is that of its start, and what an Action names.
	ID string
	// Name is that of its chat on the site. Of the agent of someone else it says whose it is.
	Name    string
	Product string
	// Doing is a sentence for the window, and Short the same in a word or two.
	Doing Status
	Short string
	// Chat says that OpenChat opens its chat. Never for the agent of someone else.
	Chat bool
	// Page says that OpenPage has something to show.
	Page bool
	// Questions are those that the person answers in Outpost itself.
	Questions []Question
	// Waits says that it only starts when the person says so, which is its only question. Until then there is nothing to stop.
	Waits bool
	// Lost says that it didn't come back when it was started again. All that is left to do with it is Seen, and OpenChat.
	Lost bool
}

// Question is one with two answers. The Action for them is Answer, with its ID and Yes or No.
type Question struct {
	ID    string
	Title string
	// Text says what it is about, such as the product and the folder.
	Text string
	// Exact is the command that is asked about, as the agent wrote it. Whoever offers Yes has to show all of it, also the characters that nobody sees:
	// ask.Visible does that.
	Exact   string
	Yes, No string // what the answers are called
}

// Joining is a product that the person has to answer something about: whether this computer is connected to it, or whether others can use it here.
type Joining struct {
	ID    string // of the product
	Title string // the question, such as "Connect this computer to Shop?"
}

// Terminal is an agent in a terminal. Outpost doesn't know which chat it is in.
type Terminal struct {
	ID string
	// Folder is where it works.
	Folder string
	// Asked says that it moves once it has finished its task, because the person pressed that.
	Asked bool
}

// Of gives what there is to see.
func Of(s control.State) State {
	v := State{Name: s.Called, Settings: settingsOf(s), Off: s.Link.State == link.LoggedOut, Ending: s.Ending, Agents: len(s.Agents), Count: count(s), Held: held(s)}
	if v.Name == "" {
		v.Name = "Outpost"
	}
	if v.Site = "CloudReady"; s.Settings.Server != "" {
		_, v.Site, _ = strings.Cut(s.Settings.Server, "://")
	}
	if !v.Off {
		for _, p := range s.Settings.Products {
			v.Here = append(v.Here, Place{p.ID, p.Name})
		}
	}
	for _, a := range s.Agents {
		one, needs := agent(a)
		if needs {
			v.Needs = append(v.Needs, one)
			continue
		}
		i := slices.IndexFunc(v.Products, func(p Product) bool { return p.Name == one.Product })
		if i < 0 {
			i, v.Products = len(v.Products), append(v.Products, Product{Name: one.Product})
		}
		v.Products[i].Agents = append(v.Products[i].Agents, one)
	}
	for _, l := range s.Lost {
		v.Needs = append(v.Needs, lost(l))
	}
	for _, j := range s.Open {
		if !j.Refused && !v.Off {
			q, _ := j.Question(s.Settings, false)
			v.Joining = append(v.Joining, Joining{j.Product, q.Title})
		}
	}
	for _, t := range s.Terminals {
		v.Terminals = append(v.Terminals, Terminal{ID: t.Hash, Folder: t.Folder, Asked: t.Asked})
	}
	// Those that are answered here come first, and the products always have the same order
	slices.SortStableFunc(v.Needs, func(a, b Agent) int { return min(len(b.Questions), 1) - min(len(a.Questions), 1) })
	slices.SortStableFunc(v.Products, func(a, b Product) int { return ByName(a.Name, b.Name) })
	slices.SortStableFunc(v.Here, func(a, b Place) int { return ByName(a.Name, b.Name) })
	v.Status, v.Trouble = status(s, len(v.Joining)+len(v.Needs))
	return v
}

// ByName is the order of products.
func ByName(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }

// count has all agents that take one of the places. One that waits to be approved has its place already.
func count(s control.State) string {
	working := 0
	for _, a := range s.Agents {
		if a.Working && !a.Restarting {
			working++
		}
	}
	switch {
	case len(s.Agents) == 0:
		return "No agents"
	case working == 0:
		return fmt.Sprintf("%d of %s, none working", len(s.Agents), Number(s.Settings.AgentLimit, "agent"))
	}
	return fmt.Sprintf("%d of %s, %d working", len(s.Agents), Number(s.Settings.AgentLimit, "agent"), working)
}

// held names the products only where there is more than one here.
func held(s control.State) string {
	var said []string
	for _, how := range []struct {
		work protocol.Work
		word string
	}{{protocol.Paused, "Paused in CloudReady"}, {protocol.Halted, "Stopped in CloudReady"}} {
		var names []string
		for _, h := range s.Held {
			if h.Work == how.work {
				names = append(names, h.Name)
			}
		}
		slices.SortFunc(names, ByName)
		switch {
		case len(names) > 0 && len(s.Settings.Products) > 1:
			said = append(said, how.word+": "+strings.Join(names, ", "))
		case len(names) > 0:
			said = append(said, how.word)
		}
	}
	return strings.Join(said, ". ")
}

// Number writes a number with what it counts, such as "1 agent" and "2 agents".
func Number(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

func status(s control.State, needs int) (Status, *Trouble) {
	switch {
	case s.Ending:
		return Status{"Stopping…", Quiet}, nil
	case s.Link.State == link.LoggedOut:
		text := "This computer isn’t connected to an account any more. Log in to run agents here."
		if s.Notice != "" {
			text = s.Notice
		}
		return Status{"Logged out", Held}, &Trouble{Title: "Logged out", Text: text, Do: LogIn, Label: "Log in"}
	case s.Broken != "":
		return Status{"No agent can start", Bad}, &Trouble{Title: "The settings are broken, so no agent starts", Text: "“outpost status” in a terminal says what is wrong."}
	case s.Link.State == link.Pausing:
		return Status{"Not connected", Held}, &Trouble{Title: "CloudReady can’t be reached", Text: "Outpost tries again by itself. No new agent can start until then.",
			Do: TryAgain, Label: "Try again now"}
	case s.Link.State == link.TooOld:
		return Status{"Not connected", Held}, &Trouble{Title: "There is a newer version of Outpost", Text: "CloudReady doesn’t work with this one any more. No agent can start until Outpost is updated."}
	case s.Link.State == link.Connecting:
		return Status{"Connecting", Quiet}, nil
	case s.Moving: // also while it tries again what was only done in part
		return Status{"Moving projects", Quiet}, nil
	case s.HalfMoved != "":
		return needYou(needs + 1), &Trouble{Title: "Projects are only partly moved", Do: FinishMove, Label: "Try again",
			Text: "No agent starts in their folders until that is settled. " + control.Sentence(errors.New(s.HalfMoved))}
	case needs > 0:
		return needYou(needs), nil
	}
	return Status{"Connected", Good}, nil
}

func needYou(n int) Status {
	if n == 1 {
		return Status{"1 needs you", Bad}
	}
	return Status{fmt.Sprintf("%d need you", n), Bad}
}

// agent gives one as people see it, and says whether it waits for the person at this computer.
func agent(a control.Agent) (Agent, bool) {
	one := Agent{ID: a.Start, Name: name(a.By, a.Name, a.Product), Product: a.Product, Chat: a.By == "", Page: a.Page, Waits: a.State == protocol.Waiting}
	is := func(tone Tone, short, text string) { one.Short, one.Doing = short, Status{text, tone} }
	needs := false
	switch {
	case one.Waits:
		q := control.StartQuestion(a.By, a.Product, a.Folder, a.Takes)
		one.Questions, needs = []Question{{ID: a.Start, Title: q.Title, Text: q.Text, Yes: q.Yes, No: q.No}}, true
		is(Bad, "waits for you", "Starts when you say so")
	case a.Restarting: // what it asked goes away with that, and comes again
		is(Quiet, "restarting", "Restarting")
	case len(a.Yours) > 0:
		for _, y := range a.Yours {
			one.Questions = append(one.Questions, yours(y))
		}
		needs = true
		is(Bad, "asks you", "Asks you something")
	case a.State == protocol.Starting:
		is(Quiet, "starting", "Starting")
	case a.Needs == protocol.UsageLimit && a.Asks == 0: // Outpost has it go on by itself after that
		is(Held, "at the usage limit", "At the usage limit of Claude Code")
	case a.By != "" && (a.Asks > 0 || a.Needs != ""):
		is(Quiet, "waits for an answer", "Waits for its person")
	case a.Asks > 0 || a.Needs == protocol.Safeguard:
		needs = true
		is(Bad, "needs you", "Asks you something in its chat")
	case a.Needs != "":
		needs = true
		is(Bad, "needs you", "Can’t continue by itself. Look in its chat")
	case a.Working:
		is(Good, "working", "Working")
	case a.By != "":
		is(Quiet, "waiting", "Waits for its person to write")
	default:
		is(Quiet, "waiting", "Waits for you to write")
	}
	return one, needs
}

func name(by, chat, product string) string {
	switch {
	case by != "":
		return by + "’s agent"
	case chat == "": // an older CloudReady leaves it out while nothing was said in the chat
		return "New chat in " + product
	}
	return chat
}

// lost is an agent that didn't come back.
func lost(l control.Lost) Agent {
	why := map[protocol.Reason]string{
		protocol.NoFolder:     "its product has no folder here",
		protocol.FolderGone:   "its folder isn’t there any more",
		protocol.NotInstalled: "Claude Code isn’t on this computer",
		protocol.Outdated:     "Claude Code is too old",
		protocol.NotLoggedIn:  "Claude Code isn’t logged in",
		protocol.NoSandbox:    "the sandbox doesn’t work",
		protocol.NotShared:    "others can’t use this computer now",
		protocol.Crashed:      "Claude Code ended by itself",
	}[l.Reason]
	if why == "" {
		why = "the log says why"
	}
	return Agent{ID: l.Start, Name: name(l.By, l.Name, l.Product), Product: l.Product, Chat: l.By == "", Lost: true, Short: "didn’t come back",
		Doing: Status{"Didn’t come back after the restart: " + why, Bad}}
}

// yours is something that an agent of someone else wants to do with the logins of this computer.
func yours(y control.Yours) Question {
	q := Question{ID: y.Request, Title: y.By + "’s agent wants to push to main, or merge", Text: y.About(), Exact: y.Exact, Yes: "Allow once", No: "Don’t allow"}
	if y.Permission == protocol.AskedDeploy {
		q.Title = y.By + "’s agent wants to deploy"
	}
	return q
}
