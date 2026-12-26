//go:build linux

package sandbox

import (
	"bytes"
	"cmp"
	"context"
	"debug/elf"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/oknormal/cloudready-outpost/internal/docker"
)

const dns = "169.254.1.1" // pasta answers here, and asks the computer

// How it fits together. Each line runs in the one above it:
//
//	pasta                          a network for this agent
//	  sandbox-net                  closes the addresses of this computer, as the only one with rights on that network, and protects the projects
//	    sandbox-keep               answers for that as long as the agent runs. See mounts.go
//	    bwrap: the outer box       the folder with the projects, programs, and what only the agent may have
//	      sandbox-outer            starts the inner box, checks it, and then starts the agent
//	        bwrap: the inner box   the same without what only the agent may have. It stays for as long as the agent does
//	          sandbox-hold         keeps it open
//	        the agent
//	          bash, sh, git …      are this program for the agent: it enters the inner box, and starts the real one there.
//	                               After Box.Once, it makes a box for this command alone. After Box.Lend, Outpost makes
//	                               all of this once more for the command. See lend.go
//
// So it doesn't depend on the agent that commands are in the inner box, as long as it starts them with a shell. A variable such as
// CLAUDE_CODE_SHELL_PREFIX isn't enough: the settings of a project can switch it off, and a command can write those. git is there
// because agents use it by themselves, and a repository can make it run something.
//
// With a filter ("only these websites"), the boxes have no network besides localhost of their own. Outpost answers on a Unix socket for each
// box, which is mounted there, and sandbox-hold and sandbox-outer pass on to it from a port. So it is the only way out, and it ends with Outpost.
//
// All commands share one inner box, so a server goes on when its command has ended, and a later one can reach or stop it.

func New(c Config) (Box, error) {
	if f, err := elf.Open(orSelf(c.Helper)); err != nil {
		return nil, err
	} else {
		defer f.Close()
		for _, p := range f.Progs {
			if p.Type == elf.PT_INTERP {
				return nil, errors.New("Outpost has to be compiled with CGO_ENABLED=0 for its sandbox")
			}
		}
	}
	b, err := newBox(c)
	if err != nil {
		return nil, err
	}
	if err := b.build(); err != nil {
		b.Close()
		return nil, err
	}
	return b, nil
}

func orSelf(p string) string {
	if p == "" {
		p, _ = os.Executable()
	}
	return p
}

func (b *box) Limits() Limits { return Limits{} }

// stand puts this program where the agent looks for shells and git. The inner box is made from what is in the outer one, so
// the real ones are there too, elsewhere, and the inner box gets them back.
func stand(helper string) (outer, inner []mount) {
	seen := map[string]bool{}
	for _, name := range []string{"bash", "sh", "dash", "zsh", "ksh", "fish", "git"} {
		for _, p := range []string{find(name), "/usr/bin/" + name, "/bin/" + name} {
			if p, err := filepath.EvalSymlinks(p); err == nil && filepath.IsAbs(p) && !seen[p] {
				seen[p] = true
				real := fmt.Sprintf("/run/programs/%d", len(seen))
				outer = append(outer, mount{"--ro-bind", p, real}, mount{"--ro-bind", helper, p})
				inner = append(inner, mount{"--ro-bind", real, p})
			}
		}
	}
	return outer, inner
}

type mount struct {
	kind, from, to string // kind is an option of bwrap: --ro-bind, --bind, --tmpfs, --symlink
}

