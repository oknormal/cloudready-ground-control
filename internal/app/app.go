// Package app has the commands of Outpost.
package app

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/apps"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/background"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/journal"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/local"
	"github.com/oknormal/cloudready-outpost/internal/moves"
	"github.com/oknormal/cloudready-outpost/internal/newest"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
	"github.com/oknormal/cloudready-outpost/internal/view"
)

// App is Outpost with everything around it, so that tests can put something else there.
type App struct {
	Version string
	Out     io.Writer
	Store   settings.Store
	// Folder is where the command was typed.
	Folder  string
	Program string // the full path of this program
	// Updates is how it updates itself. Without it, it doesn't.
	Updates *Updates
	// Administrator says that the command was given with the rights of one. Then it does nothing.
	Administrator bool
	Desktop       ask.Person
	Terminal      ask.Terminal
	Runner        agents.Runner
	Service       background.Service
	// Apps is where people find Outpost to open its window. Without it, it isn't put there.
	Apps  apps.Place
	Icon  Icon
	Times link.Times
	// Together says which folders belong to one repository, for the folder of a product.
	Together func(ctx context.Context, folder, path string) ([]string, error)
	// Pick is the folder question of the system.
	Pick control.Picker
	// Open shows an address in the browser.
	Open func(address string) error
	// Newest gives the version of the latest release. Without it, "status" doesn't look for a newer one.
	Newest func(context.Context) (string, error)
	// Problems says what the sandbox needs on this computer and doesn't have. Without it, nothing is checked here.
	Problems func(context.Context) []sandbox.Problem
	// PageProblems is the same for the window in which agents show pages.
	PageProblems func() []sandbox.Problem
	// WindowProblems is the same for the window of Outpost itself.
	WindowProblems func() []sandbox.Problem
	// Tell shows something to a person who has no terminal.
	Tell func(title, text string) error
	// Repositories gives the repositories in a folder, as full paths, or why the folder can't be used. Without it, none are looked for.
	Repositories func(ctx context.Context, folder string) ([]string, error)
	// Terminals gives what finds agents in terminals that are connected to a CloudReady. Without it, none are found, and none can be ended.
	Terminals func(server string) control.Terminals
	// Machine is this computer, for what it has and how busy it is. Without it, CloudReady hears nothing about that.
	Machine control.Machine
	// Graphics says whether there is a graphics card, and whether the sandbox closes it. Without it, the setting for that isn't offered.
	Graphics func() (there, closes bool)
	// ChooseLimit is the question of the system for the agent limit. Without it, CloudReady can't open that here.
	ChooseLimit control.LimitPicker
}

// Icon is the one in the taskbar.
type Icon interface {
	// Show has it there until over is closed, and only returns then. It goes on without one where it can't be shown.
	Show(over <-chan struct{}, c *control.Control, quit func())
	// Missing says why there is none, or nothing when it is there.
	Missing() string
	// Front opens the window, or brings it to the front. token is what the desktop gave for that to the one that the person pressed. When the window can't
	// open, it says to them why.
	Front(token string) error
}

type command struct {
	name, about string
	do          func(App, context.Context, []string) error
}

func commands() []command {
	return []command{
		{"open", "Open the window of Outpost, and start Outpost when it isn't running", App.open},
		{"install", "Connect this computer to CloudReady. Copy the command with its key from there", App.install},
		{"connect", "Answer whether this computer is connected to a product, who can use it, and where its folder is", App.connect},
		{"folders", "Show the folder of each product, give them others, and move their projects there or back", App.folders},
		{"folder", "Change the folder of a product, such as: folder --product Shop ~/products/shop", App.folder},
		{"permissions", "Show what agents may do, or change it, such as: permissions --deploy ask. With --user, for the agents of one other person", App.permissions},
		{"limit", "Show how many agents run at a time, or change it, such as: limit 10", App.limit},
		{"prompt", "Show what Outpost tells every agent here first. Your part of it is changed in CloudReady", App.prompt},
		{"websites", "Show the websites for \"Only these websites\", or change them, such as: websites --add example.com", App.websites},
		{"logins", "Show the logins that agents may read for deploying, or change them, such as: logins --add ~/.aws", App.logins},
		{"approve", "Answer what waits for you: new chats, and what agents of others want to push or deploy", App.approve},
		{"status", "Show the connection, the agents and the settings", App.status},
		{"update", "Install a newer version now, or change whether Outpost does that by itself, such as: update --by-itself on", App.update},
		{"start", "Start Outpost in the background", App.start},
		{"stop", "Stop Outpost and its agents. It stays connected to your account", App.stop},
		{"login", "Log this computer in again, in your browser", App.login},
		{"logout", "Stop the agents and log this computer out. The folder and the permissions stay", App.logout},
		{"uninstall", "Disconnect this computer, and delete the settings and the log", App.uninstall},
		{"run", "Run Outpost in this terminal", App.run},
		{"version", "Show the version", func(a App, _ context.Context, _ []string) error { fmt.Fprintln(a.Out, a.Version); return nil }},
	}
}

// Do runs one command.
func (a App) Do(ctx context.Context, arguments []string) error {
	name, rest := "help", []string(nil)
	if len(arguments) > 0 {
		name, rest = arguments[0], arguments[1:]
	}
	if name == "help" || name == "-h" || name == "--help" {
		fmt.Fprint(a.Out, "Outpost starts agents on this computer for your chats in CloudReady.\n\n")
		for _, c := range commands() {
			fmt.Fprintf(a.Out, "  %-12s %s\n", c.name, c.about)
		}
		return nil
	}
	for _, c := range commands() {
		if c.name != name {
			continue
		}
		if name != "version" && a.Administrator {
			return errors.New("Outpost only runs as yourself, and not as an administrator or root")
		}
		if err := c.do(a, ctx, rest); !errors.Is(err, flag.ErrHelp) {
			return err
		}
		return nil
	}
	return fmt.Errorf("there is no command %q. Run \"outpost help\"", name)
}

