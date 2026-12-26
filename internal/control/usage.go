package control

import (
	"cmp"
	"context"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/computer"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Machine says what this computer has, and how busy it is. It is a computer.Machine.
type Machine interface {
	// Look says what it has. folder is the one with the projects.
	Look(ctx context.Context, folder string, sandboxed bool) protocol.Computer
	// Busy measures for that long how much all processors together do, in percent.
	Busy(ctx context.Context, over time.Duration) (float64, error)
	// Used says how much memory is in use, and how much of the disk with this folder.
	Used(ctx context.Context, folder string) (memory, storage int64, err error)
}

const (
	// patientLook is how long the first hello waits to have what the computer has in it. After that, there is another one when it is known.
	patientLook = 3 * time.Second
	// longestLook is how long one look can take.
	longestLook = 20 * time.Second
	// news is how many percent of all that there is something has to be away from what CloudReady was told, to be told again.
	news = 5
)

// spot is what the answer of a look depends on.
type spot struct {
	folder    string
	sandboxed bool
}

// spot gives that of now. Projects are in the folder of all, or in those of single products. Without any, they will be in the home folder.
func (c *Control) spot() spot {
	folder := c.settings.CommonFolder
	if all := c.settings.Folders(); folder == "" && len(all) > 0 {
		folder = all[0]
	}
	if folder == "" {
		folder, _ = os.UserHomeDir()
	}
	return spot{folder, c.sandbox(c.settings) == protocol.SandboxOn}
}

// measure looks what this computer has, and measures how busy it is, until ctx ends. It comes back once the first is known, or after a moment. The channel
// closes when it doesn't measure any more.
func (c *Control) measure(ctx context.Context) <-chan struct{} {
	over := make(chan struct{})
	machine := c.config.Machine
	if machine == nil {
		close(over)
		return over
	}
	type seen struct {
		at  spot
		has protocol.Computer
	}
	type load struct {
		began, ended time.Time
		over         time.Duration
		percent      float64
		err          error
	}
	// Both have room for the one answer that can come after ctx ended, so nobody waits for a program that hangs
	looked, measured := make(chan seen, 1), make(chan load, 1)
	look := func() {
		c.mu.Lock()
		at := c.spot()
		c.mu.Unlock()
		go func() {
			limited, done := context.WithTimeout(ctx, longestLook)
			defer done()
			looked <- seen{at, machine.Look(limited, at.folder, at.sandboxed)}
		}()
	}
	busy := func(over time.Duration) {
		go func() {
			began := time.Now()
			percent, err := machine.Busy(ctx, over)
			measured <- load{began, time.Now(), over, percent, err}
		}()
	}
	c.mu.Lock()
	back := c.back
	c.mu.Unlock()
	looking, waited := true, false
	var at spot // that of the last look
	look()
	select {
	case s := <-looked:
		looking, at = false, s.at
		c.looksLike(s.has, false)
	case <-time.After(patientLook):
		waited = true
	case <-ctx.Done():
	}
	times := c.config.Times
	busy(times.First)
	go func() {
		defer close(over)
		mean, trouble := computer.Load{Of: times.Usage}, ""
		for {
			select {
			case <-ctx.Done():
				return
			case s := <-looked:
				// CloudReady hears it at once when the first look was late, or when the projects are in another place now. Anything else, such as a browser that
				// was installed, is in the next hello.
				c.looksLike(s.has, waited || at != s.at)
				looking, waited, at = false, false, s.at
			case <-back:
				c.mu.Lock()
				back = c.back
				c.mu.Unlock()
				if !looking {
					looking = true
					look()
				}
			case m := <-measured:
				if m.err != nil && ctx.Err() == nil && m.err.Error() != trouble {
					trouble = m.err.Error()
					c.log("How busy this computer is can't be measured: %v", m.err)
				}
				if m.err != nil {
					mean = computer.Load{Of: times.Usage}
				} else {
					mean.Add(m.began, m.ended, m.over, m.percent)
				}
				busy(times.Measure)
				c.mu.Lock()
				moved := c.spot() != at
				c.mu.Unlock()
				if moved && !looking {
					looking = true
					look()
				}
			}
			if percent, ok := mean.Mean(); ok && at.folder != "" {
				if memory, storage, err := machine.Used(ctx, at.folder); err == nil {
					c.tellUsage(protocol.Usage{CPU: percent, Memory: memory, Storage: storage})
				}
			}
		}
	}()
	return over
}

// looksLike keeps what this computer has, for each hello. With tell, CloudReady gets one now when it was told something else.
func (c *Control) looksLike(has protocol.Computer, tell bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	different := !reflect.DeepEqual(c.parts, has)
	c.parts = has
	if tell && different && c.link != nil && c.speaks >= protocol.Telling {
		c.link.Renew()
	}
}

// tellUsage says how busy this computer is: once after each hello, and then only now and then, when it is quite different.
func (c *Control) tellUsage(is protocol.Usage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.speaks < protocol.Telling || c.status.State == link.Pausing {
		return
	}
	if was := c.usage; was != nil && (time.Since(c.usageAt) < c.config.Times.Usage || !far(*was, is, c.parts)) {
		return
	}
	c.usage, c.usageAt = &is, time.Now()
	c.out.Put(is)
}

// far says whether one of the three is news.
func far(was, is protocol.Usage, of protocol.Computer) bool {
	away := func(was, is, all int64) bool { return max(was-is, is-was)*100 >= news*cmp.Or(all, max(was, is)) }
	return slices.Contains([]bool{away(int64(was.CPU), int64(is.CPU), 100), away(was.Memory, is.Memory, of.Memory), away(was.Storage, is.Storage, of.Storage)}, true)
}
