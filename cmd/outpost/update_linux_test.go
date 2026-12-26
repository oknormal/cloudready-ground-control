package main

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// trial is a computer where a real Outpost is installed, with a home of its own, a fake CloudReady and a fake of the releases. It can't reach the desktop, the
// login items or the Outpost of whoever runs this.
type trial struct {
	*testing.T
	server  *fake.Server
	store   settings.Store
	program string
	version string // what is on the fake of the releases
	files   string // and the folder of its files
	command *exec.Cmd
	log     *os.File
}

const credential = "gc_0123456789012345678901234567890123456789012"

// with installs a real build of version. The one that updates it is `newer`.
func with(t *testing.T, version, newer, files string, change func(*settings.Settings)) *trial {
	t.Helper()
	if os.Getenv("OUTPOST_TEST_UPDATE") == "" {
		t.Skip("OUTPOST_TEST_UPDATE isn't set. It takes minutes, and gets a release from GitHub")
	}
	home, err := os.MkdirTemp("", "ou")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	c := &trial{T: t, server: fake.NewServer(t), store: settings.Store{Folder: filepath.Join(home, "settings")}, version: newer, files: files,
		program: filepath.Join(home, "bin", "outpost")}
	releases := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if name, ok := strings.CutPrefix(r.URL.Path, "/files/v"+newer+"/"); ok {
			http.ServeFile(w, r, filepath.Join(c.files, filepath.Base(name)))
			return
		}
		fmt.Fprintf(w, `[{"tag_name":"v%s","draft":false,"prerelease":false,"published_at":"2026-01-01T00:00:00Z"},{"tag_name":"v99.0.0-rc.1","draft":false,"prerelease":true,"published_at":"2026-01-01T00:00:00Z"}]`, newer)
	}))
	t.Cleanup(releases.Close)
	c.build(c.program, version, releases.URL)
	c.server.Know(credential)
	os.Mkdir(filepath.Join(home, "shop"), 0o700)
	if _, err := c.store.Change(func(s *settings.Settings) error {
		s.Server, s.CommonFolder, s.Runner = c.server.URL, filepath.Join(home, "shop"), fake.Runs.ID
		s.Products = []settings.Product{{ID: fake.Product.ID, Name: fake.Product.Name, Others: protocol.No, Folder: filepath.Join(home, "shop")}}
		change(s)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.store.LogIn(credential); err != nil {
		t.Fatal(err)
	}
	if c.log, err = os.Create(filepath.Join(home, "said")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			said, _ := os.ReadFile(c.log.Name())
			log, _ := os.ReadFile(c.store.Log())
			t.Logf("it said:\n%s\nand its log is:\n%s", said, log)
		}
	})
	return c
}

func (c *trial) build(to, version, releases string) {
	c.Helper()
	build := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+version+" -X main.list="+releases+"/list -X main.downloads="+releases+"/files", "-o", to, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if said, err := build.CombinedOutput(); err != nil {
		c.Fatalf("%v: %s", err, said)
	}
}

func (c *trial) run() {
	c.Helper()
	home := filepath.Dir(c.store.Folder)
	c.command = exec.Command(c.program, "run")
	c.command.Env = []string{"HOME=" + home, "OUTPOST_HOME=" + c.store.Folder, "PATH=/usr/bin:/bin", "XDG_RUNTIME_DIR=" + home, "DBUS_SESSION_BUS_ADDRESS=unix:path=" + home + "/none"}
	c.command.Stdout, c.command.Stderr = c.log, c.log
	if err := c.command.Start(); err != nil {
		c.Fatal(err)
	}
	c.Cleanup(func() {
		c.command.Process.Signal(syscall.SIGTERM)
		c.command.Wait()
	})
}

func (c *trial) say(text string) (string, error) {
	line, err := net.DialTimeout("unix", c.store.Socket(), time.Second)
	if err != nil {
		return "", err
	}
	defer line.Close()
	line.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprint(line, text)
	line.(*net.UnixConn).CloseWrite()
	said, err := io.ReadAll(line)
	return string(said), err
}

// eventually waits for minutes, because these are the real times.
func (c *trial) eventually(what string, is func() bool) {
	c.Helper()
	for end := time.Now().Add(5 * time.Minute); !is(); time.Sleep(200 * time.Millisecond) {
		if time.Now().After(end) {
			c.Fatalf("not after 5 minutes: %s", what)
		}
	}
	c.Log(what)
}

func (c *trial) connected() bool {
	said, err := c.say(`{"do":"look"}`)
	return err == nil && strings.Contains(said, `"state":"connected"`)
}

func (c *trial) logged(text string) bool {
	log, _ := os.ReadFile(c.store.Log())
	return strings.Contains(string(log), text)
}

func (c *trial) installed() string {
	said, err := exec.Command(c.program, "version").Output()
	if err != nil {
		c.Fatal(err)
	}
	return strings.TrimSpace(string(said))
}

