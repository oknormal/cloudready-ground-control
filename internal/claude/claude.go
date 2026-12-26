// Package claude runs Claude Code for a chat: the one that is installed, with its own login, and within what the person allowed.
//
//	claude.go     starts it, once more after a crash, and stops it
//	session.go    talks to it while it runs, and keeps it in its chat
//	needs.go      says when it can't go on by itself, and has the person choose after its safeguards flagged a message
//	decide.go     answers what it wants to do
//	tools.go      the tools that it gets from Outpost, for pushing and pull requests
//	page.go       one more, which shows a page to the person
//	project.go    another one, with which it says what it works on
//	settings.go   its settings, arguments and instructions
//	find.go       where it is, and whether it can start
//	states.go     what the sessions in terminals wait for
//
// Codex and Copilot would each be another agents.Runner. What isn't about Claude Code is in packages of its own: sandbox, hold, commands and remote.
package claude

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/filter"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// ports is how many ports of an agent the person can open.
const ports = 10

// Runner is an agents.Runner. main has to call sandbox.Hook, browser.Hook and hold.Hook first.
type Runner struct {
	Store settings.Store
	// Screen gives the variables with which a program finds the screen, for the window with a page. Without it there is no such window.
	Screen func() []string
	// The rest is for tests. Self is this program, More are further arguments for Claude Code and Env further variables, and Pauses are those
	// before it is told to listen again.
	Self   string
	More   []string
	Env    []string
	Pauses []time.Duration
	// Grace is how long something unknown has to last before the person is told, and Again how long until a usage limit is tried again.
	Grace, Again time.Duration

	cleaned sync.Once
	docker  dockers
}

// Folder has one folder for each agent that runs now. Nothing of them stays.
func (r *Runner) folder() string { return r.Store.Agents() }

