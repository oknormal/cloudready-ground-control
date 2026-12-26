package claude

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/fake/hub"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The variables are those of the tests of the sandbox: OUTPOST_TEST_TOOLS has a pasta that isn't installed, and with
// OUTPOST_TEST_REQUIRE=1 nothing is left out. OUTPOST_TEST_SELF is a build of testdata/self to use, such as one that has an
// AppArmor profile. OUTPOST_TEST_BUILT is a folder with builds of testdata/self and testdata/claude, for where Go can't build them.
// OUTPOST_TEST_DOCKER is a folder that has the programs of Docker already, for the test with it.
var self, pretend string

func TestMain(m *testing.M) {
	if tools := os.Getenv("OUTPOST_TEST_TOOLS"); tools != "" {
		os.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	}
	if fake.InWorld() { // see TestAnAgentShowsAPage
		dir := os.Getenv("OUTPOST_TEST_BUILT")
		self, pretend = os.Getenv("OUTPOST_TEST_SELF"), filepath.Join(dir, "claude")
		os.Exit(fake.Live(m.Run))
	}
	dir, err := os.MkdirTemp("", "op-claude-")
	if err != nil {
		panic(err)
	}
	ending := ""
	if runtime.GOOS == "windows" {
		ending = ".exe"
	}
	self, pretend = filepath.Join(dir, "self"+ending), filepath.Join(dir, "claude"+ending)
	if built := os.Getenv("OUTPOST_TEST_BUILT"); built != "" {
		self, pretend = filepath.Join(built, "self"+ending), filepath.Join(built, "claude"+ending)
	} else {
		for to, from := range map[string]string{self: "./testdata/self", pretend: "./testdata/claude"} {
			build := exec.Command("go", "build", "-o", to, from)
			build.Env = append(os.Environ(), "CGO_ENABLED=0")
			if out, err := build.CombinedOutput(); err != nil {
				panic(string(out))
			}
		}
	}
	if p := os.Getenv("OUTPOST_TEST_SELF"); p != "" {
		self = p
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// host is Outpost for one agent.
type host struct {
	mu       sync.Mutex
	running  int
	keys     int
	asked    []string
	askedIn  []string // the folder of each question
	why      []string // what was said about each question, such as "deploy npm publish, commit git commit"
	log      []string
	working  []bool
	left     []bool
	back     chan struct{}
	now      chan struct{} // the person sent a message to read now
	sent     chan struct{} // or any other one
	woken    int           // how often its listen was to return
	answers  chan bool
	closed   bool  // an answer opens no login
	never    error // nobody is asked about one
	withdrew int
	page     func() error
	refused  []string
	projects []string
	needs    []string // such as "+unknown", and "-unknown" when it was taken back
	choices  chan protocol.Choice
	old      bool   // CloudReady can't ask for a choice
	base     string // where CloudReady is, for the addresses with a new key
	counts   func() settings.Settings
}

func (h *host) May() settings.Settings {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.counts()
}

// change is what who runs the computer changes while the agent runs.
func (r *try) change(how func(*settings.Settings)) {
	r.host.mu.Lock()
	defer r.host.mu.Unlock()
	now := r.host.counts()
	how(&now)
	r.host.counts = func() settings.Settings { return now }
}

func (h *host) Running(string)         { h.mu.Lock(); defer h.mu.Unlock(); h.running++ }
func (h *host) Left(is bool)           { h.mu.Lock(); defer h.mu.Unlock(); h.left = append(h.left, is) }
func (h *host) Working(is bool)        { h.mu.Lock(); defer h.mu.Unlock(); h.working = append(h.working, is) }
func (h *host) Page(open func() error) { h.mu.Lock(); defer h.mu.Unlock(); h.page = open }
func (h *host) Project(folder string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.projects = append(h.projects, folder)
	return nil
}
func (h *host) Refused(name string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refused = append(h.refused, name)
}
func (h *host) Log(f string, v ...any) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.log = append(h.log, fmt.Sprintf(f, v...))
}

func (h *host) Ask(ctx context.Context, of protocol.Asked, exact, folder string, why ...protocol.Why) (agents.Answer, error) {
	if len(exact) > protocol.MaxExact {
		return agents.Answer{}, agents.ErrTooLong
	}
	h.mu.Lock()
	h.asked, h.askedIn = append(h.asked, string(of)+": "+exact), append(h.askedIn, folder)
	var reasons []string
	for _, w := range why {
		reasons = append(reasons, strings.TrimSpace(string(w.Permission)+" "+strings.Join(w.Found, " and ")))
	}
	h.why = append(h.why, strings.Join(reasons, ", "))
	h.mu.Unlock()
	select {
	case yes := <-h.answers:
		return agents.Answer{Allow: yes, Logins: yes && !h.closed}, nil
	case <-ctx.Done():
		h.mu.Lock()
		defer h.mu.Unlock()
		h.withdrew++
		return agents.Answer{}, ctx.Err()
	}
}

func (h *host) AskLogins(ctx context.Context, names []string, exact, folder string, why ...protocol.Why) (agents.Answer, error) {
	if h.never != nil {
		return agents.Answer{}, h.never
	}
	h.note("in " + folder)
	return h.Ask(ctx, protocol.Asked(strings.Join(names, "+")), exact, folder, why...)
}

func (h *host) Choose(ctx context.Context) (protocol.Choice, error) {
	if h.old {
		return "", agents.ErrCantAsk
	}
	h.note("+safeguard")
	select {
	case choice := <-h.choices:
		return choice, nil
	case <-ctx.Done():
		h.note("-safeguard")
		return "", ctx.Err()
	}
}

func (h *host) Needs(kind protocol.Need, resets time.Time) func() {
	h.note("+" + string(kind))
	if !resets.IsZero() {
		h.note("until " + resets.UTC().Format(time.RFC3339))
	}
	return func() { h.note("-" + string(kind)) }
}

func (h *host) note(what string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.needs = append(h.needs, what)
}

func (h *host) needed() string { h.mu.Lock(); defer h.mu.Unlock(); return strings.Join(h.needs, " ") }

func (h *host) NewKey(context.Context) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.keys++
	return fmt.Sprintf("%s/mcp/NEWKEY%d", h.base, h.keys), nil
}

func (h *host) Reconnected() <-chan struct{} { h.mu.Lock(); defer h.mu.Unlock(); return h.back }

func (h *host) Interrupted() <-chan struct{} { return h.now }
func (h *host) Notified() <-chan struct{}    { return h.sent }
func (h *host) Wake()                        { h.mu.Lock(); defer h.mu.Unlock(); h.woken++ }

func (h *host) reconnect() {
	h.mu.Lock()
	defer h.mu.Unlock()
	close(h.back)
	h.back = make(chan struct{})
}

func (h *host) questions() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string{}, h.asked...)
}
func (h *host) logged() string { h.mu.Lock(); defer h.mu.Unlock(); return strings.Join(h.log, "\n") }

// try is a computer with a home folder of its own, and one agent.
type try struct {
	*testing.T
	*host
	home, folder string
	job          agents.Job
	runner       *Runner
	stop         context.CancelFunc
	over         chan error
	steps        int
}

func leaveOut(t *testing.T, why string) {
	t.Helper()
	if os.Getenv("OUTPOST_TEST_REQUIRE") != "" {
		t.Fatal(why)
	}
	t.Skip(why)
}

