package claude

import (
	"bufio"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
)

// session is Claude Code while it runs. It writes a line of JSON for each thing that happens, and gets lines back.
type session struct {
	runner  *Runner
	job     agents.Job
	host    agents.Host
	page    *page // nil when it can't show one
	found   repositories.Found
	project *project
	remotes *remote.Remotes
	program string
	resume  string
	// It goes on with the session of an earlier Job, and hears what is different: `about` are its instructions, without those of its project.
	restarted bool
	about     string
	written   string           // the file with its instructions, which goes once Claude Code has read it
	id        string           // of the session, to go on with it after a crash
	box       sandbox.Box      // nil without a sandbox
	direct    bool             // CloudReady is on this computer, and its port open in the box
	filters   []*filter.Filter // the ways out of the box, when it isn't open
	// Where files for the agent go, and how that folder is called for the agent.
	shared, seen string

	inR, outW *os.File
	in        *os.File
	writing   sync.Mutex

	mu      sync.Mutex
	number  int
	files   int
	waiting map[string]chan response      // for an answer of Claude Code
	open    map[string]context.CancelFunc // requests of Claude Code that aren't answered yet
	replied time.Time                     // when the last of them was
	granted []string                      // what the next call of a tool may do
	handed  []string
	tools   map[string]*use
	told    []string // files that appeared
	// The agent uses PowerShell: it has no other shell, or it ran its last command with it
	powershell bool
	switches   int    // how often the person chose another model, before Claude Code said that it switched
	choosing   bool   // they have to choose what happens with a flagged message
	kept       bool   // they chose that a flagged message isn't done
	after      string // what it hears after this turn

	// Only follow has these
	needs  map[protocol.Need]func() // what the person knows about, and how to take it back
	limit  limit
	resets time.Time // what they know about the usage limit
	news   news
}

// use is a tool that runs now.
type use struct {
	name   string
	main   bool // of the agent itself, and not of a subagent
	begun  time.Time
	before int // how many commands went into the box before this one. -1 when it doesn't matter
}