// flags reads those of a command, and refuses everything else.
func (a App) flags(name string, arguments []string, define func(*flag.FlagSet)) (*flag.FlagSet, error) {
	set := flag.NewFlagSet(name, flag.ContinueOnError)
	set.SetOutput(a.Out)
	if define != nil {
		define(set)
	}
	if err := set.Parse(arguments); err != nil {
		return nil, err
	}
	if set.NArg() > 0 {
		return nil, fmt.Errorf("%q isn't a setting of %q", set.Arg(0), name)
	}
	return set, nil
}

// change is what one flag changes.
type change struct {
	flag, value string
	do          func(*settings.Settings) error
}

// choices adds the flags for the permissions and the sandbox. They only change what they are given for. When they are for one person, other values can be
// right, which SetFor knows.
func (a App) choices(set *flag.FlagSet, into *[]change, person bool) {
	for _, c := range settings.Choices {
		set.Func(c.Flag, fmt.Sprintf("%s: %s", c.Label, c.Words()), func(value string) error {
			*into = append(*into, change{c.Flag, value, func(s *settings.Settings) error { return c.Set(s, value) }})
			if person {
				return nil
			}
			if err := c.Set(&settings.Settings{}, value); err != nil || c.Flag != settings.GraphicsCard || value != string(protocol.Allow) {
				return err
			}
			return a.canOpenCard()
		})
	}
	set.Func("agent-limit", fmt.Sprintf("How many agents can run at a time, yours and those of others: 1 to %d", protocol.MaxAgentLimit), func(value string) error {
		limit, err := strconv.Atoi(value)
		if err != nil || limit < 1 || limit > protocol.MaxAgentLimit {
			return fmt.Errorf("it has to be a number from 1 to %d", protocol.MaxAgentLimit)
		}
		*into = append(*into, change{"agent-limit", value, func(s *settings.Settings) error { s.AgentLimit = limit; return nil }})
		return nil
	})
	set.Func("sandbox", "Keep agents in the folder of Outpost: on, off", func(value string) error {
		*into = append(*into, change{"sandbox", value, func(s *settings.Settings) error { return s.SetSandbox(value) }})
		return new(settings.Settings).SetSandbox(value)
	})
}

func each(s *settings.Settings, changes []change) error {
	for _, one := range changes {
		if err := one.do(s); err != nil {
			return err
		}
	}
	return nil
}

// canOpenCard says why the graphics card can't be opened to agents here, if it can't.
func (a App) canOpenCard() error {
	there, closes := false, false
	if a.Graphics != nil && !noSandbox() {
		there, closes = a.Graphics()
	}
	switch {
	case !there:
		return errors.New("no graphics card was found here")
	case !closes:
		return errors.New("the sandbox doesn't close the graphics card here, so there is nothing to allow")
	}
	return nil
}

// decide is choose for a question with two buttons.
func (a App) decide(ctx context.Context, q ask.Question) (bool, error) {
	answer, err := a.choose(ctx, q)
	return answer == ask.Yes, err
}

// choose asks on the desktop, or in the terminal when there is no desktop. Without an answer it never goes on.
func (a App) choose(ctx context.Context, q ask.Question) (ask.Answer, error) {
	ctx, done := context.WithTimeout(ctx, 10*time.Minute)
	defer done()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM) // so that no question stays that nobody waits for
	defer stop()
	fmt.Fprintf(a.Out, "Waiting for your answer, on your desktop or in this terminal: %s\n", q.Title)
	answer, err := ask.Either{a.Desktop, a.Terminal}.Ask(ctx, q)
	switch {
	case errors.Is(err, ask.ErrNobody):
		return ask.None, errors.New("this has to be confirmed by a person, and there is no desktop or terminal to ask in. Run the command yourself in a terminal")
	case err != nil:
		return ask.None, err
	case answer == ask.None:
		return ask.None, errors.New("nobody answered, so nothing was done")
	}
	return answer, nil
}

// ---- install

