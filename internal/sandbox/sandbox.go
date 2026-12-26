// Package sandbox keeps an agent, and each command that it runs, in one folder, with all of the person's projects in it.
//
// It is made with what the system has: bubblewrap and pasta on Linux, Seatbelt on macOS, and the process
// security environments of Windows 11. Elsewhere there is none, and New
// returns ErrNone. Nothing in it is only for one agent: what differs comes in through Config.
//
// It catches mistakes and most tricks. It isn't a guarantee: it shares the kernel with the computer. README.md says what holds.
//
//	func main() { sandbox.Hook(); … }        // first of all: the program is also the part that runs inside
//
//	box, err := sandbox.New(config)          // errors.Is(err, sandbox.ErrNone): there is no sandbox on this system
//	defer box.Close()
//	cmd := box.Agent("claude", "-p", …)      // set Stdin, Stdout and Stderr, and add to Env
//	cmd.Env = append(cmd.Env, "CLAUDE_CODE_SHELL_PREFIX="+box.Prefix())
//	err = box.Start(cmd)                     // checks the sandbox first. If it doesn't hold, the agent isn't started
//	err = cmd.Wait()
package sandbox

import (
	"context"
	"errors"
	"net"
	"os/exec"

	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
)

// ErrNone says that this system has no sandbox. The caller has to say so to the person.
var ErrNone = errors.New("this system has no sandbox")

// ErrPortTaken says that another program took a port of the agent in the moment when it started. A new box gets others.
var ErrPortTaken = errors.New("another program took a port of the agent, so the agent wasn't started")

// Internet says what the commands of an agent can reach. The agent itself has the internet, because it needs its model, unless Config.Own is set.
type Internet int

const (
	// Never is the zero value, so that a forgotten setting doesn't open anything.
	Never Internet = iota
	Allow
	// Listed is only what Config.Way lets through
	Listed
)

// Way is a way out of a box, such as a filter.Filter: a proxy for HTTP and HTTPS. It answers on the listener until that is closed.
type Way interface {
	Serve(net.Listener) error
}

// Config says what is open. All paths are full paths and have to exist, except Protect. The rest is closed.
type Config struct {
	Dir    string             // A folder for this agent alone, such as one in ~/.local/state/cloudready-outpost. It is emptied at New, which makes "agent" in it for files that only the agent reads
	Folder string             // All that the agent can open
	Start  string             // Where it starts, in Folder. Without it, that is Folder itself
	Found  repositories.Found // What repositories.Find gave for Folder. Without it, New looks by itself
	Internet
	Ports int // How many ports the agent gets for pages that the person looks at. See Box.Ports
	// Local is a port of this computer that the agent and its commands reach, with Allow on Linux. Only for a CloudReady of the person's own. Nothing else
	// on this computer is open to them. On Windows, New returns an error for it.
	Local int

	// With Listed, both are needed. HTTPS_PROXY and so on lead to them, and what ignores those has no network. Own can be used with Never too
	Way Way `json:"-"` // For commands
	Own Way `json:"-"` // For the agent itself, which has no other network then. On a Mac only its variables lead there

	Agent     []string // Only for the agent and never for its commands: its login and settings. It can write there
	AgentRead []string // The same, for reading only, such as the file with the key of its chat
	AgentEnv  []string // NAME=value, only for the agent

	Programs []string // Outside of the usual folders of the system, for reading. See Programs
	Env      []string // NAME=value, for the agent and its commands. Without it, only names such as PATH and LANG are passed on
	Protect  []string // In Folder and in each project, what nobody may change because it runs outside of the sandbox later, such as ".mcp.json"

	Open Extra // What the person opened for every command of this agent, such as a login for deploying
	Once Extra // The same, but only for a command that Box.Once was called for
	// Closed is checked at each start, besides the home folder, such as other products that are elsewhere
	Closed []string

	// Graphics opens the graphics card, as far as rendering and computing need it. The driver behind it is a large part of the kernel, and what is in the
	// sandbox can then talk to it. See Graphics for where this changes something
	Graphics bool

	// Docker gives commands a Docker of their own, on Linux. Without it, they have none
	Docker *Docker

	Helper string // This program, unless a test sets it
}

// Docker is what commands need for the command `docker`. See the package docker.
type Docker struct {
	Programs string      // The folder with its programs, for reading. It can be empty: they are fetched when a command needs them
	Images   string      // The folder that keeps the images, for writing. Commands of Box.Lend can only read it
	Fetch    Way         `json:"-"` // Answers a command that needs the programs
	Push     docker.Push // Whether images can be pushed. A command of Box.Lend was allowed to, because the person was asked about it
}

// Extra is something that is closed otherwise.
type Extra struct {
	Read, Write []string // Full paths
	Env         []string // NAME=value
}

// Box is the sandbox of one agent. A native one for Windows can be another implementation of it.
type Box interface {
	// Agent is the command that starts the agent in the box. On Linux it can't be a script for a shell: that would run as a command. Its streams are for the caller to set, and Env can be added to.
	Agent(argv ...string) *exec.Cmd
	// Start checks that the box holds, and only then starts the agent. All of it ends when the caller does.
	// After it, cmd.Wait works as usual, and cmd.Process.Kill ends the agent with everything that it started.
	Start(cmd *exec.Cmd) error
	// Prefix is a program that the agent has to put before each command. With one argument that is text for bash, with more it
	// is a program and its arguments. On Linux and Windows it is only needed for what the agent starts without a shell: shells and git
	// are in the box of the commands anyway. On a Mac all depends on it. On Windows it doesn't work in a command.
	Prefix() string
	// Once is for one command that the person allowed, and gives the text that the agent has to run in its place.
	// Exactly that command then runs once with Config.Once open, whatever the agent does with the text.
	Once(command string) (string, error)
	// Lend is for one command that the person allowed to read a login, and gives the text that the agent has to run in its place, within a minute.
	// Exactly that command then runs once, in that folder, in a sandbox of its own that has these files and folders for reading. Neither the agent nor
	// anything else that it runs can open them, and all that the command started ends with it, before the login is closed again. Its
	// home folder is empty but for the login, and it gets no input.
	Lend(command, folder string, read []string) (string, error)
	// Commands counts what went into the box of the commands. If an agent ran one and this didn't grow, it went past it: stop it.
	Commands() int
	// Ports are those of the agent, for pages that the person looks at. No other agent has them. With Allow they are open on 127.0.0.1 of this
	// computer. Otherwise only Dial reaches them on Linux, and Windows has none. On a Mac, ports can't be closed.
	Ports() []int
	// Dial connects to one of Ports, and to nothing else.
	Dial(ctx context.Context, port int) (net.Conn, error)
	// Appeared lists files that run something outside of the sandbox and were not there at New, or were replaced since where that leaves a moment
	// without protection. The person should hear about them.
	Appeared() []string
	Limits() Limits
	// Close kills what still runs and removes Dir.
	Close() error
}

// Limits is what the person has to be told, because it differs between systems.
type Limits struct {
	AgentOutside bool // Only the commands are in the sandbox. The agent itself, with its file tools, isn't
	// Address is where Ports are open on this computer, when that isn't 127.0.0.1
	Address       string
	ServersOpen   bool // Commands reach other servers of this computer, and its browser reaches those of the agent
	ServersShared bool // Other devices on the local network reach a server of the agent that listens on all addresses
}

// LimitsHere are those of every Box on this system.
func LimitsHere() Limits { return new(box).Limits() }

// Problem is something that has to be done before a sandbox works here.
type Problem struct {
	What string // Such as "pasta is missing"
	Fix  string // The command for this distribution, or "" when we don't know one
}
