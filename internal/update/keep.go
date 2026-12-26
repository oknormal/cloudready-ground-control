package update

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/private"
)

// Again is the code with which a program ends that a Keeper started, when a new version has to be tried.
const Again = 75

// Kept is the variable with which a Keeper tells the Outpost that it started that it is there. The value is where Outpost is installed.
const Kept = "OUTPOST_KEPT"

// Keeper runs Outpost as a program below this one. It is always the version from before the update, so what a new one does can't keep it from going back: it puts
// the new programs where Outpost is installed, keeps the earlier ones beside them, and puts those back unless the new one connects. The new one runs from its
// real place at once, because a profile of AppArmor and what the system allowed count for that place only, and because its agents come back only once.
type Keeper struct {
	Program  string // where Outpost is installed
	File     string // the Record
	Settings string // the file of the settings, which a new version can write so that an earlier one can't read them
	Socket   string // of the Outpost that runs
	Log      func(format string, values ...any)
	// Patience is how long a new version can take until it is connected, and Settles how long it has to stay so.
	Patience, Settles time.Duration
}

// leaves is how long Outpost can take to stop its agents.
const leaves = 40 * time.Second

// Keep runs Outpost until it ends, and gives its code. It has to be called while no other one runs.
func (k Keeper) Keep(ctx context.Context) int {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	for {
		code := 0
		if r := Read(k.File); r.Try && r.Ready != nil {
			code = k.try(ctx, r)
		} else {
			code = k.run(ctx, k.Program)
		}
		if code != Again || ctx.Err() != nil {
			return code
		}
	}
}

// run runs the program that is installed.
func (k Keeper) run(ctx context.Context, program string) int {
	c, err := k.start(program)
	if err != nil {
		k.Log("Outpost couldn't be started: %v", err)
		return 1
	}
	return c.wait(ctx, k)
}

// try runs a new version, and installs it when it works. Otherwise it is as before, and the caller goes on with that.
func (k Keeper) try(ctx context.Context, r Record) int {
	version, was := r.Ready.Version, r
	back := func(why string) int {
		k.Log("Version %s isn't installed: %s. Going back to %s", version, why, was.Own)
		r := was // what the new one wrote there meanwhile was about itself
		r.Failed = failed(r.Failed, version, "Version "+version+" didn’t start here, so "+r.Own+" runs again.", true, time.Now())
		if r.Ready != nil {
			remove(r.Ready.Folder)
		}
		r.Try, r.Tried, r.Ready = false, false, nil
		if err := write(k.File, r); err != nil {
			k.Log("What is known about updates couldn't be saved: %v", err)
			os.Remove(k.File) // or it would be tried forever
		}
		return Again
	}
	if r.Tried { // this is the earlier version, so the main program wasn't replaced or is back. The window can be the new one
		if err := k.restore(*r.Ready); err != nil {
			k.Log("The earlier programs couldn't be put back: %v", err)
		}
		return back("it ended in the middle of the last try")
	}
	if !there(*r.Ready) {
		return back("its files aren't as they were checked")
	}
	r.Tried = true
	if err := write(k.File, r); err != nil {
		return back(err.Error())
	}
	program := filepath.Join(r.Ready.Folder, name())
	asked, done := context.WithTimeout(ctx, 30*time.Second)
	command := exec.CommandContext(asked, program, "version")
	hidden(command)
	said, err := command.Output()
	done()
	if is := strings.TrimSpace(string(said)); err != nil || is != version {
		if ctx.Err() != nil {
			return k.later(was)
		}
		return back(fmt.Sprintf("it says that it is %q, %v", is, err))
	}
	before, err := private.Read(k.Settings, 1<<20)
	if err != nil {
		return back(err.Error())
	}
	restore := func() {
		tried := was // the new one wrote about itself there. When this ends now, the next start goes on with this
		tried.Tried = true
		if err := write(k.File, tried); err != nil {
			k.Log("What is known about updates couldn't be saved: %v", err)
		}
		if err := k.restore(*r.Ready); err != nil {
			k.Log("The earlier programs couldn't be put back: %v", err)
		}
		if now, err := private.Read(k.Settings, 1<<20); err != nil || string(now) != string(before) {
			if err := private.Write(k.Settings, before); err != nil {
				k.Log("The settings couldn't be brought back: %v", err)
			}
		}
	}
	if err := k.replace(*r.Ready); err != nil {
		restore()
		return back(err.Error())
	}
	c, err := k.start(k.Program)
	if err != nil {
		restore()
		return back(err.Error())
	}
	undo := func(why string) int {
		c.stop(k)
		restore()
		return back(why)
	}
	var since time.Time // when it was first connected
	for end := time.Now().Add(k.Patience); ; {
		select {
		case <-ctx.Done():
			c.wait(ctx, k)
			restore()
			return k.later(was)
		case <-c.over:
			if c.code == 0 { // the person pressed "Quit" just now
				restore()
				return k.later(was)
			}
			return undo(fmt.Sprintf("it ended with the code %d", c.code))
		case <-time.After(k.Settles / 5):
		}
		if !k.connected() {
			since = time.Time{}
		} else if since.IsZero() {
			since = time.Now()
		}
		if !since.IsZero() && time.Since(since) >= k.Settles {
			break
		}
		if time.Now().After(end) {
			return undo("it didn't connect to CloudReady")
		}
	}
	k.Log("Outpost was updated from %s to %s", r.Own, version)
	r = Read(k.File) // the new one has written to it by now
	r.Try, r.Tried, r.Ready, r.Failed = false, false, nil, nil
	if err := write(k.File, r); err != nil {
		k.Log("What is known about updates couldn't be saved: %v", err)
		os.Remove(k.File)
	}
	return c.wait(ctx, k)
}

