// Package computer finds out what this computer has, so that people can choose one for their agents, and how busy it is. It only reads, and what can't be
// found out is left empty.
package computer

import (
	"context"
	"errors"
	"io/fs"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

const (
	// longestProgram is how long a program of the system can take that is asked for something.
	longestProgram = 5 * time.Second
	// longestDisk is how long a disk can take to say how full it is. One that is on another computer may never answer.
	longestDisk = 3 * time.Second
	// mostWaits is how many questions to disks can wait for an answer. With more, no other one is asked.
	mostWaits = 4
)

// Machine is this computer.
type Machine struct {
	// Docker says whether agents can use Docker, in the sandbox or without one, and Browser whether those in the sandbox can show pages in a browser.
	Docker  func(sandboxed bool) bool
	Browser func() bool

	mu    sync.Mutex
	parts *protocol.Computer // what stays the same while Outpost runs
	waits int
}

// Look says what it has. folder is the one with the projects, whose disk counts.
func (m *Machine) Look(ctx context.Context, folder string, sandboxed bool) protocol.Computer {
	m.mu.Lock()
	known := m.parts
	m.mu.Unlock()
	if known == nil {
		found := look(ctx)
		found.System, found.CPU, found.Graphics = tidy(found.System), processor(found.CPU), cards(found.Graphics)
		if total, _, err := memory(); err == nil {
			found.Memory = total
		}
		known = &found
		if ctx.Err() == nil { // otherwise something can be missing
			m.mu.Lock()
			m.parts = known
			m.mu.Unlock()
		}
	}
	c := *known
	c.Graphics = append([]protocol.Graphics{}, known.Graphics...)
	c.Storage, _, _ = m.disk(ctx, folder)
	c.Docker = m.Docker != nil && m.Docker(sandboxed)
	c.Browser = m.Browser != nil && sandboxed && m.Browser()
	return c
}

// Used says how much memory is in use, without what the system only keeps until a program needs the room, and how much of the disk with this folder.
func (m *Machine) Used(ctx context.Context, folder string) (inMemory, stored int64, err error) {
	if _, inMemory, err = memory(); err != nil {
		return 0, 0, err
	}
	_, stored, err = m.disk(ctx, folder)
	return inMemory, stored, err
}

// Busy measures for that long how much all processors together do, in percent.
func (m *Machine) Busy(ctx context.Context, over time.Duration) (float64, error) {
	return busy(ctx, over)
}

var errSilent = errors.New("the disk doesn't answer")

// disk gives the size of the disk with this folder, and how much of it is in use. A folder that isn't there yet will be where the one around it is.
func (m *Machine) disk(ctx context.Context, folder string) (total, used int64, err error) {
	m.mu.Lock()
	full := m.waits >= mostWaits
	if !full {
		m.waits++
	}
	m.mu.Unlock()
	if full {
		return 0, 0, errSilent
	}
	type answer struct {
		total, used int64
		err         error
	}
	said := make(chan answer, 1)
	go func() {
		var a answer
		for at := filepath.Clean(folder); ; at = filepath.Dir(at) {
			if a.total, a.used, a.err = disk(at); !errors.Is(a.err, fs.ErrNotExist) || filepath.Dir(at) == at {
				break
			}
		}
		m.mu.Lock()
		m.waits--
		m.mu.Unlock()
		if a.err == nil && !sane(a.total, a.used) {
			a = answer{err: errSilent}
		}
		said <- a
	}()
	select {
	case a := <-said:
		return a.total, a.used, a.err
	case <-ctx.Done():
		return 0, 0, ctx.Err()
	case <-time.After(longestDisk):
		return 0, 0, errSilent
	}
}

// sane says whether a disk can have this size. Some on a network say one without an end, which no message can have.
func sane(total, used int64) bool {
	return total >= 0 && total <= protocol.MaxBytes && used >= 0 && used <= total
}

// counted is what the system counted since it started: how long all processors together did something, and how long they were there. Only the difference between
// two of them says something.
type counted struct{ busy, all uint64 }

// between measures with two counts.
func between(ctx context.Context, over time.Duration, count func() (counted, error)) (float64, error) {
	a, err := count()
	if err != nil {
		return 0, err
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-time.After(over):
	}
	b, err := count()
	if err != nil {
		return 0, err
	}
	return share(a, b)
}

func share(a, b counted) (float64, error) {
	if b.all <= a.all || b.busy < a.busy || b.busy-a.busy > b.all-a.all { // such as when it began to count anew
		return 0, errors.New("the system didn't count")
	}
	return 100 * float64(b.busy-a.busy) / float64(b.all-a.all), nil
}

// says runs a program of the system for at most that long, and gives what it wrote.
func says(ctx context.Context, longest time.Duration, program string, arguments ...string) (string, error) {
	ctx, done := context.WithTimeout(ctx, longest)
	defer done()
	path, err := exec.LookPath(program)
	if err != nil {
		return "", err
	}
	c := exec.CommandContext(ctx, path, arguments...)
	c.WaitDelay = time.Second
	type answer struct {
		out []byte
		err error
	}
	said := make(chan answer, 1)
	go func() {
		out, err := c.Output()
		said <- answer{out, err}
	}()
	select {
	case a := <-said:
		return string(a.out), a.err
	case <-time.After(longest + 2*time.Second): // it can't even be killed, such as one that waits for a broken driver
		return "", errSilent
	}
}

// ---- Names, as people say them

// tidy makes one line of a name that can be in a message.
func tidy(name string) string {
	name = strings.Join(strings.FieldsFunc(strings.ToValidUTF8(name, ""), func(r rune) bool {
		return r <= ' ' || r >= 0x7f && r <= 0xa0 || r == 0x061c || r >= 0x2000 && r <= 0x206f
	}), " ")
	if runes := []rune(name); len(runes) > protocol.MaxPartName {
		name = strings.TrimSpace(string(runes[:protocol.MaxPartName]))
	}
	return name
}

var (
	marks = regexp.MustCompile(`(?i)\((r|tm|c)\)`)
	// noise is what stands around the name of a processor: how many cores it has, how fast it is, and the graphics that are in it.
	noise = regexp.MustCompile(`(?i)( CPU)? @ .*$| (\w+|\d+)-Core( Processor)?$| \d+-Cores( Processor)?$| (with|w/) Radeon.*$| Processor$|^\d+th Gen `)
)

// processor makes "Ryzen 9 7950X" of "AMD Ryzen 9 7950X 16-Core Processor".
func processor(name string) string {
	name = tidy(marks.ReplaceAllString(name, " "))
	for {
		shorter := noise.ReplaceAllString(name, "")
		if shorter == name {
			break
		}
		name = shorter
	}
	if strings.HasPrefix(name, "Intel ") {
		name = strings.Replace(name+" ", " CPU ", " ", 1)
	}
	return tidy(strings.TrimPrefix(name, "AMD "))
}

// The companies that make graphics cards, by the number that they have in a PCI slot.
var makers = map[string]string{"10de": "NVIDIA", "1002": "AMD", "8086": "Intel"}

// card makes "NVIDIA RTX 4090" of "NVIDIA GeForce RTX 4090".
func card(maker, name string) string {
	name = tidy(strings.Replace(marks.ReplaceAllString(name, " "), "GeForce ", "", 1))
	if name == "" || maker == "" || strings.HasPrefix(name, maker+" ") {
		return name
	}
	return tidy(maker + " " + name)
}

// inside fits the graphics that are part of a processor.
var inside = regexp.MustCompile(`^Intel (.*\b(UHD|HD|Iris|Graphics)\b|Arc \d+[VT]\b)|^AMD Radeon (Vega \d+\b|\d{3,4}[MS]\b|(\d{3,4}[MS]? )?Graphics$)`)

// cards gives those that count. The graphics in the processor are only there for the screen when there is a card too, and the memory that they have is that of
// the computer.
func cards(all []protocol.Graphics) []protocol.Graphics {
	own, built := []protocol.Graphics{}, []protocol.Graphics{}
	for _, g := range all {
		switch {
		case g.Name == "":
		case inside.MatchString(g.Name):
			built = append(built, protocol.Graphics{Name: g.Name})
		default:
			own = append(own, protocol.Graphics{Name: g.Name, Memory: max(g.Memory, 0)})
		}
	}
	if len(own) == 0 {
		own = built
	}
	return own[:min(len(own), protocol.MaxGraphics)]
}