func (r *Runner) Run(ctx context.Context, job agents.Job, host agents.Host) (err error) {
	// From before a crash. Outpost only runs once at a time, so none of them is in use
	r.cleaned.Do(func() { removed(r.folder()) })
	defer r.docker.use(r.Store)()
	program, err := find()
	if err != nil {
		return err
	}
	if err := ready(ctx, program, r.Env); err != nil {
		return err
	}
	work := filepath.Join(r.folder(), strings.ToLower(rand.Text()[:8]))
	defer func() {
		removed(work)
		os.Remove(r.folder()) // only when it was the last one
	}()
	if err := os.MkdirAll(filepath.Join(work, "git"), 0o700); err != nil {
		return err
	}
	job, found, err := r.around(ctx, job)
	if err != nil {
		return err
	}
	remotes, err := remote.Look(ctx, filepath.Join(work, "git"), found)
	if err != nil {
		return err
	}
	for i, why := range remotes.Broken() {
		if i == 10 {
			host.Log("Git doesn't work for the agent in %d more repositories", len(remotes.Broken())-i)
			break
		}
		host.Log("Git doesn't work for the agent in a repository: %v", why)
	}
	if names := remotes.WithLogin(); len(names) > 0 {
		host.Log("There is a login in the address of a remote (%s). Commands of the agent can use it, also to push to main", strings.Join(names, ", "))
	}
	if job.Anywhere() {
		remotes.Everywhere(r.Store.Folder)
	}
	at := &project{path: job.Project}
	page := r.newPage(job, host, work, at)
	resume, restarted := job.Resume, job.Resume != ""
	for again := false; ; {
		s := &session{runner: r, job: job, host: host, page: page, found: found, project: at, remotes: remotes, program: program, resume: resume, restarted: restarted, waiting: map[string]chan response{}, open: map[string]context.CancelFunc{},
			tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
		err := s.run(ctx, work)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		var failure *agents.Failure
		if errors.As(err, &failure) {
			return err
		}
		if restarted && s.id == "" { // that is no crash
			host.Log("It can't go on with its session, so it starts anew: %v", err)
		} else if again {
			return &agents.Failure{Reason: protocol.Crashed, Err: err}
		} else {
			again = true
			host.Log("It ended by itself, so it is started once more: %v", err)
		}
		if job.Address, err = host.NewKey(ctx); err != nil {
			return err
		}
		resume, restarted = s.id, false
	}
}

// around gives a job with its folders as they are now, and the repositories in them.
func (r *Runner) around(ctx context.Context, job agents.Job) (_ agents.Job, found repositories.Found, err error) {
	// Links are followed once, so that everything is about the same folder. The one that was chosen had none, so another agent made one that is there now.
	// On Windows the chosen one can have some, and is only looked at again
	chosen := job.Folder
	if job.Folder, err = followed(chosen); err != nil {
		return job, found, err
	}
	if runtime.GOOS == "windows" {
		if _, err := r.Store.Usable(job.Folder); err != nil {
			return job, found, &agents.Failure{Reason: protocol.FolderGone, Err: err}
		}
	} else if job.Folder != chosen {
		return job, found, &agents.Failure{Reason: protocol.FolderGone, Err: fmt.Errorf("%s leads somewhere else now", chosen)}
	}
	if job.Project = resolved(job.Project); !within(job.Project, job.Folder) || !isFolder(job.Project) {
		job.Project = job.Folder
	}
	found, err = repositories.Find(ctx, job.Folder)
	if err != nil {
		return job, found, err
	}
	if job.Only && !job.Anywhere() {
		found = found.Only()
	}
	return job, found, nil
}

// Told is what instructions gives for an agent that starts now. What is only known once it is there is "…".
func (r *Runner) Told(ctx context.Context, job agents.Job) (string, error) {
	job, found, err := r.around(ctx, job)
	if err != nil {
		return "", err
	}
	var box sandbox.Box
	if job.Sandbox == protocol.SandboxOn {
		box = ahead{}
	}
	return instructions(job, found, job.Project, box, r.shows(job)), nil
}

// ahead stands for the box of an agent that isn't there yet, as far as its instructions need one.
type ahead struct{ sandbox.Box }

func (ahead) Ports() []int           { return make([]int, ports) }
func (ahead) Limits() sandbox.Limits { return sandbox.LimitsHere() }

func isFolder(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func removed(dir string) {
	for range 50 { // what was just ended can hold a file for a moment
		if sandbox.Remove(dir) == nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// gone deletes a file. On Windows that doesn't work while something has it open, such as a program that looks for viruses. When it stays open, the file is
// emptied, which works then.
func gone(file string) (err error) {
	for range 50 {
		if err = os.Remove(file); err == nil || errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	if os.Truncate(file, 0) == nil {
		return nil
	}
	return err
}

func (r *Runner) self() (string, error) {
	if r.Self != "" {
		return r.Self, nil
	}
	return os.Executable()
}

// start makes the box, writes the files and starts Claude Code. `end` ends it with all that it started, and can be called more than once.
func (s *session) start(work string, cmd **exec.Cmd, said *tail) (end func(), err error) {
	self, err := s.runner.self()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(work, "box")
	own := filepath.Join(dir, "agent") // what only Claude Code reads
	closing := []func(){}
	all := func() {
		for _, f := range closing {
			f()
		}
	}
	defer func() {
		if err != nil {
			all()
		}
	}()
	if s.job.Sandbox == protocol.SandboxOn {
		closing = append(closing, func() {
			for _, f := range s.filters {
				f.Close()
			}
		})
		if s.box, err = s.makeBox(dir, self); err != nil {
			return nil, noBox(err)
		}
		closing = append(closing, func() { s.box.Close() })
		if s.page != nil && len(s.box.Ports()) > 0 {
			s.page.attach(s.box)
			closing = append([]func(){s.page.detach}, closing...)
		} else {
			s.page = nil
		}
		s.shared, s.seen = filepath.Join(dir, "tmp"), filepath.Join(dir, "tmp")
		if runtime.GOOS == "linux" {
			s.seen = "/tmp" // so it is called in there
		}
	} else {
		s.page = nil
		s.shared, s.seen = filepath.Join(work, "shared"), filepath.Join(work, "shared")
		for _, d := range []string{own, s.shared} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				return nil, err
			}
		}
	}
	s.job.Address = s.reachable(s.job.Address)
	outposts := func(job agents.Job) string { return instructions(job, s.found, s.project.now(), s.box, s.page != nil) }
	text, bare := withPrompt(s.job, outposts(s.job)), s.job
	bare.Settings.Prompt = "" // Claude Code writes down what is said to it, and the starting prompt is kept on no disk
	s.about = outposts(bare)
	if of := s.ofProject(s.project.now()); of != "" {
		text += "\n" + of + "\n"
	}
	args, err := arguments(s.job, own, text, s.resume)
	if err != nil {
		return nil, err
	}
	s.written = filepath.Join(own, "instructions.md")
	argv := append(append([]string{s.program}, args...), s.runner.More...)
	// The box on Linux ends everything by itself. Elsewhere something has to be in between
	holding := s.box == nil || s.box.Limits().AgentOutside
	if holding {
		argv = hold.Around(self, argv)
	}
	env := []string{
		"DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_AUTO_MEMORY=1", // the memory is shared with the person's own sessions
		"CLAUDE_CODE_DISABLE_TERMINAL_TITLE=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1",
		"CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1", // it says when it waits for something
	}
	if s.box != nil {
		*cmd = s.box.Agent(argv...)
		if runtime.GOOS != "windows" { // There it isn't needed, and would start a second bash in the one of each command
			env = append(env, "CLAUDE_CODE_SHELL_PREFIX="+s.box.Prefix())
		}
	} else {
		*cmd = exec.Command(argv[0], argv[1:]...)
		(*cmd).Dir = s.job.Project
		(*cmd).Env = remote.Environment()
	}
	c := *cmd
	c.Env = append(append(c.Env, env...), s.runner.Env...)
	c.Stdin, c.Stdout, c.Stderr = s.inR, s.outW, said
	c.WaitDelay = 2 * time.Second // when something still has the pipe
	var held *hold.Held
	if holding {
		if held, err = hold.Prepare(c); err != nil {
			return nil, err
		}
		closing = append([]func(){held.End}, closing...)
	}
	if s.box != nil {
		err = s.box.Start(c)
	} else {
		err = c.Start()
	}
	if err != nil {
		if s.box != nil {
			err = noBox(err)
		}
		return nil, err
	}
	if held != nil {
		if err = held.Started(c); err != nil {
			c.Process.Kill()
			c.Wait()
			return nil, err
		}
	}
	return all, nil
}

// local is the port of a CloudReady on this computer, which the box would keep closed. 0 when it is elsewhere.
func local(address string) int {
	u, err := url.Parse(address)
	if err != nil {
		return 0
	}
	if ip := net.ParseIP(u.Hostname()); u.Hostname() != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return 0
	}
	port, _ := strconv.Atoi(cmp.Or(u.Port(), map[string]string{"http": "80", "https": "443"}[u.Scheme]))
	return port
}

// reachable is the address of a chat as it works in the box. A port of this computer is open there on both of its own addresses, and a server often only
// answers on one of them. Claude Code doesn't try the other one then.
func (s *session) reachable(address string) string {
	u, err := url.Parse(address)
	if err != nil || !s.direct || u.Hostname() != "localhost" {
		return address
	}
	c, err := net.DialTimeout("tcp", net.JoinHostPort("localhost", strconv.Itoa(local(address))), 2*time.Second)
	if err != nil {
		return address
	}
	defer c.Close()
	u.Host = c.RemoteAddr().String()
	return u.String()
}

func noBox(err error) error { return &agents.Failure{Reason: protocol.NoSandbox, Err: err} }

func (s *session) makeBox(dir, self string) (sandbox.Box, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	if data, err := os.ReadFile(s.program); err == nil && runtime.GOOS == "linux" {
		line, _, _ := strings.Cut(string(data[:min(len(data), 200)]), "\n")
		if strings.HasPrefix(line, "#!") && strings.HasSuffix(strings.TrimSpace(line), "sh") {
			return nil, fmt.Errorf("%s is a script for a shell, which would be without its login in the sandbox. Install Claude Code itself", s.program)
		}
	}
	there := func(paths ...string) (found []string) {
		for _, p := range paths {
			p = filepath.Join(home, p)
			if info, err := os.Lstat(p); err == nil && info.Mode()&os.ModeSymlink == 0 {
				found = append(found, p)
			}
		}
		return found
	}
	c := sandbox.Config{
		Dir: dir, Folder: s.job.Folder, Start: s.job.Project, Found: s.found, Internet: sandbox.Never, Ports: ports, Protect: protect, Helper: self,
		Programs: append(sandbox.Programs(), s.program), Agent: there(".claude", ".claude.json"),
		// What the person's own Claude Code runs or takes as instructions. The agent has no business in there
		AgentRead: there(".claude/settings.json", ".claude/settings.local.json", ".claude/CLAUDE.md", ".claude/agents", ".claude/commands", ".claude/skills",
			".claude/hooks", ".claude/plugins", ".claude/output-styles", ".claude/rules", ".claude/workflows"),
		Graphics: s.job.Settings.Graphics == protocol.Allow,
	}
	// Everything else is Never. With a list, New refuses to go on without both filters
	if is := s.job.Settings.Permissions.Internet; is == protocol.Allow {
		c.Internet, c.Local = sandbox.Allow, local(s.job.Address)
		s.direct = c.Local > 0
	} else {
		allowed := func(string) bool { return false }
		if is == protocol.Listed {
			allowed = s.runner.Store.Allows()
		}
		commands, itself := filter.ForAgent(allowed, filter.ClaudeCode, s.job.Settings.Server, s.refused)
		s.filters = []*filter.Filter{commands, itself}
		c.Own = itself // it only reaches its model, its login, CloudReady and what is on the list
		if is == protocol.Listed {
			c.Internet, c.Way = sandbox.Listed, commands
		}
	}
	switch s.job.Settings.Permissions.Deploy {
	case protocol.Allow:
		c.Open.Read = s.job.Logins
	case protocol.Ask:
		c.Once.Read = s.job.Logins
	}
	if c.Docker, err = s.runner.docker.of(s.job); err != nil {
		s.host.Log("The agent has no Docker: %v", err)
	}
	return sandbox.New(c)
}

// tail keeps the end of what a program says about its problems.
type tail struct {
	mu   sync.Mutex
	data []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	t.data = t.data[max(0, len(t.data)-2000):]
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return cmp.Or(strings.TrimSpace(string(t.data)), "it said nothing")
}
