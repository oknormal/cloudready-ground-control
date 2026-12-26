package sandbox

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// What a program says when it opens a file for reading and writing, as those of a card are used.
func opens(file string) string {
	return `python3 -c 'import os,sys; os.open(sys.argv[1], os.O_RDWR)' ` + file
}

func TestGraphicsCardIsClosed(t *testing.T) {
	_, c := computer(t)
	a := start(t, c)
	if got := a.works("ls -A /dev"); strings.Contains(got, "dri") || strings.Contains(got, "nvidia") {
		t.Error("/dev has", got)
	}
	a.fails("ls /sys")
	for _, file := range cards() {
		a.fails(opens(file))
	}
	// Nothing about the box is different but what the card needs
	made := func(on bool) (outer, inner []string) {
		home, c := computer(t)
		c.Graphics = on
		made, err := New(c)
		if err != nil {
			t.Fatal(err)
		}
		defer made.Close()
		same := func(args []string) (list []string) {
			for _, a := range args {
				list = append(list, strings.ReplaceAll(a, home, "~"))
			}
			return list
		}
		return same(made.(*box).Outer), same(made.(*box).Inner)
	}
	without := func(args []string, mounts []mount) []string {
		for _, m := range mounts {
			i := 0
			for i+3 <= len(args) && !slices.Equal(args[i:i+3], []string{m.kind, m.from, m.to}) {
				i++
			}
			if i+3 > len(args) {
				t.Fatalf("%v isn't there", m)
			}
			args = slices.Delete(args, i, i+3)
		}
		return args
	}
	devices, both := graphics()
	outer, inner := made(false)
	outerOn, innerOn := made(true)
	if got := without(outerOn, append(slices.Clone(devices), both...)); !slices.Equal(got, outer) {
		t.Errorf("the box of the agent\nis  %q\nnot %q", got, outer)
	}
	if got := without(innerOn, both); !slices.Equal(got, inner) {
		t.Errorf("the box of the commands\nis  %q\nnot %q", got, inner)
	}
	for _, m := range devices {
		if slices.Contains(outer, m.to) || slices.Contains(inner, m.to) {
			t.Error("it has", m.to)
		}
	}
}

func TestGraphicsCard(t *testing.T) {
	home, c := computer(t)
	if len(cards()) == 0 {
		t.Skip("no graphics card that this user can open")
	}
	c.Graphics = true
	a := start(t, c)
	for _, file := range cards() {
		a.works(opens(file))
	}
	if got, ok := a.do("agent", "ls|/dev"); !ok {
		t.Error("the agent itself:", got)
	}
	// Only the card, and of it only what doesn't set the screens
	allowed := cards()
	mine := strings.Fields(a.works("find /dev | while read f; do [ -c $f -o -b $f ] && echo $f; done | grep -vE '^/dev/(pts/.*|std(in|out|err)|console|full|null|ptmx|random|tty|urandom|zero)$'"))
	for _, file := range mine {
		if !slices.Contains(allowed, file) {
			t.Error("commands have", file)
		}
	}
	if len(mine) != len(allowed) {
		t.Errorf("commands have %v, not %v", mine, allowed)
	}
	// Only what says which card it is, and nobody can change it
	if got := a.works("ls -A /sys"); strings.Contains(got, "class") || strings.Contains(got, "kernel") {
		t.Error("/sys has", got)
	}
	a.fails("find /sys -type f -perm -u=w | while read f; do echo x > $f && echo changed; done | grep changed")
	for _, p := range []string{".ssh/id", ".agent/login", "dev/other/code"} {
		a.fails("ls " + home + "/" + p)
	}
	// Those that are on this computer, outside of the box and in it
	for _, tool := range []string{"nvidia-smi -L", "vainfo --display drm --device /dev/dri/renderD128", "vulkaninfo --summary | grep deviceName"} {
		outside := exec.Command("bash", "-c", tool)
		outside.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home}
		if want, err := outside.Output(); err == nil {
			t.Log(tool)
			got, ok := a.run("(" + tool + ") 2>/dev/null")
			if !ok || got != strings.TrimSpace(string(want)) {
				t.Errorf("%s\noutside: %s\nin the box: %s", tool, want, got)
			}
		}
	}
	// A command with a login has a box of its own, with the same card
	text, err := a.box.Lend(opens(cards()[0]), c.Folder, []string{home + "/.aws"})
	if err != nil {
		t.Fatal(err)
	}
	a.works(text)
}
