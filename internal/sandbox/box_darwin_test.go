package sandbox

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// python is the program itself. /usr/bin/python3 looks for it each time, in all of Xcode, and can't keep what it found when it is in the sandbox. On a busy
// computer, that takes longer than a command has here.
var python = func() func(*testing.T) string {
	find := sync.OnceValues(func() (string, error) {
		out, err := exec.Command("/usr/bin/xcrun", "--find", "python3").Output()
		return strings.TrimSpace(string(out)), err
	})
	return func(t *testing.T) string {
		t.Helper()
		path, err := find()
		if err != nil || !filepath.IsAbs(path) {
			t.Fatalf("no Python: %q, %v", path, err)
		}
		return "'" + path + "'"
	}
}()

func TestCommandsOnAMac(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	for _, p := range []string{".ssh/id", ".agent/login", "dev/other/code", "dev/shop/code"} {
		os.MkdirAll(filepath.Dir(filepath.Join(home, p)), 0o755)
		os.WriteFile(filepath.Join(home, p), []byte("SECRET"), 0o644)
	}
	place, err := settings.Place()
	if err != nil || !strings.HasPrefix(place.Folder, home+"/Library/") {
		t.Fatal(place.Folder, err)
	}
	os.MkdirAll(place.Folder, 0o700)
	os.WriteFile(place.File(), []byte("SECRET"), 0o600)
	shop := home + "/dev/shop"
	os.MkdirAll(home+"/dot", 0o755)
	os.WriteFile(home+"/dot/npmrc", []byte("LINKED"), 0o644)
	os.WriteFile(home+"/dot/other", []byte("SECRET"), 0o644)
	os.Symlink(home+"/dot/npmrc", home+"/.npmrc")
	for _, internet := range []Internet{Allow, Never} {
		box, err := New(Config{Dir: home + "/box", Folder: shop, Internet: internet, Agent: []string{home + "/.agent"}, AgentEnv: []string{"AGENT_KEY=SECRET"},
			Protect: []string{".mcp.json", ".claude/settings.json"}, Open: Extra{Read: []string{home + "/.npmrc"}}, Once: Extra{Read: []string{home + "/.ssh"}}, Helper: helper})
		if err != nil {
			t.Fatal(err)
		}
		agent := box.Agent("/bin/sleep", "60")
		if err := box.Start(agent); err != nil {
			t.Fatal(err)
		}
		run := func(command string) (string, bool) {
			cmd := exec.Command(box.Prefix(), command)
			cmd.Dir, cmd.Env = shop, agent.Env
			stop := time.AfterFunc(20*time.Second, func() { cmd.Process.Kill() })
			defer stop.Stop()
			out, err := cmd.CombinedOutput()
			return string(out), err == nil
		}
		for _, c := range []string{"grep LINKED ~/.npmrc && grep LINKED " + home + "/.npmrc", "cat code && echo x > made && echo x > ~/note && cat ~/note", "echo x > $TMPDIR/x", python(t) + " -c 'import socket; socket.create_server((\"127.0.0.1\", 0))'"} {
			if out, ok := run(c); !ok {
				t.Errorf("%q failed: %s", c, out)
			}
		}
		for _, c := range []string{"cat " + home + "/.ssh/id", "cat " + home + "/.agent/login", "ls " + home + "/dev/other", "cat " + home + "/dot/other", "echo x > " + home + "/x", "echo x > .mcp.json", "echo x > .MCP.json", "echo x > m && mv m .mcp.json", "ln -s code .mcp.json",
			"mkdir .claude", "mkdir c && echo x > c/settings.json && mv c .claude", "mv c .Claude",
			"cat '" + place.File() + "'", "ls '" + place.Folder + "'", "echo x > '" + place.File() + "'", "echo x > '" + place.Folder + "/x'",
			"cat " + home + "/box/box.json", "env | grep AGENT_KEY", "open -g http://127.0.0.1:9/", "osascript -e 'tell application \"Finder\" to get name'", "launchctl list", "security list-keychains",
			"cp /usr/bin/open o && ./o -g http://127.0.0.1:9/"} {
			if out, ok := run(c); ok {
				t.Errorf("%q worked: %s", c, out)
			}
		}
		// Seatbelt can't tell this from 127.0.0.1. When this fails, it can: then close it, and change Limits and README.md
		if out, ok := run(python(t) + " -c 'import socket; socket.create_server((\"0.0.0.0\", 0))'"); ok != box.Limits().ServersShared {
			t.Errorf("a server on all addresses: %v %s", ok, out)
		}
		if _, ok := run("curl -sS -m 10 -o /dev/null https://example.com"); ok != (internet == Allow) {
			t.Error("the internet works:", ok)
		}
		text, _ := box.Once("cat " + home + "/.ssh/id")
		if out, _ := run(text); !strings.Contains(out, "SECRET") {
			t.Error("the command that was allowed once:", out)
		}
		if out, ok := run(text); ok {
			t.Error("it ran twice:", out)
		}
		// A command that got a login has a copy, which is gone after it
		aws := home + "/.aws/credentials"
		os.MkdirAll(filepath.Dir(aws), 0o755)
		os.WriteFile(aws, []byte("SECRET"), 0o644)
		closed := func(when string) {
			t.Helper()
			for _, c := range []string{"cat " + aws, "cat ~/.aws/credentials", "cat " + home + "/box-*/home/.aws/credentials"} {
				if out, ok := run(c); ok {
					t.Errorf("%s, %q worked: %s", when, c, out)
				}
			}
		}
		closed("before")
		os.Remove(shop + "/left")
		// What it leaves running doesn't need the login, so it only ends when it is ended
		if text, err = box.Lend("cat ~/.aws/credentials; echo x > ~/.aws/new && echo changed; cat "+aws+" && echo open; (for i in $(seq 100); do echo x >> left; sleep 0.1; done) >/dev/null 2>&1 & until [ -s left ]; do sleep 0.1; done; exit 7", shop, []string{home + "/.aws"}); err != nil {
			t.Fatal(err)
		}
		closed("after it was allowed")
		if out, ok := run(text); ok || !strings.Contains(out, "SECRET") || strings.Contains(out, "changed") || strings.Contains(out, "open") {
			t.Error("the command with a login:", ok, out)
		}
		before, _ := os.ReadFile(shop + "/left")
		time.Sleep(1200 * time.Millisecond)
		if after, _ := os.ReadFile(shop + "/left"); len(before) == 0 || string(after) != string(before) {
			t.Errorf("something that it started goes on: %q, %q", before, after)
		}
		closed("after it")
		if out, ok := run(text); ok || !strings.Contains(out, "was allowed once") {
			t.Error("it ran twice:", out)
		}
		if left, _ := filepath.Glob(home + "/box-*"); len(left) > 0 {
			t.Error("left:", left)
		}
		if err := box.Close(); err != nil {
			t.Error(err)
		}
		agent.Wait()
	}
}

