package update

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/private"
)

// mark comes before the version of a program and what it does, which are at its end.
var mark = []byte{'>', '-', '-', 0, '>'}

// The test program is also the Outpost that a Keeper starts. It writes down each run.
func TestMain(m *testing.M) {
	home := os.Getenv("UPDATE_TEST_HOME")
	if home == "" || len(os.Args) < 2 {
		os.Exit(m.Run())
	}
	here, _ := os.Executable()
	program, _ := os.ReadFile(here)
	version, what, _ := strings.Cut(string(program[bytes.LastIndex(program, mark)+len(mark):]), " ")
	if os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	log, _ := os.OpenFile(filepath.Join(home, "runs"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintln(log, version, os.Getenv(Kept) != "")
	log.Close()
	link := "connected"
	switch what {
	case "ends":
		return
	case "crashes":
		os.WriteFile(filepath.Join(home, "settings.json"), []byte("of a new version"), 0o600)
		os.Exit(3)
	case "never connects":
		link = "connecting"
	}
	listener, err := net.Listen("unix", filepath.Join(home, "s"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(4)
	}
	if what == "runs a moment" {
		time.AfterFunc(1500*time.Millisecond, func() { os.Exit(0) })
	}
	for {
		line, err := listener.Accept()
		if err != nil {
			return
		}
		var asked struct{ Do string }
		json.UnmarshalRead(line, &asked)
		fmt.Fprintf(line, `{"state":{"link":{"state":%q},"agents":[]}}`, link)
		line.Close()
		if asked.Do == "quit" {
			os.Exit(0)
		}
	}
}

type tried struct {
	Keeper
	home string
}

// has gives a Keeper with version 0.6.0 installed, which only ends, and 0.7.0 ready to be tried.
func has(t *testing.T, does string) tried {
	t.Helper()
	home, err := os.MkdirTemp("", "u") // t.TempDir is too long for a socket on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("UPDATE_TEST_HOME", home)
	bin := filepath.Join(home, "bin")
	folder := filepath.Join(bin, prefix+"0.7.0")
	os.MkdirAll(folder, 0o700)
	own, _ := os.Executable()
	put := func(to, version, does string) {
		if err := copied(own, filepath.Join(to, name())); err != nil {
			t.Fatal(err)
		}
		f, _ := os.OpenFile(filepath.Join(to, name()), os.O_APPEND|os.O_WRONLY, 0)
		f.Write(append(slices.Clip(mark), version+" "+does...))
		f.Close()
	}
	put(bin, "0.6.0", "ends")
	put(folder, "0.7.0", does)
	sum, err := sumOf(filepath.Join(folder, name()))
	if err != nil {
		t.Fatal(err)
	}
	k := Keeper{Program: filepath.Join(bin, name()), File: filepath.Join(home, "update.json"), Settings: filepath.Join(home, "settings.json"), Socket: filepath.Join(home, "s"),
		Log: t.Logf, Patience: 3 * time.Second, Settles: 200 * time.Millisecond}
	if err := private.Write(k.Settings, []byte("the settings")); err != nil {
		t.Fatal(err)
	}
	if err := write(k.File, Record{Own: "0.6.0", Latest: "0.7.0", AskedMay: true, Try: true, Ready: &Ready{"0.7.0", folder, map[string]string{name(): sum}}}); err != nil {
		t.Fatal(err)
	}
	return tried{k, home}
}

func (k tried) check(t *testing.T, code int, runs string, updated bool) Record {
	t.Helper()
	before, _ := sumOf(k.Program)
	if is := k.Keep(t.Context()); is != code {
		t.Errorf("it ended with %d", is)
	}
	if said, _ := os.ReadFile(filepath.Join(k.home, "runs")); string(said) != runs {
		t.Errorf("it ran %q", said)
	}
	if after, _ := sumOf(k.Program); (after != before) != updated {
		t.Errorf("the program was replaced: %v", after != before)
	}
	if settings, _ := os.ReadFile(k.Settings); string(settings) != "the settings" {
		t.Errorf("the settings are %q", settings)
	}
	r := Read(k.File)
	if r.Try || r.Tried || r.Ready != nil {
		t.Errorf("the record is %+v", r)
	}
	Clean(k.Program, k.File)
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(k.Program), prefix+"*")); len(left) > 0 {
		t.Errorf("left %v", left)
	}
	return r
}

func TestKeepInstalls(t *testing.T) {
	r := has(t, "runs a moment").check(t, 0, "0.7.0 true\n", true)
	if r.Failed != nil || !r.AskedMay {
		t.Errorf("%+v", r)
	}
}

func TestKeepGoesBack(t *testing.T) {
	for _, does := range []string{"crashes", "never connects"} {
		t.Run(does, func(t *testing.T) {
			r := has(t, does).check(t, 0, "0.7.0 true\n0.6.0 true\n", false)
			if r.Failed == nil || !r.Failed.Started || r.Failed.Version != "0.7.0" || r.Failed.Times != 1 || !strings.Contains(r.Failed.Why, "didn’t start here, so 0.6.0 runs again") {
				t.Errorf("%+v", r.Failed)
			}
		})
	}
}

func TestKeepRefusesOtherFiles(t *testing.T) {
	k := has(t, "runs a moment")
	f, _ := os.OpenFile(filepath.Join(k.home, "bin", prefix+"0.7.0", name()), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("x")
	f.Close()
	k.check(t, 0, "0.6.0 true\n", false)
}

func TestKeepRefusesAnotherVersion(t *testing.T) {
	k := has(t, "runs a moment")
	r := Read(k.File)
	r.Ready.Version = "0.8.0"
	write(k.File, r)
	k.check(t, 0, "0.6.0 true\n", false)
}

func TestKeepAfterThePowerWent(t *testing.T) { // in the middle of a try
	k := has(t, "runs a moment")
	r := Read(k.File)
	r.Tried = true
	write(k.File, r)
	if r = k.check(t, 0, "0.6.0 true\n", false); r.Failed == nil {
		t.Error("nobody hears of it")
	}
}

// With two programs, such as on Linux: whatever goes wrong and whenever this ends, both are of the same version afterwards.
func TestRestore(t *testing.T) {
	for _, what := range []string{"power", "crashes"} {
		t.Run(what, func(t *testing.T) {
			k := has(t, what)
			r := Read(k.File)
			window := filepath.Join(filepath.Dir(k.Program), windowProgram)
			os.WriteFile(window, []byte("old window"), 0o755)
			os.WriteFile(filepath.Join(r.Ready.Folder, windowProgram), []byte("new window"), 0o755)
			r.Ready.Sums[windowProgram], _ = sumOf(filepath.Join(r.Ready.Folder, windowProgram))
			if what == "power" { // the main program can't be put in place after the window was
				right := r.Ready.Sums[name()]
				r.Ready.Sums[name()] = "wrong"
				if err := k.replace(*r.Ready); err == nil {
					t.Fatal("it took a program with another checksum")
				}
				if is, _ := os.ReadFile(window); string(is) != "new window" {
					t.Fatalf("the window is %q", is)
				}
				r.Ready.Sums[name()], r.Tried = right, true
			}
			write(k.File, r)
			k.Keep(t.Context())
			if is, _ := os.ReadFile(window); string(is) != "old window" {
				t.Errorf("the window is %q", is)
			}
			if r := Read(k.File); r.Failed == nil || r.Try {
				t.Errorf("%+v", r)
			}
		})
	}
}