func (a App) install(ctx context.Context, arguments []string) error {
	var changes []change
	var key, server string
	wanted := a.Folder
	given, err := a.flags("install", arguments, func(set *flag.FlagSet) {
		set.Func("folder", "The folder of the product, such as ~/products/shop. Without it, the one you are in", func(path string) error {
			if path == "" {
				return errors.New("the path is missing")
			}
			wanted = settings.Typed(a.Folder, path)
			return nil
		})
		set.StringVar(&key, "key", "", "The key from CloudReady. It works once and for a short time")
		set.StringVar(&server, "server", settings.Server, "The address of CloudReady, for one of your own")
		set.Func("updates", "Whether Outpost updates itself while no agent works: on, off. Without it, you are asked", func(value string) error {
			changes = append(changes, change{"updates", value, func(s *settings.Settings) error { return s.SetUpdates(value) }})
			return new(settings.Settings).SetUpdates(value)
		})
		a.choices(set, &changes, false)
	})
	if err != nil {
		return err
	}
	limited := false
	given.Visit(func(f *flag.Flag) { limited = limited || f.Name == "agent-limit" })
	if key == "" {
		return errors.New("--key is missing. Copy the command from CloudReady")
	}
	if err := settings.CheckServer(server); err != nil {
		return err
	}
	place, err := a.where().At(ctx, settings.Settings{}, "", "", wanted, true)
	if err != nil {
		return err
	}
	folder := place.Path
	// Broken settings stop it here, before the key is used up.
	before, err := a.Store.Load()
	if err != nil && !errors.Is(err, settings.ErrNone) {
		return err
	}
	if credential, err := a.Store.Credential(); err != nil {
		return err
	} else if credential != "" {
		return errors.New("this computer is connected already. Run \"outpost folders\" to change a folder, or \"outpost permissions\" to change what agents may do")
	}
	client := link.NewClient(server, "", a.Version)
	fresh := settings.Defaults() // what isn't in the command gets its default
	// An agent can have run this, with something else than what the person chose
	if err := each(&fresh, changes); err != nil {
		return err
	}
	fresh.Logins, fresh.Prompt = before.Logins, before.Prompt // they are of the computer, not of an account
	if len(before.People) > 0 {                               // nobody gets more by this
		fresh.People = before.People
	}
	found, err := client.Look(ctx, key)
	if err != nil {
		return err
	}
	where := ""
	if server != settings.Server {
		where = " at " + server
	}
	q := ask.Question{Title: "Connect this computer?", Yes: "Connect", No: "Cancel"}
	text := fmt.Sprintf("The CloudReady account %s%s can then start agents here, with the permissions you chose. They can open everything in %s.",
		found.Account, where, settings.Show(folder))
	if p := found.Product; p != nil {
		q.Title, q.No = fmt.Sprintf("Connect this computer to %s?", p.Name), "Don’t connect"
		text = fmt.Sprintf("The CloudReady account %s%s can then start agents of the product %s here, with the permissions you chose. They can open everything in %s. No other product can be in it.",
			found.Account, where, p.Name, settings.Show(folder))
	}
	switch {
	case noSandbox():
		text += " There is no sandbox on this system, so they can open whatever you can."
	case fresh.Sandbox == protocol.SandboxOff:
		text += " These agents have no sandbox, so they can open whatever you can."
	}
	if fresh.NeedsLogins() && len(fresh.Logins) > 0 {
		text += fmt.Sprintf(" Logins that you opened for deploying stay open: %s.", shown(fresh.Logins))
	}
	if fresh.Prompt != "" {
		text += " Your starting prompt stays too, and everyone who can use this Outpost can read it in CloudReady."
	}
	switch fresh.Updates {
	case settings.On:
		text += " Outpost updates itself while no agent works."
	case settings.Off:
		text += " Outpost doesn’t update itself."
	}
	shares := found.Product != nil && found.Product.Others != protocol.Nobody
	if shares {
		text += "\n\n" + control.WhoElse(found.Product.Others, found.Product.People, fresh.Sandbox, noSandbox())
		if !noSandbox() {
			q.Other = "Only for me"
		}
	}
	q.Text = text
	answer, err := a.choose(ctx, q)
	if err != nil {
		return err
	}
	if answer == ask.No {
		return errors.New("cancelled. This computer isn't connected")
	}
	if fresh.Updates == "" && a.Updates != nil && update.Why(a.Version, a.installed()) == "" {
		if may, err := a.choose(ctx, update.MayIt); err == nil && may != ask.None { // or it is asked again when it runs
			fresh.Updates = settings.Off
			if may == ask.Yes {
				fresh.Updates = settings.On
			}
		}
	}
	if p := found.Product; p == nil {
		fresh.CommonFolder = folder // the first product gets it, or all of them with a CloudReady from before folders for products
	} else {
		one := fresh.Give(p.ID, p.Name, folder)
		if q.Other != "" && answer == ask.Yes {
			one.Others = protocol.Yes
		}
		one.Refused = shares && one.Others != protocol.Yes
	}

	if err := private.Folder(a.Store.Folder); err != nil {
		return err
	}
	credential := protocol.NewCredential()
	if err := client.Connect(ctx, protocol.Connect{Key: key, Credential: credential, Name: computer(), System: system()}); err != nil {
		return err
	}
	now, err := a.Store.Change(func(s *settings.Settings) error {
		fresh.Server, fresh.Account, fresh.Websites, fresh.Logins, fresh.Prompt = server, found.Account, s.Websites, s.Logins, s.Prompt
		if !limited {
			fresh.AgentLimit = s.AgentLimit
		}
		*s = fresh
		return nil
	})
	if err == nil {
		err = a.Store.LogIn(credential)
	}
	if err != nil { // nothing that CloudReady takes for connected stays behind
		link.NewClient(server, credential, a.Version).LogOut(ctx)
		return err
	}
	a.journal().Write("Connected to the account %s, with the folder %s", found.Account, settings.Show(folder))
	fmt.Fprintf(a.Out, "This computer is connected to CloudReady as %s.\nAgents work in %s. %s\n\n", found.Account, settings.Show(folder), place.Says)
	if len(now.Products) > 0 {
		fmt.Fprintf(a.Out, "%s\n\n", folderLine(now))
	}
	a.show(now)
	a.advise(now)
	if err := a.start(ctx, nil); err != nil {
		return err
	}
	a.lacking(ctx, now)
	return a.offer(ctx, now)
}

// programs are those that run outside of the sandbox, so none of them may be in the folder of the agents.
func (a App) programs() []string {
	found := []string{a.Program}
	if claude, err := exec.LookPath("claude"); err == nil {
		found = append(found, claude)
	}
	return found
}

func shown(paths []string) string {
	all := make([]string, len(paths))
	for i, path := range paths {
		all[i] = settings.Show(path)
	}
	return strings.Join(all, ", ")
}