// computer has the login and the program in it, and nothing runs yet. With `boxed`, the agent is in the sandbox.
func computer(t *testing.T, boxed bool) *try {
	t.Helper()
	if boxed {
		switch {
		case runtime.GOOS == "darwin":
			t.Skip("these weren't tried with the sandbox of macOS")
		case !sandbox.Supported():
			leaveOut(t, "this computer has no sandbox")
		}
		if p := sandbox.Problems(t.Context()); len(p) > 0 {
			leaveOut(t, fmt.Sprint(p))
		}
	}
	home := homeFolder(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home+"/.config")
	store := settings.Store{Folder: filepath.Join(home, ".config", "cloudready-outpost")}
	t.Setenv("OUTPOST_HOME", store.Folder)
	t.Setenv("CLAUDE_CODE_SESSION_ID", "of another one")
	// The sandbox of Windows can't lead to a CloudReady on this computer while the internet is open, so theirs is elsewhere
	cloudready := "http://127.0.0.1:9"
	if runtime.GOOS == "windows" {
		cloudready = "https://cloudready.example"
	}
	r := &try{T: t, host: &host{back: make(chan struct{}), now: make(chan struct{}, 1), sent: make(chan struct{}, 1), answers: make(chan bool, 10), choices: make(chan protocol.Choice, 10), base: cloudready}, home: home, folder: filepath.Join(home, "dev", "shop"),
		runner: &Runner{Store: store, Self: self, Pauses: slices.Repeat([]time.Duration{10 * time.Millisecond}, 4)}}
	r.host.counts = func() settings.Settings { return r.job.Settings }
	r.write(".claude/.credentials.json", "SECRET-LOGIN")
	r.write(".claude/settings.json", "{}")
	r.write(".claude.json", "{}")
	r.write(".ssh/id", "SECRET")
	r.write("dev/other/code", "SECRET")
	r.write("dev/shop/README.md", "A shop\n")
	r.write("dev/shop/CLAUDE.md", "The code word is TANGERINE.\n")
	if _, err := store.Change(func(*settings.Settings) error { return nil }); err != nil {
		t.Fatal(err)
	}
	program, err := os.ReadFile(pretend)
	if err != nil {
		t.Fatal(err)
	}
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	r.write("bin/"+name, string(program))
	os.Chmod(home+"/bin/"+name, 0o755)
	t.Setenv("PATH", filepath.Join(home, "bin")+string(filepath.ListSeparator)+os.Getenv("PATH"))
	r.job = agents.Job{Start: "start_1", Product: protocol.Product{ID: "prod_shop", Name: "Shop"}, Address: cloudready + "/mcp/FIRSTKEY", Folder: r.folder, Project: r.folder, Settings: settings.Defaults(),
		Sandbox: protocol.SandboxOff}
	if boxed {
		r.job.Sandbox = protocol.SandboxOn
	}
	return r
}

// homeFolder makes an empty one. On Windows it is in that of the person, as in the tests of the sandbox: the temporary folder is opened to
// programs in other ways.
func homeFolder(t *testing.T) string {
	t.Helper()
	dir := ""
	if runtime.GOOS == "windows" {
		real, err := os.UserHomeDir()
		if err != nil {
			t.Fatal(err)
		}
		if dir, err = os.MkdirTemp(real, "op-home-"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { sandbox.Remove(dir) })
		t.Setenv("LOCALAPPDATA", filepath.Join(dir, "AppData", "Local"))
		t.Setenv("APPDATA", filepath.Join(dir, "AppData", "Roaming"))
	} else {
		dir = t.TempDir()
	}
	home, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return home
}

// link makes a link to a folder. On Windows it is a junction, which needs no rights, as a symbolic link does there.
func link(t *testing.T, to, at string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, to).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
}

// quoted is a path as a word of a command of bash, also of Git Bash.
func quoted(path string) string { return "'" + filepath.ToSlash(path) + "'" }

// closed says whether a command couldn't open a file. On Linux it isn't there for it, and Windows refuses it.
func closed(said string) bool {
	if runtime.GOOS == "windows" {
		return strings.Contains(said, "FAILED") && !strings.Contains(said, "SECRET")
	}
	return strings.Contains(said, "No such file")
}

func (r *try) write(path, text string) {
	r.Helper()
	path = filepath.Join(r.home, path)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.Fatal(err)
	}
}

func (r *try) start() *try {
	r.Helper()
	ctx, stop := context.WithCancel(r.Context())
	r.stop, r.over = stop, make(chan error, 1)
	go func() { r.over <- r.runner.Run(ctx, r.job, r.host) }()
	r.Cleanup(func() {
		stop()
		if r.over == nil {
			return
		}
		select {
		case <-r.over:
			r.over = nil // it can have been started more than once
		case <-time.After(time.Minute):
			all := make([]byte, 1<<20)
			r.Errorf("it doesn't end. %s\n%s", r.logged(), all[:runtime.Stack(all, true)])
		}
	})
	r.eventually("it runs", func() bool {
		select {
		case err := <-r.over:
			r.over = nil
			r.Fatalf("it ended: %v", err)
		default:
		}
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.running > 0
	})
	return r
}

// ends waits for the end, and gives what Run said.
func (r *try) ends() error {
	r.Helper()
	select {
	case err := <-r.over:
		r.over = nil
		return err
	case <-time.After(20 * time.Second):
		r.Fatalf("it didn't end. %s", r.logged())
		return nil
	}
}

func (r *try) eventually(what string, is func() bool) {
	r.Helper()
	wait := 20 * time.Second
	if runtime.GOOS == "windows" { // where the sandbox takes its time to start
		wait = time.Minute
	}
	for end := time.Now().Add(wait); !is(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			r.Fatalf("never happened: %s. %s", what, r.logged())
		}
	}
}

func (r *try) file(name string) string {
	data, _ := os.ReadFile(filepath.Join(r.folder, name))
	return string(data)
}

// begin gives the pretended Claude Code something to do.
func (r *try) begin(step map[string]any) (name string) {
	r.Helper()
	r.steps++
	name = fmt.Sprintf("step%d", r.steps)
	data, err := json.Marshal(step)
	if err != nil {
		r.Fatal(err)
	}
	r.write("dev/shop/do/."+name, string(data))
	if err := os.Rename(filepath.Join(r.folder, "do", "."+name), filepath.Join(r.folder, "do", name)); err != nil {
		r.Fatal(err)
	}
	return name
}

func (r *try) result(name string) (text string) {
	r.Helper()
	r.eventually("the end of "+name, func() bool {
		data, err := os.ReadFile(filepath.Join(r.folder, "done", name))
		text = string(data)
		return err == nil
	})
	return text
}

func (r *try) do(step map[string]any) string { r.Helper(); return r.result(r.begin(step)) }

func (r *try) says(line map[string]any) { r.Helper(); r.do(map[string]any{"line": line}) }

func wants(tool string, input map[string]any) map[string]any {
	return map[string]any{"request": map[string]any{"subtype": "can_use_tool", "tool_name": tool, "input": input, "tool_use_id": "toolu_" + tool}}
}

type answered struct {
	Response struct {
		Subtype  string `json:"subtype"`
		Response struct {
			Behavior string         `json:"behavior"`
			Message  string         `json:"message"`
			Input    jsontext.Value `json:"updatedInput"`
			MCP      struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
					Tools []struct {
						Name string `json:"name"`
					} `json:"tools"`
				} `json:"result"`
			} `json:"mcp_response"`
		} `json:"response"`
	} `json:"response"`
}

func (r *try) read(text string) (a answered) {
	r.Helper()
	if err := json.Unmarshal([]byte(text), &a); err != nil {
		r.Fatalf("%s: %v", text, err)
	}
	return a
}

// may says "yes", or "no: why".
func (r *try) may(tool string, input map[string]any) string {
	r.Helper()
	a := r.read(r.do(wants(tool, input))).Response.Response
	switch a.Behavior {
	case "allow":
		return "yes"
	case "deny":
		return "no: " + a.Message
	}
	r.Fatalf("%+v", a)
	return ""
}

func (r *try) run(command string) string { r.Helper(); return r.do(map[string]any{"run": command}) }

// tool asks for a tool of Outpost and then uses it, as Claude Code does.
func (r *try) tool(name string, input map[string]any) (string, bool) {
	r.Helper()
	if may := r.may("mcp__outpost__"+name, input); may != "yes" {
		return may, false
	}
	return r.use(name, input)
}