func (b *box) build() (err error) {
	for _, tool := range []struct {
		name string
		path *string
	}{{"bwrap", &b.Bwrap}, {"pasta", &b.pasta}, {"nsenter", &b.Nsenter}, {"ip", &b.IP}, {"bash", &b.bash}} {
		if *tool.path = full(tool.name); *tool.path == "" {
			return fmt.Errorf("%s is missing. \"outpost status\" says how to install it", tool.name)
		}
	}
	c := b.config
	for name, content := range map[string]string{"resolv.conf": "nameserver " + dns + "\n", "box.json": ""} {
		if err := os.WriteFile(filepath.Join(b.Dir, name), []byte(content), 0o700); err != nil {
			return err
		}
	}
	for _, p := range slices.Concat(c.Agent, c.AgentRead, []string{b.Dir}) {
		if within(p, "/tmp") && !within(p, b.Home) {
			return fmt.Errorf("%s can't be in /tmp, which the agent shares with its commands", p)
		}
	}
	bind := func(kind string, paths ...string) (m []mount) {
		for _, p := range paths {
			m = append(m, mount{kind, p, p})
		}
		return m
	}
	extra := func(kind string, paths ...string) []mount {
		m := bind(kind, paths...)
		for _, p := range paths {
			for _, at := range b.links[p] {
				m = append(m, mount{kind, p, at})
			}
		}
		return m
	}
	b.inside.Prefix = "/run/" + prefixName
	system := []mount{{"--tmpfs", "", "/run"}, {"--ro-bind", c.Helper, self}, {"--ro-bind", c.Helper, b.inside.Prefix}}
	for _, p := range []string{"/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32"} {
		if to, err := os.Readlink(p); err == nil {
			system = append(system, mount{"--symlink", to, p})
		} else if _, err := os.Stat(p); err == nil {
			system = append(system, bind("--ro-bind", p)...)
		}
	}
	for _, p := range []string{"/usr", "/etc", "/opt", "/nix", "/gnu", "/home/linuxbrew/.linuxbrew"} {
		if _, err := os.Stat(p); err == nil {
			system = append(system, bind("--ro-bind", p)...)
		}
	}
	// Whoever reaches the service of Nix can have it download something, with all that is open to that service
	if _, err := os.Stat("/nix/var/nix/daemon-socket"); err == nil {
		system = append(system, mount{"--tmpfs", "", "/nix/var/nix/daemon-socket"})
	}
	// Often a link to somewhere in /run
	if resolv, err := filepath.EvalSymlinks("/etc/resolv.conf"); err == nil {
		system = append(system, mount{"--ro-bind", filepath.Join(b.Dir, "resolv.conf"), resolv})
	}
	devices := []mount{}
	if c.Graphics {
		opened, both := graphics()
		devices, system = opened, append(system, both...)
	}
	shared := bind("--ro-bind", c.Programs...)
	for _, p := range []string{".gitconfig", ".config/git/config", ".config/git/ignore"} {
		p = filepath.Join(b.Home, p)
		if to, err := filepath.EvalSymlinks(p); err == nil {
			shared = append(shared, mount{"--ro-bind", to, p})
		}
	}
	if b.Mounts, err = b.planned(); err != nil {
		return err
	}
	for _, d := range []string{"fences", "again"} {
		p := filepath.Join(b.Dir, d)
		if d == "again" {
			err = os.WriteFile(p, nil, 0o600)
		} else {
			err = os.Mkdir(p, 0o700)
		}
		if err != nil {
			return err
		}
	}
	// With all that sandbox-net has mounted in them
	shared = append(shared, bind("--bind", b.Mounts.Shared...)...)
	shared = append(append(shared, extra("--ro-bind", c.Open.Read...)...), extra("--bind", c.Open.Write...)...)
	once := append(extra("--ro-bind", c.Once.Read...), extra("--bind", c.Once.Write...)...)

	standing, back := stand(c.Helper)
	ways := []mount{}
	for _, w := range []struct {
		way    Way
		at     string
		direct string
	}{{c.Own, ownWay, ""}, {c.Way, commandsWay, ownServers}} {
		if w.way == nil {
			continue
		}
		file := filepath.Join(b.Dir, filepath.Base(w.at))
		l, err := Listen(file)
		if err != nil {
			return err
		}
		if w.at == commandsWay {
			e := entryOf(l)
			b.way, l = e, e
		}
		b.open(w.way, l)
		ways = append(ways, mount{"--ro-bind", file, w.at})
		if w.at == ownWay {
			b.env = append(b.env, proxy(wayPort, w.direct)...)
			b.Closed = append(b.Closed, ownWay)
		} else {
			b.Proxy = proxy(wayPort, w.direct)
			back = append(back, mount{"--ro-bind", w.at, w.at})
		}
	}
	if !b.alone {
		file := filepath.Join(b.Dir, filepath.Base(lendWay))
		l, err := Listen(file)
		if err != nil {
			return err
		}
		b.lends(l)
		b.inside.Lend = lendWay
		b.Closed = append(b.Closed, lendWay)
		ways = append(ways, mount{"--ro-bind", file, lendWay})
	}
	if c.Docker != nil {
		out, in, err := b.docker()
		if err != nil {
			return err
		}
		ways, back = append(ways, out...), append(back, in...)
	}
	doorOut, doorIn, err := b.openDoor()
	if err != nil {
		return err
	}
	ways, back = append(ways, doorOut...), append(back, doorIn...)
	outer := slices.Concat(system, devices, []mount{{"--tmpfs", "", b.Home}, {"--bind", b.Dir + "/tmp", "/tmp"}}, bind("--bind", b.Dir),
		bind("--ro-bind", b.Dir+"/box.json"), []mount{{"--ro-bind", b.Dir + "/box.json", boxFile}},
		shared, once, bind("--bind", c.Agent...), bind("--ro-bind", c.AgentRead...), standing, ways)
	// The inner box is made in the outer one, where this program is elsewhere
	inner := slices.Concat(system, []mount{{"--ro-bind", self, self}, {"--ro-bind", self, b.inside.Prefix}, {"--bind", b.Dir + "/home", b.Home}, {"--bind", b.Dir + "/tmp", "/tmp"}}, shared, back)
	// So that an agent can't put a link where a login goes later, there is something empty for all other commands
	empty := []mount{}
	for _, m := range once {
		from := filepath.Join(b.Dir, "empty")
		if info, err := os.Stat(m.from); err == nil && info.IsDir() {
			from += "-folder"
			err = os.MkdirAll(from, 0o500)
		} else {
			err = os.WriteFile(from, nil, 0o600)
		}
		if err != nil {
			return err
		}
		empty = append(empty, mount{"--ro-bind", from, m.to})
	}
	own := []string{"--unshare-user", "--uid", strconv.Itoa(os.Getuid()), "--gid", strconv.Itoa(os.Getgid()), "--unshare-pid", "--unshare-ipc", "--unshare-uts",
		"--die-with-parent", "--new-session", "--proc", "/proc"}
	b.Outer = append(slices.Clone(own), "--dev", "/dev")
	// The one of the outer box, which has little in it. With "--dev", bwrap makes a second user namespace that nobody can enter
	own = append(own, "--dev-bind", "/dev", "/dev")
	if c.Own != nil {
		b.Outer = append(b.Outer, "--unshare-net")
	}
	closed := slices.Clone(own)
	if b.Net {
		closed = append(closed, "--unshare-net")
	}
	if c.Way == nil { // Otherwise it goes into the network that the filter is in. See enter
		own = closed
	}
	if b.Inner, err = b.arrange(closed, append(slices.Clone(inner), empty...)); err != nil {
		return err
	}
	if b.inside.Once, err = b.arrange(own, append(inner, once...)); err != nil {
		return err
	}
	if b.Outer, err = b.arrange(b.Outer, outer); err != nil {
		return err
	}
	if b.Unreachable, err = addresses(); err != nil {
		return err
	}
	if err := b.givePorts(); err != nil {
		return err
	}
	run := fmt.Sprintf("/run/user/%d", os.Getuid())
	b.Closed = append(b.Closed, run, "/run/dbus", "/run/systemd/private", "/run/systemd/journal", "/run/docker.sock", "/run/podman", "/run/WSL", "/tmp/.X11-unix", "/mnt", "/media", "/root")
	opened := []string{}
	for _, m := range append(shared, once...) {
		opened = append(opened, m.to)
	}
	b.Closed = slices.DeleteFunc(b.Closed, func(p string) bool {
		return slices.ContainsFunc(opened, func(o string) bool { return within(o, p) })
	})
	return b.finish(opened)
}