// lacking says what has to be done before agents can start, because they never do without the sandbox that the settings ask for, and before they can
// show a page. It only says it, and installs nothing.
func (a App) lacking(ctx context.Context, s settings.Settings) {
	var problems, pages, window []sandbox.Problem
	if a.Problems != nil && s.Sandbox != protocol.SandboxOff {
		ctx, done := context.WithTimeout(ctx, time.Minute) // one try of the sandbox alone can take 40 s
		defer done()
		problems = a.Problems(ctx)
		if a.PageProblems != nil && (s.BrowserLocalhost == settings.OwnPorts || s.BrowserLocalhost == settings.AllPorts) {
			pages = a.PageProblems()
		}
	}
	if a.WindowProblems != nil {
		window = a.WindowProblems()
	}
	if len(problems)+len(pages)+len(window) == 0 {
		return
	}
	if noSandbox() {
		// There is no window for pages on such a computer either
		for _, p := range problems {
			fmt.Fprintf(a.Out, "\n%s. Agents start here without a sandbox.\n", p.What)
		}
		return
	}
	say := func(title string, list []sandbox.Problem) {
		if len(list) == 0 {
			return
		}
		fmt.Fprintln(a.Out, "\n"+title)
		for _, p := range list {
			fmt.Fprintf(a.Out, "\n- %s\n", p.What)
			if p.Fix != "" {
				fmt.Fprintf(a.Out, "  To fix it, run:\n\n%s\n", p.Fix)
			}
		}
	}
	say("No agent can start yet, because the sandbox doesn't work on this computer:", problems)
	say("Agents can't show you pages in a window yet:", pages)
	say("The window of Outpost can't open yet. Agents run all the same:", window)
	fmt.Fprintln(a.Out, "\nOutpost doesn't change the system by itself. To check again: outpost status")
}

// advise says what the settings don't prevent.
func (a App) advise(s settings.Settings) {
	fmt.Fprintln(a.Out)
	if s.Sandbox == protocol.SandboxOff || noSandbox() {
		fmt.Fprintln(a.Out, "Without the sandbox, an agent can open whatever you can, push to main with a script, and change these settings.")
		if !noSandbox() {
			fmt.Fprintln(a.Out, "Your agents are told that they can work and push in every project on this computer. What you allow counts there too.")
		}
	} else {
		fmt.Fprintln(a.Out, "The sandbox keeps commands in the folder. It catches mistakes and most tricks, but it isn't a guarantee.")
	}
	if s.Graphics == protocol.Allow && s.Sandbox == protocol.SandboxOn && !noSandbox() {
		fmt.Fprintln(a.Out, "What uses the graphics card can reach its driver, a large part of the system that the sandbox doesn't protect.")
	}
	switch s.Permissions.Internet {
	case protocol.Allow:
		fmt.Fprintln(a.Out, "The internet is open, so an agent could send away what is in the folder, including keys.")
	case protocol.Listed:
		if s.Sandbox == protocol.SandboxOff || noSandbox() {
			fmt.Fprintln(a.Out, "\"Only these websites\" is part of the sandbox. Without it, agents reach all of the internet.")
		} else {
			fmt.Fprintln(a.Out, "Agents only reach the websites on your list: outpost websites. Some of them take data, such as GitHub, so a script could still send\nsomething away there.")
		}
	}
	if !noSandbox() && s.NeedsLogins() && len(s.Logins) > 0 {
		if s.Permissions.Deploy == protocol.Allow {
			fmt.Fprintln(a.Out, "Every command of an agent can read the logins that you opened: outpost logins")
		} else {
			fmt.Fprintln(a.Out, "A deploy command that you allow can read the logins that you opened: outpost logins")
		}
	}
	fmt.Fprintln(a.Out, "Pushing to main and deploying are recognised by their commands, and a script can hide those. So protect the main branch on GitHub, and keep\ndeploy keys out of the folder.")
}

func (a App) journal() *journal.Journal { return journal.Open(a.Store.Log()) }

// noSandbox is for computers where Outpost has none: a Windows that is too old for it, and Windows Server. It only asks once, and not as
// this package starts, because the programs of the sandbox start it too.
var noSandbox = sync.OnceValue(func() bool { return !sandbox.Supported() })

func system() protocol.System {
	if runtime.GOOS == "darwin" {
		return protocol.MacOS
	}
	return protocol.System(runtime.GOOS)
}

func computer() string {
	name, _ := os.Hostname()
	if name = protocol.Line(strings.TrimSuffix(name, ".local"), 200); name == "" {
		return "computer"
	}
	return name
}

// client speaks as this computer.
func (a App) client() (settings.Settings, *link.Client, error) {
	now, err := a.Store.Load()
	if err != nil {
		return now, nil, err
	}
	credential, err := a.Store.Credential()
	if err == nil && credential == "" {
		err = errors.New("this computer isn't logged in. Run: outpost login")
	}
	return now, link.NewClient(now.Server, credential, a.Version), err
}

// poke tells Outpost, when it runs, that something is different. When it doesn't, the next start reads it anyway.
func (a App) poke() error {
	_, err := a.poked()
	return err
}

