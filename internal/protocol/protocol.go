// Package protocol has the messages between Outpost and CloudReady. PROTOCOL.md says what each of them means and how they are sent.
//
// It is the list of all that CloudReady can ask of this computer. Whatever isn't in here is refused: a message that nobody knows, a field too many, a
// field that is missing, and a value that doesn't fit. No message to an Outpost has a command, a path or a permission, and none changes a setting. The
// prompt in a Start is text for one agent, as its first message is: it informs the agent and allows it nothing.
package protocol

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Version is the number of the protocol. Every change of a message is a new number. With a CloudReady that doesn't know this one, Outpost still speaks
// those before it, down to Oldest.
const (
	Version  = 7 // older.go has what is different before that
	Updating = 7 // Update is new
	Telling  = 6 // what this computer has and how busy it is, permissions for each person, and a prompt that CloudReady keeps
	Sharing  = 5 // a folder for each product, and agents of others
	Waking   = 4 // Interrupt, Notify and Wake are new
	Needing  = 3 // Needs, Blocked and Choose are new
	Oldest   = 2
)

// The most bytes that one message can have.
const (
	MaxFromServer   = 64 << 10
	MaxFromComputer = 128 << 10
)

// MaxExact is how many characters of a command or a file name can be shown to the person. What is longer is never cut: Outpost refuses it
// without asking, because nobody can allow what they don't see.
const MaxExact = 16_000

// MaxAsks is how many things one agent can ask the person at once. CloudReady takes no more than that.
const MaxAsks = 20

const (
	maxName    = 200
	maxAccount = 320
	maxFolder  = 400
	maxVersion = 40
	maxAgents  = 100
	// MaxProducts is how many products one computer can have.
	MaxProducts = 50
	// MaxAgentLimit is the highest number of agents that someone can allow at a time.
	MaxAgentLimit = 50
	// MaxPrompt is how many characters the starting prompt can have. What is longer is refused, and never cut.
	MaxPrompt = 4_000
	maxPeople = 100_000
	// MaxUsers is how many people CloudReady names for a product, and MaxPeople how many of them can have permissions of their own here.
	MaxUsers  = 200
	MaxPeople = 200
	// MaxGraphics and MaxPartName are for Computer.
	MaxGraphics = 8
	MaxPartName = 100
	maxCores    = 10_000
	maxWebsites = 100_000
	MaxBytes    = 1<<53 - 1 // what a number in JavaScript can count
	// MaxLogins and MaxLogin are for AskPerson.Logins.
	MaxLogins = 10
	MaxLogin  = 40
	// MaxWhy, MaxFound and MaxPart are for AskPerson.Why.
	MaxWhy   = 6
	MaxFound = 3
	MaxPart  = 100
	// MaxTerminals is how many agents in terminals CloudReady is told of.
	MaxTerminals = 100
	maxLasts     = 60 * 60 * 1000
)

// FromServer is a message that CloudReady sends.
type FromServer interface {
	Message
	fromServer()
}

// FromComputer is a message that Outpost sends.
type FromComputer interface {
	Message
	fromComputer()
}

// Message is any of them.
type Message interface {
	kind() string
	check() error
}

// ---- From CloudReady

// Connected is the first message on a connection. Connection goes in the address that Outpost sends its own messages to.
type Connected struct {
	Connection string `json:"connection"`
	// What the computer is called in CloudReady. This and Runner are empty before Sharing.
	Name string `json:"name"`
	// Runner is the id of the person who runs this computer.
	Runner string `json:"runner"`
	// PromptKept says that CloudReady keeps the starting prompt of this computer, also when that is empty. So Outpost deletes the one that it kept itself
	// before Telling. Not there before Telling.
	PromptKept bool `json:"promptKept"`
}

// Products are all that this computer is connected to, after each Connected and each time that it changes. That one is in here opens nothing: the person
// at this computer has to agree to a new one, and to agents of others.
type Products struct {
	Products []ForProduct `json:"products"`
}

type ForProduct struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Others says who else should be able to use it, as far as the runner chose that in CloudReady.
	Others Wanted `json:"others"`
	// People is how many that are now, without the runner. It is only for the question.
	People int `json:"people"`
	// Work says whether CloudReady starts new agents of it here. It is only shown: CloudReady is what holds them back. Before Telling it is Open.
	Work Work `json:"work"`
	// Users are who these people are. With very many it isn't all of them. Before Telling there are none.
	Users []Person `json:"users"`
}

type Work string

const (
	Open Work = "open"
	// Paused: those that are here go on, and no new one starts.
	Paused Work = "paused"
	// Halted: those that were here were stopped too.
	Halted Work = "stopped"
)

type Wanted string

const (
	Nobody Wanted = "none"
	// Some are single people.
	Some Wanted = "people"
	// Everyone who can edit the product, also who joins later.
	Everyone Wanted = "everyone"
)

// Called says that the computer has another name in CloudReady now.
type Called struct {
	Name string `json:"name"`
}

// Show opens a setting in Outpost, for the person to change it there. It changes nothing. Only a CloudReady before Telling asks for it.
type Show struct {
	What Shown `json:"what"`
}