// Where the filters are in the boxes. The port is the same in both, because each has a network of its own.
const (
	ownWay      = "/run/cloudready-outpost-own"
	commandsWay = "/run/cloudready-outpost-way"
	lendWay     = "/run/cloudready-outpost-lend" // For commands of Box.Lend, only in the box of the agent
	wayPort     = 48123
)

// docker puts the command `docker` first in PATH, and in place of the one of the computer, which would only say that nothing answers. The socket of
// the computer's Docker stays closed: see Closed.
func (b *box) docker() (outer, inner []mount, err error) {
	d := b.config.Docker
	b.Docker, b.Asked = true, newName()
	in := docker.Inside{Folder: b.Folder, Push: d.Push, Secret: docker.Sum(b.Asked), Keep: !b.alone}
	if b.alone && in.Push == docker.AskedFirst {
		in.Push = docker.Always
	}
	data, err := json.Marshal(in)
	if err != nil {
		return nil, nil, err
	}
	settings, fetch := filepath.Join(b.Dir, "docker.json"), filepath.Join(b.Dir, "docker-fetch")
	if err := os.WriteFile(settings, data, 0o600); err != nil {
		return nil, nil, err
	}
	l, err := Listen(fetch)
	if err != nil {
		return nil, nil, err
	}
	b.open(d.Fetch, l)
	images := "--bind"
	if b.alone {
		images = "--ro-bind"
	}
	outer = []mount{{"--ro-bind", b.config.Helper, docker.Command}, {"--ro-bind", d.Programs, docker.Programs}, {images, d.Images, docker.Images},
		{"--ro-bind", settings, docker.Settings}, {"--ro-bind", settings, settings}, {"--ro-bind", fetch, docker.Fetch}}
	for _, m := range outer {
		if m.to != settings {
			inner = append(inner, mount{m.kind, m.to, m.to})
		}
	}
	for _, p := range []string{find("docker"), "/usr/bin/docker", "/usr/local/bin/docker"} {
		if p, err := filepath.EvalSymlinks(p); err == nil && filepath.IsAbs(p) && filepath.Base(p) == "docker" && !within(p, b.Home) {
			outer = append(outer, mount{"--ro-bind", b.config.Helper, p})
		}
	}
	path := "/usr/local/bin:/usr/bin:/bin"
	b.env = slices.DeleteFunc(b.env, func(e string) bool {
		has, ok := strings.CutPrefix(e, "PATH=")
		if ok {
			path = has
		}
		return ok
	})
	b.env = append(b.env, "PATH="+docker.Folder+":"+path)
	return outer, inner, nil
}

// Listen makes a socket, also where its full path is too long for one.
func Listen(file string) (net.Listener, error) {
	folder, err := os.Open(filepath.Dir(file))
	if err != nil {
		return nil, err
	}
	defer folder.Close()
	l, err := net.Listen("unix", fmt.Sprintf("/proc/self/fd/%d/%s", folder.Fd(), filepath.Base(file)))
	if err == nil {
		l.(*net.UnixListener).SetUnlinkOnClose(false) // Dir goes as a whole
	}
	return l, err
}

// pass gives what comes to the port to a filter outside of the box.
func pass(way string) error {
	l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", wayPort))
	if err != nil {
		return err
	}
	go func() {
		for {
			here, err := l.Accept()
			if err != nil {
				time.Sleep(50 * time.Millisecond) // Such as too many files
				continue
			}
			go func() {
				defer here.Close()
				there, err := net.Dial("unix", way)
				if err != nil {
					return
				}
				defer there.Close()
				done := make(chan struct{})
				go func() {
					defer close(done)
					io.Copy(there, here)
					there.(*net.UnixConn).CloseWrite()
				}()
				io.Copy(here, there)
				here.(*net.TCPConn).CloseWrite()
				<-done
			}()
		}
	}()
	return nil
}