// poked is poke, and gives how all is then, or nil when Outpost doesn't run.
func (a App) poked() (*control.State, error) {
	said, err := local.Ask(a.Store.Socket(), local.Reload, "", false)
	if errors.Is(err, local.ErrNotRunning) {
		fmt.Fprintln(a.Out, "Outpost isn't running. Start it with: outpost start")
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &said.State, nil
}

// changed is poke after something was changed that agents keep, and says which of them still have what was before.
func (a App) changed() error {
	now, err := a.poked()
	if now == nil {
		return err
	}
	if !a.sayEarlier(*now) {
		fmt.Fprintln(a.Out, "\nThis counts for all agents.")
	}
	return nil
}

// sayEarlier says how to restart the agents that have earlier settings, when there are some.
func (a App) sayEarlier(s control.State) bool {
	r := view.Of(s).Settings.Restart
	if r == nil {
		return false
	}
	fmt.Fprintf(a.Out, "\n%s. %s\nRun: outpost permissions --restart\n", r.Title, r.Text)
	return true
}

// ---- permissions

func (a App) permissions(ctx context.Context, arguments []string) error {
	var changes []change
	var restart, users, asOthers *bool
	var user string
	person := slices.ContainsFunc(arguments, func(one string) bool {
		name, _, _ := strings.Cut(strings.TrimLeft(one, "-"), "=")
		return name == "user" && one != name
	})
	if _, err := a.flags("permissions", arguments, func(set *flag.FlagSet) {
		a.choices(set, &changes, person)
		set.StringVar(&user, "user", "", "Only for the agents of this other person, by the name or the id. Then --push-main and --deploy are runner, person or never, and what others can't have for themselves can't be changed")
		users = set.Bool("users", false, "Show who else can use this Outpost, and who has permissions of their own")
		asOthers = set.Bool("as-others", false, "With --user: the person has no permissions of their own any more")
		restart = set.Bool("restart", false, "Restart the agents that still have earlier settings. They pick up where they left off")
	}); err != nil {
		return err
	}
	switch {
	case *users && (person || *asOthers || *restart || len(changes) > 0):
		return errors.New("--users only shows who there is. It goes with nothing else")
	case *asOthers && (!person || len(changes) > 0):
		return errors.New("--as-others needs --user, and goes with no other change")
	case *users:
		return a.users()
	case person:
		return a.permissionsOf(user, changes, *asOthers, *restart)
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(changes) == 0 && *restart {
		return a.restart()
	}
	if len(changes) == 0 {
		a.show(now)
		if said, err := local.Ask(a.Store.Socket(), local.Look, "", false); err == nil {
			a.sayEarlier(said.State)
		}
		return nil
	}
	before := now
	if now, err = a.Store.Change(func(s *settings.Settings) error { return a.counts(*s, each(s, changes)) }); err != nil {
		return err
	}
	a.journal().Write("Changed the permissions: %s", strings.Join(arguments, " "))
	a.show(now)
	a.advise(now)
	a.lacking(ctx, now)
	if *restart {
		err = a.restart()
	} else {
		err = a.changed()
	}
	if err != nil {
		return err
	}
	if before.NeedsLogins() && before.Permissions.Deploy == now.Permissions.Deploy {
		return nil
	}
	return a.offer(ctx, now)
}

// counts says where permissions count, before they are saved: there are none for each product. It gives back what is wrong with them.
func (a App) counts(in settings.Settings, wrong error) error {
	if wrong != nil || len(in.Products) < 2 {
		return wrong
	}
	names := make([]string, len(in.Products))
	for i, p := range in.Products {
		names[i] = p.Name
	}
	fmt.Fprintf(a.Out, "This counts in all products that use this Outpost: %s\n\n", strings.Join(names, ", "))
	return nil
}

// restart starts the agents again that have earlier settings, and doesn't wait for them.
func (a App) restart() error {
	before, err := a.poked()
	if before == nil {
		return err
	}
	said, err := local.Ask(a.Store.Socket(), local.Restart, "", false)
	if err != nil {
		return err
	}
	if said.Failed != "" {
		return errors.New(said.Failed)
	}
	n := 0
	for _, one := range said.State.Agents {
		if one.Restarting {
			n++
		}
	}
	if n == 0 {
		fmt.Fprintln(a.Out, "\nAll agents have these settings.")
		return nil
	}
	fmt.Fprintf(a.Out, "\nRestarting %s, one after the other. To see how they are, run: outpost status\n", view.Number(n, "agent"))
	return nil
}

// ---- limit

func (a App) limit(_ context.Context, arguments []string) error {
	var wanted *string
	if len(arguments) > 0 && !strings.HasPrefix(arguments[0], "-") {
		wanted, arguments = &arguments[0], arguments[1:]
	}
	if _, err := a.flags("limit", arguments, nil); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if wanted != nil {
		limit, err := strconv.Atoi(*wanted)
		if err != nil {
			return fmt.Errorf("%q isn't a number. The agent limit can be from 1 to %d", *wanted, protocol.MaxAgentLimit)
		}
		if now, err = a.Store.Change(func(s *settings.Settings) error { return s.SetAgentLimit(limit) }); err != nil {
			return err
		}
		a.journal().Write("Changed the agent limit to %d", limit)
	}
	fmt.Fprintf(a.Out, "Agent limit: %d\n", now.AgentLimit)
	if wanted == nil {
		return nil
	}
	fmt.Fprintln(a.Out, "This counts at once. Agents that run aren't stopped: while there are more, no new one starts.")
	return a.poke()
}

// ---- websites

func (a App) websites(_ context.Context, arguments []string) error {
	var changes []change
	var said []string
	add := func(what string, do func(*settings.Settings, string) (string, error)) func(string) error {
		return func(text string) error {
			changes = append(changes, change{do: func(s *settings.Settings) error {
				entry, err := do(s, text)
				said = append(said, what+" "+entry)
				return err
			}})
			return nil
		}
	}
	if _, err := a.flags("websites", arguments, func(set *flag.FlagSet) {
		set.Func("add", "A website that agents may reach, such as example.com, or *.example.com for all below it", add("Added", (*settings.Settings).AddWebsite))
		set.Func("remove", "A website that they may not reach any more", add("Removed", (*settings.Settings).RemoveWebsite))
	}); err != nil {
		return err
	}
	now, err := a.Store.Load()
	if err != nil {
		return err
	}
	if len(changes) > 0 {
		if now, err = a.Store.Change(func(s *settings.Settings) error { return each(s, changes) }); err != nil {
			return err
		}
		for _, line := range said {
			a.journal().Write("%s, for the websites that agents may reach", line)
			fmt.Fprintf(a.Out, "%s. This counts at once, also for agents that run.\n", line)
		}
	} else {
		for _, w := range now.Websites {
			fmt.Fprintln(a.Out, w)
		}
	}
	if now.Permissions.Internet != protocol.Listed || now.Sandbox == protocol.SandboxOff || noSandbox() {
		fmt.Fprintln(a.Out, "\nThe list doesn't count now. It does with the sandbox on, and with: outpost permissions --internet listed")
	}
	return nil
}

func (a App) show(s settings.Settings) {
	line := func(label, value string) { fmt.Fprintf(a.Out, "  %-50s %s\n", label, value) }
	fmt.Fprintln(a.Out, "What agents may do:")
	for _, c := range settings.Choices {
		if !c.InSandbox() {
			if !noSandbox() {
				c = c.With(s.Sandbox)
			}
			line(c.Label, c.Word(c.Get(s)))
		}
	}
	line("Agents at a time, yours and those of others", fmt.Sprint(s.AgentLimit))
	fmt.Fprintln(a.Out, "Sandbox:")
	on := "On"
	if noSandbox() {
		on = "No sandbox on this system"
	} else if s.Sandbox == protocol.SandboxOff {
		on = "Off: they work in all of your projects, and the ones below don't count"
	}
	line("Keep agents in the folder of Outpost", on)
	for _, c := range settings.Choices {
		if c.InSandbox() && (c.Flag != settings.GraphicsCard || c.Get(s) == protocol.Allow || a.canOpenCard() == nil) {
			line(c.Label, c.Word(c.Get(s)))
		}
	}
}

// ---- approve

func (a App) approve(ctx context.Context, arguments []string) error {
	if _, err := a.flags("approve", arguments, nil); err != nil {
		return err
	}
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err != nil {
		return err
	}
	waiting := 0
	for _, one := range said.State.Agents {
		for _, y := range one.Yours {
			waiting++
			question, whole := y.Question()
			if !whole { // a terminal shows all of it, however long
				question.Text += "\n" + ask.Visible(y.Exact)
			}
			if err := a.answer(ctx, question, local.Answer, y.Request); err != nil {
				return err
			}
		}
		if one.State != protocol.Waiting {
			continue
		}
		waiting++
		question := control.StartQuestion(one.By, one.Product, one.Folder, one.Takes)
		if one.Name != "" {
			question.Text += fmt.Sprintf("\nThe chat is called %q.", one.Name)
		}
		if err := a.answer(ctx, question, local.Decide, one.Start); err != nil {
			return err
		}
	}
	if waiting == 0 {
		fmt.Fprintln(a.Out, "Nothing waits for you.")
	}
	return nil
}

// answer puts one question in the terminal, and tells Outpost what was said.
func (a App) answer(ctx context.Context, question ask.Question, do, about string) error {
	answer, err := a.Terminal.Ask(ctx, question)
	if errors.Is(err, ask.ErrNobody) {
		return errors.New("only a person can answer this. Run it yourself in a terminal")
	}
	if err != nil {
		return err
	}
	if answer == ask.None {
		return errors.New("not answered. The agent still waits")
	}
	done, err := local.Ask(a.Store.Socket(), do, about, answer == ask.Yes)
	if err != nil {
		return err
	}
	if !done.Done {
		fmt.Fprintln(a.Out, "That doesn't wait any more.")
	}
	return nil
}

// ---- status

func (a App) status(ctx context.Context, arguments []string) error {
	if _, err := a.flags("status", arguments, nil); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "Outpost %s\n", a.Version)
	defer a.sayNewer(a.lookForNewer(ctx))
	said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
	if err != nil && !errors.Is(err, local.ErrNotRunning) {
		return err
	}
	running := err == nil
	now, broken := a.Store.Load()
	if errors.Is(broken, settings.ErrNone) {
		fmt.Fprintln(a.Out, "Not set up on this computer. Copy the setup command in CloudReady.")
		return nil
	}
	credential, _ := a.Store.Credential()
	switch {
	case credential == "":
		fmt.Fprintln(a.Out, "Not logged in. Log in with: outpost login")
	case !running:
		fmt.Fprintln(a.Out, "Not running. Start it with: outpost start")
	default:
		fmt.Fprintln(a.Out, connection(said.State))
		if said.NoIcon != "" {
			fmt.Fprintf(a.Out, "No icon in the taskbar: %s\n", said.NoIcon)
		} else {
			fmt.Fprintln(a.Out, "The icon is in the taskbar")
		}
	}
	if broken != nil {
		return broken
	}
	if running {
		for _, j := range said.State.Open {
			if !j.Refused {
				q, _ := j.Question(now, noSandbox())
				fmt.Fprintf(a.Out, "\n%s Run: outpost connect\n", q.Title)
			}
		}
		fmt.Fprintf(a.Out, "\nAgents: %d of %d\n", len(said.State.Agents), said.State.Settings.AgentLimit)
		for _, one := range said.State.Agents {
			name := one.Name
			if one.By != "" {
				name = control.Whose(one.By)
			} else if name == "" {
				name = "New chat"
			}
			state := string(one.State)
			if one.State == protocol.Waiting {
				state = "waits for you. Run: outpost approve"
			} else if one.Restarting {
				state = "restarting"
			} else if len(one.Yours) > 0 {
				state = "asks you something. Run: outpost approve"
			} else if one.By != "" && (one.Asks > 0 || one.Needs != "" && one.Needs != protocol.UsageLimit) {
				state = "waits for an answer"
			} else if one.Asks > 0 || one.Needs == protocol.Safeguard {
				state = "asks you something in the chat"
			} else if one.Needs == protocol.UsageLimit {
				state = "reached the usage limit of Claude Code"
			} else if one.Needs != "" {
				state = "can't continue by itself. Look in the chat"
			}
			fmt.Fprintf(a.Out, "  %s, %s in %s: %s\n", name, one.Product, one.Folder, state)
		}
		for _, one := range view.Of(said.State).Needs {
			if one.Lost {
				fmt.Fprintf(a.Out, "  %s, %s: %s\n", one.Name, one.Product, one.Doing.Text)
			}
		}
		a.sayEarlier(said.State)
		if is := said.State.Update; is.Kind != "" {
			line := "\n" + strings.TrimSuffix(view.UpdateText(is), ".") + "."
			if is.Latest != "" && is.Kind != update.Cannot {
				line += " To update now, run: outpost update"
			}
			fmt.Fprintln(a.Out, line)
		}
	}
	fmt.Fprintf(a.Out, "\n%s\n\n", folderLine(now))
	a.show(now)
	fmt.Fprintf(a.Out, "\nSettings: %s\nLog:      %s\n", a.Store.File(), a.Store.Log())
	a.lacking(ctx, now)
	return nil
}

// lookForNewer asks for a newer version while "status" says the rest. What it gives is empty when there is none, or when that can't be seen,
// such as without a connection.
func (a App) lookForNewer(ctx context.Context) <-chan string {
	found := make(chan string, 1)
	if a.Newest == nil || newest.FromSource(a.Version) {
		found <- ""
		return found
	}
	go func() {
		latest, err := a.Newest(ctx)
		if err != nil || !newest.Newer(latest, a.Version) {
			latest = ""
		}
		found <- latest
	}()
	return found
}

func (a App) sayNewer(found <-chan string) {
	if latest := <-found; latest != "" {
		fmt.Fprintf(a.Out, "\nThere is a newer version: %s. See %s/tag/v%s\n", latest, newest.Releases, latest)
	}
}

func connection(s control.State) string {
	switch s.Link.State {
	case link.Connected:
		return "Connected to CloudReady as " + s.Settings.Account
	case link.Connecting:
		return "Connecting"
	case link.LoggedOut:
		return "Not logged in"
	case link.TooOld:
		return "Not connected: " + s.Link.Why
	}
	return "Not connected, trying again: " + s.Link.Why
}

// ---- start, run and stop

func (a App) start(ctx context.Context, arguments []string) error {
	if _, err := a.flags("start", arguments, nil); err != nil {
		return err
	}
	if _, err := a.Store.Load(); err != nil {
		return err
	}
	if a.Apps != nil {
		if err := a.Apps.Add(a.Program); err != nil { // it runs all the same
			fmt.Fprintf(a.Out, "\nOutpost couldn't be put among your apps: %v\n", err)
		}
	}
	if _, err := local.Ask(a.Store.Socket(), local.Reload, "", false); errors.Is(err, local.ErrNotRunning) {
		err := a.Service.Install(a.Program)
		if errors.Is(err, background.ErrOnlyNow) {
			fmt.Fprintf(a.Out, "\nOutpost was started, but %v.\nAfter a restart, run: outpost start\n", err)
		} else if err != nil {
			return fmt.Errorf("Outpost couldn't be started: %w", err)
		}
	}
	// Whether it works is said here, and not only in a log.
	for end := time.Now().Add(10 * time.Second); ; {
		said, err := local.Ask(a.Store.Socket(), local.Look, "", false)
		if err == nil && said.State.Link.State != link.Connecting {
			fmt.Fprintf(a.Out, "\nOutpost runs. %s.\n", connection(said.State))
			return nil
		}
		if time.Now().After(end) {
			if err != nil {
				return fmt.Errorf("Outpost didn't start. The log may say why: %s", a.Store.Log())
			}
			fmt.Fprintln(a.Out, "\nOutpost runs, and is still connecting. See: outpost status")
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second / 5):
		}
	}
}