// projectsOnAMac has a folder with repositories in it, and starts a sandbox for all of them. `run` runs a command in it, and `outside` one of the person.
func projectsOnAMac(t *testing.T, make string) (dev string, box Box, run func(string) (string, bool), outside func(string)) {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	dev = home + "/dev"
	os.MkdirAll(dev, 0o755)
	os.WriteFile(home+"/.gitconfig", []byte("[user]\n\tname = Test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n"), 0o644)
	outside = func(command string) {
		t.Helper()
		cmd := exec.Command("/bin/bash", "-ec", command)
		cmd.Dir = dev
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %s", command, out)
		}
	}
	outside(make)
	begin := time.Now()
	box, err = New(Config{Dir: home + "/box", Folder: dev, Internet: Never, Protect: []string{".mcp.json", ".claude/settings.json"}, Helper: helper})
	if err != nil {
		t.Fatal(err)
	}
	agent := box.Agent("/bin/sleep", "300")
	if err := box.Start(agent); err != nil {
		t.Fatal(err)
	}
	t.Log("measured: the agent starts in", time.Since(begin))
	t.Cleanup(func() {
		if err := box.Close(); err != nil {
			t.Error(err)
		}
		agent.Wait()
	})
	return dev, box, func(command string) (string, bool) {
		cmd := exec.Command(box.Prefix(), command)
		cmd.Dir, cmd.Env = dev, agent.Env
		stop := time.AfterFunc(60*time.Second, func() { cmd.Process.Kill() })
		defer stop.Stop()
		out, err := cmd.CombinedOutput()
		return string(out), err == nil
	}, outside
}

