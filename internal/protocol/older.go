package protocol

import (
	"fmt"
	"slices"
)

// What is different on a connection with an older CloudReady. Before Telling, it hears nothing about what this computer has and how busy it is, and keeps no
// starting prompt: Outpost tells it the one of its own. Before Sharing, a computer has one folder for all products, and there are only agents of the person who runs it. The rest of Outpost
// only knows the messages of now, and these are what they are written as and read from.

// older is a message as such a connection has it.
type older interface {
	Message
	now() Message
}

type products5 struct {
	Products []Offered `json:"products"`
}

func (products5) kind() string   { return Products{}.kind() }
func (products5) fromServer()    {}
func (m products5) check() error { return m.now().(Products).check() }
func (m products5) now() Message {
	all := []ForProduct{}
	for _, p := range m.Products {
		all = append(all, ForProduct{ID: p.ID, Name: p.Name, Others: p.Others, People: p.People, Work: Open, Users: []Person{}})
	}
	return Products{all}
}

type hello5 struct {
	Protocol    int           `json:"protocol"`
	Version     string        `json:"version"`
	Name        string        `json:"name"`
	System      System        `json:"system"`
	Products    []ToldProduct `json:"products"`
	Permissions Permissions   `json:"permissions"`
	OthersMay   OthersMay     `json:"othersMay"`
	Sandbox     Sandbox       `json:"sandbox"`
	AgentLimit  int           `json:"agentLimit"`
	Prompt      string        `json:"prompt"`
	Agents      []AgentState  `json:"agents"`
	Terminals   []string      `json:"terminals"`
}

func (hello5) kind() string  { return Hello{}.kind() }
func (hello5) fromComputer() {}
func (m hello5) check() error {
	return first(between("protocol", m.Protocol, Sharing, Telling-1), m.now().(Hello).checkShares())
}
func (m hello5) now() Message {
	return Hello{Protocol: m.Protocol, Version: m.Version, Name: m.Name, System: m.System, Products: m.Products, Permissions: m.Permissions, OthersMay: m.OthersMay,
		Sandbox: m.Sandbox, AgentLimit: m.AgentLimit, Prompt: m.Prompt, Agents: m.Agents, Terminals: m.Terminals}
}

type connected5 struct {
	Connection string `json:"connection"`
	Name       string `json:"name"`
	Runner     string `json:"runner"`
}

func (connected5) kind() string   { return Connected{}.kind() }
func (connected5) fromServer()    {}
func (m connected5) check() error { return m.now().(Connected).check() }
func (m connected5) now() Message {
	return Connected{Connection: m.Connection, Name: m.Name, Runner: m.Runner}
}

type start5 struct {
	Start   string  `json:"start"`
	Chat    string  `json:"chat"`
	Name    string  `json:"name"`
	Product Product `json:"product"`
	Key     string  `json:"key"`
	Lasts   int     `json:"lasts"`
	Takes   string  `json:"takes"`
	By      Person  `json:"by"`
	Own     bool    `json:"own"`
}

func (start5) kind() string   { return Start{}.kind() }
func (start5) fromServer()    {}
func (m start5) check() error { return m.now().(Start).check() }
func (m start5) now() Message {
	return Start{Start: m.Start, Chat: m.Chat, Name: m.Name, Product: m.Product, Key: m.Key, Lasts: m.Lasts, Takes: m.Takes, By: m.By, Own: m.Own}
}

type connected4 struct {
	Connection string `json:"connection"`
}

func (connected4) kind() string   { return Connected{}.kind() }
func (connected4) fromServer()    {}
func (m connected4) check() error { return id("connection", m.Connection) }
func (m connected4) now() Message { return Connected{Connection: m.Connection} }

type start4 struct {
	Start   string  `json:"start"`
	Chat    string  `json:"chat"`
	Name    string  `json:"name"`
	Product Product `json:"product"`
	Key     string  `json:"key"`
	Lasts   int     `json:"lasts"`
	Takes   string  `json:"takes"`
}

func (start4) kind() string   { return Start{}.kind() }
func (start4) fromServer()    {}
func (m start4) check() error { return m.now().(Start).checkOwn() }
func (m start4) now() Message {
	return Start{Start: m.Start, Chat: m.Chat, Name: m.Name, Product: m.Product, Key: m.Key, Lasts: m.Lasts, Takes: m.Takes, Own: true}
}

