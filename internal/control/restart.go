package control

import (
	"cmp"
	"errors"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// An agent keeps the settings that it started with. After a change, the person can have those that run start again with the settings of now: the program of an
// agent ends with all that it started, and another one goes on in the same session and the same chat. To CloudReady it is the same start all the time, and
// the new program gets into the chat with a new key, as after a crash.
//
// What can be done to an agent meanwhile stays the same, because it is the same agent: it can be stopped, it stops when Outpost ends, and it keeps its place
// among those that can run.

// Lost is an agent that didn't come back when it was started again. It is only for people to see, until they have, or until its chat has another one.
type Lost struct {
	Start   string          `json:"start"`
	By      string          `json:"by"` // as of an Agent, and so are the next three
	Chat    string          `json:"chat"`
	Name    string          `json:"name"`
	Product string          `json:"product"`
	Reason  protocol.Reason `json:"reason"`
	At      time.Time       `json:"at"`
}

// mostLost is how many are kept.
const mostLost = 20

// Restart starts all agents again that have earlier settings than those of now, one after the other, and says how many. It doesn't wait for them.
func (c *Control) Restart(where string) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read() // also what was changed by hand
	if c.broken != nil {
		return 0, c.broken
	}
	if c.ending {
		return 0, errors.New("Outpost is ending")
	}
	n := 0
	for _, a := range c.live {
		if !a.due && a.ctx.Err() == nil && c.earlier(a) {
			a.due = true
			n++
		}
	}
	if n == 0 {
		return 0, nil
	}
	c.log("Restarting agents that have earlier settings, %s: %d", where, n)
	c.tell()
	if !c.restarts {
		c.restarts = true
		c.working.Go(func() {
			for c.restartNext() {
			}
		})
	}
	return n, nil
}

// restartNext restarts one, waits until that is back or gone, and says whether there can be another.
func (c *Control) restartNext() bool {
	c.mu.Lock()
	i := slices.IndexFunc(c.live, func(a *agent) bool { return a.due && a.ctx.Err() == nil })
	if i < 0 || c.ending {
		c.restarts = false
		c.mu.Unlock()
		return false
	}
	a := c.live[i]
	if !c.earlier(a) { // the change was taken back
		a.due = false
		c.tell()
		c.mu.Unlock()
		return true
	}
	c.log("Restarting %s", a.about())
	back := make(chan struct{})
	a.back, a.anew = back, true
	if a.end != nil {
		a.end()
	}
	c.mu.Unlock()
	select {
	case <-back:
	case <-a.gone:
	}
	return true
}

// restarted says whether the program of an agent ended because it is started again. Nothing of that program is left then.
func (c *Control) restarted(a *agent) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !a.anew || a.ctx.Err() != nil {
		return false
	}
	a.inside, a.working, a.left, a.page = false, false, false, nil
	c.tell()
	return true
}

// lose writes down that an agent didn't come back.
func (c *Control) lose(a *agent, reason protocol.Reason) {
	c.lost = append(c.lost, Lost{Start: a.start, By: a.by, Chat: a.chat, Name: a.name, Product: a.product.Name, Reason: cmp.Or(reason, protocol.Other), At: time.Now()})
	c.lost = c.lost[max(0, len(c.lost)-mostLost):]
}

// Seen takes one of State.Lost away, and says whether it was there.
func (c *Control) Seen(start string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	before := len(c.lost)
	c.lost = slices.DeleteFunc(c.lost, func(l Lost) bool { return l.Start == start })
	if len(c.lost) == before {
		return false
	}
	c.tell()
	return true
}