// TestUpdateToAnotherRelease is with a real release: it is fetched, its attestation is really checked, and it is tried. It never stays, because it is older than this source and
// can't read its settings. An update that stays is in TestUpdateByItself.
func TestUpdateToAnotherRelease(t *testing.T) {
	files := t.TempDir()
	if os.Getenv("OUTPOST_TEST_UPDATE") != "" {
		for _, name := range []string{"SHA256SUMS", "attestations.jsonl", "outpost-linux-" + runtime.GOARCH} {
			get(t, update.Downloads+"/v0.5.1/"+name, filepath.Join(files, name))
		}
	}
	for name, one := range map[string]struct {
		change func(*settings.Settings)
		spoil  func(string)
		log    string
	}{
		"it doesn't start":     {func(*settings.Settings) {}, nil, "Going back to 0.5.0"}, // 0.5.1 can't read the settings of later versions
		"another program":      {func(*settings.Settings) {}, changed, "the checksum of outpost-linux-" + runtime.GOARCH + " is wrong"},
		"its checksum as well": {func(*settings.Settings) {}, func(f string) { changed(f); sums(f) }, "the attestation of outpost-linux-" + runtime.GOARCH},
	} {
		t.Run(name, func(t *testing.T) {
			has := files
			if one.spoil != nil {
				has = t.TempDir()
				if err := os.CopyFS(has, os.DirFS(files)); err != nil {
					t.Fatal(err)
				}
				one.spoil(has)
			}
			c := with(t, "0.5.0", "0.5.1", has, one.change)
			c.run()
			c.eventually("it is connected", c.connected)
			was := c.command.Process.Pid
			if said, err := c.say(`{"do":"update","yes":true}`); err != nil || strings.Contains(said, `"failed":"`) && !strings.Contains(said, `"failed":""`) {
				t.Fatal(said, err)
			}
			c.eventually(one.log, func() bool { return c.logged(one.log) })
			c.eventually("it is connected again", c.connected)
			if name == "it doesn't start" && !c.logged("Its checksum and its attestation are right") {
				t.Error("it wasn't checked")
			}
			if is := c.installed(); is != "0.5.0" {
				t.Errorf("%s is installed", is)
			}
			hellos := c.server.Hellos()
			if is := hellos[len(hellos)-1].Version; is != c.installed() {
				t.Errorf("%s runs", is)
			}
			if err := syscall.Kill(was, 0); err != nil {
				t.Errorf("the program that systemd started is gone: %v", err)
			}
		})
	}
}

// TestUpdateByItself is with two builds of this source, so nothing of them has an attestation: what is fetched and checked is there already.
func TestUpdateByItself(t *testing.T) {
	c := with(t, "0.6.0", "0.7.0", "", func(s *settings.Settings) { s.SetUpdates(settings.On) })
	folder := filepath.Join(filepath.Dir(c.program), ".outpost-0.7.0")
	os.Mkdir(folder, 0o700)
	c.build(filepath.Join(folder, "outpost"), "0.7.0", "http://127.0.0.1:1")
	record, _ := json.Marshal(update.Record{Own: "0.6.0", Looked: time.Now(), Next: time.Now().Add(time.Hour), Latest: "0.7.0", Since: time.Now().Add(-25 * time.Hour),
		Ready: &update.Ready{Version: "0.7.0", Folder: folder, Sums: map[string]string{"outpost": sum(t, filepath.Join(folder, "outpost"))}}})
	os.WriteFile(c.store.Update(), record, 0o600)
	c.run()
	c.eventually("it is connected", c.connected)
	began := time.Now()
	c.eventually("it was updated", func() bool { return c.logged("Outpost was updated from 0.6.0 to 0.7.0") })
	if time.Since(began) < 100*time.Second {
		t.Error("it didn't wait until it was quiet")
	}
	if c.installed() != "0.7.0" || !c.connected() {
		t.Errorf("%s is installed", c.installed())
	}
	// The next start has nothing left of it
	c.command.Process.Signal(syscall.SIGTERM)
	if err := c.command.Wait(); err != nil {
		t.Errorf("it ended with %v", err)
	}
	c.run()
	c.eventually("it is connected after a new start", c.connected)
	if _, err := os.Stat(folder); err == nil {
		t.Error("the folder of the update is still there")
	}
	if s, err := c.store.Load(); err != nil || s.Updates != settings.On {
		t.Errorf("%q, %v", s.Updates, err)
	}
}

func get(t *testing.T, address, to string) {
	t.Helper()
	ctx, done := context.WithTimeout(t.Context(), 2*time.Minute)
	defer done()
	request, _ := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	answer, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer answer.Body.Close()
	file, err := os.Create(to)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := io.Copy(file, answer.Body); err != nil || answer.StatusCode != http.StatusOK {
		t.Fatal(answer.Status, err)
	}
}

// changed makes the program of a release another one.
func changed(folder string) {
	file, _ := os.OpenFile(filepath.Join(folder, "outpost-linux-"+runtime.GOARCH), os.O_APPEND|os.O_WRONLY, 0)
	file.WriteString("x")
	file.Close()
}

// sums makes the checksums right again, as whoever can change a release could.
func sums(folder string) {
	name := "outpost-linux-" + runtime.GOARCH
	data, _ := os.ReadFile(filepath.Join(folder, name))
	os.WriteFile(filepath.Join(folder, "SHA256SUMS"), fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(data), name), 0o600)
}

func sum(t *testing.T, file string) string {
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("%x", sha256.Sum256(data))
}