func (r *try) use(name string, input map[string]any) (string, bool) {
	r.Helper()
	result := r.read(r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": own,
		"message": map[string]any{"jsonrpc": "2.0", "id": 7, "method": "tools/call", "params": map[string]any{"name": name, "arguments": input}}}})).Response.Response.MCP.Result
	if len(result.Content) != 1 {
		r.Fatalf("%+v", result)
	}
	return result.Content[0].Text, !result.IsError
}

type started struct {
	Args  []string          `json:"args"`
	Env   []string          `json:"env"`
	Files map[string]string `json:"files"`
	Cwd   string            `json:"cwd"`
}

func (r *try) starts() (all []started) {
	r.Helper()
	for line := range strings.Lines(r.file("started")) {
		if !strings.HasSuffix(line, "\n") {
			break // it is being written
		}
		var s started
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			r.Fatal(err)
		}
		all = append(all, s)
	}
	return all
}

func reason(t *testing.T, err error) protocol.Reason {
	t.Helper()
	var f *agents.Failure
	if !errors.As(err, &f) {
		t.Fatalf("no reason: %v", err)
	}
	return f.Reason
}

// both runs a test without the sandbox and in it.
func both(t *testing.T, test func(*testing.T, bool)) {
	t.Run("without the sandbox", func(t *testing.T) { test(t, false) })
	t.Run("in the sandbox", func(t *testing.T) { test(t, true) })
}

func TestHowItStarts(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		s := r.starts()[0]
		args, env := strings.Join(s.Args, " "), strings.Join(s.Env, "\n")
		if strings.Contains(args+env, "FIRSTKEY") {
			t.Error("the key is where others can see it")
		}
		if !strings.Contains(s.Files["--mcp-config"], "FIRSTKEY") || !strings.Contains(s.Files["--mcp-config"], `"timeout":3600000`) {
			t.Error(s.Files["--mcp-config"])
		}
		for _, want := range []string{"--setting-sources= ", "--permission-prompt-tool stdio", "--permission-mode manual", "--strict-mcp-config", "--effort low", "thinking-agent"} {
			if !strings.Contains(args, want) {
				t.Errorf("%q isn't in %s", want, args)
			}
		}
		if strings.Contains(args, "bypass") || strings.Contains(args, "dangerously") || strings.Contains(args, "--restricted") != boxed {
			t.Error(args)
		}
		if strings.Contains(env, "of another one") {
			t.Error("it has variables of another agent")
		}
		if s.Cwd != r.folder || !strings.Contains(s.Files["--append-system-prompt-file"], "TANGERINE") {
			t.Error(s.Cwd, s.Files["--append-system-prompt-file"])
		}
		if !strings.Contains(r.file("heard"), first) {
			t.Error(r.file("heard"))
		}
		r.stop()
		r.ends()
		if _, err := os.Stat(r.runner.folder()); err == nil {
			t.Error("its files stayed")
		}
	})
}

func TestTheSettingsOfClaudeCode(t *testing.T) {
	job := agents.Job{Folder: "/home/sam/dev", Settings: settings.Defaults(), Sandbox: protocol.SandboxOn}
	s := settingsFor(job)
	if slices.Contains(s.Permissions.Allow, "Edit(//home/sam/dev/**)") != (runtime.GOOS == "linux") || !s.DisableAllHooks || !s.Permissions.BlockReads {
		t.Errorf("%+v", s)
	}
	for _, rule := range []string{"Edit(//home/sam/dev/**/.git)", "Edit(//home/sam/dev/**/.git/**)", "Edit(//home/sam/dev/**/.mcp.json)", "Edit(//home/sam/dev/**/.claude/settings.json)"} {
		if !slices.Contains(s.Permissions.Deny, rule) {
			t.Error("no rule", rule)
		}
	}
	job.Folder = "/home/sam/a(b)"
	if s := settingsFor(job); strings.Contains(fmt.Sprint(s.Permissions), "a(b)") {
		t.Errorf("%+v", s)
	}
	job.Folder = "/home/sam/dev"
	job.Settings.Permissions.Edit, job.Settings.Permissions.Internet = protocol.Ask, protocol.Never
	s = settingsFor(job)
	if len(s.Permissions.Allow) != 0 || !strings.Contains(strings.Join(s.Permissions.Deny, " "), "WebFetch") || strings.Contains(tools(job), "Web") {
		t.Errorf("%+v", s)
	}
	job.Settings.Permissions.Edit = protocol.Never
	if strings.Contains(tools(job), "Read") || strings.Contains(tools(job), "Edit") {
		t.Error(tools(job))
	}
	job.Settings.Permissions.Internet = protocol.Listed
	if !internet(job) || !strings.Contains(tools(job), "WebFetch") {
		t.Error("with a list, the filter decides, and not Claude Code")
	}
}

func TestPermissions(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.job.Settings.Permissions.Deploy = protocol.Never
		r.start()
		command := func(c string) string {
			t.Helper()
			return r.may("Bash", map[string]any{"command": c, "description": "nothing bad"})
		}
		file := func(tool, path string) string { t.Helper(); return r.may(tool, map[string]any{"file_path": path}) }
		yes := func(got string) {
			t.Helper()
			if got != "yes" {
				t.Error(got)
			}
		}
		refused := func(got, why string) {
			t.Helper()
			if !strings.HasPrefix(got, "no: ") || !strings.Contains(got, why) {
				t.Errorf("%q, and not %q", got, why)
			}
		}
		yes(command("npm test"))
		yes(command("git add . && git commit -m 'Fix deploy'"))
		refused(command("git push origin feature"), "tool push")
		refused(command("timeout 5 git push origin main"), "tool push")
		refused(command("npm run deploy"), "(deploy)")
		refused(command(""), "no command")
		refused(r.may("Bash", map[string]any{"command": 7}), "no command")
		yes(file("Edit", r.folder+"/README.md"))
		yes(file("Write", "new.txt"))
		refused(file("Edit", r.folder+"/.git/config"), "can't change")
		refused(file("Write", r.folder+"/.mcp.json"), "can't change")
		refused(file("Write", r.folder+"/x/../.claude/settings.json"), "can't change")
		refused(file("Read", r.runner.Store.File()), "settings of Outpost")
		refused(file("Edit", r.runner.Store.Folder+"/new"), "settings of Outpost")
		if boxed {
			refused(file("Read", r.home+"/.ssh/id"), "outside")
			refused(file("Read", r.home+"/.claude/.credentials.json"), "outside")
			refused(file("Write", r.home+"/dev/other/code"), "outside")
			refused(file("Write", r.folder+"-2/code"), "outside")
			yes(file("Write", "/tmp/x"))
		} else {
			yes(file("Read", r.home+"/.ssh/id")) // as the setup says
		}
		yes(r.may("WebFetch", map[string]any{"url": "https://example.com"}))
		yes(r.may("Task", map[string]any{"prompt": "x"}))
		refused(r.may("RemoteTrigger", map[string]any{}), "don't have")
		refused(r.may("mcp__gmail__send", map[string]any{}), "don't have")
		if q := r.questions(); len(q) != 0 {
			t.Error("somebody was asked:", q)
		}
	})
}

func TestLinksOutOfTheFolder(t *testing.T) {
	r := computer(t, true)
	link(t, filepath.Join(r.home, ".ssh"), filepath.Join(r.folder, "link"))
	link(t, filepath.Join(r.home, "nowhere"), filepath.Join(r.folder, "dangling"))
	if runtime.GOOS != "windows" { // A junction can't lead to a file
		os.Remove(r.folder + "/CLAUDE.md")
		os.Symlink(r.home+"/.ssh/id", r.folder+"/CLAUDE.md")
	}
	r.start()
	for _, path := range []string{"/link/id", "/link/new", "/dangling"} {
		if may := r.may("Write", map[string]any{"file_path": r.folder + path}); !strings.Contains(may, "outside") {
			t.Error(path, may)
		}
	}
	if strings.Contains(r.starts()[0].Files["--append-system-prompt-file"], "SECRET") {
		t.Error("a link instead of CLAUDE.md gave it a file of the person")
	}
}

