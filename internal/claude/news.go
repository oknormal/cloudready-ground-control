package claude

import (
	"maps"
	"slices"
)

// news is what the agent has to hear while it does something else: that the person sent it a message, and that something that it left in the background is
// over. It hears a message only from its chat, so all that Outpost ever does is have it listen. Only follow has this.
//
// Claude Code runs one tool after another. So while a command runs in the foreground, a listen that was called with it hasn't begun, and while the agent
// listens, it doesn't hear that a command in the background is over.
type news struct {
	listens bool // it called listen, which hasn't returned
	// It was told that there is a message to read now, and no listen has returned since
	hurry bool
	// The same for any other message: what it was told with, and whether it had that
	notice string
	passed bool
	held   bool // the person has to choose something before it can be told
	// Its listen has returned with a message, and Claude hasn't read that yet, because something else runs first
	brought bool
	// The commands and subagents that it waits for, by their tasks, and which use of a tool each is. None of a subagent
	front map[string]string
	// All commands and subagents that run, also in the background and those of a subagent, by their tasks
	runs map[string]bool
	// Something in the background is over and Claude doesn't know it. It is `due` once Claude Code tells it with what Claude reads next
	over, due bool
	woke      bool   // the listen that is open was asked to return for that
	last      string // the last message of Claude
}

const (
	// What it hears when the person sent a message to read now.
	hurry = "The person sent you a message to read now. Call listen at once, then go on with what you were doing."
	// What it hears when they sent any other one.
	notice = "The person sent you a message. Call listen now to get it, and answer it. Then go on with what you were doing."
)

// waits says that it was told something that it doesn't have yet.
func (n *news) waits() bool { return n.notice != "" && !n.passed }

// interrupt tells it that the person sent a message to read now. Claude Code then ends what Claude writes, or moves the command that runs to the background,
// where it continues.
func (s *session) interrupt() {
	if s.news.hurry || s.news.listens && s.alone() { // it knows, or gets the message right now
		return
	}
	s.news.hurry = true
	if s.news.listens { // it gets it as soon as that has begun
		s.free()
		return
	}
	s.tell(hurry, "now")
}

// notify tells it that the person sent any other message. That stops nothing: it hears it before the next step, and what it waits for goes on in the
// background.
func (s *session) notify() {
	if s.news.hurry || s.news.notice != "" || s.news.listens && s.alone() {
		return
	}
	if s.news.listens {
		s.news.notice, s.news.passed = "none", true
	} else {
		s.news.notice, s.news.passed = s.tell(notice, "next"), false
	}
	s.free()
}

// tell sends it a message while it works. Without the uuid and the origin, it would wait until the command is over.
func (s *session) tell(text, priority string) string {
	id := uuid()
	s.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}, "priority": priority, "uuid": id,
		"origin": map[string]any{"kind": "human"}})
	return id
}

// free moves all that it waits for to the background, where it continues. What its subagents wait for stays as it is.
func (s *session) free() {
	for task, use := range s.news.front {
		delete(s.news.front, task)
		s.order(map[string]any{"subtype": "background_tasks", "tool_use_id": use})
	}
}

// begins is when it calls listen.
func (s *session) begins() {
	s.news.listens, s.news.woke = true, false
	if s.news.waits() { // it gets the message with this. Hearing of it afterwards would have it listen again, in the middle of its work
		s.order(map[string]any{"subtype": "cancel_async_message", "message_uuid": s.news.notice})
		s.news.passed = true
	}
}

// returns is when its listen is over.
func (s *session) returns(message bool) {
	s.news.listens, s.news.hurry, s.news.notice, s.news.passed, s.news.held = false, false, "", false, false
	if message {
		s.news.brought = true
		s.free()
	}
}

// ends is when a turn is over. Nothing that it waited for runs any more, also when a message ended the turn and the result of a tool never came.
func (s *session) ends() {
	s.news.listens = false
	clear(s.news.front)
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.tools, func(_ string, u *use) bool { return u.main })
}

// alone says that no other tool of the agent runs or is to run.
func (s *session) alone() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.tools {
		if u.main && u.name != listen {
			return false
		}
	}
	return true
}

// follows sees from each line what runs in the background, and what Claude has read.
func (s *session) follows(m message, idle bool) {
	n := &s.news
	switch {
	case m.Type == "command_lifecycle":
		n.passed = n.passed || m.State == "started" && m.Command == n.notice
	case m.Type == "result":
		n.due = n.over
	case m.Type == "user" && m.Parent == "":
		n.due = n.over
	case m.Type == "assistant" && m.Parent == "" && (m.Message.ID == "" || m.Message.ID != n.last):
		n.last, n.brought = m.Message.ID, false
		if n.due {
			n.over, n.due = false, false
		}
	case m.Type != "system" || m.Owned:
	case m.Subtype == "task_started" && m.Background != nil && !*m.Background && m.Use != "":
		n.front[m.Task] = m.Use
		if n.hurry || n.notice != "" || n.brought {
			s.free()
		}
	case m.Subtype == "task_updated" && m.Patch.Background:
		delete(n.front, m.Task)
	case m.Subtype == "task_notification":
		if _, waited := n.front[m.Task]; waited { // the result of the tool says it
			delete(n.front, m.Task)
			return
		}
		n.over, n.due = true, n.due || idle
		s.wakes()
	}
}

// leaves follows what runs beside what the agent does itself. An update of Outpost would end it.
func (s *session) leaves(m message) {
	if m.Type != "system" || m.Task == "" {
		return
	}
	before := len(s.news.runs) > 0
	switch {
	case m.Subtype == "task_started":
		s.news.runs[m.Task] = true
	case m.Subtype == "task_notification", m.Subtype == "task_updated" && slices.Contains([]string{"completed", "failed", "killed", "stopped"}, m.Patch.Status):
		delete(s.news.runs, m.Task)
	}
	if now := len(s.news.runs) > 0; now != before {
		s.host.Left(now)
	}
}

// wakes has its listen return when it has to hear that something is over.
func (s *session) wakes() {
	if s.news.over && s.news.listens && !s.news.woke && s.alone() {
		s.news.woke = true
		s.host.Wake()
	}
}
