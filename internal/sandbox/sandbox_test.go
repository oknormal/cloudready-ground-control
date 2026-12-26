package sandbox

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// These look at the text of the profile, on every system. TestCommandsOnAMac uses it.
func TestSeatbeltProfile(t *testing.T) {
	s := seatbelt{read: []string{"/Users/x/.nvm"}, write: []string{`/Users/x/dev/a "b"`}, frozen: []string{"/Users/x/dev/.git"},
		keeps: []keep{{[]string{".mcp.json"}, []string{".c"}, []string{"/Users/x/dev", "/Users/x/dev/a+b"}}, {nil, []string{".c"}, []string{"/Users/x/dev"}}}}
	never := s.String()
	s.internet = true
	allow := s.String()
	s.internet, s.denied = false, 4123
	if p := s.String(); strings.LastIndex(p, `(deny network-outbound (remote ip "localhost:4123"))`) < strings.LastIndex(p, "(allow network-outbound") {
		t.Error("commands can use the filter of the agent")
	}
	for name, p := range map[string]string{"never": never, "allow": allow} {
		if strings.Count(p, "(") != strings.Count(p, ")") {
			t.Error(name, "has a bracket too many")
		}
		for _, must := range []string{
			"(deny default)", `(subpath "/Users/x/dev/a \"b\"")`, `(subpath "/Users/x/.nvm")`,
			`(deny file-write* (require-all (regex "^/Users/x/(dev|dev/a[+]b)/([.][mM][cC][pP][.][jJ][sS][oO][nN]|[.][cC](/|$)|[.]([.][mM][cC][pP][.][jJ][sS][oO][nN]))") (regex "^/.*")))`,
			`(deny file-write* (require-all (regex "^/Users/x/(dev)/([.][cC](/|$))") `, `(deny file-write-unlink (require-all (regex "^/Users/x/dev/([.]git)$") `,
			"(deny appleevent-send)", "(deny lsopen)", "(deny job-creation)",
			`(literal "/usr/bin/open")`, `(literal "/usr/bin/osascript")`, `(literal "/bin/launchctl")`,
		} {
			if !strings.Contains(p, must) {
				t.Error(name, "doesn't have", must)
			}
		}
		// The last rule that fits counts, so these have to come after all that is allowed
		denied := p[strings.LastIndex(p, "(allow"):]
		for _, service := range []string{"com.apple.coreservices.appleevents", "com.apple.coreservices.launchservicesd", "com.apple.CoreServices.coreservicesd", "com.apple.lsd.",
			"com.apple.SecurityServer", "com.apple.securityd.xpc", "com.apple.windowserver.active", "com.apple.pasteboard.1"} {
			if !strings.Contains(denied, `"`+service+`"`) {
				t.Error(name, "doesn't close", service)
			}
			if strings.Contains(strings.TrimSuffix(p, denied), `"`+service+`"`) {
				t.Error(name, "opens", service)
			}
		}
		if strings.Index(p, `(deny file-write*`) < strings.LastIndex(p, "(allow file-write*") {
			t.Error(name, "opens what is protected again")
		}
		for _, not := range []string{"(allow network*)", "(allow network-outbound)", "(allow mach-lookup)", "(allow file-read*)", "(allow default)", "procargs2\"", "/Users\")", `(subpath "/private/tmp")`, `(subpath "/")`} {
			if strings.Contains(p, not) {
				t.Error(name, "has", not)
			}
		}
	}
	if out := `(allow network-outbound (remote ip "*:*"))`; strings.Contains(never, out) || !strings.Contains(allow, out) {
		t.Error("the internet isn't as it was set")
	}
	// The graphics card is only open when it was set, and what is closed for everyone still comes after it
	s.denied, s.graphics = 0, true
	card := s.String()
	if strings.Contains(never, "IOAccelerator") || strings.Contains(never, "MTLCompiler") || strings.Replace(card, seatbeltGraphics, "", 1) != never {
		t.Error("the graphics card isn't all that is different")
	}
	if strings.Index(card, seatbeltGraphics) > strings.Index(card, "(deny appleevent-send)") || strings.Count(card, "(") != strings.Count(card, ")") {
		t.Error("the rules for the graphics card aren't where they belong")
	}
	if strings.Contains(never, "mDNSResponder") {
		t.Error("names can be looked up, which is a way out")
	}
}