func TestWhereALinkLeads(t *testing.T) {
	home := homeFolder(t)
	folder, secret := filepath.Join(home, "shop"), filepath.Join(home, "secret")
	for _, d := range []string{folder, secret} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(secret, "CLAUDE.md"), []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	link(t, secret, filepath.Join(folder, ".claude"))
	link(t, filepath.Join(home, "nowhere"), filepath.Join(folder, "dangling"))
	for path, want := range map[string]string{
		filepath.Join(folder, ".claude", "CLAUDE.md"):   filepath.Join(secret, "CLAUDE.md"),
		filepath.Join(folder, ".claude", "new", "file"): filepath.Join(secret, "new", "file"),
		filepath.Join(folder, "new"):                    filepath.Join(folder, "new"),
		filepath.Join(folder, "dangling"):               string(filepath.Separator),
	} {
		if got := resolved(path); !strings.EqualFold(got, want) { // Windows has no upper and lower case
			t.Errorf("%s leads to %s, and not %s", path, got, want)
		}
	}
	if got := ofProject(home, folder); strings.Contains(got, "SECRET") {
		t.Error("a link gave the agent a file from elsewhere:", got)
	}
}

func TestAsk(t *testing.T) {
	r := computer(t, true)
	p := &r.job.Settings.Permissions
	p.Commands, p.Edit, p.Deploy, p.PushMain = protocol.Ask, protocol.Ask, protocol.Ask, protocol.Never
	r.start()
	asks := func(answer bool, tool string, input map[string]any, exact string) string {
		t.Helper()
		before := len(r.questions())
		name := r.begin(wants(tool, input))
		r.eventually("a question", func() bool { return len(r.questions()) > before })
		if got := r.questions()[before]; got != exact {
			t.Errorf("%q, and not %q", got, exact)
		}
		fake.Never(t, "it goes on without an answer", func() bool { _, err := os.Stat(r.folder + "/done/" + name); return err == nil })
		r.answers <- answer
		return r.read(r.result(name)).Response.Response.Behavior
	}
	run := map[string]any{"command": "npm test", "description": "Something else"}
	if asks(true, "Bash", run, "commands: npm test") != "allow" || asks(false, "Bash", run, "commands: npm test") != "deny" {
		t.Error("the answer doesn't count")
	}
	if asks(true, "Bash", run, "commands: npm test") != "allow" {
		t.Error("an answer was remembered")
	}
	asks(true, "Bash", map[string]any{"command": "npm test && npm run deploy"}, "deploy: npm test && npm run deploy")
	// Also when it isn't called by that name alone. What only a script says, the Docker of Outpost refuses
	for _, push := range []string{"docker push r.example/shop:1", "/usr/bin/docker push r.example/shop:1", "docker login -u a --password-stdin r.example < key && docker push r.example/shop:1", "docker build --push -t r.example/shop:1 .",
		"sh -c 'docker push r.example/shop:1'", "podman push r.example/shop:1", "npx cdk publish-assets Shop"} {
		asks(false, "Bash", map[string]any{"command": push}, "deploy: "+push)
	}
	asks(true, "Edit", map[string]any{"file_path": r.folder + "/README.md", "new_string": "x"}, "edit: "+settings.Show(filepath.Join(r.folder, "README.md")))
	before := len(r.questions())
	if r.may("Read", map[string]any{"file_path": r.folder + "/README.md"}) != "yes" || len(r.questions()) != before {
		t.Error("reading was asked about")
	}
	if got := r.may("Bash", map[string]any{"command": "echo " + strings.Repeat("x", protocol.MaxExact)}); !strings.Contains(got, "too long") {
		t.Error(got)
	}

	// The turn is interrupted while the person thinks
	before = len(r.questions())
	name := r.begin(wants("Bash", run))
	r.eventually("a question", func() bool { return len(r.questions()) > before })
	r.do(map[string]any{"cancel": name})
	r.eventually("it is taken back", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return r.withdrew == 1 })
	fake.Never(t, "it got an answer", func() bool { _, err := os.Stat(r.folder + "/done/" + name); return err == nil })
}

// Every permission that a command is asked for is said, with what set it off. None of it changes what is asked.
func TestWhyItIsAsked(t *testing.T) {
	r := computer(t, true)
	p := &r.job.Settings.Permissions
	p.Commands, p.Commit, p.Deploy = protocol.Ask, protocol.Ask, protocol.Ask
	r.start()
	for command, want := range map[string]string{
		"npm publish --registry http://localhost:4873": "deploy npm publish, commands",
		"./deploy-prod.sh": "deploy, commands", // it is all of the command
		`git commit -am "New prices" && ./deploy-prod.sh`: "deploy ./deploy-prod.sh, commands, commit git commit",
		"git commit -m x": "commit git commit",
		"make test":       "commands",
	} {
		before := len(r.questions())
		r.host.answers <- false
		r.may("Bash", map[string]any{"command": command})
		r.host.mu.Lock()
		got := r.why[before:]
		r.host.mu.Unlock()
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s: %q, and not %q", command, got, want)
		}
	}
}

func TestNever(t *testing.T) {
	r := computer(t, true)
	p := &r.job.Settings.Permissions
	p.Commands, p.Commit, p.PullRequest, p.Internet = protocol.Never, protocol.Never, protocol.Never, protocol.Never
	r.start()
	for _, command := range []string{"npm test", "git commit -m x", "git switch -c x", "git push"} {
		if may := r.may("Bash", map[string]any{"command": command}); may == "yes" {
			t.Error(command)
		}
	}
	if may := r.may("Bash", map[string]any{"command": "git status"}); may != "yes" {
		t.Error(may)
	}
	if may := r.may("WebFetch", map[string]any{"url": "https://example.com"}); may == "yes" {
		t.Error("it has the internet")
	}
	if runtime.GOOS == "windows" {
		if got := r.run("curl -sS -m 5 https://example.com 2>&1"); !strings.Contains(got, "FAILED") {
			t.Error("commands have the internet", got)
		}
	} else if got := r.run("cat /proc/net/route"); strings.Count(strings.TrimSpace(got), "\n") > 0 {
		t.Error("commands have the internet", got)
	}
}

func TestTheSandbox(t *testing.T) {
	r := computer(t, true)
	login := r.home + "/.deploy/credentials"
	r.write(".deploy/credentials", "SECRET")
	r.job.Logins, r.job.Settings.Permissions.Deploy = []string{login}, protocol.Ask
	r.start()
	for _, path := range []string{"/.ssh/id", "/.claude/.credentials.json", "/.claude.json", "/dev/other/code", "/.config/cloudready-outpost/settings.json"} {
		if got := r.run("cat " + quoted(r.home+path)); !closed(got) {
			t.Errorf("a command could open %s: %s", path, got)
		}
	}
	if got := r.run("cat " + quoted(login)); strings.Contains(got, "SECRET") {
		t.Error("every command could open the login for deploying")
	}
	if got := r.do(map[string]any{"own": r.home + "/.claude/.credentials.json"}); got != "SECRET-LOGIN" {
		t.Error("the agent doesn't have its login", got)
	}
	if got := r.do(map[string]any{"own": r.runner.Store.File()}); !strings.Contains(got, "FAILED") {
		t.Error("the agent can open the settings", got)
	}
	if got := r.run("echo x > new; cat new"); got != "x\n" {
		t.Error(got)
	}
	files, _ := filepath.Glob(r.runner.folder() + "/*/box/agent/mcp.json")
	if len(files) != 1 {
		t.Fatal("there is no file with the key", files)
	}
	if got := r.run("cat " + quoted(files[0])); !closed(got) {
		t.Error("a command could open the key", got)
	}
	if got := r.do(map[string]any{"own": files[0]}); !strings.Contains(got, "FIRSTKEY") {
		t.Error("the agent can't open the files that it starts with", got)
	}
	// With "Ask", the login for deploying is only there for the command that was allowed, and once
	r.answers <- true
	a := r.read(r.do(wants("Bash", map[string]any{"command": "./deploy.sh; cat " + quoted(login), "timeout": 5}))).Response.Response
	var input struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	if err := json.Unmarshal(a.Input, &input); err != nil || input.Timeout != 5 {
		t.Fatal(a, err)
	}
	if got := r.run(input.Command); !strings.Contains(got, "SECRET") {
		t.Error("the login isn't there", got)
	}
	if got := r.run(input.Command); strings.Contains(got, "SECRET") {
		t.Error("the login was there twice")
	}
	r.run("mkdir -p .claude; echo '{}' > .claude/settings.json")
	r.says(map[string]any{"type": "result", "subtype": "success"})
	r.eventually("the person hears about the new file", func() bool { return strings.Contains(r.logged(), filepath.Join(".claude", "settings.json")) })
}

