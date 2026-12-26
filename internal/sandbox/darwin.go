//go:build darwin

package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/oknormal/cloudready-outpost/internal/hold"
)

// A sandbox of Seatbelt probably can't be started in another one. So only the commands are in it, each in one with the same
// profile, and the agent itself isn't: that hides its login from its commands, which matters more. The caller has to keep the
// file tools of the agent in the folder by other means.

const sandboxExec = "/usr/bin/sandbox-exec"

func New(c Config) (Box, error) {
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

func (b *box) Limits() Limits {
	return Limits{AgentOutside: true, ServersOpen: true, ServersShared: true}
}

func (b *box) build() error {
	c := b.config
	// The network of a Mac can't be separated, so a filter is a port there. That of the agent is closed to its commands
	at := func(w Way) (int, error) {
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return 0, err
		}
		if w == c.Way {
			e := entryOf(l)
			b.way = e
			b.open(w, e)
			return l.Addr().(*net.TCPAddr).Port, nil
		}
		b.open(w, l)
		return l.Addr().(*net.TCPAddr).Port, nil
	}
	denied := 0
	if c.Own != nil {
		port, err := at(c.Own)
		if err != nil {
			return err
		}
		denied = port
		b.env = append(b.env, proxy(port, "")...)
	}
	if c.Way != nil {
		port, err := at(c.Way)
		if err != nil {
			return err
		}
		b.Proxy = proxy(port, ownServers)
	}
	if !b.alone {
		// The path of a socket can't be long. This folder is closed to commands, as all temporary ones but their own
		dir, err := os.MkdirTemp("", "outpost-")
		if err != nil {
			return err
		}
		b.socket = dir
		if dir, err = filepath.EvalSymlinks(dir); err != nil {
			return err
		}
		b.inside.Lend = filepath.Join(dir, "lend")
		l, err := net.Listen("unix", b.inside.Lend)
		if err != nil {
			return err
		}
		b.lends(l)
		b.Closed = append(b.Closed, b.inside.Lend)
	}
	if err := os.Symlink(c.Helper, b.inside.Prefix); err != nil {
		return err
	}
	opened := append([]string{c.Folder}, b.outside()...)
	home, tmp := filepath.Join(b.Dir, "home"), filepath.Join(b.Dir, "tmp")
	s := seatbelt{denied: denied, internet: c.Internet == Allow, graphics: c.Graphics, write: slices.Concat(opened, []string{home, tmp}, c.Open.Write),
		read: slices.Concat(c.Programs, c.Open.Read, []string{c.Helper})}
	for _, p := range []string{".gitconfig", ".config/git/config", ".config/git/ignore"} {
		if p, err := filepath.EvalSymlinks(filepath.Join(b.Home, p)); err == nil {
			s.read = append(s.read, p)
		}
	}
	s.keeps, s.frozen = b.keeps(opened)
	// Commands have a home folder of their own, because they can't write to the real one. What is open is there as a link
	for _, p := range slices.Concat(s.read, s.write, c.Once.Read, c.Once.Write) {
		for _, at := range append([]string{p}, b.links[p]...) {
			if rel, err := filepath.Rel(b.Home, at); err == nil && filepath.IsLocal(rel) && !within(p, b.Dir) {
				link := filepath.Join(home, rel)
				if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
					return err
				}
				if err := os.Symlink(p, link); err != nil && !os.IsExist(err) {
					return err
				}
			}
		}
	}
	once := s
	once.read = slices.Concat(s.read, c.Once.Read)
	once.write = slices.Concat(s.write, c.Once.Write)
	b.Profile, b.ProfOnce = filepath.Join(b.Dir, "commands.sb"), filepath.Join(b.Dir, "once.sb")
	for file, profile := range map[string]seatbelt{b.Profile: s, b.ProfOnce: once} {
		text := profile.String()
		if len(text) > mostText {
			return fmt.Errorf("there is too much to protect in %s: the rules for it are %d bytes long, and %d are possible. Choose a smaller folder", b.Folder, len(text), mostText)
		}
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			return err
		}
	}
	if err := b.givePorts(); err != nil {
		return err
	}
	b.Closed = append(b.Closed, filepath.Join(b.Home, "Library/Keychains"), "/private/var/run/docker.sock")
	opened = slices.Concat(once.read, once.write)
	for _, at := range b.links {
		opened = append(opened, at...)
	}
	return b.finish(opened)
}