// arrange puts the mounts in order, the outer folders first, and gives each folder between two of them a mount of its own.
//
// Without that, an agent could rename such a folder in between, such as .claude above .claude/settings.json, and put another one
// in its place: a mount can't be renamed, but what it is in can.
func (b *box) arrange(args []string, mounts []mount) ([]string, error) {
	at := map[string]mount{}
	for _, m := range mounts {
		at[m.to] = m // A later one counts
	}
	for _, m := range mounts {
		for up := filepath.Dir(m.to); up != "/"; up = filepath.Dir(up) {
			base, ok := at[up]
			if !ok {
				continue
			}
			if base.kind != "--bind" {
				break
			}
			rel, _ := filepath.Rel(up, m.to)
			private := within(base.from, b.Dir)
			parts, from, to := strings.Split(rel, "/"), base.from, up
			for i, part := range parts {
				from, to = filepath.Join(from, part), filepath.Join(to, part)
				if i == len(parts)-1 {
					break
				}
				if private {
					if err := os.MkdirAll(from, 0o700); err != nil {
						return nil, err
					}
				}
				if _, ok := at[to]; !ok {
					at[to] = mount{"--bind", from, to}
				}
			}
			if private { // Where it goes has to exist
				if info, err := os.Stat(m.from); m.kind != "--tmpfs" && err == nil && !info.IsDir() {
					f, err := os.OpenFile(from, os.O_CREATE|os.O_WRONLY, 0o600)
					if err != nil {
						return nil, err
					}
					f.Close()
				} else if err := os.MkdirAll(from, 0o700); err != nil {
					return nil, err
				}
			}
			break
		}
	}
	order := []string{}
	for to := range at {
		order = append(order, to)
	}
	slices.SortFunc(order, func(a, b string) int {
		return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/"))
	})
	for _, to := range order {
		m := at[to]
		args = append(args, m.kind)
		if m.from != "" {
			args = append(args, m.from)
		}
		args = append(args, m.to)
	}
	return args, nil
}

// addresses of this computer that would lead out of the network of the agent and back to servers of this computer, such as those
// that listen on all addresses. The networks of Docker and of virtual machines are closed as a whole.
func addresses() (list []string, err error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, i := range interfaces {
		if i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			return nil, err
		}
		_, notBridge := os.Stat("/sys/class/net/" + i.Name + "/bridge")
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.IsLinkLocalUnicast() && n.IP.To4() == nil {
				continue
			}
			if n.IP.To4() != nil {
				list = append(list, n.IP.String()+"/32")
			} else {
				list = append(list, n.IP.String()+"/128")
			}
			if notBridge == nil {
				list = append(list, (&net.IPNet{IP: n.IP.Mask(n.Mask), Mask: n.Mask}).String())
			}
		}
	}
	return list, nil
}

const startIt = `exec "$0" "$@"`

func (b *box) Agent(argv ...string) *exec.Cmd {
	ports := "none"
	if len(b.ports) > 0 && !b.Net {
		// Never "auto": that opens each port of the agent to the whole local network
		ports = fmt.Sprintf("127.0.0.1/%d-%d", b.ports[0], b.ports[len(b.ports)-1])
	}
	local := "none" // and never "auto", which opens every server on this computer
	if b.config.Local > 0 {
		local = strconv.Itoa(b.config.Local)
	}
	args := []string{"--config-net", "--quiet", "--foreground", "--no-map-gw", "--dns-forward", dns, "-t", ports, "-u", "none", "-T", local, "-U", "none", "--",
		// The AppArmor profile that comes with pasta only lets it start what is in the folders for programs, so bash starts this
		// program. With -p, no variable makes it run something else first
		b.bash, "-p", "-c", startIt, b.config.Helper, "sandbox-net", b.Dir}
	cmd := exec.Command(b.pasta, append(args, argv...)...)
	cmd.Dir = b.Dir
	cmd.Env = append(slices.Clone(b.env), append([]string{"TMPDIR=/tmp"}, b.config.AgentEnv...)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	return cmd
}

// Pdeathsig counts for the thread that started something, and Go ends threads. This one stays for as long as the program does.
var starter = func() chan func() {
	c := make(chan func())
	go func() {
		runtime.LockOSThread()
		for f := range c {
			f()
		}
	}()
	return c
}()

func (b *box) Start(cmd *exec.Cmd) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := filepath.Join(b.Dir, "state")
	os.Remove(state)
	// What pasta or bwrap says when it fails
	last := &tail{}
	if cmd.Stderr == nil {
		cmd.Stderr = last
	} else if _, direct := cmd.Stderr.(*os.File); !direct {
		cmd.Stderr = io.MultiWriter(cmd.Stderr, last)
	}
	b.letGo()
	result := make(chan error)
	starter <- func() { result <- cmd.Start() }
	if err := <-result; err != nil {
		return err
	}
	if err := b.watch(cmd.Process.Pid); err != nil {
		kill(cmd)
		cmd.Wait()
		return err
	}
	for end := time.Now().Add(40 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		data, err := os.ReadFile(state)
		if err == nil && string(data) == "ok" {
			b.started = append(b.started, cmd)
			return nil
		}
		// Not Wait, which is for the caller: this only looks
		var info [128]byte
		_, _, e := syscall.Syscall6(syscall.SYS_WAITID, 1 /* P_PID */, uintptr(cmd.Process.Pid), uintptr(unsafe.Pointer(&info)), syscall.WEXITED|syscall.WNOHANG|syscall.WNOWAIT, 0, 0)
		ended := e == 0 && info[0] == byte(syscall.SIGCHLD)
		select {
		case <-b.quit:
			ended = true
		default:
		}
		if ended || time.Now().After(end) {
			kill(cmd)
			cmd.Wait()
			if why := strings.TrimSpace(strings.TrimPrefix(last.String(), "Couldn't get any nameserver address\n")); why != "" {
				if len(b.ports) > 0 && strings.Contains(why, "Address already in use") { // pasta says it
					b.ports = nil // never given back, so that the next box gets others
					return fmt.Errorf("%w: %s", ErrPortTaken, why)
				}
				return fmt.Errorf("the sandbox doesn't work, so the agent wasn't started: %s", why)
			}
			return errors.New("the sandbox doesn't work, so the agent wasn't started")
		}
	}
}