// later is when it ended before anyone could tell. It is tried anew the next time that Outpost starts.
func (k Keeper) later(r Record) int {
	r.Tried = false
	if err := write(k.File, r); err != nil {
		k.Log("What is known about updates couldn't be saved: %v", err)
	}
	return 0
}

// connected asks the one that runs. It only reads what no version may change: see State in package control and package local.
func (k Keeper) connected() bool {
	line, err := net.DialTimeout("unix", k.Socket, time.Second)
	if err != nil {
		return false
	}
	defer line.Close()
	line.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := line.Write([]byte(`{"do":"look"}`)); err != nil {
		return false
	}
	if half, ok := line.(*net.UnixConn); ok {
		half.CloseWrite()
	}
	var said struct {
		State struct {
			Link struct {
				State string `json:"state"`
			} `json:"link"`
			Broken string `json:"broken"`
		} `json:"state"`
	}
	if json.UnmarshalRead(io.LimitReader(line, 16<<20), &said) != nil || said.State.Broken != "" {
		return false
	}
	// CloudReady answered that this computer was logged out just now. That isn't because of the version
	return said.State.Link.State == "connected" || said.State.Link.State == "logged-out"
}

// replace puts the new programs where Outpost is installed, and the earlier ones beside them for restore. The main one is the last: as long as that is the
// earlier one, it can put the others back.
func (k Keeper) replace(r Ready) error {
	names := []string{}
	for one := range r.Sums {
		if one != name() {
			names = append(names, one)
		}
	}
	for _, one := range append(names, name()) {
		fresh, kept := filepath.Join(r.Folder, "new-"+one), filepath.Join(r.Folder, "old-"+one)
		if err := copied(filepath.Join(r.Folder, one), fresh); err != nil {
			return err
		}
		if sum, err := sumOf(fresh); err != nil || sum != r.Sums[one] {
			return fmt.Errorf("%s changed: %w", one, errors.Join(err, ErrRefused))
		}
		half := kept + ".half" // what is called old is always whole
		if err := copied(k.place(one), half); err != nil {
			return err
		}
		if err := os.Rename(half, kept); err != nil {
			return err
		}
		if err := swap(fresh, k.place(one)); err != nil {
			return err
		}
	}
	return nil
}

// restore puts back what replace replaced. The main program is the first.
func (k Keeper) restore(r Ready) error {
	names := []string{name()}
	for one := range r.Sums {
		if one != name() {
			names = append(names, one)
		}
	}
	var all error
	for _, one := range names {
		kept := filepath.Join(r.Folder, "old-"+one)
		if _, err := os.Stat(kept); err == nil {
			all = errors.Join(all, swap(kept, k.place(one)))
		}
	}
	return all
}

// place is where a program of Outpost is installed.
func (k Keeper) place(one string) string {
	if one == name() {
		return k.Program
	}
	return filepath.Join(filepath.Dir(k.Program), one)
}

func copied(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	os.Remove(to)
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Chmod(0o755), out.Sync(), out.Close())
}

func name() string {
	if runtime.GOOS == "windows" {
		return "outpost.exe"
	}
	return "outpost"
}

// Clean deletes what earlier updates left beside the program, but not what is ready to be installed. Nothing may run from there any more.
func Clean(program, file string) {
	keep := ""
	if r := Read(file); r.Ready != nil && !r.Tried {
		keep = filepath.Base(r.Ready.Folder)
	}
	all, _ := filepath.Glob(filepath.Join(filepath.Dir(program), prefix+"*"))
	for _, one := range all {
		if filepath.Base(one) != keep {
			remove(one)
		}
	}
}

// child is the Outpost that runs.
type child struct {
	command *exec.Cmd
	over    chan struct{}
	code    int
}

func (k Keeper) start(program string) (*child, error) {
	command := exec.Command(program, "run")
	command.Env = append(os.Environ(), Kept+"="+k.Program)
	command.Stdin, command.Stdout, command.Stderr = os.Stdin, os.Stdout, os.Stderr
	below(command)
	c := &child{command: command, over: make(chan struct{})}
	began := make(chan error, 1)
	go func() {
		runtime.LockOSThread() // on Linux the program ends with this thread, and that has to stay for as long as it runs
		defer runtime.UnlockOSThread()
		if err := command.Start(); err != nil {
			began <- err
			return
		}
		began <- nil
		command.Wait()
		if c.code = command.ProcessState.ExitCode(); c.code < 0 { // a signal
			c.code = 1
		}
		close(c.over)
	}()
	return c, <-began
}

// wait gives the code of the end. When ctx ends, it has it end.
func (c *child) wait(ctx context.Context, k Keeper) int {
	select {
	case <-c.over:
	case <-ctx.Done():
		c.stop(k)
	}
	return c.code
}

// stop has it stop its agents, and ends it when it doesn't.
func (c *child) stop(k Keeper) {
	select {
	case <-c.over:
		return
	default:
	}
	if runtime.GOOS == "windows" { // where a program gets no signal
		if line, err := net.DialTimeout("unix", k.Socket, time.Second); err == nil {
			line.SetDeadline(time.Now().Add(5 * time.Second))
			line.Write([]byte(`{"do":"quit"}`))
			if half, ok := line.(*net.UnixConn); ok {
				half.CloseWrite()
			}
			io.Copy(io.Discard, line)
			line.Close()
		} else {
			c.command.Process.Kill()
		}
	} else {
		c.command.Process.Signal(syscall.SIGTERM)
	}
	select {
	case <-c.over:
	case <-time.After(leaves):
		k.Log("Outpost didn't end, so it was stopped")
		c.command.Process.Kill()
		<-c.over
	}
}