// message is a line of Claude Code. It has much more in it that doesn't matter here.
type message struct {
	Type    string         `json:"type"`
	Subtype string         `json:"subtype"`
	Session string         `json:"session_id"`
	Parent  string         `json:"parent_tool_use_id"` // of a subagent
	Tools   jsontext.Value `json:"tools"`              // that it has, when it begins
	Error   jsontext.Value `json:"error"`
	IsError bool           `json:"is_error"`
	Result  jsontext.Value `json:"result"`
	// Why a turn ended, such as "completed", or "aborted_streaming" and "aborted_tools" when a message for now ended it
	Terminal string `json:"terminal_reason"`
	Servers  []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"mcp_servers"`
	State     string   `json:"state"`           // of the session
	Limit     limit    `json:"rate_limit_info"` // when it changes
	APIError  string   `json:"api_error"`
	Original  string   `json:"original_model"` // before a switch
	Fallback  string   `json:"fallback_model"`
	RequestID string   `json:"request_id"`
	Request   request  `json:"request"`
	Response  response `json:"response"`
	Message   struct {
		ID      string         `json:"id"`
		Content jsontext.Value `json:"content"`
	} `json:"message"`
	// Of a message that it was sent while it worked
	Command string `json:"command_uuid"`
	// Of a command or a subagent, when it takes longer
	Task       string `json:"task_id"`
	Use        string `json:"tool_use_id"`
	Owned      bool   `json:"owned_by_subagent"`
	Background *bool  `json:"is_backgrounded"`
	Patch      struct {
		Background bool `json:"is_backgrounded"`
	} `json:"patch"`
}

type request struct {
	Subtype string         `json:"subtype"`
	Tool    string         `json:"tool_name"`
	Use     string         `json:"tool_use_id"`
	Input   jsontext.Value `json:"input"`
	Server  string         `json:"server_name"`
	Message jsontext.Value `json:"message"`
	Dialog  string         `json:"dialog_kind"`
	Payload struct {
		Original string `json:"originalModel"`
		Fallback string `json:"fallbackModel"`
	} `json:"payload"`
}

// waits says that Claude Code does nothing until the person or Outpost decided this.
func (r request) waits() bool {
	return r.Subtype == "can_use_tool" || r.Subtype == "request_user_dialog" && r.Dialog == flagged
}

type response struct {
	Subtype   string         `json:"subtype"`
	RequestID string         `json:"request_id"`
	Error     jsontext.Value `json:"error"`
	Response  jsontext.Value `json:"response"`
}

type block struct {
	Type    string         `json:"type"`
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Use     string         `json:"tool_use_id"`
	IsError bool           `json:"is_error"`
	Content jsontext.Value `json:"content"`
}

// Longest line of Claude Code, such as one with a picture in it.
const longest = 64 << 20

const (
	listen = "mcp__cloudready__listen"
	// It has begun when it says so, and that never took long.
	begins = 2 * time.Minute
	// How long it has to go on after a turn that this ended.
	cut = 30 * time.Second
	// A listen that lasted this long was a real one.
	real = 20 * time.Second
	// How long a command can take to show up in the box.
	shows = 5 * time.Second
)

// speaks are the tools with which it says something in the chat.
var speaks = []string{"mcp__cloudready__reply", "mcp__cloudready__ask"}

// The pauses before it is told to listen again, when it stops again and again.
var pauses = []time.Duration{time.Second, 5 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

// run is one life of Claude Code. It only returns when nothing of it is left. Without a Failure, it ended by itself.
func (s *session) run(ctx context.Context, work string) error {
	ctx, over := context.WithCancel(ctx)
	var err error
	if s.inR, s.in, err = os.Pipe(); err != nil {
		over()
		return err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		over()
		s.inR.Close()
		s.in.Close()
		return err
	}
	s.outW = outW
	// When it doesn't read any more, a line for it could wait forever, and with it the end
	defer context.AfterFunc(ctx, func() { s.in.Close() })()
	var said *tail
	var cmd *exec.Cmd
	var end func()
	for tries := 1; ; tries++ {
		said = &tail{}
		end, err = s.start(work, &cmd, said)
		if tries == 5 || !errors.Is(err, sandbox.ErrPortTaken) {
			break
		}
		s.host.Log("Trying again with other ports: %v", err)
	}
	s.inR.Close()
	s.outW.Close()
	if err != nil {
		over()
		s.in.Close()
		outR.Close()
		return err
	}
	var working sync.WaitGroup
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	lines := make(chan message)
	working.Go(func() {
		defer close(lines)
		s.read(ctx, outR, lines)
	})
	err = s.follow(ctx, lines, ended, said, &working)
	over()
	end()
	s.in.Close()
	outR.Close()
	<-ended
	working.Wait()
	return err
}

// read gives each line that it understands.
func (s *session) read(ctx context.Context, from io.Reader, to chan<- message) {
	r := bufio.NewReaderSize(from, 1<<16)
	for {
		var line []byte
		for {
			part, err := r.ReadSlice('\n')
			line = append(line, part...)
			if err == nil {
				break
			}
			if !errors.Is(err, bufio.ErrBufferFull) {
				return
			}
			if len(line) > longest {
				s.host.Log("Claude Code wrote a line that is too long")
				return
			}
		}
		var m message
		if err := json.Unmarshal(line, &m); err != nil {
			// Something else than expected. When it was a request, Claude Code waits for an answer, so it gets a no
			var least struct {
				Type      string `json:"type"`
				RequestID string `json:"request_id"`
			}
			if json.Unmarshal(line, &least) == nil && least.Type == "control_request" {
				s.answer(least.RequestID, nil, errors.New("not understood"))
			}
			continue
		}
		select {
		case to <- m:
		case <-ctx.Done():
			return
		}
	}
}

func (s *session) send(what any) error {
	data, err := json.Marshal(what)
	if err != nil {
		return err
	}
	s.writing.Lock()
	defer s.writing.Unlock()
	_, err = s.in.Write(append(data, '\n'))
	return err
}

func (s *session) say(text string) {
	s.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
}

// uuid makes a random one.
func uuid() string {
	b := make([]byte, 16)
	rand.Read(b)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (s *session) answer(id string, with any, err error) {
	r := map[string]any{"subtype": "success", "request_id": id, "response": with}
	if err != nil {
		r = map[string]any{"subtype": "error", "request_id": id, "error": err.Error()}
	}
	s.send(map[string]any{"type": "control_response", "response": r})
}

// order asks something of Claude Code itself, whatever comes of it.
func (s *session) order(what map[string]any) {
	s.mu.Lock()
	s.number++
	id := fmt.Sprintf("%s-%d", own, s.number)
	s.mu.Unlock()
	s.send(map[string]any{"type": "control_request", "request_id": id, "request": what})
}

// control asks something of Claude Code itself, and waits for the answer.
func (s *session) control(ctx context.Context, what map[string]any) error {
	came := make(chan response, 1)
	s.mu.Lock()
	s.number++
	id := fmt.Sprintf("%s-%d", own, s.number)
	s.waiting[id] = came
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.waiting, id)
	}()
	if err := s.send(map[string]any{"type": "control_request", "request_id": id, "request": what}); err != nil {
		return err
	}
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	select {
	case r := <-came:
		if r.Subtype != "success" {
			return fmt.Errorf("Claude Code refused %v: %s", what["subtype"], r.Error)
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// follow does what is needed for each line, until it is over.
func (s *session) follow(ctx context.Context, lines <-chan message, ended chan error, said *tail, working *sync.WaitGroup) error {
	s.send(map[string]any{"type": "control_request", "request_id": own, "request": map[string]any{"subtype": "initialize", "sdkMcpServers": []string{own},
		"supportedDialogKinds": []string{flagged}}})
	defer s.fine()
	s.news = news{front: map[string]string{}}
	switch {
	case s.resume == "":
		s.say(first)
	case s.restarted:
		s.say(restarted(s.job, s.about))
	default:
		s.say("You were started again, with a new connection to CloudReady. If you were in the middle of something, look at how far it got and continue. Then call listen again.")
	}
	begun := time.NewTimer(begins)
	defer begun.Stop()
	broken := make(chan error, 1)
	back := s.host.Reconnected()
	wait := s.runner.Pauses
	if wait == nil {
		wait = pauses
	}
	next := time.NewTimer(time.Hour)
	next.Stop()
	defer next.Stop()
	odd := time.NewTimer(time.Hour) // since when it may wait for something unknown
	odd.Stop()
	defer odd.Stop()
	patient := cmp.Or(s.runner.Grace, grace)
	known := func() { // it goes on
		odd.Stop()
		s.fine(protocol.Unknown)
	}
	idle, tries, helping := false, 0, false
	failed := ""        // the error of the last thing that it said
	var later time.Time // when it is tried again after a usage limit
	helped := make(chan struct{})
	notified := func() { // the person sent it a message
		switch {
		case s.chooses():
			s.news.held = true
		case !idle:
			s.notify()
		case tries == 0 && !helping && later.IsZero(): // it is about to be told to listen
			next.Reset(0)
		}
	}
	var last error // why it ended, while its last lines are read
	exit := (<-chan error)(ended)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-broken:
			return err
		case err := <-exit:
			ended <- err // for the one who waits for the end
			last, exit = why(err, said), nil
			if lines == nil {
				return last
			}
			begun.Reset(2 * time.Second)
		case <-begun.C:
			if last != nil {
				return last
			}
			return fmt.Errorf("it didn't begin: %s", said)
		case m, ok := <-lines:
			if !ok && last != nil {
				return last
			}
			if !ok {
				lines = nil // its end comes next. When it only closed its output, nobody hears it any more
				begun.Reset(10 * time.Second)
				continue
			}
			if s.news.held && !s.chooses() {
				s.news.held = false
				notified()
			}
			s.follows(m, idle)
			switch m.Type {
			case "control_request":
				if s.needs[protocol.Unknown] != nil && m.Request.waits() {
					known() // this is what it waits for, and it only came late
					odd.Reset(patient)
				}
				if !s.asked(ctx, m, broken, working) {
					s.host.Log("Claude Code asked for something that Outpost doesn't know: %q %q", m.Request.Subtype, m.Request.Dialog)
					odd.Reset(patient)
				}
			case "control_cancel_request":
				known()
				s.mu.Lock()
				if stop := s.open[m.RequestID]; stop != nil {
					stop()
				}
				s.mu.Unlock()
			case "control_response":
				s.mu.Lock()
				if came := s.waiting[m.Response.RequestID]; came != nil {
					came <- m.Response
					delete(s.waiting, m.Response.RequestID)
				}
				s.mu.Unlock()
			case "system":
				if m.Subtype == "init" {
					begun.Stop()
					if err := gone(s.written); err != nil { // it has the starting prompt in it, which is kept on no disk
						s.host.Log("The file with its instructions is still there: %v", err)
					}
					if s.id != m.Session { // told again with each turn
						s.id = m.Session
						s.host.Running(s.id)
					}
					var has []string
					if json.Unmarshal(m.Tools, &has) == nil && slices.Contains(has, "PowerShell") && !slices.Contains(has, "Bash") {
						s.mu.Lock()
						s.powershell = true
						s.mu.Unlock()
					}
					for _, server := range m.Servers { // told again with each turn
						if server.Name == "cloudready" && server.Status == "failed" && tries == 0 {
							s.host.Log("It couldn't reach CloudReady")
							tries = 1 // only telling it to listen can't help
						}
					}
				}
				switch m.Subtype {
				case "session_state_changed":
					if m.State == "requires_action" {
						odd.Reset(patient) // what it asks for comes right after this
					} else {
						known()
					}
				case "model_refusal_fallback":
					s.switched(m)
				}
			case "rate_limit_event":
				s.limit = m.Limit
			case "assistant", "user":
				if string(m.Error) == `"authentication_failed"` {
					return notLoggedIn()
				}
				if m.Parent == "" {
					idle = false
					next.Stop()
					known()
					if failed = word(m.Error); m.Type == "assistant" && failed == "" {
						later = time.Time{}
						s.next("")
						s.fine(protocol.UsageLimit)
					}
				}
				heard, spoke := s.used(ctx, m, broken, working)
				if heard {
					tries = 0
				}
				if spoke {
					s.fine(protocol.TurnFailed)
				}
			case "result":
				s.ends()
				s.appeared()
				// It should be in listen all the time. When it isn't, nobody hears the chat
				idle = true
				known()
				if s.news.hurry && strings.HasPrefix(m.Terminal, "aborted") { // the message to read now ended this turn, and begins the next one
					next.Reset(cut)
					continue
				}
				s.busy(false)
				kept := s.wasKept() // Claude Code can call that an error as well
				if m.IsError && !kept {
					s.host.Log("A turn ended with an error: %s", m.Result)
				}
				if kept {
					tries = 0
				} else if m.IsError && s.limited(m, failed) {
					// It ends by itself, so this isn't a try. Each one costs nothing until then
					s.limits()
					later = s.retry()
					next.Reset(min(checks, time.Until(later)))
					continue
				} else if m.IsError {
					s.need(protocol.TurnFailed, time.Time{})
				}
				later = time.Time{} // whatever ended this turn, it wasn't the limit
				s.fine(protocol.UsageLimit)
				if s.news.waits() && !m.IsError { // it gets that now, which begins the next turn
					next.Reset(cut)
					continue
				}
				if tries < len(wait) {
					next.Reset(wait[tries])
					continue
				}
				// Each try costs the person some of what they pay for, so it doesn't go on forever
				return &agents.Failure{Reason: protocol.Crashed, Err: errors.New("it couldn't get back into its chat")}
			}
		case <-back:
			back = s.host.Reconnected()
			tries = 0
			s.news.woke = false // that can have got lost
			s.wakes()
			if idle && !helping && later.IsZero() { // it lost its chat while CloudReady was away
				next.Reset(0)
			}
		case <-s.host.Interrupted():
			switch {
			case s.chooses(): // the person has to choose something first
			case !idle:
				s.interrupt()
			case tries == 0 && !helping && later.IsZero(): // it is about to be told to listen
				next.Reset(0)
			}
		case <-s.host.Notified():
			notified()
		case <-next.C:
			if !idle || helping {
				continue
			}
			if !later.IsZero() {
				if left := time.Until(later); left > 0 {
					next.Reset(min(checks, left))
					continue
				}
				later = s.retry() // when nothing comes of this one
				next.Reset(min(checks, time.Until(later)))
				s.say(s.resumes())
				continue
			}
			tries++
			if tries == 1 {
				s.say(s.tells())
				continue
			}
			// Telling it wasn't enough, so its key doesn't count any more
			helping = true
			working.Go(func() {
				if err := s.renew(ctx); err != nil && ctx.Err() == nil {
					s.host.Log("It couldn't get back into its chat: %v", err)
				}
				select {
				case helped <- struct{}{}:
				case <-ctx.Done():
				}
			})
		case <-odd.C:
			if left := s.holds(patient); left > 0 {
				odd.Reset(left)
				continue
			}
			s.host.Log("Claude Code waits for something that Outpost doesn't know")
			s.need(protocol.Unknown, time.Time{})
		case <-helped:
			helping = false
			if idle {
				s.host.Log("It lost its chat, and continues with a new key")
				s.say("You have a new connection to CloudReady. " + s.tells())
			}
		}
	}
}

// renew gives it a new key, in the same session.
func (s *session) renew(ctx context.Context) error {
	address, err := s.host.NewKey(ctx)
	if err != nil {
		return err
	}
	return s.control(ctx, map[string]any{"subtype": "mcp_set_servers", "servers": servers(s.reachable(address))})
}

func why(err error, said *tail) error {
	if err == nil {
		return fmt.Errorf("it ended without an error: %s", said)
	}
	return fmt.Errorf("%w: %s", err, said)
}

// refused hears of each website that the filter refused, once. It must not wait for anything.
func (s *session) refused(r filter.Refusal) {
	go func() {
		s.host.Log("Refused for the agent: %s", r)
		if s.job.Settings.Permissions.Internet == protocol.Listed { // with Never, it knows that there is none
			if r.Why == filter.NotListed {
				s.host.Refused(r.Name)
			}
			s.say(r.ForAgent() + " Tell the person in the chat, if it matters for what they want.")
		}
	}()
}

// busy tells the menu whether it does something, or waits in its chat.
func (s *session) busy(is bool) {
	s.host.Working(is)
}

// asked answers a request of Claude Code. That can take as long as the person does, so it is on the side. It says false for one that it doesn't know, which
// gets an error.
func (s *session) asked(ctx context.Context, m message, broken chan<- error, working *sync.WaitGroup) bool {
	if !m.Request.waits() && m.Request.Subtype != "mcp_message" {
		s.answer(m.RequestID, nil, errors.New("not known"))
		return false
	}
	ctx, stop := context.WithCancel(ctx)
	s.mu.Lock()
	s.open[m.RequestID] = stop
	dialog := m.Request.Subtype == "request_user_dialog"
	s.choosing = s.choosing || dialog
	s.mu.Unlock()
	working.Go(func() {
		defer func() {
			s.mu.Lock()
			delete(s.open, m.RequestID)
			s.replied = time.Now()
			s.choosing = s.choosing && !dialog
			s.mu.Unlock()
			stop()
		}()
		r := m.Request
		switch r.Subtype {
		case "can_use_tool":
			v := s.decide(ctx, r.Tool, r.Input)
			if ctx.Err() != nil {
				return // it was taken back
			}
			if !v.allow {
				s.host.Log("Refused %s: %s", r.Tool, v.why)
				s.answer(m.RequestID, map[string]any{"behavior": "deny", "message": v.why}, nil)
				return
			}
			if v.input == nil {
				v.input = r.Input
			}
			if shellTool(r.Tool) {
				s.mu.Lock()
				s.powershell = r.Tool == "PowerShell"
				s.mu.Unlock()
			}
			if s.box != nil && shellTool(r.Tool) {
				s.mu.Lock()
				u := s.tools[r.Use]
				if u == nil {
					u = &use{name: r.Tool, begun: time.Now()}
					s.tools[r.Use] = u
				}
				u.before = s.box.Commands()
				s.mu.Unlock()
			}
			s.answer(m.RequestID, map[string]any{"behavior": "allow", "updatedInput": v.input}, nil)
		case "mcp_message":
			if r.Server != own {
				s.answer(m.RequestID, nil, errors.New("not known"))
				return
			}
			s.answer(m.RequestID, map[string]any{"mcp_response": s.serve(ctx, r.Message)}, nil)
		case "request_user_dialog":
			s.choose(ctx, m)
		}
	})
	return true
}

// used follows which tools run. `heard` is true when it heard from the chat, or waited there for a while, and `spoke` when it said something there or
// heard a message.
func (s *session) used(ctx context.Context, m message, broken chan<- error, working *sync.WaitGroup) (heard, spoke bool) {
	var blocks []block
	if json.Unmarshal(m.Message.Content, &blocks) != nil { // it can be only text
		return false, false
	}
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			s.mu.Lock()
			if s.tools[b.ID] == nil {
				s.tools[b.ID] = &use{name: b.Name, begun: time.Now(), before: -1}
			}
			s.tools[b.ID].main = m.Parent == ""
			s.mu.Unlock()
			if m.Parent == "" {
				s.busy(b.Name != listen)
				if b.Name == listen {
					s.begins()
				}
			}
		case "tool_result":
			s.mu.Lock()
			u := s.tools[b.Use]
			delete(s.tools, b.Use)
			s.mu.Unlock()
			if u == nil {
				continue
			}
			if u.name == listen && m.Parent == "" {
				s.busy(true)
				if s.page != nil && !b.IsError {
					s.page.heard(b.Content)
				}
				message := !b.IsError && strings.Contains(string(b.Content), "<message")
				heard, spoke = heard || message || !b.IsError && (s.news.woke || time.Since(u.begun) > real), spoke || message
				s.returns(message)
			}
			if slices.Contains(speaks, u.name) && m.Parent == "" && !b.IsError {
				spoke = true
			}
			if shellTool(u.name) && u.before >= 0 && !b.IsError {
				working.Go(func() { s.inBox(ctx, u.before, broken) })
			}
			if shellTool(u.name) {
				s.appeared()
			}
		}
	}
	s.wakes()
	return heard, spoke
}

// shellTool says whether a tool runs commands in a shell that has to be in the box.
func shellTool(name string) bool { return name == "Bash" || name == "PowerShell" }

// inBox checks that a command that ran was in the box for commands. If Claude Code ever starts them in another way, it has to stop.
func (s *session) inBox(ctx context.Context, before int, broken chan<- error) {
	for end := time.Now().Add(shows); time.Now().Before(end); {
		if s.box.Commands() > before {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	select {
	case broken <- noBox(errors.New("a command didn't run in the sandbox. This version of Claude Code may start them in another way")):
	default:
	}
}

// appeared writes down files that run something outside of the sandbox later, and that the agent could have written.
func (s *session) appeared() {
	if s.box == nil {
		return
	}
	for _, file := range s.box.Appeared() {
		s.mu.Lock()
		is := slices.Contains(s.told, file)
		if !is {
			s.told = append(s.told, file)
		}
		s.mu.Unlock()
		if !is {
			s.host.Log("%s was made or replaced while the agent ran. Look at it before you use Claude Code or git there yourself: it can start programs outside of the sandbox", file)
		}
	}
}