// Its group has pasta and what it starts first. All others end with them.
// watch ends an agent when Outpost is gone, however that ended. Pdeathsig alone isn't enough: Linux forgets it when a program
// starts under another AppArmor profile, and pasta has one on some systems.
func (b *box) watch(pid int) error {
	fd, _, e := syscall.Syscall(434 /* pidfd_open */, uintptr(pid), 0, 0)
	if e != 0 {
		return e
	}
	process := os.NewFile(fd, "process")
	defer process.Close()
	watcher := exec.Command(b.config.Helper, "sandbox-watch", "-")
	watcher.Env, watcher.Dir = clean, "/"
	watcher.ExtraFiles = []*os.File{process}
	watcher.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // Ctrl+C in a terminal is for Outpost, and not for this
	// Nothing is ever written to it. It closes with this program
	if _, err := watcher.StdinPipe(); err != nil {
		return err
	}
	if err := watcher.Start(); err != nil {
		return err
	}
	go watcher.Wait()
	return nil
}

func insideWatch() error {
	const process = 3
	go func() {
		io.Copy(io.Discard, os.Stdin)
		syscall.Syscall6(424 /* pidfd_send_signal */, process, uintptr(syscall.SIGKILL), 0, 0, 0, 0)
		os.Exit(0)
	}()
	// Until the agent ended by itself
	poll := struct {
		fd              int32
		events, revents int16
	}{fd: process, events: 1 /* POLLIN */}
	for {
		_, _, e := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&poll)), 1, 0, 0, 0, 0)
		if e != syscall.EINTR {
			return nil
		}
	}
}

func kill(cmd *exec.Cmd) { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

// only is the start of a command that has this box for itself. All that is left of it ends with the box, which ends with the command.
func (b *box) only(command string, out []*os.File) (cmd *exec.Cmd, started func() error, end func(), err error) {
	cmd = b.Agent(b.Prefix(), command)
	// What pasta says about the network, older versions also with --quiet, isn't what the command says. So pasta has the place for that as its input, and
	// what it starts turns that around. The command has no input: nobody saw what would come from there
	i := slices.Index(cmd.Args, startIt)
	cmd.Args[i] = startIt + " 2>&0 </dev/null"
	cmd.Stdin, cmd.Stdout = out[1], out[0]
	return cmd, func() error { return nil }, func() {
		if cmd.Process != nil {
			kill(cmd)
		}
	}, nil
}

// --- What runs inside ---

func runInside(mode string, args []string) error {
	switch mode {
	case "sandbox-net":
		return insideNet(args[0], args[1:])
	case "sandbox-outer":
		return insideOuter(args[0], args[1:])
	case "sandbox-keep":
		return insideKeep(args[0])
	case "sandbox-hold":
		return insideHold()
	case "sandbox-enter":
		return insideEnter()
	case "sandbox-check":
		return check(args)
	case "sandbox-watch":
		return insideWatch()
	case "sandbox-try":
		return insideTry(context.Background(), args[0], args[1])
	}
	return errors.New("unknown")
}

// clean is for what starts between the agent and a box. None of what a project set may have a say there.
var clean = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"}

// keeperFile is a number for a file that nothing else has at that point.
const keeperFile = 100

func insideNet(dir string, argv []string) error {
	in, err := load(filepath.Join(dir, "box.json"))
	if err != nil {
		return err
	}
	for _, a := range in.Unreachable {
		family := "-4"
		if strings.Contains(a, ":") {
			family = "-6"
			if _, err := os.Stat("/proc/net/if_inet6"); err != nil {
				continue
			}
		}
		cmd := exec.Command(in.IP, family, "route", "replace", "unreachable", a, "metric", "1")
		cmd.Env = clean
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("can't close %s: %s", a, bytes.TrimSpace(out))
		}
	}
	args := slices.Concat([]string{in.Bwrap}, in.Outer, []string{"--chdir", in.Start, "--", self, "sandbox-outer", dir}, argv)
	keeper, err := in.Mounts.make(dir)
	if err != nil {
		return err
	}
	// sandbox-outer gets it with this number
	if err := unix.Dup3(int(keeper.Fd()), keeperFile, 0); err != nil && int(keeper.Fd()) != keeperFile {
		return err
	}
	unix.FcntlInt(keeperFile, unix.F_SETFD, 0)
	// The keys that the person's session keeps in Linux, such as a login of Kerberos, aren't for the agent. From here on there is an empty place for them.
	// Where Linux has none or doesn't allow this, nothing is there
	runtime.LockOSThread() // it counts for the thread that becomes the next program
	unix.KeyctlInt(unix.KEYCTL_JOIN_SESSION_KEYRING, 0, 0, 0, 0)
	return syscall.Exec(in.Bwrap, args, os.Environ())
}