func TestKeptNames(t *testing.T) {
	many := keep{begin: []string{"config", "hooks", "config.worktree"}}
	for i := range 300 {
		many.dirs = append(many.dirs, "/Users/x/dev/project-"+strconv.Itoa(i)+"/.git")
	}
	all := many.expressions()
	if len(all) < 5 || len(all) > 20 {
		t.Error(len(all), "expressions")
	}
	for _, e := range all {
		if len(quote(e)) > 1023 || strings.ContainsAny(e, "?*") {
			t.Error("the system doesn't take this, or not as it is meant:", e)
		}
	}
	fits := func(list []string, p string) (n int) {
		for _, e := range list {
			if regexp.MustCompile(e).MatchString(p) {
				n++
			}
		}
		return n
	}
	for _, i := range []string{"0", "150", "299"} {
		for name, want := range map[string]int{"config": 1, "CONFIG": 1, "config.lock": 1, "config.worktree": 1, ".config.swp": 1, "hooks": 1, "hooks/a/b": 1, "HEAD": 0, "objects/config": 0, "refs/heads/config": 0, "myconfig": 0} {
			if got := fits(all, "/Users/x/dev/project-"+i+"/.git/"+name); got != want {
				t.Error(name, "fits", got)
			}
		}
	}
	// Together with one that has nothing in common, and names with characters that mean something in an expression
	odd := []string{"/x", "/Users/x/dev/a+b (1) [2] {3} $4 ^5 |6", "/Users/x/dev/\\7 * ?.8 \"9\"", "/Users/x/dev/größe", "/Users/x/de"}
	for _, dir := range odd {
		if e := (keep{begin: []string{"config"}, dirs: odd}).expressions(); fits(e, dir+"/config") != 1 || fits(e, strings.ReplaceAll(dir, "x", "y")+"/config") != 0 {
			t.Error(dir, e)
		}
	}
	git := keep{[]string{".mcp.json"}, []string{".git", ".claude"}, []string{"/x"}}.expressions()
	if fits(git, "/x/.git") != 1 || fits(git, "/x/.GIT") != 1 || fits(git, "/x/.git/a") != 1 || fits(git, "/x/.gitignore") != 0 || fits(git, "/x/.mcp.json.tmp") != 1 || fits(git, "/x/.claude") != 1 {
		t.Error(git)
	}
}

func TestPrograms(t *testing.T) {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	file := func(p string) {
		os.MkdirAll(filepath.Dir(filepath.Join(home, p)), 0o755)
		os.WriteFile(filepath.Join(home, p), []byte("x"), 0o755)
	}
	for _, p := range []string{".nvm/versions/node/v22/bin/node", ".nvm/versions/node/v22/lib/npm", ".local/bin/tool", ".local/share/keyrings/login", ".local/share/claude/versions/2",
		".cargo/bin/cargo", ".cargo/credentials.toml", ".local/go/bin/go", ".local/go/pkg/tool/x", "dev/other/secret", "dev/tool/bin/tool", "dev/tool/.git/config"} {
		file(p)
	}
	if err := os.Symlink(home+"/.local/share/claude/versions/2", home+"/.local/bin/claude"); err != nil {
		t.Skip(err)
	}
	path := []string{home}
	for _, p := range []string{".nvm/versions/node/v22/bin", ".local/bin", ".cargo/bin", ".local/go/bin", "gone/bin", "dev/tool/bin"} {
		path = append(path, filepath.Join(home, p))
	}
	t.Setenv("PATH", strings.Join(path, string(filepath.ListSeparator)))
	got := Programs()
	slices.Sort(got)
	want := []string{}
	for _, p := range []string{".cargo/bin", ".local/bin", ".local/go", ".local/share/claude/versions/2", ".nvm/versions", "dev/tool/bin"} {
		want = append(want, filepath.Join(home, p))
	}
	if !slices.Equal(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

func TestVariablesForCommands(t *testing.T) {
	in := inside{EnvOnly: []string{"PLAIN"}, EnvPass: []string{"SHOP_TOKEN"}}
	got := in.forCommands([]string{"PATH=/bin", "PLAIN=x", "GITHUB_TOKEN=x", "SHOP_TOKEN=x", "aws_secret_access_key=x", "ANTHROPIC_API_KEY=x", "SSH_AUTH_SOCK=x", "GIT_AUTHOR_NAME=x"})
	if want := []string{"PATH=/bin", "SHOP_TOKEN=x", "GIT_AUTHOR_NAME=x"}; !slices.Equal(got, want) {
		t.Error(got)
	}
}