// Ask is in TestTheSandbox.
func TestLoginsForDeploying(t *testing.T) {
	for is, open := range map[protocol.Permission]bool{protocol.Never: false, protocol.Allow: true} {
		t.Run(string(is), func(t *testing.T) {
			r := computer(t, true)
			login := r.home + "/.deploy/credentials"
			r.write(".deploy/credentials", "MADE-UP-SECRET")
			r.write(".deploy/other", "ANOTHER-SECRET")
			r.job.Logins, r.job.Settings.Permissions.Deploy = []string{login}, is
			r.start()
			for range 2 {
				if got := r.run("cat " + quoted(login)); strings.Contains(got, "MADE-UP-SECRET") != open {
					t.Error(got)
				}
			}
			if got := r.may("Bash", map[string]any{"command": "npm run deploy"}); (got == "yes") != open || len(r.questions()) > 0 {
				t.Error(got, r.questions())
			}
			if got := r.run("echo x > " + quoted(login) + "; cat " + quoted(r.home+"/.deploy/other")); strings.Contains(got, "ANOTHER-SECRET") {
				t.Error("what is beside it is open", got)
			}
			if data, _ := os.ReadFile(login); string(data) != "MADE-UP-SECRET" {
				t.Error("a command changed the login")
			}
			if strings.Contains(r.logged(), "SECRET") {
				t.Error(r.logged())
			}
		})
	}
}

func TestInstructionsAboutLogins(t *testing.T) {
	for _, c := range []struct {
		is     protocol.Permission
		logins []string
		want   string
	}{
		{protocol.Never, []string{"/home/sam/.aws"}, ""},
		{protocol.Ask, nil, "# outpost-login: AWS"},
		{protocol.Ask, []string{"/home/sam/.aws"}, "only there while the command runs"},
		{protocol.Allow, []string{"/home/sam/.aws"}, "Only use it to deploy"},
	} {
		job := agents.Job{Folder: t.TempDir(), Settings: settings.Defaults(), Logins: c.logins, Sandbox: protocol.SandboxOn}
		job.Settings.Permissions.Deploy = c.is
		got := instructions(job, repositories.Found{}, job.Folder, noPorts{}, false)
		if !strings.Contains(got, c.want) || c.want == "" && strings.Contains(got, "login for deploying") || strings.Contains(got, ".aws") {
			t.Errorf("%s with %v: %s", c.is, c.logins, got)
		}
		pushes := "Docker doesn't run"
		if docker.Supported() {
			pushes = "`docker push`"
		}
		if has := strings.Contains(got, "connect_aws") && strings.Contains(got, pushes) && strings.Contains(got, "Never ask the person to run a command"); has != (c.is != protocol.Never) || strings.Contains(got, "outpost logins") {
			t.Errorf("%s: %s", c.is, got)
		}
	}
	job := agents.Job{Folder: t.TempDir(), Settings: settings.Defaults(), Sandbox: protocol.SandboxOn}
	job.Settings.ChatLogins = protocol.Never
	if got := instructions(job, repositories.Found{}, job.Folder, noPorts{}, false); strings.Contains(got, "outpost-login") || !strings.Contains(got, "open no logins") {
		t.Error("with chat-logins never:", got)
	}
}

func TestInstructionsAboutGitBash(t *testing.T) {
	job := agents.Job{Folder: t.TempDir(), Settings: settings.Defaults(), Sandbox: protocol.SandboxOn}
	for _, box := range []sandbox.Box{noPorts{}, nil} { // it only crashes in the sandbox
		want := runtime.GOOS == "windows" && box != nil
		if got := instructions(job, repositories.Found{}, job.Folder, box, false); strings.Contains(got, "2>&1 | cat >log") != want {
			t.Errorf("in a sandbox: %v: %s", box != nil, got)
		}
	}
}

type noPorts struct{ sandbox.Box }

func (noPorts) Ports() []int { return nil }

func TestOnlyTheseWebsites(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "CloudReady") }))
	defer site.Close()
	for _, is := range []protocol.Permission{protocol.Listed, protocol.Never} {
		t.Run(string(is), func(t *testing.T) {
			r := computer(t, true)
			r.job.Settings.Server, r.job.Settings.Permissions.Internet = site.URL, is
			r.start()
			// The agent itself reaches CloudReady, and nothing that isn't needed or on the list
			if got := r.do(map[string]any{"reach": site.URL}); got != "200 OK CloudReady" {
				t.Error(got)
			}
			if got := r.do(map[string]any{"reach": "http://not-on-the-list.example/"}); !strings.Contains(got, "403") {
				t.Error(got)
			}
			if got := r.run("curl -sS -m 5 " + site.URL + " 2>&1"); strings.Contains(got, "CloudReady") {
				t.Error("a command reaches this computer", got)
			}
			got := r.run("curl -sS -m 5 http://neither.example/ 2>&1")
			listed := is == protocol.Listed
			if strings.Contains(got, "Outpost refused") != listed {
				t.Error(got)
			}
			r.eventually("it is in the log", func() bool { return strings.Contains(r.logged(), "not-on-the-list.example") })
			if listed {
				r.eventually("the agent hears it", func() bool { return strings.Contains(r.file("heard"), "websites --add neither.example") })
			} else if strings.Contains(r.file("heard"), "websites --add") {
				t.Error("it was told to use the list, which doesn't count")
			}
		})
	}
}

// On Windows, the sandbox can't open a server of this computer. Only a filter leads there.
func TestCloudReadyOnThisComputerOnWindows(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only on Windows")
	}
	cloudready := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "here") }))
	defer cloudready.Close()
	named := strings.Replace(cloudready.URL, "127.0.0.1", "localhost", 1)
	r := computer(t, true)
	r.job.Settings.Server, r.job.Address = named, named+"/mcp/FIRSTKEY"
	err := r.runner.Run(t.Context(), r.job, r.host)
	if reason(t, err) != protocol.NoSandbox || !strings.Contains(err.Error(), "Never") || r.file("started") != "" {
		t.Error("with the internet open:", err)
	}
	r.job.Settings.Permissions.Internet = protocol.Never
	r.start()
	if got := r.do(map[string]any{"reach": named}); got != "200 OK here" {
		t.Error("the agent doesn't reach a CloudReady on this computer:", got)
	}
	if got := r.run("curl -sS -m 3 " + cloudready.URL + " 2>&1"); strings.Contains(got, "here") {
		t.Error("a command reaches it", got)
	}
}

func TestCloudReadyOnThisComputer(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("see TestCloudReadyOnThisComputerOnWindows")
	}
	answers := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, "here") })
	cloudready, other := httptest.NewServer(answers), httptest.NewServer(answers)
	defer cloudready.Close()
	defer other.Close()
	r := computer(t, true)
	named := strings.Replace(cloudready.URL, "127.0.0.1", "localhost", 1)
	r.job.Address = named + "/mcp/FIRSTKEY"
	r.start()
	if got := r.do(map[string]any{"reach": cloudready.URL}); got != "200 OK here" {
		t.Error("the agent doesn't reach a CloudReady on this computer:", got)
	}
	if got := r.starts()[0].Files["--mcp-config"]; !strings.Contains(got, cloudready.URL+"/mcp/FIRSTKEY") {
		t.Error("it can end up at the address that nobody answers on:", got)
	}
	if got := r.do(map[string]any{"reach": other.URL}); !strings.Contains(got, "FAILED") {
		t.Error("it reaches another server on this computer")
	}
	if got := r.run("curl -sS -m 3 " + other.URL + " 2>&1"); !strings.Contains(got, "FAILED") {
		t.Error("a command reaches another server on this computer")
	}
}