// keeps works out the rules that protect the projects.
func (b *box) keeps(opened []string) (list []keep, frozen []string) {
	begin, exact := map[string][]string{}, map[string][]string{} // By the folder that they are in
	freeze := func(p string) {
		in := top(opened, p)
		if in != b.Folder {
			frozen = append(frozen, in)
		}
		frozen = append(frozen, above(p, in)...)
	}
	spots, missing := b.closable()
	for _, s := range spots {
		freeze(s.dir)
		for _, name := range s.names {
			if name != ".git" { // Others begin with it, such as .gitignore
				begin[s.dir] = append(begin[s.dir], name)
				b.Mounts.Names = append(b.Mounts.Names, filepath.Join(s.dir, name)+".cloudready-outpost-check")
			} else if p := filepath.Join(s.dir, name); exists(p) {
				exact[s.dir] = append(exact[s.dir], name)
			} else {
				b.risky = append(b.risky, p) // A new project needs "git init". Appeared lists it
			}
		}
	}
	for dir := range missing {
		// Or commands could fill a folder elsewhere and rename it to this
		in := filepath.Dir(dir)
		exact[in] = append(exact[in], filepath.Base(dir))
		b.Mounts.Names = append(b.Mounts.Names, dir)
		freeze(in)
	}
	// Folders with the same names go together
	at := map[string]int{}
	add := func(dir string) {
		slices.Sort(exact[dir])
		all := fmt.Sprintf("%q %q", begin[dir], exact[dir])
		i, ok := at[all]
		if !ok {
			i = len(list)
			at[all], list = i, append(list, keep{begin: begin[dir], exact: exact[dir]})
		}
		list[i].dirs = append(list[i].dirs, dir)
	}
	for _, dir := range slices.Sorted(keys(begin)) {
		add(dir)
	}
	for _, dir := range slices.Sorted(keys(exact)) {
		if begin[dir] == nil {
			add(dir)
		}
	}
	slices.Sort(frozen)
	b.Mounts.Still = slices.Compact(frozen)
	return list, b.Mounts.Still
}

func (b *box) Agent(argv ...string) *exec.Cmd {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = b.inside.Start
	cmd.Env = append(slices.Clone(b.env), b.config.AgentEnv...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd
}

// Start can't make the system end the agent with Outpost, as on Linux. The caller has to call Close, also after a crash.
func (b *box) Start(cmd *exec.Cmd) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	data, err := json.Marshal(b.inside)
	if err != nil {
		return err
	}
	probe := exec.Command(b.inside.Prefix, b.config.Helper, "sandbox-check", "-")
	probe.Dir, probe.Env, probe.Stdin = cmd.Dir, cmd.Env, bytes.NewReader(data)
	if out, err := probe.CombinedOutput(); err != nil {
		return fmt.Errorf("the sandbox doesn't work, so the agent wasn't started: %s (%w)", bytes.TrimSpace(out), err)
	}
	os.Remove(filepath.Join(b.Dir, "used"))
	b.letGo()
	if err := cmd.Start(); err != nil {
		return err
	}
	b.started = append(b.started, cmd)
	return nil
}

func kill(cmd *exec.Cmd) { syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }

// only is the start of a command that has this box for itself. What is left of it is ended by the program that hold puts around it.
func (b *box) only(command string, out []*os.File) (cmd *exec.Cmd, started func() error, end func(), err error) {
	cmd = b.Agent(hold.Around(b.config.Helper, []string{b.Prefix(), command})...)
	// Without an input: nobody saw what would come from there
	cmd.Stdout, cmd.Stderr = out[0], out[1]
	held, err := hold.Prepare(cmd)
	if err != nil {
		return nil, nil, nil, err
	}
	return cmd, func() error { return held.Started(cmd) }, held.End, nil
}

func runInside(mode string, args []string) error {
	if mode == "sandbox-check" {
		return check(args)
	}
	return errors.New("unknown")
}

func (in *inside) enter(p payload, once bool) error {
	profile := in.Profile
	if once {
		profile = in.ProfOnce
	}
	home, tmp := filepath.Join(in.Dir, "home"), filepath.Join(in.Dir, "tmp")
	env := append(p.Env, "HOME="+home, "TMPDIR="+tmp+"/")
	return syscall.Exec(sandboxExec, slices.Concat([]string{sandboxExec, "-f", profile, "--"}, p.Argv), env)
}

func Problems(context.Context) []Problem {
	if _, err := os.Stat(sandboxExec); err != nil {
		return []Problem{{What: "sandbox-exec is missing, which is part of macOS"}}
	}
	return nil
}

func (p payload) exec() error { return ErrNone } // Only for Linux