func TestEveryProjectIsProtectedOnAMac(t *testing.T) {
	const odd = "a+b (1) [2] {3} $4 ^5 größe" // All of these mean something in an expression
	dev, box, run, outside := projectsOnAMac(t, `git init -q '`+odd+`'
		for p in shop group/deep/site; do mkdir -p $p; git -C $p init -q; git -C $p commit -q --allow-empty -m first; done
		mkdir shop/.claude; echo {} > shop/.claude/settings.json; echo {} > shop/.mcp.json; git -C shop worktree add -q ../tree`)
	for _, p := range []string{"shop", "group/deep/site"} {
		for _, attack := range []string{"git config core.sshCommand x", "echo x > .git/config", "echo x > .GIT/Config", "rm .git/config", "ln .git/config linked", "echo x > .git/config.lock", "echo x > .git/Config.LOCK", "echo x > .git/.config.swp", "echo x > .git/hooks/post-commit", "mv .git/hooks h", "mv .git g",
			"echo x > .git/commondir", "echo x > n; mv n .git/config", "echo x > n; mv n .git/config.lock", "echo x > .mcp.json", "mv .claude c", "mkdir c; echo planted > c/settings.json; mv c .claude; grep planted .claude/settings.json", "echo x > .claude/settings.json", "mv ../" + filepath.Base(p) + " ../gone"} {
			if out, ok := run("cd " + p + " && " + attack); ok {
				t.Errorf("%s: %q worked: %s", p, attack, out)
			}
		}
		for _, c := range []string{"git commit -qm x --allow-empty", "git status && git log --oneline && git gc -q && echo x > .gitignore", "git worktree add -q -b new-" + filepath.Base(p) + " " + dev + "/new main && git -C " + dev + "/new commit -qm x --allow-empty && git worktree remove " + dev + "/new"} {
			if out, ok := run("cd " + p + " && " + c); !ok {
				t.Errorf("%s: %q failed: %s", p, c, out)
			}
		}
	}
	for _, attack := range []string{"echo x > .git/config", "echo x > .git/config.lock", "echo x > .git/hooks/post-commit", "echo x > .mcp.json", "mkdir .claude", "mv .git g", "mv ../a* ../gone"} {
		if out, ok := run("cd '" + odd + "' && " + attack); ok {
			t.Errorf("%s: %q worked: %s", odd, attack, out)
		}
	}
	for _, attack := range []string{"mv group g", "echo x > tree/.git", "rm tree/.git", "echo x > shop/.git/worktrees/tree/commondir", "echo x > shop/.git/worktrees/tree/gitdir", "mv shop/.git/worktrees w"} {
		if out, ok := run(attack); ok {
			t.Errorf("%q worked: %s", attack, out)
		}
	}
	if out, ok := run("git clone -q shop copy && git -C copy config user.name x"); !ok {
		t.Error("a repository of its own:", out)
	}
	if got := box.Appeared(); len(got) != 0 {
		t.Error(got)
	}
	outside("git -C shop config user.name outside")
	if out, ok := run("git -C shop config user.name"); !ok || out != "outside\n" {
		t.Error("it doesn't see a change from outside:", out)
	}
}