type Shown string

// AgentLimit is the only one that there is.
const AgentLimit Shown = "agent-limit"

// Start asks for an agent for a chat. The same Start can arrive twice and starts one agent.
type Start struct {
	Start string `json:"start"`
	// For an agent of someone else it is an id that was made for this start alone.
	Chat string `json:"chat"`
	// What the person sees in the menu. Empty while nothing was said in the chat, and always for an agent of someone else.
	Name    string  `json:"name"`
	Product Product `json:"product"`
	// Connects one agent to the chat, once.
	Key string `json:"key"`
	// Milliseconds from now until the key stops working.
	Lasts int `json:"lasts"`
	// Takes is the agent in a terminal that this one takes over from: one of those that this computer named in Terminals. Empty for none.
	Takes string `json:"takes"`
	// By is the person of the chat, and Own says that they run this computer. Don't believe Own: compare By with the runner that is known here. Before
	// Sharing, By is empty and Own is true, because there are only agents of the runner.
	By  Person `json:"by"`
	Own bool   `json:"own"`
	// Prompt is what who runs this computer wrote in CloudReady for all agents here, those of others too, such as what it has. Empty for none. Outpost gives
	// it to this agent, and never saves or logs it. Before Telling there is none: Outpost has its own then.
	Prompt string `json:"prompt"`
}

type Person struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Product says which one, and what to call it. Where on this computer its project is, only the computer knows.
type Product struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Key is a new key for an agent that is here already. It only comes after a NewKey.
type Key struct {
	Start string `json:"start"`
	Key   string `json:"key"`
	Lasts int    `json:"lasts"`
}

// Name says that the chat is called something else now.
type Name struct {
	Start string `json:"start"`
	Name  string `json:"name"`
}

// Stop ends the agent.
type Stop struct {
	Start string `json:"start"`
}

// Interrupt says that the person sent the agent a message to read now, while it does something else. The message isn't in it: the agent gets that from
// its chat.
type Interrupt struct {
	Start string `json:"start"`
}

// Notify says that the person sent the agent any other message, while it does something else. It stops nothing, and the message isn't in it either.
type Notify struct {
	Start string `json:"start"`
}

// End ends the program in a terminal that the agent of this start took over from. It can't name another one.
type End struct {
	Start string `json:"start"`
}

// Answer is what the person said to an Ask. It counts for that one request, once.
type Answer struct {
	Request string `json:"request"`
	Allow   bool   `json:"allow"`
}

// Choose is what the person chose for a Needs that is a Safeguard. It counts for that one, once.
type Choose struct {
	Request string `json:"request"`
	Choice  Choice `json:"choice"`
}

type Choice string

const (
	// SwitchModel has the message done by the other model that Claude Code offers.
	SwitchModel Choice = "switch-model"
	// KeepModel leaves the message undone. The person can write another one.
	KeepModel Choice = "keep-model"
)

// ---- From this computer

// Hello opens a connection, and says all that CloudReady knows about this computer.
type Hello struct {
	Protocol int `json:"protocol"`
	// The version of Outpost.
	Version string `json:"version"`
	Name    string `json:"name"`
	System  System `json:"system"`
	// Products are those that the person at this computer agreed to.
	Products    []ToldProduct `json:"products"`
	Permissions Permissions   `json:"permissions"`
	OthersMay   OthersMay     `json:"othersMay"`
	Sandbox     Sandbox       `json:"sandbox"`
	// How many agents can be there at a time.
	AgentLimit int `json:"agentLimit"`
	// Prompt is the one that Outpost keeps itself. From Telling on it is only there while Outpost still has one from before, and never empty. CloudReady
	// takes it when it keeps none. See Connected.PromptKept.
	Prompt string `json:"prompt,omitzero"`
	// The agents that are here, and those that ended without CloudReady having heard it.
	Agents []AgentState `json:"agents"`
	// See Terminals.
	Terminals []string `json:"terminals"`
	// This and all below aren't there before Telling.
	Computer Computer `json:"computer"`
	// Websites is how many are on the list for Listed. Which those are stays on this computer.
	Websites int `json:"websites"`
	// GraphicsForAgents says that agents here can use the graphics card.
	GraphicsForAgents bool `json:"graphicsForAgents"`
	// People are those who have permissions of their own here. All others have what someone new has.
	People []PersonMay `json:"people"`
	// Folder is the one that all agents work in, as the person sees it. Only a CloudReady before Sharing gets it, in place of Products, OthersMay,
	// AgentLimit and Prompt.
	Folder string `json:"-"`
}

// Computer is what this computer has. A text is empty and a number 0 where that can't be found out.
type Computer struct {
	// System is its name and version, such as "Ubuntu 24.04".
	System string `json:"system"`
	// CPU is the name of the processor, such as "Ryzen 9 7950X".
	CPU   string `json:"cpu"`
	Cores int    `json:"cores"`
	// Both in bytes. Storage is that of the disk with the folders of the products.
	Memory   int64      `json:"memory"`
	Storage  int64      `json:"storage"`
	Graphics []Graphics `json:"graphics"`
	// Docker and Browser say that agents can use one.
	Docker  bool `json:"docker"`
	Browser bool `json:"browser"`
}