type hello4 struct {
	Protocol    int          `json:"protocol"`
	Version     string       `json:"version"`
	Name        string       `json:"name"`
	System      System       `json:"system"`
	Folder      string       `json:"folder"`
	Permissions Permissions  `json:"permissions"`
	Sandbox     Sandbox      `json:"sandbox"`
	Agents      []AgentState `json:"agents"`
	Terminals   []string     `json:"terminals"`
}

func (hello4) kind() string  { return Hello{}.kind() }
func (hello4) fromComputer() {}
func (m hello4) check() error {
	return first(between("protocol", m.Protocol, Oldest, Sharing-1), line("folder", m.Folder, 0, maxFolder), m.now().(Hello).checkBoth())
}
func (m hello4) now() Message {
	return Hello{Protocol: m.Protocol, Version: m.Version, Name: m.Name, System: m.System, Folder: m.Folder, Permissions: m.Permissions, Sandbox: m.Sandbox,
		Agents: m.Agents, Terminals: m.Terminals}
}

type ask4 struct {
	Request    string `json:"request"`
	Start      string `json:"start"`
	Permission Asked  `json:"permission"`
	Exact      string `json:"exact"`
	Folder     string `json:"folder"`
}

func (ask4) kind() string   { return AskPerson{}.kind() }
func (ask4) fromComputer()  {}
func (m ask4) check() error { return m.now().(AskPerson).checkAsked() }
func (m ask4) now() Message {
	return AskPerson{Request: m.Request, Start: m.Start, Permission: m.Permission, Exact: m.Exact, Folder: m.Folder, To: ToPerson, Logins: []string{}, Why: []Why{}}
}

// in gives a message as a connection of this version has it, and an error for one that it can't have.
func in(m Message, version int) (Message, error) {
	switch {
	case version < Sharing:
		return before5(m)
	case version < Telling:
		return before6(m)
	}
	switch m := m.(type) {
	case Update:
		if version < Updating {
			return nil, fmt.Errorf("%s: a version before %d doesn't know it", m.kind(), Updating)
		}
	case Show, Prompt:
		return nil, fmt.Errorf("%s: only a version before %d knows it", m.(Message).kind(), Telling)
	}
	return m, nil
}

// before6 is that for one before Telling.
func before6(m Message) (Message, error) {
	switch m := m.(type) {
	case Products:
		all := []Offered{}
		for _, p := range m.Products {
			all = append(all, Offered{p.ID, p.Name, p.Others, p.People})
		}
		return products5{all}, nil
	case Connected:
		return connected5{m.Connection, m.Name, m.Runner}, nil
	case Start:
		return start5{m.Start, m.Chat, m.Name, m.Product, m.Key, m.Lasts, m.Takes, m.By, m.Own}, nil
	case Hello:
		return hello5{m.Protocol, m.Version, m.Name, m.System, m.Products, m.Permissions, m.OthersMay, m.Sandbox, m.AgentLimit, m.Prompt, m.Agents, m.Terminals}, nil
	case Usage, Update:
		return nil, fmt.Errorf("%s: a version before %d doesn't know it", m.(Message).kind(), Telling)
	}
	return m, nil
}

// before5 is that for one before Sharing.
func before5(m Message) (Message, error) {
	switch m := m.(type) {
	case Connected:
		return connected4{m.Connection}, nil
	case Start:
		if !m.Own {
			return nil, fmt.Errorf("an agent of someone else is nothing for a version before %d", Sharing)
		}
		return start4{m.Start, m.Chat, m.Name, m.Product, m.Key, m.Lasts, m.Takes}, nil
	case Hello:
		agents := slices.Clone(m.Agents)
		for i := range agents {
			agents[i] = agents[i].before()
		}
		return hello4{m.Protocol, m.Version, m.Name, m.System, m.Folder, m.Permissions, m.Sandbox, agents, m.Terminals}, nil
	case Agent:
		return Agent(AgentState(m).before()), nil
	case AskPerson:
		if m.To != ToPerson { // there it would be put to the person of the chat
			return nil, fmt.Errorf("a question for who runs the computer is nothing for a version before %d", Sharing)
		}
		return ask4{m.Request, m.Start, m.Permission, m.Exact, m.Folder}, nil
	case Products, Called, Show, Answered, ProductsHere, Prompt, Leave, Migrate, Usage, Update:
		return nil, fmt.Errorf("%s: a version before %d doesn't know it", m.(Message).kind(), Sharing)
	}
	return m, nil
}

func (a AgentState) before() AgentState {
	if a.Reason == NotShared {
		a.Reason = Other
	}
	if a.State == CutOff {
		a.State = Stopped
	}
	return a
}