func insideOuter(dir string, argv []string) error {
	in, err := load(filepath.Join(dir, "box.json"))
	if err != nil {
		return err
	}
	if len(argv) == 0 {
		return errors.New("no agent")
	}
	syscall.CloseOnExec(keeperFile)
	go lost(os.NewFile(keeperFile, "keeper"))
	for _, p := range in.Settings {
		if exists(p) {
			return fmt.Errorf("the agent could open %s. So it isn't started", p)
		}
	}
	if in.Own {
		if routes() {
			return errors.New("the agent could reach the internet without the filter. So it isn't started")
		}
		if err := pass(ownWay); err != nil {
			return err
		}
		if err := answers(wayPort); err != nil {
			return err
		}
	}
	infoR, infoW, err := os.Pipe()
	if err != nil {
		return err
	}
	readyR, readyW, err := os.Pipe()
	if err != nil {
		return err
	}
	runtime.LockOSThread() // For --die-with-parent of bwrap, as in starter
	hold := exec.Command(in.Bwrap, slices.Concat(in.Inner, []string{"--as-pid-1", "--info-fd", "3", "--", self, "sandbox-hold", "4"})...)
	hold.Env, hold.Stderr, hold.ExtraFiles = clean, os.Stderr, []*os.File{infoW, readyW}
	if err := hold.Start(); err != nil {
		return err
	}
	infoW.Close()
	readyW.Close()
	var info struct {
		Pid int `json:"child-pid"`
	}
	if err := json.NewDecoder(infoR).Decode(&info); err != nil {
		return errors.New("the box for commands didn't start")
	}
	if n, _ := readyR.Read(make([]byte, 1)); n != 1 {
		return errors.New("the box for commands didn't open")
	}
	if err := os.WriteFile(filepath.Join(dir, "holder"), []byte(strconv.Itoa(info.Pid)), 0o600); err != nil {
		return err
	}
	// In the way that the agent will use, and in the same box
	data, err := json.Marshal(in)
	if err != nil {
		return err
	}
	probe := exec.Command(in.Prefix, self, "sandbox-check", "-")
	probe.Stdin = bytes.NewReader(data)
	if out, err := probe.CombinedOutput(); err != nil {
		return errors.New(strings.TrimPrefix(cmp.Or(string(bytes.TrimSpace(out)), err.Error()), said))
	}
	os.Remove(filepath.Join(dir, "used"))

	agent := exec.Command(argv[0], argv[1:]...)
	agent.Stdin, agent.Stdout, agent.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := agent.Start(); err != nil {
		return err
	}
	os.Stdin.Close()
	os.Stdout.Close()
	if err := os.WriteFile(filepath.Join(dir, "state"), []byte("ok"), 0o600); err != nil {
		return err
	}
	go func() { // Without the inner box no command runs any more, so the agent is of no use
		hold.Wait()
		os.Exit(125)
	}()
	agent.Wait()
	status := agent.ProcessState.Sys().(syscall.WaitStatus)
	if status.Signaled() {
		os.Exit(128 + int(status.Signal()))
	}
	os.Exit(status.ExitStatus())
	return nil
}

// insideHold is the first process of the inner box. Commands can't end it, and it has to clean up after those that ended.
func insideHold() error {
	syscall.Close(3) // bwrap mostly has closed it already. Later, the number can be that of something else
	child := make(chan os.Signal, 1)
	signal.Notify(child, syscall.SIGCHLD)
	if exists(commandsWay) {
		if err := pass(commandsWay); err != nil {
			return err
		}
	}
	if exists(doorWay) {
		if err := holdDoor(); err != nil {
			return err
		}
	}
	ready := os.NewFile(4, "ready")
	ready.WriteString(".")
	ready.Close()
	for range child {
		for {
			if pid, err := syscall.Wait4(-1, nil, syscall.WNOHANG, nil); pid <= 0 || err != nil {
				break
			}
		}
	}
	return nil
}

func (in *inside) enter(p payload, once bool) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(in.Dir, "command-")
	if err != nil {
		return err
	}
	os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		return err
	}
	if _, err := f.Seek(0, 0); err != nil {
		return err
	}
	// The same file, without closing at exec
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		return err
	}
	then := []string{self, "sandbox-enter", strconv.Itoa(fd)}
	os.Args = nil
	own := slices.Concat([]string{in.Bwrap}, in.Once, []string{"--"}, then)
	if once && !in.Way {
		return syscall.Exec(in.Bwrap, own, clean)
	}
	pid, err := os.ReadFile(filepath.Join(in.Dir, "holder"))
	if err != nil {
		return err
	}
	if once {
		return syscall.Exec(in.Nsenter, slices.Concat([]string{in.Nsenter, "--target", string(pid), "--user", "--net", "--preserve-credentials", "--"}, own), clean)
	}
	args := []string{in.Nsenter, "--target", string(pid), "--user", "--mount", "--pid", "--ipc", "--uts", "--preserve-credentials"}
	if in.Net {
		args = append(args, "--net")
	}
	return syscall.Exec(in.Nsenter, slices.Concat(args, []string{"--"}, then), clean)
}

// insideEnter is the last step before a command: it is in the box already.
func insideEnter() error {
	fd, err := strconv.Atoi(os.Args[2])
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(fd), "command")
	var p payload
	if err := json.NewDecoder(f).Decode(&p); err != nil {
		return err
	}
	f.Close()
	p.Env = append(p.Env, docker.Began+"="+strconv.Itoa(os.Getpid())) // which stays the same for the program that this becomes
	return p.exec()
}

func (p payload) exec() (err error) {
	if err := os.Chdir(p.Cwd); err != nil {
		return fmt.Errorf("commands can't be in %s", p.Cwd)
	}
	runtime.LockOSThread()
	const setNoNewPrivs = 38
	if _, _, e := syscall.RawSyscall(syscall.SYS_PRCTL, setNoNewPrivs, 1, 0); e != 0 {
		return e
	}
	if p.Program == "" {
		for _, e := range p.Env {
			if path, ok := strings.CutPrefix(e, "PATH="); ok {
				os.Setenv("PATH", path)
			}
		}
		if p.Program, err = exec.LookPath(p.Argv[0]); err != nil {
			return err
		}
	}
	return syscall.Exec(p.Program, p.Argv, p.Env)
}

