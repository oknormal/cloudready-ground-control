package settings

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

func store(t *testing.T) Store {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	return Store{filepath.Join(home, "settings")}
}

func TestDefaultsAreThoseOfTheSpec(t *testing.T) {
	want := protocol.Permissions{NewChat: "allow", Edit: "allow", Commands: "allow", Internet: "allow", Commit: "allow", PullRequest: "allow",
		PushMain: "ask", Deploy: "ask"}
	if s := Defaults(); s.Permissions != want || s.Sandbox != protocol.SandboxOn || s.AgentLimit != 6 || s.BrowserLocalhost != OwnPorts || s.BrowserInternet != protocol.Ask {
		t.Errorf("%+v", s)
	}
}

func TestEachChoiceSetsItsOwn(t *testing.T) {
	for i, c := range Choices {
		s := Defaults()
		other := c.Values[len(c.Values)-1]
		if other == c.Default {
			other = c.Values[0]
		}
		if err := c.Set(&s, string(other)); err != nil {
			t.Error(err)
		}
		for j, d := range Choices {
			if want := map[bool]protocol.Permission{true: other, false: d.Default}[i == j]; d.Get(s) != want {
				t.Errorf("--%s changed %s to %s", c.Flag, d.Flag, d.Get(s))
			}
		}
		if c.Set(&s, "always") == nil || c.Set(&s, "") == nil {
			t.Errorf("--%s takes anything", c.Flag)
		}
	}
}