// open is what the entry among the apps does. All that it says to the one that runs is to open its window.
func (a App) open(ctx context.Context, arguments []string) error {
	if _, err := a.flags("open", arguments, nil); err != nil {
		return err
	}
	err := a.front(ctx)
	if err != nil && a.Tell != nil { // whoever pressed the entry sees no terminal
		a.Tell("Outpost can’t open", err.Error())
	}
	return err
}

func (a App) front(ctx context.Context) error {
	token := cmp.Or(os.Getenv("XDG_ACTIVATION_TOKEN"), os.Getenv("DESKTOP_STARTUP_ID"))
	started := false
	for end := time.Now().Add(20 * time.Second); ; {
		err := local.ToFront(a.Store.Socket(), token)
		if !errors.Is(err, local.ErrNotRunning) {
			return err
		}
		if time.Now().After(end) {
			return fmt.Errorf("Outpost didn’t start. The log may say why: %s", settings.Show(a.Store.Log()))
		}
		if !started && !a.running() {
			if _, err := a.Store.Load(); errors.Is(err, settings.ErrNone) {
				return errors.New("Outpost isn’t set up on this computer. Copy the setup command in CloudReady, under Outposts")
			}
			if err := a.Service.Install(a.Program); err != nil && !errors.Is(err, background.ErrOnlyNow) {
				return fmt.Errorf("Outpost couldn’t be started: %w", err)
			}
			started = true
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second / 10):
		}
	}
}

