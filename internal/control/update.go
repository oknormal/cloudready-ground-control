package control

import (
	"slices"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/update"
)

// Busy says whether an end of Outpost would interrupt something now, how many agents work, and how many are here. An agent that only listens in its chat loses
// nothing: it comes back there. One with a command or a subagent in the background is at work, and so is one that waits for an answer to go on with a command.
func (c *Control) Busy() (busy bool, working, agents int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, a := range c.live {
		if a.state == protocol.Waiting { // it hasn't started, and CloudReady asks for it again
			continue
		}
		agents++
		if a.state != protocol.Running || a.working || a.left || a.due || a.closing || len(a.asks) > 0 || slices.ContainsFunc(a.needs, func(n *need) bool { return n.choice != nil }) {
			working++
		}
	}
	return working > 0 || c.moving != nil || c.undoing || c.choosing || c.limiting || c.asked != "", working, agents
}

// SetUpdate says what is known about a newer version, for the window and for CloudReady.
func (c *Control) SetUpdate(is update.State) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if was := c.update; was == is {
		return
	}
	c.update = is
	c.tellUpdate()
	c.tell()
}

// tellUpdate tells CloudReady. While there is no connection, the next one starts with it.
func (c *Control) tellUpdate() {
	is := c.update
	if c.speaks < protocol.Updating || is.Kind == "" {
		return
	}
	m := protocol.Update{State: protocol.UpdateState(is.Kind), Latest: is.Latest}
	if is.Latest != "" {
		m.Since = protocol.Moment(is.Since)
	}
	c.out.Put(m)
}

// AskUpdate is the button "Update". The person is asked before anything is interrupted.
func (c *Control) AskUpdate() {
	if c.config.Update != nil {
		c.config.Update(false)
	}
}

// UpdateNow is for someone who was asked already.
func (c *Control) UpdateNow() {
	if c.config.Update != nil {
		c.config.Update(true)
	}
}