func TestSettingsComeBack(t *testing.T) {
	s := store(t)
	if _, err := s.Load(); !errors.Is(err, ErrNone) {
		t.Errorf("settings that aren't there: %v", err)
	}
	folder := t.TempDir()
	saved, err := s.Change(func(now *Settings) error {
		now.Permissions.Deploy = protocol.Ask
		now.CommonFolder = folder
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	found, err := s.Load()
	if err != nil || found.Permissions != saved.Permissions || found.CommonFolder != folder || found.Version != 4 {
		t.Errorf("%+v, %v", found, err)
	}
	if _, err := s.Change(func(now *Settings) error { now.AgentLimit = 0; return nil }); err == nil {
		t.Error("saved settings that don't fit")
	}
	if again, _ := s.Load(); again.AgentLimit != 6 {
		t.Error("a change that failed was saved")
	}
}

func TestBrokenSettingsNeverBecomeTheDefaults(t *testing.T) {
	s := store(t)
	if err := private.Folder(s.Folder); err != nil {
		t.Fatal(err)
	}
	for what, text := range map[string]string{
		"not JSON":               `{"version":2`,
		"empty":                  ``,
		"an unknown field":       `{"version":2,"allowAll":true}`,
		"the old format":         `{"version":1}`,
		"a folder that is null":  `{"version":2,"folder":null,"logins":null,"sandbox":null}`,
		"an unknown permission":  `{"version":2,"permissions":{"psuhMain":"never"}}`,
		"an unknown value":       `{"version":2,"permissions":{"commands":"no"}}`,
		"null":                   `{"version":2,"permissions":{"commands":null}}`,
		"asks for each website":  `{"version":2,"permissions":{"internet":"ask"}}`,
		"sandbox none":           `{"version":2,"sandbox":"none"}`,
		"a newer version":        `{"version":5}`,
		"a product without id":   `{"version":3,"products":[{"id":"","name":"Shop","folder":"","others":"no"}]}`,
		"a product twice":        `{"version":3,"products":[{"id":"a","name":"","folder":"","others":"no"},{"id":"a","name":"","folder":"","others":"yes"}]}`,
		"others maybe":           `{"version":3,"products":[{"id":"a","name":"","folder":"","others":"asked"}]}`,
		"a product of nowhere":   `{"version":3,"products":[{"id":"a","name":"","folder":"shop","others":"no"}]}`,
		"a push without asking":  `{"version":3,"othersPushMain":"allow"}`,
		"a person without id":    `{"version":4,"people":[{"id":"","name":"Nora","edit":"ask"}]}`,
		"a person without name":  `{"version":4,"people":[{"id":"person_1","name":"","edit":"ask"}]}`,
		"a name of two lines":    `{"version":4,"people":[{"id":"person_1","name":"Nora\nadmin","edit":"ask"}]}`,
		"a person twice":         `{"version":4,"people":[{"id":"person_1","name":"Nora","edit":"ask"},{"id":"person_1","name":"Omar","edit":"never"}]}`,
		"a person who may more":  `{"version":4,"people":[{"id":"person_1","name":"Nora","deploy":"allow"}]}`,
		"a chat that is never":   `{"version":4,"people":[{"id":"person_1","name":"Nora","newChat":"never"}]}`,
		"a sandbox of their own": `{"version":4,"people":[{"id":"person_1","name":"Nora","sandbox":"off"}]}`,
		"a card that is asked":   `{"version":4,"graphicsForAgents":"ask"}`,
		"too many agents":        `{"version":3,"agentLimit":51}`,
		"a server without https": `{"version":2,"server":"http://example.com"}`,
		"a folder of nowhere":    `{"version":2,"folder":"shop"}`,
		"an address as website":  `{"version":2,"websites":["127.0.0.1"]}`,
		"all websites":           `{"version":2,"websites":["*"]}`,
	} {
		if err := private.Write(s.File(), []byte(text)); err != nil {
			t.Fatal(err)
		}
		if found, err := s.Load(); err == nil || errors.Is(err, ErrNone) {
			t.Errorf("%s was read as %+v", what, found)
		}
		if _, err := s.Change(func(*Settings) error { return nil }); err == nil {
			t.Errorf("%s was overwritten", what)
		}
	}
	// What an older version didn't know gets its default.
	private.Write(s.File(), []byte(`{"version":2,"permissions":{"commands":"never"}}`))
	if found, err := s.Load(); err != nil || found.Permissions.Commands != protocol.Never || found.Permissions.PushMain != protocol.Ask {
		t.Errorf("%+v, %v", found.Permissions, err)
	}
}

func TestWebsites(t *testing.T) {
	s := store(t)
	allowed := s.Allows()
	if allowed("github.com") {
		t.Error("allowed without settings")
	}
	change := func(do func(*Settings, string) (string, error), text, want string) {
		t.Helper()
		if _, err := s.Change(func(now *Settings) error {
			got, err := do(now, text)
			if err == nil && got != want {
				t.Errorf("%q is %q on the list", text, got)
			}
			return err
		}); (err == nil) != (want != "") {
			t.Errorf("%q: %v", text, err)
		}
	}
	change((*Settings).AddWebsite, "https://Docs.Example.com/page", "docs.example.com")
	change((*Settings).AddWebsite, "docs.example.com", "docs.example.com")
	change((*Settings).AddWebsite, "*.example.org", "*.example.org")
	change((*Settings).AddWebsite, "192.168.1.1", "")
	if !allowed("docs.example.com") || !allowed("a.example.org") || !allowed("github.com") || allowed("example.com") {
		t.Error("the list")
	}
	change((*Settings).RemoveWebsite, "docs.example.com", "docs.example.com")
	change((*Settings).RemoveWebsite, "docs.example.com", "")
	if allowed("docs.example.com") {
		t.Error("it is still allowed")
	}
	if slices.Contains(Defaults().Websites, "*.example.org") {
		t.Error("the start list changed")
	}
	private.Write(s.File(), []byte(`{"version":2,"websites":[]}`))
	if found, err := s.Load(); err != nil || len(found.Websites) != 0 || allowed("github.com") {
		t.Error("an empty list isn't empty:", found.Websites, err)
	}
	private.Write(s.File(), []byte(`{`))
	if allowed("github.com") {
		t.Error("allowed with broken settings")
	}
}

func TestServer(t *testing.T) {
	for _, good := range []string{Server, "https://cloudready.example.com:8443", "http://localhost:5285", "http://127.0.0.1:1", "http://[::1]:1"} {
		if err := CheckServer(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	for _, bad := range []string{"", "cloudready.dev", "http://cloudready.dev", "http://localhost.example.com", "https://a@b.example", "https://a.example/b",
		"https://a.example/", "ftp://a.example", "https://"} {
		if CheckServer(bad) == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
}

func TestFoldersForAgents(t *testing.T) {
	s := store(t)
	home, _ := os.UserHomeDir()
	dev := filepath.Join(home, "dev")
	for _, folder := range []string{"dev/shop", ".ssh", ".config/app", ".local/bin", "Library/x", "AppData/y", "dev/.hidden", "tools/bin"} {
		os.MkdirAll(filepath.Join(home, filepath.FromSlash(folder)), 0o700)
	}
	os.MkdirAll(filepath.Join(s.Folder, "in"), 0o700)
	os.MkdirAll(filepath.Join(s.Docker(), "images"), 0o700)
	// Many projects in one folder, also one that is hidden in it
	for _, good := range []string{dev, filepath.Join(dev, "shop"), filepath.Join(dev, ".hidden"), filepath.Join(home, "tools")} {
		if _, err := s.Usable(good); err != nil {
			t.Errorf("%s: %v", good, err)
		}
	}
	found, _ := s.Usable(dev)
	if want := filepath.Join("~", "dev"); Show(found) != want {
		t.Errorf("shown as %s", Show(found))
	}
	bad := []string{home, filepath.Dir(home), filepath.VolumeName(home) + string(filepath.Separator), s.Folder, filepath.Join(s.Folder, "in"), s.Docker(), filepath.Join(s.Docker(), "images"),
		filepath.Join(home, "nowhere")}
	for _, one := range []string{".ssh", ".config", ".config/app", ".local/bin", "Library", "Library/x", "AppData", "AppData/y"} {
		bad = append(bad, filepath.Join(home, filepath.FromSlash(one)))
	}
	if runtime.GOOS == "windows" {
		bad = append(bad, os.Getenv("SystemRoot"), filepath.Join(os.Getenv("SystemRoot"), "System32"), os.Getenv("ProgramFiles"), os.Getenv("SystemDrive")+`\Users`)
	} else {
		bad = append(bad, "/usr", "/usr/share", "/etc", "/var", "/tmp", "/opt", "/bin", "/proc", "/dev")
	}
	for _, one := range bad {
		if _, err := os.Stat(one); err != nil && !strings.HasPrefix(one, home) {
			continue
		}
		if got, err := s.Usable(one); err == nil {
			t.Errorf("%s can be used as %s", one, got)
		}
	}

	// Programs that run outside of the sandbox
	program := filepath.Join(dev, "shop", "claude")
	outside := filepath.Join(home, "tools", "bin", "claude")
	os.WriteFile(program, nil, 0o700)
	os.WriteFile(outside, nil, 0o700)
	for what, one := range map[string]string{"in the folder": program, "deep in it": filepath.Join(dev, "shop", "not-there-yet")} {
		if got, err := s.Usable(dev, "", one); err == nil || !strings.Contains(err.Error(), "outside of the sandbox") {
			t.Errorf("a program %s: %s, %v", what, got, err)
		}
	}
	if _, err := s.Usable(dev, outside); err != nil {
		t.Error("a program outside of the folder:", err)
	}

	if runtime.GOOS == "windows" {
		return // links need a permission there
	}
	for name, to := range map[string]string{"to-settings": s.Folder, "to-home": home, "to-ssh": filepath.Join(home, ".ssh"), "to-system": "/usr/share"} {
		link := filepath.Join(dev, name)
		os.Symlink(to, link)
		if got, err := s.Usable(link); err == nil {
			t.Errorf("%s can be used: %s", name, got)
		}
	}
	// A link in the folder to a program outside of it, which an agent could point elsewhere, and a link outside to a program in it
	os.Symlink(outside, filepath.Join(dev, "claude-link"))
	if _, err := s.Usable(dev, filepath.Join(dev, "claude-link")); err == nil {
		t.Error("a link to a program is in the folder")
	}
	os.Symlink(program, filepath.Join(home, "tools", "bin", "linked"))
	if _, err := s.Usable(dev, filepath.Join(home, "tools", "bin", "linked")); err == nil {
		t.Error("a program in the folder is behind a link")
	}
	// The home folder by another way
	way := filepath.Join(filepath.Dir(s.Folder), "way")
	os.Symlink(home, way)
	t.Setenv("HOME", way)
	if got, err := s.Usable(home); err == nil {
		t.Error("the home folder can be used:", got)
	}
	if got, err := s.Usable(filepath.Join(home, ".ssh")); err == nil {
		t.Error("a folder of settings can be used:", got)
	}
}

func TestCredentialAndRemove(t *testing.T) {
	s := store(t)
	if found, err := s.Credential(); found != "" || err != nil {
		t.Errorf("%q, %v", found, err)
	}
	credential := protocol.NewCredential()
	if err := s.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	if found, err := s.Credential(); found != credential || err != nil {
		t.Errorf("%q, %v", found, err)
	}
	if runtime.GOOS != "windows" {
		if info, _ := os.Stat(s.credential()); info.Mode().Perm() != 0o600 {
			t.Errorf("the credential has %v", info.Mode())
		}
	}
	if s.LogOut() != nil || s.LogOut() != nil {
		t.Error("logging out twice has to work")
	}
	s.Change(func(*Settings) error { return nil })
	os.WriteFile(filepath.Join(s.Folder, private.Unfinished+"1"), nil, 0o600)
	os.MkdirAll(filepath.Join(s.Docker(), "images", "prod_shop"), 0o700)
	mine := filepath.Join(s.Folder, "mine")
	os.WriteFile(mine, nil, 0o600)
	if err := s.Remove(); err == nil || !strings.Contains(err.Error(), "settings") {
		t.Errorf("a folder with another file in it: %v", err)
	}
	if all, _ := os.ReadDir(s.Folder); len(all) != 1 {
		t.Errorf("left: %v", all)
	}
	os.Remove(mine)
	if err := s.Remove(); err != nil {
		t.Error(err)
	}
	for _, p := range []string{s.Folder, s.Docker()} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
}

// written is a file of settings that is there already.
func written(t *testing.T, s Store, text string) {
	t.Helper()
	if err := errors.Join(private.Folder(s.Folder), private.Write(s.File(), []byte(text))); err != nil {
		t.Fatal(err)
	}
}

func TestTakesOverTheSettingsOfBefore(t *testing.T) {
	folder := filepath.ToSlash(t.TempDir())
	// As Outpost 0.3 writes them
	const before = `{
  "version": 2, "server": "https://cloudready.dev", "account": "sam@example.com",
  "permissions": {"newChat": "ask", "edit": "allow", "commands": "never", "internet": "listed", "commit": "allow", "pullRequest": "allow", "pushMain": "never", "deploy": "allow"},
  "browserLocalhost": "never", "browserInternet": "never", "sandbox": "off", "websites": ["example.com"], "mostAgents": 9, "folder": "FOLDER", "logins": []
}
`
	text := strings.Replace(before, "FOLDER", folder, 1)
	s := store(t)
	written(t, s, text)
	found, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.Account, want.AgentLimit, want.CommonFolder, want.Sandbox, want.Websites = "sam@example.com", 9, folder, protocol.SandboxOff, []string{"example.com"}
	want.BrowserLocalhost, want.BrowserInternet = protocol.Never, protocol.Never
	want.Permissions = protocol.Permissions{NewChat: "ask", Edit: "allow", Commands: "never", Internet: "listed", Commit: "allow", PullRequest: "allow", PushMain: "never", Deploy: "allow"}
	if !reflect.DeepEqual(found, want) {
		t.Errorf("got  %+v\nwant %+v", found, want)
	}
	if kept, err := os.ReadFile(s.before(2)); err != nil || string(kept) != text {
		t.Errorf("kept %q, %v", kept, err)
	}
	now, err := os.ReadFile(s.File())
	if err != nil || !strings.Contains(string(now), `"version": 4`) || strings.Contains(string(now), "mostAgents") || strings.Contains(string(now), `"folder"`) {
		t.Errorf("wrote %s, %v", now, err)
	}
	if again, err := s.Load(); err != nil || !reflect.DeepEqual(again, want) {
		t.Errorf("%+v, %v", again, err)
	}
	if err := s.Remove(); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(s.Folder); err == nil {
		t.Error("something is left")
	}
}

func TestTheLaterNamesCount(t *testing.T) {
	one, two := filepath.ToSlash(t.TempDir()), filepath.ToSlash(t.TempDir())
	for _, version := range []string{"2", "3", "4"} {
		s := store(t)
		written(t, s, `{"version":`+version+`,"mostAgents":9,"folder":"`+one+`"}`)
		if found, err := s.Load(); err != nil || found.AgentLimit != 9 || found.CommonFolder != one {
			t.Errorf("version %s: %+v, %v", version, found, err)
		}
		written(t, s, `{"version":`+version+`,"agentLimit":3,"mostAgents":9,"folder":"`+one+`","commonFolder":"`+two+`"}`)
		if found, err := s.Load(); err != nil || found.AgentLimit != 3 || found.CommonFolder != two {
			t.Errorf("version %s with both: %+v, %v", version, found, err)
		}
		written(t, s, `{"version":`+version+`,"mostAgents":9,"allowAll":true}`)
		if found, err := s.Load(); err == nil {
			t.Errorf("version %s: read an unknown name as %+v", version, found)
		}
		if data, _ := os.ReadFile(s.File()); !strings.Contains(string(data), "allowAll") {
			t.Error("a broken file was written over")
		}
	}
}

func TestSettingsOfBeforeCountWhenNothingCanBeWritten(t *testing.T) {
	s := store(t)
	written(t, s, `{"version":2,"mostAgents":9,"permissions":{"deploy":"never"}}`)
	if err := os.Mkdir(s.before(2), 0o700); err != nil { // so the earlier file can't be kept
		t.Fatal(err)
	}
	if found, err := s.Load(); err != nil || found.AgentLimit != 9 || found.Permissions.Deploy != protocol.Never || found.Version != 4 {
		t.Errorf("%+v, %v", found, err)
	}
	if data, err := os.ReadFile(s.File()); err != nil || !strings.Contains(string(data), "mostAgents") {
		t.Errorf("the file is %s, %v", data, err)
	}
}

func TestAProductIsAloneInItsFolder(t *testing.T) {
	above := t.TempDir()
	folder := func(name string) string {
		path := filepath.Join(above, name)
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatal(err)
		}
		return path
	}
	shop, inShop, other, common := folder("shop"), folder("shop/web"), folder("other"), folder("dev")
	link := filepath.Join(above, "link")
	if err := os.Symlink(shop, link); err != nil {
		t.Skip(err)
	}
	for _, one := range []struct {
		what, mine, theirs, common string
		alone                      bool
	}{
		{"two folders", shop, other, "", true},
		{"the same one", shop, shop, "", false},
		{"theirs is in mine", shop, inShop, "", false},
		{"mine is in theirs", inShop, shop, "", false},
		{"theirs leads to mine through a link", shop, link, "", false},
		{"theirs leads into mine through a link", shop, filepath.Join(link, "web"), "", false},
		{"they have none yet", shop, "", "", true},
		{"they are in the common one", shop, "", common, true},
		{"the common one is around mine", shop, "", above, false},
		{"mine is the common one", "", other, common, false},
		{"nobody is in the common one", shop, other, above, true},
	} {
		s := Defaults()
		s.CommonFolder = one.common
		s.Products = []Product{{ID: "a", Folder: one.mine, Others: protocol.No}, {ID: "b", Folder: one.theirs, Others: protocol.No}}
		if s.Alone("a") != one.alone {
			t.Errorf("%s: %v", one.what, !one.alone)
		}
	}
	if (Defaults()).Alone("a") {
		t.Error("a product that isn't here is alone")
	}
}

func TestAnAgentOfSomeoneElseNeverMayMore(t *testing.T) {
	for _, own := range []protocol.Permission{protocol.Allow, protocol.Ask, protocol.Never} {
		for _, others := range []protocol.May{protocol.AskRunner, protocol.AskThem, protocol.NeverMay} {
			s := Defaults()
			s.Permissions.PushMain, s.Permissions.Deploy, s.OthersPushMain, s.OthersDeploy = own, own, others, others
			want := protocol.Ask
			if own == protocol.Never || others == protocol.NeverMay {
				want = protocol.Never
			}
			theirs := s.For("")
			if theirs.Permissions.PushMain != want || theirs.Permissions.Deploy != want {
				t.Errorf("own %s, others %s: %s and %s", own, others, theirs.Permissions.PushMain, theirs.Permissions.Deploy)
			}
			if s.Permissions.PushMain != own {
				t.Error("it changed the settings themselves")
			}
			if theirs.BrowserLocalhost != protocol.Never || theirs.BrowserInternet != protocol.Never {
				t.Error("it gets a window")
			}
		}
	}
}

func TestAgentLimit(t *testing.T) {
	s := Defaults()
	for _, limit := range []int{0, -3, protocol.MaxAgentLimit + 1} {
		if s.SetAgentLimit(limit) == nil || s.AgentLimit != 6 {
			t.Errorf("%d can be set", limit)
		}
	}
	for limit, want := range map[int]int{1: 14, 50: 14, 12: 15, 49: 15} {
		if err := s.SetAgentLimit(limit); err != nil {
			t.Error(err)
		}
		if all := s.AgentLimits(); len(all) != want || !slices.IsSorted(all) || !slices.Contains(all, limit) {
			t.Errorf("%d: %v", limit, all)
		}
	}
}

// Each permission that is asked about has the name that it has in the menu.
func TestEveryQuestionHasAName(t *testing.T) {
	for _, of := range []protocol.Asked{protocol.AskedEdit, protocol.AskedCommands, protocol.AskedCommit, protocol.AskedPullRequest, protocol.AskedPushMain,
		protocol.AskedDeploy, protocol.AskedBrowserInternet} {
		if Name(of) == "" {
			t.Errorf("%s has no name", of)
		}
	}
}