// --- What has to be installed ---

func find(name string) string {
	if p, err := exec.LookPath(name); err == nil {
		p, _ = filepath.Abs(p)
		return p
	}
	for _, dir := range []string{"/usr/bin", "/usr/sbin", "/sbin", "/bin"} { // A service often has a shorter PATH
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return filepath.Join(dir, name)
		}
	}
	return ""
}

// full is find without the short versions of BusyBox, which lack options that the sandbox needs.
func full(name string) string {
	p := find(name)
	if to, err := filepath.EvalSymlinks(p); err == nil && filepath.Base(to) == "busybox" {
		return ""
	}
	return p
}

// Problems says what is missing for a sandbox. Empty means that nothing is known to be in the way: Start still checks each time.
func Problems(ctx context.Context) []Problem {
	program, _ := os.Executable()
	return problems(ctx, program, hooked)
}

// trying is set for what problems starts. A program that got there without Hook must not start another one.
const trying = "OUTPOST_SANDBOX_TRY"

func problems(ctx context.Context, program string, hooked bool) (list []Problem) {
	if os.Getenv(trying) != "" {
		return []Problem{{What: "main has to call sandbox.Hook first"}}
	}
	release, _ := os.ReadFile("/etc/os-release")
	install := installer(string(release))
	missing, packages := []string{}, []string{}
	for _, t := range [][2]string{{"bwrap", "bubblewrap"}, {"pasta", "passt"}, {"nsenter", "util-linux"}, {"ip", "iproute2"}, {"bash", "bash"}} {
		if full(t[0]) == "" {
			missing = append(missing, t[0])
			if t[1] == "iproute2" && strings.Contains(install, "dnf") {
				t[1] = "iproute"
			} else if t[1] == "util-linux" && strings.Contains(install, "apk") {
				t[1] = "util-linux-misc"
			}
			packages = append(packages, t[1])
		}
	}
	if len(missing) > 0 {
		p := Problem{What: strings.Join(missing, " and ") + " missing"}
		if install != "" {
			p.Fix = install + " " + strings.Join(packages, " ")
		} else {
			p.What += ". Most distributions have them in the packages " + strings.Join(packages, ", ")
		}
		list = append(list, p)
	}
	bwrap, pasta := find("bwrap"), find("pasta")
	if len(missing) > 0 {
		// The setting is known without trying, and people should only have to do this once
		if setting(restricted) == "1" {
			list = append(list, refused(setting, cmp.Or(bwrap, "/usr/bin/bwrap"), cmp.Or(pasta, "/usr/bin/pasta"), program, ""))
		}
		return list
	}
	if f, err := os.OpenFile(fuse, os.O_RDWR, 0); err == nil {
		f.Close()
	} else if errors.Is(err, os.ErrPermission) {
		return append(list, Problem{What: "Only the administrator can use /dev/fuse, which protects the Git folders", Fix: "echo 'KERNEL==\"fuse\", MODE=\"0666\"' | sudo tee /etc/udev/rules.d/60-cloudready-outpost.rules && sudo chmod 666 /dev/fuse"})
	} else {
		return append(list, Problem{What: "/dev/fuse is missing, which protects the Git folders", Fix: "echo fuse | sudo tee /etc/modules-load.d/cloudready-outpost.conf && sudo modprobe fuse"})
	}
	// From this program, as at a start: a profile of AppArmor can count for this program only
	// Without Hook, it would do all that it does again, and that again
	try := func() error {
		if !hooked {
			return insideTry(ctx, bwrap, pasta)
		}
		cmd := exec.CommandContext(ctx, program, "sandbox-try", bwrap, pasta)
		cmd.Env, cmd.WaitDelay = append(os.Environ(), trying+"=1"), time.Second
		out, err := cmd.CombinedOutput()
		if ctx.Err() != nil {
			return errors.New("the try didn't end in time")
		}
		if err != nil {
			return errors.New(cmp.Or(strings.TrimPrefix(string(bytes.TrimSpace(out)), said), err.Error()))
		}
		return nil
	}
	err := try()
	// A missing permission stays. Other things can be over in a moment, such as when the computer is out of processes
	if err != nil && !denied(err.Error()) {
		select {
		case <-time.After(time.Second):
			err = try()
		case <-ctx.Done():
		}
	}
	if err != nil {
		return append(list, refused(setting, bwrap, pasta, program, err.Error()))
	}
	return list
}

// tryFor is how long each of the two can take. They mostly need less than a tenth of a second.
const tryFor = 20 * time.Second

// insideTry makes a network, and a box in a box, which is what agents need. Some systems only allow a part of that.
func insideTry(ctx context.Context, bwrap, pasta string) error {
	box := []string{bwrap, "--unshare-user", "--unshare-pid", "--unshare-net", "--dev-bind", "/", "/", "--proc", "/proc", "--"}
	network := []string{pasta, "--config-net", "--quiet", "--foreground", "-t", "none", "-u", "none", "-T", "none", "-U", "none", "--"}
	for _, argv := range [][]string{append(slices.Concat(box, box), find("true")), append(network, find("true"))} {
		ctx, done := context.WithTimeout(ctx, tryFor)
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Env, cmd.WaitDelay = clean, time.Second
		out, err := cmd.CombinedOutput()
		late := ctx.Err() != nil
		done()
		if late {
			return fmt.Errorf("%s didn't end", filepath.Base(argv[0]))
		}
		if err != nil {
			if text := bytes.TrimSpace(out); len(text) > 0 {
				return errors.New(string(text))
			}
			return fmt.Errorf("%s: %w", filepath.Base(argv[0]), err)
		}
	}
	return nil
}