// Graphics is a graphics card.
type Graphics struct {
	Name   string `json:"name"`
	Memory int64  `json:"memory"`
}

// PersonMay is what the agents of one other person may do here. It is what counts, so never more than the runner allows their own agents.
type PersonMay struct {
	ID          string     `json:"id"`
	NewChat     Permission `json:"newChat"`
	Edit        Permission `json:"edit"`
	Commands    Permission `json:"commands"`
	Commit      Permission `json:"commit"`
	PullRequest Permission `json:"pullRequest"`
	PushMain    May        `json:"pushMain"`
	Deploy      May        `json:"deploy"`
}

// ToldProduct is what CloudReady hears about a product here.
type ToldProduct struct {
	Product string `json:"product"`
	// Where its agents work, as the person sees it, such as "~/products/shop". Empty while none is chosen.
	Folder string `json:"folder"`
	// Alone says that this folder is only for this product: no other one is in it, in a folder in it, or in one around it.
	Alone  bool   `json:"alone"`
	Others Agreed `json:"others"`
}

// Agreed is whether the person at this computer said yes to agents of others.
type Agreed string

const (
	Yes Agreed = "yes"
	No  Agreed = "no"
	// StillAsked is while the question is open.
	StillAsked Agreed = "asked"
)

// OthersMay is what happens when an agent of someone else wants to do that.
type OthersMay struct {
	PushMain May `json:"pushMain"`
	Deploy   May `json:"deploy"`
}

type May string

const (
	AskRunner May = "runner"
	AskThem   May = "person"
	NeverMay  May = "never"
)

// ProductsHere are the products in the Hello, each time that something about them changed.
type ProductsHere struct {
	Products []ToldProduct `json:"products"`
}

// Prompt is that of an Outpost, each time that it changes. Only a version before Telling has it. CloudReady shows it to those who can use the computer.
// Empty when there is none.
type Prompt struct {
	Prompt string `json:"prompt"`
}

// Usage is how busy this computer is: after each Connected, and then when something about it is quite different.
type Usage struct {
	// CPU is in percent of all cores together, the mean of the last minute.
	CPU int `json:"cpu"`
	// What is in use, in bytes. Storage is as in Computer.
	Memory  int64 `json:"memory"`
	Storage int64 `json:"storage"`
}

// Update is whether there is a newer version for this computer, and why it isn't installed: after each Connected, and each time that it changes. CloudReady
// changes nothing with it, and there is no message that asks for an update.
type Update struct {
	State UpdateState `json:"state"`
	// Latest is the newer version, and Since when it became available to this computer. Both are empty when there is none.
	Latest string `json:"latest"`
	Since  string `json:"since"`
}

type UpdateState string

const (
	UpToDate      UpdateState = "current"
	UpdateSoon    UpdateState = "soon"    // it is about to be fetched or installed
	UpdateWaits   UpdateState = "waiting" // it was fetched and checked, and only waits until no agent works
	UpdatesOff    UpdateState = "off"     // the person doesn't want it to update itself, or didn't say so yet
	UpdatesCannot UpdateState = "cannot"  // such as for a program that belongs to somebody else
	UpdateFailed  UpdateState = "failed"  // a check failed, or it didn't start here
)

// Leave says that the person at this computer doesn't want it connected to a product, or not any more.
type Leave struct {
	Product string `json:"product"`
}

// Permissions are what the person chose, only to show it. They change on this computer and nowhere else.
type Permissions struct {
	NewChat     Permission `json:"newChat"`
	Edit        Permission `json:"edit"`
	Commands    Permission `json:"commands"`
	Internet    Permission `json:"internet"`
	Commit      Permission `json:"commit"`
	PullRequest Permission `json:"pullRequest"`
	PushMain    Permission `json:"pushMain"`
	Deploy      Permission `json:"deploy"`
}

type Permission string

const (
	Allow Permission = "allow"
	Ask   Permission = "ask"
	Never Permission = "never"
	// Listed is only for the internet: "Only these websites". Which those are stays on this computer.
	Listed Permission = "listed"
)

type System string

const (
	Linux   System = "linux"
	MacOS   System = "macos"
	Windows System = "windows"
)

type Sandbox string

const (
	SandboxOn  Sandbox = "on"
	SandboxOff Sandbox = "off"
	// SandboxNone is for a system that has none.
	SandboxNone Sandbox = "none"
)

// Agent says how the agent of a Start is doing, each time that this changes.
type Agent AgentState

type AgentState struct {
	Start string `json:"start"`
	State State  `json:"state"`
	// Only with Failed, and always then.
	Reason Reason `json:"reason,omitzero"`
}

type State string

const (
	// Waiting for the person to approve the chat on the desktop.
	Waiting State = "waiting"
	// Starting: it was approved, or needs no approval.
	Starting State = "starting"
	Running  State = "running"
	// Declined on the desktop.
	Declined State = "declined"
	// Stopped by the person, by CloudReady, or by something that they changed. It doesn't start again by itself.
	Stopped State = "stopped"
	// CutOff: it was here when Outpost ended or crashed, and nobody had stopped it. CloudReady starts another one in its place once Outpost is back. Before
	// Sharing this is Stopped.
	CutOff State = "cut-off"
	// Failed: it couldn't start, or it broke.
	Failed State = "failed"
)