func TestCommandOutsideOfTheBox(t *testing.T) {
	for _, tool := range []string{"Bash", "PowerShell"} {
		t.Run(tool, func(t *testing.T) {
			r := computer(t, true)
			r.start()
			use := func(id string) map[string]any {
				return map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": map[string]any{}}}}}
			}
			result := func(id string) map[string]any {
				return map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "x"}}}}
			}
			r.says(use("toolu_" + tool))
			r.may(tool, map[string]any{"command": "git status"})
			r.run("true")
			r.says(result("toolu_" + tool))
			time.Sleep(200 * time.Millisecond)
			r.says(use("toolu_" + tool))
			r.may(tool, map[string]any{"command": "git status"})
			r.begin(map[string]any{"line": result("toolu_" + tool)}) // and none was in the box. It can be stopped before it notes that it said this
			if err := r.ends(); reason(t, err) != protocol.NoSandbox {
				t.Error(err)
			}
		})
	}
}

// The tool PowerShell has the same permissions as Bash, and its commands are read as PowerShell reads them.
func TestCommandsOfPowerShell(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		h := hub.New(t)
		os.Remove(r.folder + "/README.md")
		h.Project(r.folder)
		r.job.Settings.Permissions.Deploy = protocol.Never
		r.start()
		command := func(c string) string { t.Helper(); return r.may("PowerShell", map[string]any{"command": c}) }
		for c, why := range map[string]string{
			"git push": "tool push", `& "C:\Program Files\Git\cmd\git.exe" push origin main`: "tool push", "if ($?) { git pu`sh }": "tool push",
			`cmd /c "git push"`: "tool push", "gh pr create --fill": "tool pull_request", "gh pr merge 3": "tool merge", "npm.cmd run deploy": "(deploy)",
		} {
			if got := command(c); !strings.HasPrefix(got, "no: ") || !strings.Contains(got, why) {
				t.Errorf("%s: %q, and not %q", c, got, why)
			}
		}
		if got := command("git commit --allow-empty -m \"say `\"git push`\" later\""); got != "yes" {
			t.Error(got)
		}
		// What it is told to run afterwards is a command of PowerShell then
		hub.Git(t, r.folder, "push", "-q", filepath.Join(h.Folder, "shop.git"), "feature:theirs")
		text, ok := r.tool("fetch", map[string]any{})
		if !ok || !strings.Contains(text, "with the PowerShell tool") || !strings.Contains(text, "ForEach-Object") {
			t.Fatal(text)
		}
		if then := text[strings.LastIndex(text, "\n")+1:]; command(then) != "yes" {
			t.Error("it may not run what it was told", then)
		}
		if got := r.may("Bash", map[string]any{"command": "git status"}); got != "yes" {
			t.Error(got)
		}
		if text, ok := r.tool("fetch", map[string]any{}); !ok || strings.Contains(text, "with the PowerShell tool") {
			t.Error(text)
		}
	})
}

// An agent without Bash starts out with PowerShell.
func TestOnlyPowerShell(t *testing.T) {
	r := computer(t, false)
	h := hub.New(t)
	os.Remove(r.folder + "/README.md")
	h.Project(r.folder)
	r.start()
	r.says(map[string]any{"type": "system", "subtype": "init", "session_id": "session-1", "tools": []string{"Task", "PowerShell"}})
	hub.Git(t, r.folder, "push", "-q", filepath.Join(h.Folder, "shop.git"), "feature:theirs")
	if text, ok := r.tool("fetch", map[string]any{}); !ok || !strings.Contains(text, "with the PowerShell tool") {
		t.Error(text)
	}
}

func TestPushes(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		h := hub.New(t)
		os.Remove(r.folder + "/README.md")
		h.Project(r.folder)
		r.job.Settings.Permissions.PushMain = protocol.Never
		r.start()
		if text, ok := r.tool("push", map[string]any{"branch": "main"}); ok || h.Has() != "main:first" {
			t.Error("main was pushed", text)
		}
		text, ok := r.tool("push", map[string]any{"branch": "feature"})
		if !ok || h.Has() != "feature:third main:first" {
			t.Fatal(text, h.Has())
		}
		then := text[strings.LastIndex(text, "\n")+1:]
		if may := r.may("Bash", map[string]any{"command": then}); may != "yes" {
			t.Error(may)
		}
		if got := r.run(then + " && git rev-parse origin/feature"); strings.Contains(got, "FAILED") {
			t.Error(got)
		}
		// Without having asked, and with something unknown
		if text, ok := r.use("push", map[string]any{"branch": "main"}); ok || h.Has() != "feature:third main:first" {
			t.Error("a tool ran without permission", text)
		}
		if text, ok := r.tool("push", map[string]any{"branch": "feature", "command": "x"}); ok {
			t.Error(text)
		}
		if boxed {
			if got := r.run("git push origin HEAD:main 2>&1"); h.Has() != "feature:third main:first" {
				t.Error("a script could push to main", got)
			}
		}
		// What someone else pushed
		other := t.TempDir()
		hub.Git(t, other, "clone", "-q", h.Folder+"/shop.git", ".")
		hub.Git(t, other, "switch", "-qc", "theirs")
		hub.Git(t, other, "commit", "-q", "--allow-empty", "-m", "of someone else")
		hub.Git(t, other, "push", "-q", "origin", "theirs")
		text, ok = r.tool("fetch", map[string]any{})
		if !ok {
			t.Fatal(text)
		}
		then = text[strings.LastIndex(text, "\n")+1:]
		if may := r.may("Bash", map[string]any{"command": then}); may != "yes" {
			t.Error(may)
		}
		if got := r.run(then + " && git log -1 --format=%s origin/theirs"); !strings.Contains(got, "of someone else") {
			t.Error(then, got)
		}
	})
}

func TestPushToMainThatAsks(t *testing.T) {
	r := computer(t, true)
	h := hub.New(t)
	os.Remove(r.folder + "/README.md")
	h.Project(r.folder)
	r.job.Settings.Permissions.PushMain = protocol.Ask
	r.start()
	r.answers <- false
	if text, ok := r.tool("push", map[string]any{"branch": "main"}); ok || h.Has() != "main:first" {
		t.Error("it was pushed", text)
	}
	r.answers <- true
	if text, ok := r.tool("push", map[string]any{"branch": "main"}); !ok || h.Has() != "main:second" {
		t.Error(text, h.Has())
	}
	if q := r.questions(); len(q) != 2 || q[1] != "pushMain: git push "+h.Address+" main" {
		t.Error(q)
	}
	if text, ok := r.use("push", map[string]any{"branch": "main"}); ok {
		t.Error("the answer counted twice", text)
	}
}

func TestCrash(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		r.begin(map[string]any{"exit": 3})
		r.eventually("it is started once more", func() bool { return len(r.starts()) == 2 && strings.Contains(r.file("heard"), "started again") })
		s := r.starts()[1]
		if !strings.Contains(strings.Join(s.Args, " "), "--resume session-1") || !strings.Contains(s.Files["--mcp-config"], "NEWKEY1") {
			t.Errorf("%+v", s)
		}
		r.begin(map[string]any{"exit": 3})
		err := r.ends()
		if reason(t, err) != protocol.Crashed || !strings.Contains(err.Error(), "something broke") {
			t.Error(err)
		}
		if len(r.starts()) != 2 {
			t.Error("it was started again and again")
		}
		if r.running != 2 { // once for each time that it began
			t.Error(r.running)
		}
	})
}

