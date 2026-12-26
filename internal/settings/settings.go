// Package settings has what the person chose. It is in a file on this computer, and nothing that CloudReady sends can change what
// agents may do. What was chosen for a person stays when they have no access any more, and counts again when they do.
package settings

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Server is where CloudReady is, unless the person chose another one, such as their own.
const Server = "https://cloudready.dev"

const (
	version      = 4
	usualAgents  = 6
	mostWebsites = 1000
)

// Settings are all of it.
type Settings struct {
	Version int `json:"version"`
	// Server is the address of CloudReady. It never comes from a message.
	Server string `json:"server"`
	// Account that this computer is connected to, as the person saw it when they agreed.
	Account string `json:"account"`
	// Runner is the id of the person who runs this computer, as the first connection after a login said it. Empty until then, and no agent of someone
	// else starts without it.
	Runner string `json:"runner"`
	// Products are those that the person agreed to at this computer.
	Products []Product `json:"products"`
	// CommonFolder has all products in it that have no folder of their own. It is from before there was a folder for each: nothing new comes into it.
	CommonFolder string `json:"commonFolder"`
	// KeepFolders says that the person chose "Later" when they were asked whether each product should have a folder of its own.
	KeepFolders bool `json:"keepFolders"`
	// Earlier are the folders of products that were here before. They open nothing.
	Earlier []Earlier `json:"earlier"`
	// What the agents of everyone who uses this computer may do.
	Permissions protocol.Permissions `json:"permissions"`
	// What the window reaches that an agent can open to show its page. CloudReady isn't told.
	BrowserLocalhost protocol.Permission `json:"browserLocalhost"`
	BrowserInternet  protocol.Permission `json:"browserInternet"`
	Sandbox          protocol.Sandbox    `json:"sandbox"`
	// OthersPushMain and OthersDeploy say who is asked when an agent of someone else wants to, unless something else was chosen for that person. That agent
	// never may more than one of the runner.
	OthersPushMain protocol.May `json:"othersPushMain"`
	OthersDeploy   protocol.May `json:"othersDeploy"`
	// People are those of whom something else was chosen. See For, which says what counts.
	People []Own `json:"people"`
	// Graphics is whether what agents run can use the graphics card, in the sandbox. Allow or Never. See sandbox.Config.
	Graphics protocol.Permission `json:"graphicsForAgents"`
	// ChatLogins is Ask when an answer in a chat can open a login for deploying, and Never when only an answer at this computer can.
	ChatLogins protocol.Permission `json:"chatLogins"`
	// Websites are what agents reach with "Only these websites", as filter.Entry gives them. CloudReady isn't told.
	Websites []string `json:"websites"`
	// AgentLimit is how many agents can be there at the same time, those of others with them.
	AgentLimit int `json:"agentLimit"`
	// Logins are files or folders that agents may read for deploying, as Store.Login gives them. CloudReady isn't told.
	Logins []string `json:"logins"`
	// Prompt is what the person told every agent here, those of others too, with Outpost before protocol 6. CloudReady keeps that now: it stays here until
	// CloudReady says that it has it, and with an older one it is what agents are told. Nothing changes it any more.
	Prompt string `json:"prompt"`
	// Updates is On when Outpost may update itself, and Off when not. While nobody said it, it is empty and not in the file, and Outpost doesn't.
	Updates string `json:"updates,omitzero"`
}

// The values of Updates.
const (
	On  = "on"
	Off = "off"
)

// SetUpdates changes whether Outpost may update itself.
func (s *Settings) SetUpdates(value string) error {
	if value != On && value != Off {
		return errors.New("--updates can be on, off")
	}
	s.Updates = value
	return nil
}

// Only for BrowserLocalhost: the ports of the agent itself, or those of everything on this computer, such as a database.
const (
	OwnPorts protocol.Permission = "own-ports"
	AllPorts protocol.Permission = "all"
)

// Choice is one permission: how the person sets it, and what it can be.
type Choice struct {
	Flag   string
	Label  string
	Menu   string // the shorter label in the window
	Values []protocol.Permission
	// Default is what it is when nobody chose.
	Default protocol.Permission
	of      func(*Settings) *protocol.Permission
}

var all = []protocol.Permission{protocol.Allow, protocol.Ask, protocol.Never}

// others are who is asked when an agent of someone else wants something.
var others = []protocol.Permission{protocol.Permission(protocol.AskRunner), protocol.Permission(protocol.AskThem), protocol.Never}