// running says whether there is one, also while it is still starting or stopping its agents.
func (a App) running() bool {
	unlock, err := private.TryLock(a.Store.Running())
	if err == nil {
		unlock()
	}
	return errors.Is(err, private.ErrLocked)
}

func (a App) run(ctx context.Context, arguments []string) error {
	if _, err := a.flags("run", arguments, nil); err != nil {
		return err
	}
	if _, err := a.Store.Load(); err != nil { // before the folder is made
		if !errors.Is(err, settings.ErrNone) {
			a.journal().Write("%v", err)
		}
		return err
	}
	if err := private.Folder(a.Store.Folder); err != nil {
		return err
	}
	if a.tries() && a.free() {
		return code(a.keeper().Keep(ctx))
	}
	unlock, err := private.TryLock(a.Store.Running())
	if errors.Is(err, private.ErrLocked) {
		return errors.New("Outpost runs already")
	}
	if err != nil {
		return err
	}
	unlock = sync.OnceFunc(unlock)
	defer unlock()
	var c *control.Control
	var updater *update.Updater
	press := func(agreed bool) { updater.Press(agreed) }
	if a.Updates == nil {
		press = nil
	} else if !a.Updates.Kept {
		update.Clean(a.installed(), a.Store.Update())
	}
	show := func(protocol.Shown) { // the agent limit is all that there is
		if a.ChooseLimit != nil {
			go c.ChooseLimit(a.ChooseLimit)
		}
	}
	c, err = control.New(control.Config{
		Version: a.Version, Computer: computer(), System: system(), NoSandbox: noSandbox(), Store: a.Store, Journal: a.journal(), Runner: a.Runner,
		Desktop: a.Desktop, Times: a.Times, Programs: a.programs(), Repositories: a.Repositories, Terminals: a.Terminals, Machine: a.Machine, Open: a.Open,
		Together: a.Together, Pick: a.Pick, Show: show, Graphics: a.Graphics, Update: press,
	})
	if err != nil {
		return err
	}
	before := ctx
	ctx, quit := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer quit()
	newer := false // it ends to go on as a new version
	if a.Updates != nil {
		updater = a.updater(c, func() { newer = true; quit() })
	}
	if err := local.Serve(ctx, a.Store.Socket(), local.Running{Control: c, NoIcon: a.Icon.Missing, Front: a.Icon.Front, Quit: quit}); err != nil {
		return fmt.Errorf("other commands couldn't reach Outpost: %w", err)
	}
	over := make(chan struct{})
	var updating sync.WaitGroup
	if updater != nil {
		updating.Go(func() { updater.Run(ctx) })
	}
	go func() {
		defer close(over)
		c.Run(ctx)
		updating.Wait()
	}()
	a.Icon.Show(over, c, quit)
	<-over
	if newer {
		unlock()
		return a.again(before)
	}
	return nil
}