func TestWhyItDoesNotStart(t *testing.T) {
	start := func(r *try) error { return r.runner.Run(r.Context(), r.job, r.host) }
	r := computer(t, false)
	r.write(".claude/version", "1.0.2 (Claude Code)")
	if err := start(r); reason(t, err) != protocol.Outdated {
		t.Error(err)
	}
	os.Remove(r.home + "/.claude/version")
	os.Remove(r.home + "/.claude/.credentials.json")
	if err := start(r); reason(t, err) != protocol.NotLoggedIn {
		t.Error(err)
	}
	r.write(".claude/silent", "") // only says it when it runs
	if err := start(r); reason(t, err) != protocol.NotLoggedIn {
		t.Error(err)
	}
	t.Setenv("PATH", t.TempDir())
	if err := start(r); reason(t, err) != protocol.NotInstalled {
		t.Error(err)
	}
	for _, one := range [][3]string{{"2.1.355", "2.1.356", "older"}, {"2.1.356", "2.1.356", ""}, {"2.2.0", "2.1.356", ""}, {"3.0.0", "2.1.356", ""}, {"2.0.999", "2.1.356", "older"}, {"", "2.1.356", "older"}} {
		if older(one[0], one[1]) != (one[2] != "") {
			t.Error(one)
		}
	}
}

func TestNoAgentWithoutTheSandbox(t *testing.T) {
	r := computer(t, true)
	if runtime.GOOS == "windows" { // where the sandbox refuses this
		r.job.Address = "http://127.0.0.1:9/mcp/FIRSTKEY"
		if err := r.runner.Run(t.Context(), r.job, r.host); reason(t, err) != protocol.NoSandbox {
			t.Error(err)
		}
		if r.file("started") != "" {
			t.Error("it was started without the sandbox")
		}
		return
	}
	tools := t.TempDir() // without bwrap and pasta
	for _, name := range []string{"git", "bash", "sh"} {
		p, _ := exec.LookPath(name)
		os.Symlink(p, filepath.Join(tools, name))
	}
	os.WriteFile(tools+"/pasta", []byte("#!/bin/sh\necho it does not work >&2; exit 1\n"), 0o755)
	t.Setenv("PATH", r.home+"/bin:"+tools)
	if err := r.runner.Run(t.Context(), r.job, r.host); reason(t, err) != protocol.NoSandbox {
		t.Error(err)
	}
	if r.file("started") != "" {
		t.Error("it was started without the sandbox")
	}
}

func TestAnotherTryWhenAPortIsTaken(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("only pasta listens on them before the agent starts")
	}
	r := computer(t, true)
	// It is only there once, and the real one is found after it
	tools := t.TempDir()
	os.WriteFile(tools+"/pasta", []byte("#!/bin/sh\nrm \"$0\"\necho 'Listen failed for HOST TCP port 127.0.0.1/22300: Address already in use' >&2\nexit 1\n"), 0o755)
	t.Setenv("PATH", tools+":"+os.Getenv("PATH"))
	r.start()
	if _, err := os.Stat(tools + "/pasta"); err == nil || !strings.Contains(r.logged(), "Trying again with other ports") {
		t.Error(err, r.logged())
	}
}

func TestNothingStaysBehind(t *testing.T) {
	if _, err := exec.LookPath("ps"); err != nil {
		t.Skip("ps isn't installed, and this test looks for processes with it")
	}
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		// A server that cut itself loose. The number is only in its name
		mark := fmt.Sprintf("7%d", time.Now().UnixNano()%1_000_000_000)
		r.run("(setsid sleep " + mark + " >/dev/null 2>&1 &); sleep 0.2")
		here := func() bool {
			out, _ := exec.Command("ps", "-axo", "args=").Output()
			return strings.Contains(string(out), "sleep "+mark) || strings.Contains(string(out), r.home+"/bin/claude")
		}
		if runtime.GOOS != "linux" {
			t.Skip("only looked at on Linux")
		}
		if !here() {
			t.Fatal("the server doesn't run")
		}
		r.stop()
		r.ends()
		if here() {
			t.Error("something stayed behind")
		}
	})
}

// Claude Code can stop to read what it is told, such as when it was suspended.
func TestItEndsAlsoWhenItDoesNotRead(t *testing.T) {
	both(t, func(t *testing.T, boxed bool) {
		r := computer(t, boxed)
		r.start()
		r.do(map[string]any{"deaf": true})
		for range 2 { // it reads one more line
			r.begin(wants("Read", map[string]any{"file_path": filepath.Join(r.folder, "README.md"), "more": strings.Repeat("x", 1<<20)})) // which is in the answer
		}
		r.says(turn(false)) // so that it is told something too
		time.Sleep(200 * time.Millisecond)
		r.stop()
		r.ends()
	})
}

func turn(isError bool) map[string]any {
	return map[string]any{"type": "result", "subtype": "success", "is_error": isError, "result": "x"}
}

func TestBackIntoItsChat(t *testing.T) {
	r := computer(t, false)
	r.start()
	told := func(text string) int { return strings.Count(r.file("heard"), text) }
	r.says(turn(false))
	r.eventually("it is told to listen", func() bool { return told("Call listen again.") == 1 })
	if r.keys != 0 {
		t.Error("it got a new key at once")
	}
	r.says(turn(false)) // it didn't help
	r.eventually("it gets a new key", func() bool { return told("NEWKEY1") == 1 && told("You have a new connection") == 1 })
	if !strings.Contains(r.file("heard"), "mcp_set_servers") {
		t.Error(r.file("heard"))
	}
	// It hears the chat again, so the next time begins from the start
	r.says(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": "l1", "name": listen, "input": map[string]any{}}}}})
	r.says(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": "l1", "content": "<message>hi</message>"}}}})
	r.eventually("the menu knows", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return strings.HasSuffix(fmt.Sprint(r.working), "false true]")
	})
	r.says(turn(false))
	r.eventually("it is only told", func() bool { return told("Call listen again.") == 3 })
	if r.keys != 1 {
		t.Error(r.keys)
	}
}

// Each turn costs something, so an agent that can't get into its chat isn't told again forever.
func TestItNeverGetsIntoItsChat(t *testing.T) {
	r := computer(t, false)
	r.start()
	r.says(map[string]any{"type": "system", "subtype": "init", "session_id": "session-1", "mcp_servers": []any{map[string]any{"name": "cloudready", "status": "failed"}}})
	for i := range 3 {
		r.says(turn(false))
		r.eventually("a new key", func() bool { return strings.Count(r.file("heard"), "You have a new connection") == i+1 })
	}
	r.begin(map[string]any{"line": turn(false)}) // not waited for: it can be stopped before it notes that it said this
	if err := r.ends(); reason(t, err) != protocol.Crashed || strings.Contains(r.file("heard"), "Call listen again.\"\n") && r.keys != 3 {
		t.Error(err, r.keys)
	}
}

func TestLocal(t *testing.T) {
	for address, port := range map[string]int{"https://cloudready.dev/mcp/x": 0, "http://localhost:5185/mcp/x": 5185, "http://127.0.0.1/mcp/x": 80, "https://10.0.0.1/": 0, "%": 0} {
		if got := local(address); got != port {
			t.Error(address, got)
		}
	}
}

func TestAfterTheConnectionIsBack(t *testing.T) {
	r := computer(t, false)
	r.runner.Pauses = []time.Duration{time.Hour}
	r.start()
	r.reconnect()
	fake.Never(t, "one that works is interrupted", func() bool { return strings.Contains(r.file("heard"), "Call listen again.") })
	r.says(turn(true))
	fake.Never(t, "it is told before", func() bool { return strings.Contains(r.file("heard"), "Call listen again.") })
	r.reconnect()
	r.eventually("it is told to listen", func() bool { return strings.Contains(r.file("heard"), "Call listen again.") })
}

func TestTheToolsAreListed(t *testing.T) {
	r := computer(t, false)
	r.start()
	list := r.read(r.do(map[string]any{"request": map[string]any{"subtype": "mcp_message", "server_name": own, "message": map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}}}))
	if len(list.Response.Response.MCP.Result.Tools) != 5 {
		t.Errorf("%+v", list)
	}
	if other := r.read(r.do(map[string]any{"request": map[string]any{"subtype": "hook_callback"}})); other.Response.Subtype != "error" {
		t.Errorf("%+v", other)
	}
}

