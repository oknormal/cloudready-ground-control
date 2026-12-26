package claude

import (
	"encoding/json/v2"
	"path/filepath"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// asks has the agent ask whether it may run a command, and gives what it runs then. Without a yes that is "", and `said` is why.
func (r *try) asks(command string) (runs, said string) {
	r.Helper()
	a := r.read(r.do(wants("Bash", map[string]any{"command": command, "timeout": 5000}))).Response.Response
	if a.Behavior != "allow" {
		return "", a.Message
	}
	var input struct {
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	if err := json.Unmarshal(a.Input, &input); err != nil || input.Timeout != 5000 {
		r.Fatal(a, err)
	}
	return input.Command, ""
}

func TestALoginForOneCommand(t *testing.T) {
	r := computer(t, true)
	login := filepath.Join(r.home, ".aws", "credentials")
	r.start()
	const command = "# outpost-login: aws\ncat ~/.aws/credentials"
	if _, said := r.asks(command); !strings.Contains(said, "no login for AWS") || !strings.Contains(said, "connect_aws") || len(r.questions()) > 0 {
		t.Error("without a login:", said, r.questions())
	}

	r.write(".aws/credentials", "MADE-UP-SECRET") // The agent runs already
	closed := func(when string) {
		t.Helper()
		if got := r.run("cat " + quoted(login) + " ~/.aws/credentials"); strings.Contains(got, "SECRET") {
			t.Errorf("%s, every command can read it: %s", when, got)
		}
		if got := r.do(map[string]any{"own": login}); !strings.Contains(got, "FAILED") {
			t.Errorf("%s, the agent itself can read it: %s", when, got)
		}
	}
	closed("before")
	r.host.answers <- true
	runs, said := r.asks(command + "\necho x > here")
	if got := r.questions(); len(got) != 1 || got[0] != "AWS: cat ~/.aws/credentials\necho x > here" {
		t.Fatalf("asked %q, %s", got, said)
	}
	if got := r.needed(); got != "in "+r.folder {
		t.Error("asked", got)
	}
	if got := r.host.why[0]; got != "deploy" { // it is asked whatever the permissions say, and this one is set to Ask
		t.Error("why:", got)
	}
	closed("after a yes")
	if got := r.run(runs); !strings.Contains(got, "MADE-UP-SECRET") || r.file("here") != "x\n" {
		t.Error("the command:", got)
	}
	closed("after it ran")
	if got := r.run(runs); strings.Contains(got, "SECRET") || !strings.Contains(got, "allowed once") {
		t.Error("twice:", got)
	}
	if log := r.logged(); !strings.Contains(log, "Opened the login for AWS for this command only") || !strings.Contains(log, "cat ~/.aws/credentials") || strings.Contains(log, "SECRET") {
		t.Error(log)
	}

	// The same again is a new question
	r.host.answers <- false
	if runs, said := r.asks(command); runs != "" || !strings.Contains(said, "The person said no") {
		t.Error(runs, said)
	}
	// Nobody answers, and then the agent is stopped
	r.begin(wants("Bash", map[string]any{"command": command}))
	r.eventually("it asks", func() bool { return len(r.questions()) == 3 })
	r.stop()
	r.ends()
	if r.withdrew != 1 {
		t.Error("the question wasn't taken back")
	}
}

func TestWhatNobodyIsAskedAbout(t *testing.T) {
	r := computer(t, true)
	r.write(".aws/credentials", "SECRET")
	r.write(".ssh/id", "SECRET")
	r.write("dev/shop/.npmrc", "in the folder of the agent")
	link(t, filepath.Join(r.home, ".ssh"), filepath.Join(r.home, ".azure"))
	r.start()
	for command, want := range map[string]string{
		"# outpost-login: AWS\n":                            "The command is missing",
		"# outpost-login:\nls":                              "no login with that name",
		"# outpost-login: ~/.aws\nls":                       "no login with that name. Possible are: AWS, Google Cloud",
		"# outpost-login: " + r.home + "/.aws\nls":          "no login with that name",
		"# outpost-login: Git\nls":                          "For Git, use the tools",
		"# outpost-login: AWS, GitHub\nls":                  "no login with that name",
		"# outpost-login: AWS, Fly.io\nls":                  "no login for Fly.io",
		"# outpost-login: Azure\nls":                        "can't be opened here", // It leads to a login for Git
		"ls\n# outpost-login: AWS\nls":                      "the first line",
		"# outpost-login: AWS\n# outpost-login: npm\nls":    "the first line",
		"# outpost-login: AWS\ngit push":                    "Use the tool push",
		"# outpost-login: AWS\ncdk deploy && gh pr merge 1": "Use the tool merge",
	} {
		if runs, said := r.asks(command); runs != "" || !strings.Contains(said, want) {
			t.Errorf("%q: %s%s", command, runs, said)
		}
	}
	if got := r.may("Monitor", map[string]any{"command": "# outpost-login: AWS\nls"}); !strings.Contains(got, "only for a command of Bash") {
		t.Error(got)
	}
	r.host.never = agents.ErrLoginsClosed
	if _, said := r.asks("# outpost-login: AWS\nls"); !strings.Contains(said, "doesn't open logins") {
		t.Error(said)
	}
	r.host.never = agents.ErrCantAsk
	if _, said := r.asks("# outpost-login: AWS\nls"); !strings.Contains(said, "too old") {
		t.Error(said)
	}
	r.host.never = nil
	if got := r.questions(); len(got) > 0 {
		t.Error("asked", got)
	}
	if _, said := r.asks("# outpost-login: AWS\n" + strings.Repeat("x", protocol.MaxExact+1)); !strings.Contains(said, "too long") {
		t.Error(said)
	}
	// A yes that opens no login isn't one
	r.host.closed = true
	r.host.answers <- true
	if runs, said := r.asks("# outpost-login: AWS\ntrue"); runs != "" || !strings.Contains(said, "but not the login") {
		t.Error(runs, said)
	}
}

func TestLoginsByTheSettings(t *testing.T) {
	const command = "# outpost-login: AWS\ntrue"
	for name, c := range map[string]struct {
		set  func(*agents.Job)
		want string // is in what the agent hears. "" is a question
	}{
		"deploy never":   {func(j *agents.Job) { j.Settings.Permissions.Deploy = protocol.Never }, "doesn't allow this on their computer (deploy)"},
		"commands never": {func(j *agents.Job) { j.Settings.Permissions.Commands = protocol.Never }, "(run commands)"},
		"internet never": {func(j *agents.Job) { j.Settings.Permissions.Internet = protocol.Never }, "(the internet)"},
		"deploy allow":   {func(j *agents.Job) { j.Settings.Permissions.Deploy = protocol.Allow }, ""},
		"open for all": {func(j *agents.Job) {
			j.Settings.Permissions.Deploy = protocol.Allow
			j.Logins = []string{filepath.Join(filepath.Dir(filepath.Dir(j.Folder)), ".aws")}
		}, "can read the login for AWS already"},
		"of others": {func(j *agents.Job) { j.By, j.Settings = "Nora Lindqvist", settings.Defaults().For("") }, ""},
		"of others and never": {func(j *agents.Job) {
			j.By, j.Settings.OthersDeploy = "Nora Lindqvist", protocol.NeverMay
			j.Settings = j.Settings.For("")
		}, "doesn't allow this to agents of others"},
	} {
		t.Run(name, func(t *testing.T) {
			r := computer(t, true)
			r.write(".aws/credentials", "SECRET")
			c.set(&r.job)
			r.start()
			r.host.answers <- false
			runs, said := r.asks(command)
			want := c.want
			if want == "" {
				if want = "The person said no"; r.job.By != "" {
					want = "Who runs this computer said no"
				}
			}
			if asked := len(r.questions()) == 1; runs != "" || !strings.Contains(said, want) || asked != (c.want == "") {
				t.Errorf("%s%s, asked: %v", runs, said, r.questions())
			}
		})
	}
	r := computer(t, false)
	r.start()
	if _, said := r.asks(command); !strings.Contains(said, "There is no sandbox here") {
		t.Error("without the sandbox:", said)
	}
}