// Ends says that nothing comes after this state. Another agent for the chat takes a new Start.
func (s State) Ends() bool { return s == Declined || s == Stopped || s == CutOff || s == Failed }

type Reason string

const (
	NoFolder     Reason = "no-folder"     // no folder is chosen on this computer
	FolderGone   Reason = "folder-gone"   // one is chosen, but it isn't there any more
	NotInstalled Reason = "not-installed" // Claude Code isn't on this computer
	Outdated     Reason = "outdated"      // Claude Code is too old
	NotLoggedIn  Reason = "not-logged-in" // Claude Code isn't logged in
	NoSandbox    Reason = "no-sandbox"    // the sandbox is on and doesn't work
	TooMany      Reason = "too-many"      // as many agents run as the person allows
	NotShared    Reason = "not-shared"    // the person at this computer didn't agree to agents of others here
	Crashed      Reason = "crashed"       // it ended by itself, also after it was started again
	Other        Reason = "other"         // the log on this computer says more
)

// AskPerson is a request that somebody has to answer, for a permission that is set to Ask.
type AskPerson struct {
	Request string `json:"request"`
	Start   string `json:"start"`
	// The permission that is behind it.
	Permission Asked `json:"permission"`
	// The exact command, the file for Edit, or the name of the website for BrowserInternet. Never what the agent says about it.
	Exact string `json:"exact"`
	// Where it runs, as the person sees it.
	Folder string `json:"folder"`
	// To says who answers it. This and Logins aren't there before Sharing.
	To To `json:"to"`
	// Logins are of what the command could read the login here, such as "AWS". Never where they are.
	Logins []string `json:"logins"`
	// Why are the permissions that are set to Ask and that this needs, the one that matters most first. This isn't there before Sharing either.
	Why []Why `json:"why"`
}

// Why is one of the permissions that an AskPerson is asked for, and what set it off.
type Why struct {
	Permission Asked `json:"permission"`
	// Found are pieces of Exact, so that nothing is shown that isn't in there. Empty when it is all of it or a file, or when it can't be said.
	Found []string `json:"found"`
}

type To string

const (
	// ToPerson is the person of the chat.
	ToPerson To = "person"
	// ToRunner is the person who runs this computer.
	ToRunner To = "runner"
)

// Answered says that the runner answered an AskPerson in Outpost itself.
type Answered struct {
	Request string `json:"request"`
	Allow   bool   `json:"allow"`
}

// Asked is a permission that comes up in the chat. New chats are approved on the desktop, and nobody is asked about the internet of the agent.
type Asked string

const (
	AskedEdit        Asked = "edit"
	AskedCommands    Asked = "commands"
	AskedCommit      Asked = "commit"
	AskedPullRequest Asked = "pullRequest"
	AskedPushMain    Asked = "pushMain"
	AskedDeploy      Asked = "deploy"
	// AskedBrowserInternet is a website that the browser wants to open in which an agent shows its page.
	AskedBrowserInternet Asked = "browser-internet"
)

// Needs says that an agent can't go on by itself, and why. What Claude Code says about it stays in the log on this computer.
type Needs struct {
	Request string `json:"request"`
	Start   string `json:"start"`
	Kind    Need   `json:"kind"`
	// Resets is when the limit is over, such as "2026-12-23T18:00:00Z". Only with UsageLimit, and only when Claude Code says it.
	Resets string `json:"resets,omitzero"`
}

type Need string

const (
	// Safeguard: the safeguards of Claude flagged a message. The person says with a Choose what happens, and nothing does until then.
	Safeguard Need = "safeguard"
	// UsageLimit: the account can't use Claude Code for now.
	UsageLimit Need = "usage-limit"
	// TurnFailed: a turn ended with an error, so the last message may not be done.
	TurnFailed Need = "turn-failed"
	// Unknown: it waits for something that Outpost doesn't know.
	Unknown Need = "unknown"
)

// Withdraw takes a request or a Needs back, such as when the turn of the agent was interrupted. An answer that comes after that counts for nothing.
type Withdraw struct {
	Request string `json:"request"`
}

// NewKey asks for a Key: the agent lost its chat, or was approved after its key was over.
type NewKey struct {
	Start string `json:"start"`
}

// Wake asks for the listen of the agent to come back: something that it left in the background is over, and Claude Code only tells it that then.
type Wake struct {
	Start string `json:"start"`
}

// Terminals are the agents of this person that run in terminals on this computer, connected to this CloudReady, wherever they work. It is always all of
// them, each time that they change, and none while no folder is chosen. Each is the SHA-256 of the key that it connected with, in hex. That opens
// nothing: only CloudReady knows which chat it belongs to, and nobody can get back to the key from it.
type Terminals struct {
	Terminals []string `json:"terminals"`
}