// Choices are the permissions in the order in which people see them. By default everything that a normal task needs is allowed, and what goes live
// is asked about.
var Choices = []Choice{
	{"new-chat", "Start an agent for a new chat", "Start an agent for a new chat", []protocol.Permission{protocol.Allow, protocol.Ask}, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.NewChat }},
	{"edit", "Read and edit files in the folder", "Read and edit files in the folder", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Edit }},
	{"commit", "Create branches and commits", "Create branches and commits", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Commit }},
	{"pull-request", "Push branches and create pull requests", "Push branches and create pull requests", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.PullRequest }},
	{"commands", "Run commands, such as tests", "Run commands", all, protocol.Allow,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Commands }},
	{"push-main", "Push to main or master, and merge", "Push to main or master, and merge", all, protocol.Ask,
		func(s *Settings) *protocol.Permission { return &s.Permissions.PushMain }},
	{"deploy", "Deploy or publish", "Deploy or publish", all, protocol.Ask,
		func(s *Settings) *protocol.Permission { return &s.Permissions.Deploy }},
	{"others-push-main", "Agents of others: push to main, and merge", "Push to main, and merge", others, protocol.Permission(protocol.AskRunner),
		func(s *Settings) *protocol.Permission { return (*protocol.Permission)(&s.OthersPushMain) }},
	{"others-deploy", "Agents of others: deploy or publish", "Deploy or publish", others, protocol.Permission(protocol.AskRunner),
		func(s *Settings) *protocol.Permission { return (*protocol.Permission)(&s.OthersDeploy) }},
	{"chat-logins", "Open a login for deploying by an answer in a chat", "Open a login by an answer in a chat", []protocol.Permission{protocol.Ask, protocol.Never}, protocol.Ask,
		func(s *Settings) *protocol.Permission { return &s.ChatLogins }},
	// From here on they are part of the sandbox. When that is off, nothing enforces them.
	{"internet", "Agent's internet, such as for packages and GitHub", "Agent’s internet", []protocol.Permission{protocol.Allow, protocol.Listed, protocol.Never},
		protocol.Allow, func(s *Settings) *protocol.Permission { return &s.Permissions.Internet }},
	{"browser-localhost", "Browser that agents can open: localhost", "Browser, localhost", []protocol.Permission{protocol.Never, OwnPorts, AllPorts}, OwnPorts,
		func(s *Settings) *protocol.Permission { return &s.BrowserLocalhost }},
	{"browser-internet", "Browser that agents can open: public internet", "Browser, public internet", []protocol.Permission{protocol.Never, protocol.Ask, protocol.Allow},
		protocol.Ask, func(s *Settings) *protocol.Permission { return &s.BrowserInternet }},
	{GraphicsCard, "Agents use the graphics card", "Agents use the graphics card", []protocol.Permission{protocol.Allow, protocol.Never},
		protocol.Never, func(s *Settings) *protocol.Permission { return &s.Graphics }},
}

// GraphicsCard is the flag of the choice that is only offered where sandbox.Graphics says so.
const GraphicsCard = "graphics"

// With gives the choice with the labels that fit this sandbox: without one, agents of the person work in files everywhere, and it counts there too.
func (c Choice) With(sandbox protocol.Sandbox) Choice {
	if c.Flag == "edit" && sandbox == protocol.SandboxOff {
		c.Label, c.Menu = "Read and edit files", "Read and edit files"
	}
	return c
}

// ForOthers says that the choice is about agents of others.
func (c Choice) ForOthers() bool { return strings.HasPrefix(c.Flag, "others-") }

// InSandbox says that the choice doesn't count when the sandbox is off.
func (c Choice) InSandbox() bool {
	return c.Flag == "internet" || c.Flag == GraphicsCard || strings.HasPrefix(c.Flag, "browser-")
}

// Word is what people see for a value.
func (c Choice) Word(value protocol.Permission) string {
	switch value {
	case protocol.Allow:
		return "Allow"
	case protocol.Ask:
		return "Ask"
	case protocol.Listed:
		return "Only these websites"
	case protocol.Permission(protocol.AskRunner):
		return "You are asked"
	case protocol.Permission(protocol.AskThem):
		return "They are asked"
	case OwnPorts:
		return "Restricted ports"
	case AllPorts:
		return "Allow all"
	}
	return "Never"
}

// Name is what the permission that is behind a question is called in the window, and in CloudReady.
func Name(of protocol.Asked) string {
	flag := map[protocol.Asked]string{protocol.AskedPullRequest: "pull-request", protocol.AskedPushMain: "push-main"}[of]
	for _, c := range Choices {
		if c.Flag == cmp.Or(flag, string(of)) {
			return c.Menu
		}
	}
	return ""
}

// Get says what it is set to.
func (c Choice) Get(s Settings) protocol.Permission { return *c.of(&s) }