func (a App) stop(ctx context.Context, arguments []string) error {
	if _, err := a.flags("stop", arguments, nil); err != nil {
		return err
	}
	was, err := a.end(ctx)
	if err != nil {
		return err
	}
	if was {
		fmt.Fprintln(a.Out, "Outpost and its agents stopped. Start it again with: outpost start")
	} else {
		fmt.Fprintln(a.Out, "Outpost isn't running.")
	}
	return nil
}

// end stops the one that runs, and waits until it is gone. It says whether there was one.
func (a App) end(ctx context.Context) (bool, error) {
	if _, err := os.Stat(a.Store.Folder); err != nil {
		return false, nil
	}
	_, err := local.Ask(a.Store.Socket(), local.Quit, "", false)
	if err != nil && !errors.Is(err, local.ErrNotRunning) {
		return false, err
	}
	was := err == nil // it can be gone before the first look at the lock
	if was {
		fmt.Fprintln(a.Out, "Stopping…")
	}
	for end := time.Now().Add(30 * time.Second); ; {
		unlock, err := private.TryLock(a.Store.Running())
		if err == nil {
			unlock()
			return was, nil
		}
		if !errors.Is(err, private.ErrLocked) {
			return was, err
		}
		was = true
		if time.Now().After(end) {
			return was, errors.New("Outpost is still stopping its agents. Try again in a moment")
		}
		select {
		case <-ctx.Done():
			return was, ctx.Err()
		case <-time.After(time.Second / 10):
		}
	}
}

// ---- uninstall

func (a App) uninstall(ctx context.Context, arguments []string) error {
	if _, err := a.flags("uninstall", arguments, nil); err != nil {
		return err
	}
	if _, err := a.end(ctx); err != nil {
		return err
	}
	if half, err := (moves.Journal{File: a.Store.Moves()}).Unfinished(); err == nil && half != nil { // only that file knows how to bring it together
		return errors.New("some projects were only partly moved. Run \"outpost start\" and then \"outpost folders\" to finish that first")
	}
	if err := a.Service.Remove(); err != nil {
		return err
	}
	if a.Apps != nil {
		if err := a.Apps.Remove(); err != nil {
			return err
		}
	}
	// Broken settings or no connection must not keep anyone from uninstalling. Then the person ends the login in CloudReady.
	ended := true
	if credential, err := a.Store.Credential(); err != nil || credential != "" {
		_, client, err := a.client()
		if err == nil {
			err = client.LogOut(ctx)
		}
		ended = err == nil
	}
	if err := a.Store.Remove(); err != nil {
		return err
	}
	fmt.Fprintln(a.Out, "The settings, the login and the log of Outpost are deleted from this computer.")
	if !ended {
		fmt.Fprintln(a.Out, "CloudReady couldn't be told. Press \"Disconnect\" at this computer in your account settings too.")
	}
	fmt.Fprintf(a.Out, "The last thing that is left is the program itself: %s\n", a.Program)
	return nil
}