const restricted = "kernel/apparmor_restrict_unprivileged_userns"

func setting(name string) string {
	data, _ := os.ReadFile("/proc/sys/" + name)
	return strings.TrimSpace(string(data))
}

// ownProfile is what newer versions of Ubuntu have for bwrap. It allows a box, but not a second one in it, also when the setting is off.
const ownProfile = "/etc/apparmor.d/bwrap-userns-restrict"

// fuse is a variable for the tests, which also run where it is missing, such as in a container.
var fuse = "/dev/fuse"

// ownInstalled is where the command that refused suggests puts the profile.
var ownInstalled = "/etc/apparmor.d/cloudready-outpost"

// denied is whether what bwrap or pasta said means that a permission is missing, and not that something else went wrong.
func denied(why string) bool {
	why = strings.ToLower(why)
	return slices.ContainsFunc([]string{"permission denied", "operation not permitted", "no permissions to create"}, func(s string) bool { return strings.Contains(why, s) })
}

// refused says why no sandbox can be made. why is what the try said, or "" when nothing was tried. The settings of the system are only
// blamed when they can be the reason: AppArmor forbids, so only when a permission is missing.
func refused(setting func(string) string, bwrap, pasta, program, why string) Problem {
	because := ""
	if why != "" {
		because = ": " + why
	}
	text := profile(bwrap, pasta, program)
	appArmor := Problem{"AppArmor doesn't let Outpost make a sandbox",
		"sudo tee /etc/apparmor.d/cloudready-outpost >/dev/null <<'END' && sudo apparmor_parser -r /etc/apparmor.d/cloudready-outpost\n" + text + "END"}
	if data, _ := os.ReadFile(ownInstalled); string(data) == text {
		appArmor.What += ", although its profile is there"
	}
	appArmor.What += because
	forbidden := why == "" || denied(why)
	const system = "This system doesn't let programs make a sandbox"
	switch {
	case forbidden && setting(restricted) == "1":
		return appArmor
	case setting("kernel/unprivileged_userns_clone") == "0":
		return Problem{system + because, "echo kernel.unprivileged_userns_clone=1 | sudo tee /etc/sysctl.d/60-cloudready-outpost.conf && sudo sysctl --system"}
	case setting("user/max_user_namespaces") == "0":
		return Problem{system + because, "echo user.max_user_namespaces=15000 | sudo tee /etc/sysctl.d/60-cloudready-outpost.conf && sudo sysctl --system"}
	case !denied(why):
		return Problem{"The sandbox didn't work when it was tried" + because, ""}
	}
	if enabled, _ := os.ReadFile("/sys/module/apparmor/parameters/enabled"); strings.HasPrefix(string(enabled), "Y") && exists(ownProfile) {
		return appArmor
	}
	return Problem{"The sandbox doesn't work here" + because, ""}
}

// profile is for AppArmor of Ubuntu, which only lets programs with a profile make a sandbox. The one that newer versions have for
// bwrap doesn't let a box be made in another one, and it isn't changed: this one only counts for what Outpost starts.
// It limits nothing by itself. The boxes do that. pasta is in it because older versions have no
// profile for pasta, and with that of newer ones Outpost couldn't end pasta.
func profile(bwrap, pasta, program string) string {
	quoted := func(p string) string {
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`, `{`, `\{`, `}`, `\}`, `^`, `\^`, `@`, `\@`).Replace(p) + `"`
	}
	if p, err := filepath.EvalSymlinks(bwrap); err == nil {
		bwrap = p
	}
	if p, err := filepath.EvalSymlinks(pasta); err == nil {
		pasta = p
	}
	const all = `capability, network, mount, remount, umount, pivot_root, signal, ptrace, dbus, unix, mqueue, io_uring, userns, change_profile,`
	return `abi <abi/4.0>,
include <tunables/global>

profile cloudready-outpost ` + quoted(program) + ` flags=(attach_disconnected,mediate_deleted) {
  ` + all + `
  /{,**} rwlkm,
  /** pux,
  ` + quoted(bwrap) + ` cx -> box,
  ` + quoted(pasta) + ` cx -> network,

  profile network flags=(attach_disconnected,mediate_deleted) {
    ` + all + `
    /{,**} rwlkm,
    /** pux,
    ` + quoted(pasta+".avx2") + ` ix,
  }

  profile box flags=(attach_disconnected,mediate_deleted) {
    ` + all + `
    /{,**} rwlkm,
    /** ix,
  }
}
`
}

// Installer gives the start of the command that installs a package, from the content of /etc/os-release, or "" when it isn't known.
func Installer(release string) string { return installer(release) }

func installer(release string) string {
	ids := ""
	for line := range strings.Lines(release) {
		if name, value, _ := strings.Cut(strings.TrimSpace(line), "="); name == "ID" || name == "ID_LIKE" {
			ids += " " + strings.Trim(value, `"`)
		}
	}
	for _, id := range strings.Fields(ids) {
		switch id {
		case "debian", "ubuntu":
			return "sudo apt install"
		case "fedora", "rhel":
			return "sudo dnf install"
		case "arch":
			return "sudo pacman -S"
		case "suse", "opensuse":
			return "sudo zypper install"
		case "alpine":
			return "sudo apk add"
		case "void":
			return "sudo xbps-install"
		}
	}
	return ""
}