// Migrate asks CloudReady to move the chat of one of those to Outpost: the person pressed that in Outpost. It starts nothing here. When the agent in the
// terminal is ready for it, CloudReady sends a Start that Takes over from it, as after "Migrate" in the chat.
type Migrate struct {
	// The hash, as in Terminals.
	Terminal string `json:"terminal"`
}

// Blocked are the agents in terminals that wait for something which can only be answered there. It is always all of them, each time that they change and
// on each new connection. One that is in here and not in Terminals can't be taken over from.
type Blocked struct {
	Terminals []BlockedTerminal `json:"terminals"`
}

type BlockedTerminal struct {
	// The hash, as in Terminals.
	Terminal string `json:"terminal"`
	Waits    Waits  `json:"waits"`
}

type Waits string

const (
	WaitsPermission Waits = "permission" // to be allowed something
	WaitsInput      Waits = "input"      // for an answer to a question of the agent
	WaitsDialog     Waits = "dialog"     // on a dialog of Claude Code itself
	WaitsOther      Waits = "other"
)

// Ended is what became of an End.
type Ended struct {
	Start string `json:"start"`
	How   How    `json:"how"`
}

type How string

const (
	// Closed: it ended because of this.
	Closed How = "ended"
	// Gone: it had ended before.
	Gone How = "gone"
	// NotClosed: it is still there, or it wasn't asked to end, because it isn't certain that it is the right one.
	NotClosed How = "failed"
)

// Alive is the sign of life.
type Alive struct{}

// ---- Setting up. Plain requests, each with one answer

// Look asks whose setup key this is. The key can still be used after that.
type Look struct {
	Key string `json:"key"`
	// The one that Outpost asks with, so that CloudReady answers in its words.
	Protocol int `json:"protocol"`
}

// Looked is what the person has to see before this computer connects.
type Looked struct {
	Account string `json:"account"`
	// The one that this computer gets connected to, when the key is for one. Not before Sharing.
	Product *Offered `json:"product,omitzero"`
}

// Offered is a ForProduct before this computer is connected to it: nobody can have paused it, and nobody works on it here.
type Offered struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Others Wanted `json:"others"`
	People int    `json:"people"`
}

// Connect uses the setup key up. This computer makes its credential by itself, see NewCredential.
type Connect struct {
	Key        string `json:"key"`
	Credential string `json:"credential"`
	Name       string `json:"name"`
	System     System `json:"system"`
}

type ConnectedAs struct {
	Computer string `json:"computer"`
}

// LogIn asks for this computer to be logged in again. It makes its credential by itself here too, and that counts once the person said yes.
type LogIn struct {
	Credential string `json:"credential"`
	Name       string `json:"name"`
	System     System `json:"system"`
}

// LogInCode is where the person says yes, and the code that both sides show.
type LogInCode struct {
	Login string `json:"login"`
	Code  string `json:"code"`
	Lasts int    `json:"lasts"`
}

type LoggedInAs struct {
	Account  string `json:"account"`
	Computer string `json:"computer"`
}

// Speaks is what CloudReady answers when it doesn't speak the protocol of a Hello.
type Speaks struct {
	Speaks []int `json:"speaks"`
}

// ---- What they are called

func (Connected) kind() string { return "connected" }
func (Products) kind() string  { return "products" }
func (Called) kind() string    { return "called" }
func (Show) kind() string      { return "show" }
func (Start) kind() string     { return "start" }
func (Key) kind() string       { return "key" }
func (Name) kind() string      { return "name" }
func (Stop) kind() string      { return "stop" }
func (Interrupt) kind() string { return "interrupt" }
func (Notify) kind() string    { return "notify" }
func (End) kind() string       { return "end" }
func (Answer) kind() string    { return "answer" }
func (Choose) kind() string    { return "choose" }

func (Connected) fromServer() {}
func (Products) fromServer()  {}
func (Called) fromServer()    {}
func (Show) fromServer()      {}
func (Start) fromServer()     {}
func (Key) fromServer()       {}
func (Name) fromServer()      {}
func (Stop) fromServer()      {}
func (Interrupt) fromServer() {}
func (Notify) fromServer()    {}
func (End) fromServer()       {}
func (Answer) fromServer()    {}
func (Choose) fromServer()    {}

func (Hello) kind() string        { return "hello" }
func (Agent) kind() string        { return "agent" }
func (AskPerson) kind() string    { return "ask" }
func (Answered) kind() string     { return "answered" }
func (ProductsHere) kind() string { return "products" }
func (Prompt) kind() string       { return "prompt" }
func (Usage) kind() string        { return "usage" }
func (Update) kind() string       { return "update" }
func (Leave) kind() string        { return "leave" }
func (Needs) kind() string        { return "needs" }
func (Withdraw) kind() string     { return "withdraw" }
func (NewKey) kind() string       { return "new-key" }
func (Wake) kind() string         { return "wake" }
func (Terminals) kind() string    { return "terminals" }
func (Migrate) kind() string      { return "migrate" }
func (Blocked) kind() string      { return "blocked" }
func (Ended) kind() string        { return "ended" }
func (Alive) kind() string        { return "alive" }