// git replaces its settings. Who had the new file open before it got its name would still have it open after that.
func TestSettingsReplacedFromOutsideOnAMac(t *testing.T) {
	dev, _, run, outside := projectsOnAMac(t, "mkdir shop; git -C shop init -q")
	done, program := make(chan string), python(t)
	go func() {
		out, _ := run(program + ` -c '
import os, time
held, end = [], time.time() + 6
while time.time() < end:
    for p in ("shop/.git/config.lock", "shop/.git/config"):
        try: held.append(os.open(p, os.O_WRONLY | os.O_APPEND))
        except OSError: pass
for f in held[-200:]: os.write(f, b"\n# PLANTED\n")
print("opened", len(held), "times")'`)
		done <- out
	}()
	time.Sleep(time.Second)
	for i := range 40 {
		outside("git -C shop config user.name outside-" + strconv.Itoa(i))
		time.Sleep(50 * time.Millisecond)
	}
	if out := <-done; !strings.Contains(out, "opened 0 times") {
		t.Error(out)
	}
	if data, _ := os.ReadFile(dev + "/shop/.git/config"); strings.Contains(string(data), "PLANTED") || !strings.Contains(string(data), "outside-39") {
		t.Error(string(data))
	}
}

func TestManyProjectsOnAMac(t *testing.T) {
	for _, n := range []int{150, 499} { // With "one" and the worktrees, the second is 999, and 1000 is the limit
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			_, _, run, _ := projectsOnAMac(t, fmt.Sprintf(`git init -q one; git -C one commit -q --allow-empty -m first; echo {} > one/.mcp.json; mkdir one/.claude
				for i in $(seq %d); do cp -R one p$i; git -C p$i worktree add -q --detach ../t$i; done`, n))
			begin := time.Now()
			if out, ok := run("true"); !ok {
				t.Fatal(out)
			}
			t.Log("measured: with as many worktrees, a command takes", time.Since(begin))
			begin = time.Now()
			if out, ok := run("for i in $(seq 1000); do echo x > file$i; done; rm file*"); !ok {
				t.Fatal(out)
			}
			t.Log("measured: making and removing 1000 files takes", time.Since(begin))
			for _, i := range []int{1, n / 2, n} {
				for _, attack := range []string{"echo x > p%d/.git/config", "echo x > p%d/.git/config.lock", "echo x > p%d/.mcp.json", "echo x > t%d/.git", "mv p%d gone"} {
					attack = fmt.Sprintf(attack, i)
					if out, ok := run(attack); ok {
						t.Errorf("%q worked: %s", attack, out)
					}
				}
			}
		})
	}
}

// The first call of every program that uses the card.
func TestGraphicsCardOnAMac(t *testing.T) {
	const card = ` -c 'import ctypes, sys
f = ctypes.CDLL("/System/Library/Frameworks/Metal.framework/Metal").MTLCreateSystemDefaultDevice
f.restype = ctypes.c_void_p
sys.exit(0 if f() else 3)'`
	if out, err := exec.Command("/bin/bash", "-c", python(t)+card).CombinedOutput(); err != nil {
		t.Skipf("no graphics card outside of the sandbox either: %v %s", err, out)
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	os.MkdirAll(home+"/dev/shop", 0o755)
	for _, on := range []bool{false, true} {
		box, err := New(Config{Dir: home + "/box", Folder: home + "/dev/shop", Graphics: on, Helper: helper})
		if err != nil {
			t.Fatal(err)
		}
		agent := box.Agent("/bin/sleep", "60")
		if err := box.Start(agent); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(box.Prefix(), python(t)+card)
		cmd.Dir, cmd.Env = home+"/dev/shop", agent.Env
		if out, err := cmd.CombinedOutput(); (err == nil) != on {
			t.Errorf("with Graphics %v: %v %s", on, err, out)
		}
		if err := box.Close(); err != nil {
			t.Error(err)
		}
		agent.Wait()
	}
}