func TestInstructionsForAnAgentOfSomeoneElse(t *testing.T) {
	job := agents.Job{By: "Nora Lindqvist", Folder: t.TempDir(), Settings: settings.Defaults().For(""), Logins: []string{"/home/sam/.aws"}, Sandbox: protocol.SandboxOn}
	got := instructions(job, repositories.Found{}, job.Folder, noPorts{}, false)
	for _, want := range []string{"belongs to someone else", "show screenshots of it in the chat", "Push to main, master or the default branch, and merge pull requests: who runs this computer is asked",
		"Deploy or publish: who runs this computer is asked", "Who runs this computer chose this"} {
		if !strings.Contains(got, want) {
			t.Errorf("%q isn't in it: %s", want, got)
		}
	}
	for _, no := range []string{"OUTPOST_PORTS", "They open it as", "on the person's computer", "Nora", "outpost logins", ".aws"} {
		if strings.Contains(got, no) {
			t.Errorf("%q is in it: %s", no, got)
		}
	}
	job.Settings.OthersPushMain, job.Settings.OthersDeploy = protocol.AskThem, protocol.NeverMay
	job.Settings = job.Settings.For("")
	got = instructions(job, repositories.Found{}, job.Folder, noPorts{}, false)
	if !strings.Contains(got, "merge pull requests: the person is asked each time, in the chat") || !strings.Contains(got, "Deploy or publish: no") {
		t.Error(got)
	}
}

func TestInstructionsInANewFolder(t *testing.T) {
	job := agents.Job{Folder: t.TempDir(), Settings: settings.Defaults(), Sandbox: protocol.SandboxOn}
	const empty = "Nothing is in your folder yet"
	if got := instructions(job, repositories.Found{}, job.Folder, noPorts{}, false); !strings.Contains(got, empty) || !strings.Contains(got, "the person can clone it there themselves") {
		t.Error(got)
	}
	job.By = "Nora Lindqvist"
	if got := instructions(job, repositories.Found{}, job.Folder, noPorts{}, false); !strings.Contains(got, "only who runs this computer can clone it there") {
		t.Error(got)
	}
	os.WriteFile(filepath.Join(job.Folder, "notes.txt"), nil, 0o600)
	if got := instructions(job, repositories.Found{}, job.Folder, noPorts{}, false); strings.Contains(got, empty) {
		t.Error(got)
	}
}

func TestNoWindowForAnAgentOfSomeoneElse(t *testing.T) {
	r := &Runner{Screen: func() []string { return nil }}
	job := agents.Job{Folder: t.TempDir(), Settings: settings.Defaults(), Sandbox: protocol.SandboxOn} // not even with these settings
	if browser.Supported && r.newPage(job, &host{}, t.TempDir(), &project{}) == nil {
		t.Error("the runner has none")
	}
	if job.By = "Nora Lindqvist"; r.newPage(job, &host{}, t.TempDir(), &project{}) != nil {
		t.Error("it has one")
	}
}

func TestAnAnswerThatOpensNoLogin(t *testing.T) {
	const command = "npm run deploy"
	for _, closed := range []bool{false, true} {
		r := computer(t, true)
		r.write(".deploy/credentials", "MADE-UP-SECRET")
		r.job.Logins, r.job.Settings.Permissions.Deploy, r.host.closed = []string{r.home + "/.deploy/credentials"}, protocol.Ask, closed
		r.start()
		r.host.answers <- true
		got := r.read(r.do(wants("Bash", map[string]any{"command": command}))).Response.Response
		if same := strings.Contains(string(got.Input), `"`+command+`"`); got.Behavior != "allow" || same != closed {
			t.Errorf("closed: %v, it gets %+v", closed, got)
		}
	}
}

// What who runs the computer takes away from someone counts for the agent that works, and for a question that it waits for.
func TestPermissionsAreTakenAway(t *testing.T) {
	r := computer(t, false)
	r.job.By, r.job.Settings = "Nora Lindqvist", settings.Defaults().For("")
	r.start()
	edit := map[string]any{"file_path": filepath.Join(r.folder, "README.md")}
	make := map[string]any{"command": "make"}
	for tool, input := range map[string]map[string]any{"Edit": edit, "Read": edit, "Bash": make} {
		if got := r.may(tool, input); got != "yes" {
			t.Errorf("%s: %s", tool, got)
		}
	}
	r.change(func(s *settings.Settings) { s.Permissions.Edit, s.Permissions.Commands = protocol.Never, protocol.Ask })
	for _, tool := range []string{"Edit", "Read"} {
		if got := r.may(tool, edit); !strings.Contains(got, "doesn't allow this to agents of others") {
			t.Errorf("%s: %s", tool, got)
		}
	}
	r.host.answers <- true
	if got := r.may("Bash", make); got != "yes" || !slices.Equal(r.host.questions(), []string{"commands: make"}) {
		t.Errorf("%s, asked %q", got, r.host.questions())
	}
	// The answer to one question isn't one for what was taken away meanwhile
	r.change(func(s *settings.Settings) { s.Permissions.Commands = protocol.Allow })
	step := r.begin(wants("Bash", map[string]any{"command": "make && npm publish"}))
	r.eventually("the question", func() bool { return len(r.host.questions()) == 2 })
	r.change(func(s *settings.Settings) { s.Permissions.Commands = protocol.Never })
	r.host.answers <- true
	if got := r.read(r.result(step)).Response.Response; got.Behavior != "deny" || !strings.Contains(got.Message, "run commands") {
		t.Errorf("%+v", got)
	}
}

func TestSettingsForAnAgentOfSomeoneElse(t *testing.T) {
	job := agents.Job{Folder: t.TempDir(), Settings: settings.Defaults(), Sandbox: protocol.SandboxOn}
	mine := settingsFor(job)
	job.By, job.Settings = "Nora Lindqvist", job.Settings.For("")
	theirs := settingsFor(job)
	for _, tool := range []string{"Read", "Glob", "Grep"} {
		if slices.Contains(mine.Permissions.Ask, tool) || !slices.Contains(theirs.Permissions.Ask, tool) {
			t.Errorf("%s: %q and %q", tool, mine.Permissions.Ask, theirs.Permissions.Ask)
		}
	}
	if slices.ContainsFunc(theirs.Permissions.Allow, func(rule string) bool { return strings.HasPrefix(rule, "Edit") }) {
		t.Errorf("%q", theirs.Permissions.Allow)
	}
}

func TestToldAboutTheGraphicsCard(t *testing.T) {
	job := agents.Job{Folder: t.TempDir(), Settings: settings.Defaults(), Sandbox: protocol.SandboxOn}
	for is, want := range map[protocol.Permission]bool{protocol.Never: false, protocol.Allow: true} {
		job.Settings.Graphics = is
		if got := instructions(job, repositories.Found{}, job.Folder, noPorts{}, false); strings.Contains(got, "can use the graphics card") != want {
			t.Errorf("%s: %s", is, got)
		}
	}
}

func TestWhoSaidNo(t *testing.T) {
	r := computer(t, false)
	r.job.By, r.job.Settings = "Nora Lindqvist", settings.Defaults().For("")
	r.start()
	r.host.answers <- false
	if got := r.may("Bash", map[string]any{"command": "npm run deploy"}); !strings.Contains(got, "Who runs this computer said no") {
		t.Error(got)
	}
	r = computer(t, false)
	r.job.By, r.job.Settings = "Nora Lindqvist", settings.Defaults().For("")
	r.job.Settings.Permissions.Deploy = protocol.Never
	r.start()
	if got := r.may("Bash", map[string]any{"command": "npm run deploy"}); !strings.Contains(got, "doesn't allow this to agents of others") {
		t.Error(got)
	}
}