func (Hello) fromComputer()        {}
func (Agent) fromComputer()        {}
func (AskPerson) fromComputer()    {}
func (Answered) fromComputer()     {}
func (ProductsHere) fromComputer() {}
func (Prompt) fromComputer()       {}
func (Usage) fromComputer()        {}
func (Update) fromComputer()       {}
func (Leave) fromComputer()        {}
func (Needs) fromComputer()        {}
func (Withdraw) fromComputer()     {}
func (NewKey) fromComputer()       {}
func (Wake) fromComputer()         {}
func (Terminals) fromComputer()    {}
func (Migrate) fromComputer()      {}
func (Blocked) fromComputer()      {}
func (Ended) fromComputer()        {}
func (Alive) fromComputer()        {}

// ---- What fits

var (
	idForm         = regexp.MustCompile(`^[A-Za-z0-9_]{1,64}$`)
	keyForm        = regexp.MustCompile(`^[a-z0-9]{32,64}$`)
	credentialForm = regexp.MustCompile(`^gc_[A-Za-z0-9_-]{43}$`)
	hashForm       = regexp.MustCompile(`^[0-9a-f]{64}$`)
	codeForm       = regexp.MustCompile(`^[A-Z]{4}-[0-9]{4}$`)
	versionForm    = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}$`)
	timeForm       = regexp.MustCompile(`^20[0-9]{2}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z$`)
)

func matches(name string, form *regexp.Regexp, value string) error {
	if !form.MatchString(value) {
		return fmt.Errorf("%s doesn't fit", name) // without the value: it can be a key
	}
	return nil
}

// Moment is a time as messages have it.
func Moment(at time.Time) string { return at.UTC().Format("2006-01-02T15:04:05Z") }

func moment(name, value string) error {
	if _, err := time.Parse(time.RFC3339, value); err != nil {
		return fmt.Errorf("%s isn't a time", name)
	}
	return matches(name, timeForm, value)
}

func id(name, value string) error { return matches(name, idForm, value) }

func hash(name, value string) error { return matches(name, hashForm, value) }

func key(value string, lasts int) error {
	return first(matches("key", keyForm, value), between("lasts", lasts, 1, maxLasts))
}

func between(name string, value, least, most int) error {
	if value < least || value > most {
		return fmt.Errorf("%s has to be from %d to %d", name, least, most)
	}
	return nil
}

// bytes is how many something has.
func bytes(name string, value int64) error {
	if value < 0 || value > MaxBytes {
		return fmt.Errorf("%s has to be from 0 to %d", name, int64(MaxBytes))
	}
	return nil
}

func text(name, value string, least, most int) error {
	if !utf8.ValidString(value) {
		return fmt.Errorf("%s isn't UTF-8", name)
	}
	if n := utf8.RuneCountInString(value); n < least || n > most {
		return fmt.Errorf("%s has to have %d to %d characters", name, least, most)
	}
	return nil
}

// line is text that people see on one line, so nothing in it can break the line or turn the writing direction.
func line(name, value string, least, most int) error {
	if strings.ContainsFunc(value, hidden) {
		return fmt.Errorf("%s has characters that don't belong in one line", name)
	}
	return text(name, value, least, most)
}

func hidden(r rune) bool {
	return r < 0x20 || r >= 0x7f && r <= 0x9f || r == 0x061c || r == 0x200e || r == 0x200f ||
		r >= 0x2028 && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

func oneOf[T ~string](name string, value T, all ...T) error {
	for _, v := range all {
		if v == value {
			return nil
		}
	}
	return fmt.Errorf("%s isn't one of %v", name, all)
}

func first(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func each[T any](name string, all []T, least, most int, check func(T) error) error {
	if err := between("the number of "+name, len(all), least, most); err != nil {
		return err
	}
	for _, one := range all {
		if err := check(one); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (m Connected) check() error {
	return first(id("connection", m.Connection), line("name", m.Name, 1, maxName), id("runner", m.Runner))
}
func (m Products) check() error {
	return each("products", m.Products, 0, MaxProducts, ForProduct.check)
}
func (p ForProduct) check() error {
	return first(
		Offered{p.ID, p.Name, p.Others, p.People}.check(), oneOf("work", p.Work, Open, Paused, Halted), each("users", p.Users, 0, MaxUsers, Person.check),
	)
}
func (p Offered) check() error {
	return first(id("id", p.ID), line("name", p.Name, 1, maxName), oneOf("others", p.Others, Nobody, Some, Everyone), between("people", p.People, 0, maxPeople))
}

// Check says whether someone can be this. Two people can have the same name.
func (p Person) Check() error { return p.check() }
func (p Person) check() error {
	return first(id("the id of the person", p.ID), line("the name of the person", p.Name, 1, maxName))
}
func (m Called) check() error { return line("name", m.Name, 1, maxName) }
func (m Show) check() error   { return oneOf("what", m.What, AgentLimit) }
func (m Start) check() error {
	if !m.Own && (m.Name != "" || m.Takes != "") {
		return fmt.Errorf("an agent of someone else has a name or takes over") // without either of them
	}
	return first(m.checkOwn(), m.By.check(), CheckPrompt(m.Prompt))
}

// checkOwn is all of it but whose it is, which nothing says before Sharing.
func (m Start) checkOwn() error {
	return first(id("start", m.Start), id("chat", m.Chat), line("name", m.Name, 0, maxName), m.Product.check(), key(m.Key, m.Lasts), m.takes())
}
func (m Start) takes() error {
	if m.Takes == "" {
		return nil
	}
	return hash("takes", m.Takes)
}
func (p Product) check() error {
	return first(id("product", p.ID), line("the name of the product", p.Name, 1, maxName))
}
func (m Key) check() error       { return first(id("start", m.Start), key(m.Key, m.Lasts)) }
func (m Name) check() error      { return first(id("start", m.Start), line("name", m.Name, 0, maxName)) }
func (m Stop) check() error      { return id("start", m.Start) }
func (m Interrupt) check() error { return id("start", m.Start) }
func (m Notify) check() error    { return id("start", m.Start) }
func (m End) check() error       { return id("start", m.Start) }
func (m Answer) check() error    { return id("request", m.Request) }
func (m Choose) check() error {
	return first(id("request", m.Request), oneOf("choice", m.Choice, SwitchModel, KeepModel))
}

func (m Hello) check() error {
	return first(
		between("protocol", m.Protocol, Telling, Version),
		m.checkShares(),
		m.Computer.check(),
		between("websites", m.Websites, 0, maxWebsites),
		each("people", m.People, 0, MaxPeople, PersonMay.check),
	)
}

// checkShares is what a hello has since Sharing.
func (m Hello) checkShares() error {
	return first(
		m.checkBoth(),
		ProductsHere{m.Products}.check(),
		m.OthersMay.check(),
		between("agentLimit", m.AgentLimit, 1, MaxAgentLimit),
		CheckPrompt(m.Prompt),
	)
}

// checkBoth is what a hello has in every version.
func (m Hello) checkBoth() error {
	return first(
		line("version", m.Version, 1, maxVersion),
		line("name", m.Name, 1, maxName),
		m.System.check(),
		m.Permissions.Check(),
		oneOf("sandbox", m.Sandbox, SandboxOn, SandboxOff, SandboxNone),
		each("agents", m.Agents, 0, maxAgents, AgentState.check),
		Terminals{m.Terminals}.check(),
	)
}

func (c Computer) check() error {
	return first(
		line("system", c.System, 0, MaxPartName), line("cpu", c.CPU, 0, MaxPartName), between("cores", c.Cores, 0, maxCores),
		bytes("memory", c.Memory), bytes("storage", c.Storage),
		each("graphics", c.Graphics, 0, MaxGraphics, func(g Graphics) error {
			return first(line("name", g.Name, 1, MaxPartName), bytes("memory", g.Memory))
		}),
	)
}

func (p PersonMay) check() error {
	return first(
		id("id", p.ID),
		oneOf("newChat", p.NewChat, Allow, Ask),
		oneOf("edit", p.Edit, Allow, Ask, Never),
		oneOf("commands", p.Commands, Allow, Ask, Never),
		oneOf("commit", p.Commit, Allow, Ask, Never),
		oneOf("pullRequest", p.PullRequest, Allow, Ask, Never),
		OthersMay{p.PushMain, p.Deploy}.check(),
	)
}

func (m ProductsHere) check() error {
	return each("products", m.Products, 0, MaxProducts, func(p ToldProduct) error {
		return first(id("product", p.Product), line("folder", p.Folder, 0, maxFolder), oneOf("others", p.Others, Yes, No, StillAsked))
	})
}
func (m Prompt) check() error { return CheckPrompt(m.Prompt) }
func (m Usage) check() error {
	return first(between("cpu", m.CPU, 0, 100), bytes("memory", m.Memory), bytes("storage", m.Storage))
}

func (m Update) check() error {
	if err := oneOf("state", m.State, UpToDate, UpdateSoon, UpdateWaits, UpdatesOff, UpdatesCannot, UpdateFailed); err != nil {
		return err
	}
	if m.Latest == "" && m.Since == "" && slices.Contains([]UpdateState{UpToDate, UpdatesCannot}, m.State) {
		return nil
	}
	if m.State == UpToDate {
		return errors.New("there is a newer version, and it says that there is none")
	}
	return first(matches("latest", versionForm, m.Latest), moment("since", m.Since))
}

// CheckPrompt says whether a text can be the starting prompt. The error doesn't have the text in it.
func CheckPrompt(value string) error {
	if err := text("the starting prompt", value, 0, MaxPrompt); err != nil {
		return err
	}
	if strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return errors.New("the starting prompt has control characters")
	}
	return nil
}

func (m Leave) check() error   { return id("product", m.Product) }
func (m Migrate) check() error { return hash("terminal", m.Terminal) }
func (m OthersMay) check() error {
	return first(m.PushMain.check("pushMain"), m.Deploy.check("deploy"))
}

func (m May) check(name string) error { return oneOf(name, m, AskRunner, AskThem, NeverMay) }

func (s System) check() error { return oneOf("system", s, Linux, MacOS, Windows) }

// Check says whether each permission has a value that it can have.
func (p Permissions) Check() error {
	return first(
		oneOf("newChat", p.NewChat, Allow, Ask),
		oneOf("edit", p.Edit, Allow, Ask, Never),
		oneOf("commands", p.Commands, Allow, Ask, Never),
		oneOf("internet", p.Internet, Allow, Listed, Never),
		oneOf("commit", p.Commit, Allow, Ask, Never),
		oneOf("pullRequest", p.PullRequest, Allow, Ask, Never),
		oneOf("pushMain", p.PushMain, Allow, Ask, Never),
		oneOf("deploy", p.Deploy, Allow, Ask, Never),
	)
}

func (m Agent) check() error { return AgentState(m).check() }
func (a AgentState) check() error {
	if err := first(id("start", a.Start), oneOf("state", a.State, Waiting, Starting, Running, Declined, Stopped, CutOff, Failed)); err != nil {
		return err
	}
	if a.State != Failed {
		if a.Reason != "" {
			return fmt.Errorf("only an agent that failed has a reason")
		}
		return nil
	}
	return oneOf("reason", a.Reason, NoFolder, FolderGone, NotInstalled, Outdated, NotLoggedIn, NoSandbox, TooMany, NotShared, Crashed, Other)
}

func (m AskPerson) check() error {
	return first(
		m.checkAsked(), oneOf("to", m.To, ToPerson, ToRunner),
		each("logins", m.Logins, 0, MaxLogins, func(one string) error { return line("one", one, 1, MaxLogin) }),
		m.checkWhy(),
	)
}

func (m AskPerson) checkWhy() error {
	seen := map[Asked]bool{}
	return each("why", m.Why, 0, MaxWhy, func(w Why) error {
		if seen[w.Permission] {
			return fmt.Errorf("%s is there twice", w.Permission)
		}
		seen[w.Permission] = true
		return first(
			oneOf("permission", w.Permission, asked...),
			each("found", w.Found, 0, MaxFound, func(part string) error {
				if !strings.Contains(m.Exact, part) {
					return fmt.Errorf("a part isn't in the command")
				}
				return text("a part", part, 1, MaxPart)
			}),
		)
	})
}

var asked = []Asked{AskedEdit, AskedCommands, AskedCommit, AskedPullRequest, AskedPushMain, AskedDeploy, AskedBrowserInternet}

// checkAsked is all of it but who answers.
func (m AskPerson) checkAsked() error {
	return first(
		id("request", m.Request), id("start", m.Start),
		oneOf("permission", m.Permission, asked...),
		text("exact", m.Exact, 1, MaxExact), line("folder", m.Folder, 1, maxFolder),
	)
}
func (m Answered) check() error { return id("request", m.Request) }
func (m Needs) check() error {
	return first(id("request", m.Request), id("start", m.Start), oneOf("kind", m.Kind, Safeguard, UsageLimit, TurnFailed, Unknown), m.resets())
}
func (m Needs) resets() error {
	if m.Resets == "" {
		return nil
	}
	if m.Kind != UsageLimit {
		return fmt.Errorf("only a usage limit resets")
	}
	return moment("resets", m.Resets)
}
func (m Withdraw) check() error { return id("request", m.Request) }
func (m NewKey) check() error   { return id("start", m.Start) }
func (m Terminals) check() error {
	return each("terminals", m.Terminals, 0, MaxTerminals, func(one string) error { return hash("one", one) })
}
func (m Blocked) check() error {
	return each("terminals", m.Terminals, 0, MaxTerminals, func(one BlockedTerminal) error {
		return first(hash("terminal", one.Terminal), oneOf("waits", one.Waits, WaitsPermission, WaitsInput, WaitsDialog, WaitsOther))
	})
}
func (m Ended) check() error {
	return first(id("start", m.Start), oneOf("how", m.How, Closed, Gone, NotClosed))
}
func (m Wake) check() error { return id("start", m.Start) }
func (Alive) check() error  { return nil }

func (m Look) check() error {
	return first(matches("key", keyForm, m.Key), between("protocol", m.Protocol, Oldest, Version))
}
func (m Looked) check() error {
	if m.Product != nil {
		if err := m.Product.check(); err != nil {
			return err
		}
	}
	return line("account", m.Account, 1, maxAccount)
}
func (m Connect) check() error {
	return first(matches("key", keyForm, m.Key), matches("credential", credentialForm, m.Credential), line("name", m.Name, 1, maxName), m.System.check())
}
func (m ConnectedAs) check() error { return id("computer", m.Computer) }
func (m LogIn) check() error {
	return first(matches("credential", credentialForm, m.Credential), line("name", m.Name, 1, maxName), m.System.check())
}
func (m LogInCode) check() error {
	return first(id("login", m.Login), matches("code", codeForm, m.Code), between("lasts", m.Lasts, 1, maxLasts))
}
func (m LoggedInAs) check() error {
	return first(line("account", m.Account, 1, maxAccount), id("computer", m.Computer))
}
func (m Speaks) check() error {
	return each("speaks", m.Speaks, 1, 100, func(n int) error { return between("speaks", n, 1, 1_000_000) })
}