// Set changes it, and refuses a value that it can't have.
func (c Choice) Set(s *Settings, value string) error {
	if !slices.Contains(c.Values, protocol.Permission(value)) {
		return fmt.Errorf("--%s can be %s", c.Flag, c.Words())
	}
	*c.of(s) = protocol.Permission(value)
	return nil
}

// Words are the values that the flag can have.
func (c Choice) Words() string {
	words := make([]string, len(c.Values))
	for i, v := range c.Values {
		words[i] = string(v)
	}
	return strings.Join(words, ", ")
}

// SetSandbox turns the sandbox on or off.
func (s *Settings) SetSandbox(value string) error {
	if value != string(protocol.SandboxOn) && value != string(protocol.SandboxOff) {
		return errors.New("--sandbox can be on, off")
	}
	s.Sandbox = protocol.Sandbox(value)
	return nil
}

// SetAgentLimit changes how many agents can be here at the same time.
func (s *Settings) SetAgentLimit(limit int) error {
	if limit < 1 || limit > protocol.MaxAgentLimit {
		return fmt.Errorf("the agent limit can be from 1 to %d", protocol.MaxAgentLimit)
	}
	s.AgentLimit = limit
	return nil
}

// AgentLimits are those that the question of the system offers: the usual ones and the present one.
func (s Settings) AgentLimits() []int {
	list := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 15, 20, 30, protocol.MaxAgentLimit}
	if !slices.Contains(list, s.AgentLimit) {
		list = append(list, s.AgentLimit)
		slices.Sort(list)
	}
	return list
}

// Defaults are the settings when nobody chose anything.
func Defaults() Settings {
	s := Settings{Version: version, Server: Server, Sandbox: protocol.SandboxOn, AgentLimit: usualAgents, Logins: []string{}, Products: []Product{},
		Earlier: []Earlier{}, People: []Own{}, Websites: slices.Clone(filter.Start)}
	for _, c := range Choices {
		*c.of(&s) = c.Default
	}
	return s
}

// AddWebsite puts what the person typed on the list, and gives it as it is there. Adding it again changes nothing.
func (s *Settings) AddWebsite(text string) (string, error) {
	entry, err := filter.Entry(text)
	if err != nil || slices.Contains(s.Websites, entry) {
		return entry, err
	}
	if len(s.Websites) == mostWebsites {
		return "", fmt.Errorf("there can't be more than %d websites", mostWebsites)
	}
	s.Websites = append(s.Websites, entry)
	return entry, nil
}

// RemoveWebsite takes one off the list.
func (s *Settings) RemoveWebsite(text string) (string, error) {
	entry, err := filter.Entry(text)
	if err != nil {
		return "", err
	}
	i := slices.Index(s.Websites, entry)
	if i < 0 {
		return "", fmt.Errorf("%s isn't on the list", entry)
	}
	s.Websites = slices.Delete(s.Websites, i, i+1)
	return entry, nil
}

func (s Settings) check() error {
	if s.Version != version {
		return fmt.Errorf("version is %d, and this version of Outpost knows %d", s.Version, version)
	}
	if err := CheckServer(s.Server); err != nil {
		return err
	}
	for _, c := range Choices {
		if !slices.Contains(c.Values, c.Get(s)) {
			return fmt.Errorf("%q has to be %s", c.Label, c.Words())
		}
	}
	if s.Sandbox != protocol.SandboxOn && s.Sandbox != protocol.SandboxOff {
		return errors.New("sandbox has to be on or off")
	}
	if s.Updates != "" && s.Updates != On && s.Updates != Off {
		return errors.New("updates has to be on or off")
	}
	if len(s.Websites) > mostWebsites {
		return errors.New("there are too many websites")
	}
	for _, w := range s.Websites {
		if entry, err := filter.Entry(w); err != nil {
			return err
		} else if entry != w {
			return fmt.Errorf("the website %q has to be written as %q", w, entry)
		}
	}
	if s.AgentLimit < 1 || s.AgentLimit > protocol.MaxAgentLimit {
		return fmt.Errorf("agentLimit has to be from 1 to %d", protocol.MaxAgentLimit)
	}
	if err := protocol.CheckPrompt(s.Prompt); err != nil {
		return err
	}
	if err := s.checkProducts(); err != nil {
		return err
	}
	if err := s.checkPeople(); err != nil {
		return err
	}
	return checkLogins(s.Logins)
}

// CheckServer refuses an address that would send the credential without encryption, except to this computer.
func CheckServer(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the server has to be an address such as " + Server)
	}
	here := u.Hostname() == "localhost"
	if ip := net.ParseIP(u.Hostname()); ip != nil {
		here = ip.IsLoopback()
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && here) {
		return errors.New("the server has to start with https://")
	}
	return nil
}
