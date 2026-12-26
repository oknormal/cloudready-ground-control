package claude

import (
	"encoding/json/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// calls has it begin to use a tool, which is still at work then.
func (r *try) calls(id, tool string) {
	r.Helper()
	r.says(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": map[string]any{}}}}})
}

func (r *try) gets(id, result string) {
	r.Helper()
	r.says(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": result}}}})
}

// interrupted is how often Claude Code got a message for now.
func (r *try) interrupted() int { return strings.Count(r.file("now"), `"priority":"now"`) }

func (r *try) wantInterrupted(times int) {
	r.Helper()
	r.eventually("it is interrupted", func() bool { return r.interrupted() == times })
}

func (r *try) neverInterrupted(what string) {
	r.Helper()
	was := r.interrupted()
	fake.Never(r.T, what, func() bool { return r.interrupted() > was })
}

func TestAMessageToReadNow(t *testing.T) {
	r := needing(t)
	r.calls("b1", "Bash")
	r.now <- struct{}{}
	r.wantInterrupted(1)
	var got struct {
		Type    string `json:"type"`
		Message struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"message"`
		Priority string            `json:"priority"`
		UUID     string            `json:"uuid"`
		Origin   map[string]string `json:"origin"`
	}
	if err := json.Unmarshal([]byte(r.file("now")), &got, json.RejectUnknownMembers(true)); err != nil {
		t.Fatal(err)
	}
	if got.Type != "user" || got.Message.Role != "user" || got.Message.Content != hurry || got.Priority != "now" || got.Origin["kind"] != "human" ||
		!regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(got.UUID) {
		t.Errorf("%+v", got)
	}

	// Only once until it listens
	r.now <- struct{}{}
	r.gets("b1", "Command was moved to the background")
	r.now <- struct{}{}
	r.neverInterrupted("it is told again")
	r.calls("l1", listen)
	r.now <- struct{}{}
	r.neverInterrupted("it is interrupted while it listens")
	r.gets("l1", "<message>Use the other branch</message>")
	r.calls("b2", "Bash")
	r.now <- struct{}{}
	r.wantInterrupted(2)
	lines := strings.Split(strings.TrimSpace(r.file("now")), "\n")
	if lines[0] == lines[1] {
		t.Error("the same uuid twice")
	}
}

// A message for now can end a turn. That is no error, and the next one begins by itself.
func TestATurnThatAMessageToReadNowEnds(t *testing.T) {
	r := needing(t)
	r.saysText(nil)
	r.now <- struct{}{}
	r.wantInterrupted(1)
	for _, failed := range []bool{false, true} {
		r.ended(map[string]any{"terminal_reason": "aborted_streaming", "is_error": failed})
	}
	fake.Never(t, "it is told to listen as well", func() bool { return r.told("Call listen again.") > 0 })
	if r.needed() != "" || r.keys != 0 {
		t.Error(r.needed(), r.keys)
	}
	r.saysText(nil)
	r.ended(map[string]any{"terminal_reason": "completed"}) // it didn't listen
	r.eventually("it is told to listen", func() bool { return r.told("Call listen again.") == 1 })
}

func TestAMessageToReadNowBetweenTwoTurns(t *testing.T) {
	r := computer(t, false)
	r.runner.Pauses = slices.Repeat([]time.Duration{time.Hour}, 4)
	r.start()
	r.ended(nil)
	r.now <- struct{}{}
	r.eventually("it is told to listen at once", func() bool { return r.told("Call listen again.") == 1 })
	r.now <- struct{}{}
	fake.Never(t, "it is told more", func() bool { return r.interrupted() > 0 || r.told("Call listen again.") > 1 || r.keys > 0 })
}

// Claude Code would take the question back, and nobody could choose any more.
func TestAMessageToReadNowWhileThePersonChooses(t *testing.T) {
	r := needing(t)
	step := r.flag()
	r.wantNeeds("+safeguard")
	r.now <- struct{}{}
	r.neverInterrupted("it is interrupted while the person chooses")
	r.choices <- protocol.SwitchModel
	r.chose(step)
	r.eventually("it is interrupted after that", func() bool {
		select {
		case r.now <- struct{}{}:
		default:
		}
		return r.interrupted() == 1
	})
}

// An update of Outpost would end what an agent left in the background, so it has to be known until it is over.
func TestWhatItLeavesInTheBackground(t *testing.T) {
	r := needing(t)
	left := func(what string, want ...bool) {
		t.Helper()
		r.eventually(what, func() bool { r.mu.Lock(); defer r.mu.Unlock(); return slices.Equal(r.left, want) })
	}
	task := func(kind, id string, more map[string]any) {
		m := map[string]any{"type": "system", "subtype": kind, "task_id": id}
		for name, value := range more {
			m[name] = value
		}
		r.says(m)
	}
	left("nothing at first", false)
	task("task_started", "t1", map[string]any{"is_backgrounded": true})
	left("a command", false, true)
	task("task_started", "t2", map[string]any{"owned_by_subagent": true})
	task("task_updated", "t1", map[string]any{"patch": map[string]any{"status": "running"}})
	task("task_notification", "t1", map[string]any{"status": "completed"})
	task("task_updated", "t2", map[string]any{"patch": map[string]any{"status": "killed"}})
	left("both are over", false, true, false)
}
