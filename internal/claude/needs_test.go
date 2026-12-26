package claude

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/fake"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// heard is how often it was told something.
func (r *try) told(text string) int { return strings.Count(r.file("heard"), text) }

func (r *try) wantNeeds(want string) {
	r.Helper()
	r.eventually("the person knows \""+want+"\", and not \""+r.needed()+"\"", func() bool { return r.needed() == want })
}

func (r *try) state(is string) {
	r.Helper()
	r.says(map[string]any{"type": "system", "subtype": "session_state_changed", "state": is})
}

func (r *try) saysText(more map[string]any) {
	r.Helper()
	line := map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": "Hm"}}}}
	maps.Copy(line, more)
	r.says(line)
}

func (r *try) ended(more map[string]any) {
	r.Helper()
	line := map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "ok"}
	maps.Copy(line, more)
	r.says(line)
}

// uses has it use a tool, with this as the result.
func (r *try) uses(tool, result string) {
	r.Helper()
	r.steps++
	id := "toolu_x" + strings.Repeat("x", r.steps)
	r.says(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": id, "name": tool, "input": map[string]any{}}}}})
	r.says(map[string]any{"type": "user", "message": map[string]any{"content": []any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": result}}}})
}

// flag is what Claude Code 2.1.357 sends when its safeguards flagged a message. The test never has a message that would be flagged.
func (r *try) flag() (step string) {
	r.Helper()
	r.state("requires_action")
	return r.begin(map[string]any{"request": map[string]any{"subtype": "request_user_dialog", "dialog_kind": "refusal_fallback_prompt",
		"payload": map[string]any{"originalModel": "model-a", "fallbackModel": "model-b", "apiRefusalCategory": "cyber", "retractedMessageUuids": []any{}}}})
}

// chose is what Claude Code got as the answer.
func (r *try) chose(step string) map[string]any {
	r.Helper()
	var line struct {
		Response struct {
			Subtype  string         `json:"subtype"`
			Response map[string]any `json:"response"`
		} `json:"response"`
	}
	if err := json.Unmarshal([]byte(r.result(step)), &line); err != nil || line.Response.Subtype != "success" {
		r.Fatalf("%v: %+v", err, line)
	}
	return line.Response.Response
}

func same(a, b map[string]any) bool { return maps.Equal(a, b) }

func needing(t *testing.T) *try {
	r := computer(t, false)
	r.runner.Grace = time.Hour // how long this lasts is only tried where the test has the clock, see onTheClock
	r.runner.Again = time.Hour
	return r.start()
}

func (r *try) unanswered(step string) {
	r.Helper()
	fake.Never(r.T, "an answer that nobody gave", func() bool { return r.file("done/"+step) != "" })
}

func TestAFlaggedMessage(t *testing.T) {
	r := needing(t)
	if heard := r.file("heard"); !strings.Contains(heard, `"supportedDialogKinds":["refusal_fallback_prompt"]`) {
		t.Error(heard)
	}
	if s := r.starts()[0]; !strings.Contains(s.Files["--settings"], `"switchModelsOnFlag":false,"dialogExpiry":"never"`) ||
		!strings.Contains(strings.Join(s.Env, " "), "CLAUDE_CODE_EMIT_SESSION_STATE_EVENTS=1") {
		t.Errorf("%+v", s)
	}
	step := r.flag()
	r.wantNeeds("+safeguard")
	r.unanswered(step)
	r.choices <- protocol.SwitchModel
	if got := r.chose(step); !same(got, map[string]any{"behavior": "completed", "result": "retry_fallback"}) {
		t.Errorf("%v", got)
	}
	r.state("running")
	switched := map[string]any{"type": "system", "subtype": "model_refusal_fallback", "original_model": "model-a", "fallback_model": "model-b"}
	r.says(switched)
	if r.told("by itself") != 0 {
		t.Error("it is told about a switch that the person chose")
	}
	r.says(switched)
	r.eventually("the chat hears of a switch that nobody chose", func() bool { return r.told("switched to another model by itself, from model-a to model-b") == 1 })
	if r.needed() != "+safeguard" {
		t.Error(r.needed())
	}
}

func TestAFlaggedMessageThatIsNotDone(t *testing.T) {
	r := needing(t)
	for i, failed := range []bool{true, false, true, true, true, true} { // more often than the pauses: none of them is a try to get into its chat
		step := r.flag()
		r.wantNeeds(strings.TrimSpace(strings.Repeat("+safeguard ", i+1)))
		r.choices <- protocol.KeepModel
		if got := r.chose(step); !same(got, map[string]any{"behavior": "completed", "result": "edit_prompt"}) {
			t.Errorf("%v", got)
		}
		r.ended(map[string]any{"is_error": failed, "terminal_reason": "aborted_streaming", "stop_reason": "refusal"})
		r.eventually("it listens again", func() bool { return r.told("The person chose that the last message isn't done") == i+1 })
	}
	r.uses(listen, "<message>Another one</message>")
	r.ended(nil)
	r.eventually("it is only told to listen", func() bool { return r.told(`"Call listen again."`) == 1 })
	if strings.Contains(r.needed(), "turn-failed") {
		t.Error(r.needed())
	}
}

func TestAFlaggedMessageThatIsTakenBack(t *testing.T) {
	r := needing(t)
	step := r.flag()
	r.wantNeeds("+safeguard")
	r.do(map[string]any{"cancel": step})
	r.wantNeeds("+safeguard -safeguard")
	r.unanswered(step)
}

func TestAFlaggedMessageWithAnOlderCloudReady(t *testing.T) {
	r := computer(t, false)
	r.old = true
	r.start()
	if got := r.chose(r.flag()); !same(got, map[string]any{"behavior": "cancelled"}) { // no other model
		t.Errorf("%v", got)
	}
	r.ended(map[string]any{"is_error": true})
	r.eventually("the chat hears of it", func() bool { return r.told("Say that in the chat") == 1 })
}

func TestAUsageLimit(t *testing.T) {
	r := needing(t)
	at := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	limited := func(at time.Time) {
		if !at.IsZero() {
			r.says(map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "rejected", "resetsAt": at.Unix(), "rateLimitType": "five_hour"}})
		}
		r.saysText(map[string]any{"error": "rate_limit"})
		r.ended(map[string]any{"is_error": true, "api_error": "usage_limit_reached"})
	}
	limited(at)
	want := "+usage-limit until " + at.UTC().Format(time.RFC3339)
	r.wantNeeds(want)
	for range 6 { // it never becomes a crash
		limited(time.Time{})
	}
	r.reconnect()
	fake.Never(t, "it is tried again, or told twice", func() bool { return r.told("listen again") > 0 || r.needed() != want })
	later := at.Add(time.Hour)
	limited(later)
	want += " -usage-limit +usage-limit until " + later.UTC().Format(time.RFC3339)
	r.wantNeeds(want)
	r.uses(listen, "<message>Is it over?</message>")
	r.wantNeeds(want + " -usage-limit")
}

func TestAUsageLimitIsTriedAgain(t *testing.T) {
	r := computer(t, false)
	r.runner.Again = 50 * time.Millisecond
	r.start()
	r.saysText(map[string]any{"error": "billing_error"})
	r.ended(map[string]any{"is_error": true})
	r.wantNeeds("+usage-limit") // without a time, because Claude Code doesn't say it
	r.eventually("it is tried more often than the pauses", func() bool { return r.told("A usage limit stopped you") > 6 })
	if r.told("a message has no answer yet") == 0 || r.told(`"Call listen again."`) > 0 {
		t.Error("it isn't told to continue what the limit stopped")
	}
	if r.keys != 0 {
		t.Error("it got a new key for that")
	}
	r.saysText(nil)
	r.wantNeeds("+usage-limit -usage-limit")
	was := r.told("A usage limit stopped you")
	fake.Never(t, "it is tried while it works", func() bool { return r.told("A usage limit stopped you") > was+1 })
}

func TestAnotherErrorAfterAUsageLimit(t *testing.T) {
	r := needing(t)
	r.saysText(map[string]any{"error": "rate_limit"})
	r.ended(map[string]any{"is_error": true, "api_error": "usage_limit_reached"})
	r.wantNeeds("+usage-limit")
	r.saysText(map[string]any{"error": "server_error"})
	r.ended(map[string]any{"is_error": true})
	r.wantNeeds("+usage-limit +turn-failed -usage-limit")
	r.eventually("it is tried soon", func() bool { return r.told("Call listen again.") == 1 })
}

func TestAFailedTurn(t *testing.T) {
	r := needing(t)
	r.saysText(map[string]any{"error": "server_error"})
	r.ended(map[string]any{"is_error": true, "result": "API Error: SECRET"})
	r.wantNeeds("+turn-failed")
	r.eventually("it listens again", func() bool { return r.told("Call listen again.") == 1 })
	r.saysText(nil) // that alone says nothing about the message
	r.ended(map[string]any{"is_error": true})
	if r.needed() != "+turn-failed" {
		t.Error(r.needed())
	}
	r.uses(listen, "<message>Again, please</message>")
	r.wantNeeds("+turn-failed -turn-failed")
	r.ended(map[string]any{"is_error": true})
	r.uses("mcp__cloudready__reply", "Shown.")
	r.wantNeeds("+turn-failed -turn-failed +turn-failed -turn-failed")
}

func TestSomethingUnknown(t *testing.T) {
	r := computer(t, false)
	r.runner.Grace = 50 * time.Millisecond
	r.start()
	unknown := map[string]any{"request": map[string]any{"subtype": "something_new"}}
	if got := r.do(unknown); !strings.Contains(got, `"error":"not known"`) {
		t.Error(got)
	}
	r.wantNeeds("+unknown")
	r.saysText(nil)
	r.wantNeeds("+unknown -unknown")
	// A dialog that it didn't say it knows
	if got := r.do(map[string]any{"request": map[string]any{"subtype": "request_user_dialog", "dialog_kind": "another"}}); !strings.Contains(got, `"error":"not known"`) {
		t.Error(got)
	}
	r.wantNeeds("+unknown -unknown +unknown")
	r.state("running")
	r.wantNeeds("+unknown -unknown +unknown -unknown")
}

// timed is what follows Claude Code, on a clock that only goes on while all of it waits. So the times are exact, however slow the computer is.
type timed struct {
	*testing.T
	*host
	lines chan message
}

// onTheClock has no Claude Code: the test writes its lines.
func onTheClock(t *testing.T, do func(r *timed)) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		in, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		r := &timed{t, &host{back: make(chan struct{}), answers: make(chan bool), choices: make(chan protocol.Choice)}, make(chan message)}
		s := &session{runner: &Runner{}, job: agents.Job{Settings: settings.Defaults()}, host: r.host, project: &project{}, in: in, waiting: map[string]chan response{},
			open: map[string]context.CancelFunc{}, tools: map[string]*use{}, needs: map[protocol.Need]func(){}}
		s.job.Settings.Permissions.Commands = protocol.Ask
		r.counts = func() settings.Settings { return s.job.Settings }
		ctx, stop := context.WithCancel(t.Context())
		var working sync.WaitGroup
		working.Go(func() { s.follow(ctx, r.lines, make(chan error, 1), &tail{}, &working) })
		r.writes(`{"type": "system", "subtype": "init"}`)
		do(r)
		stop()
		working.Wait()
	})
}

func (r *timed) writes(line string) {
	r.Helper()
	var m message
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		r.Fatal(err)
	}
	r.lines <- m
	synctest.Wait()
}

// after lets time go by, and then the person has to know this.
func (r *timed) after(passed time.Duration, want string) {
	r.Helper()
	time.Sleep(passed)
	synctest.Wait()
	if got := r.needed(); got != want {
		r.Errorf("the person knows %q, and not %q", got, want)
	}
}

const (
	waits  = `{"type": "system", "subtype": "session_state_changed", "state": "requires_action"}`
	goesOn = `{"type": "system", "subtype": "session_state_changed", "state": "running"}`
	soon   = grace - time.Millisecond
	late   = grace + time.Millisecond
)

// known are the requests that somebody answers. Claude Code first says that it waits, then for what, and that it goes on once it has the answer.
var known = map[string]struct {
	request, told string
	answer        func(*timed)
}{
	"a permission": {`{"type": "control_request", "request_id": "1", "request": {"subtype": "can_use_tool", "tool_name": "Bash", "input": {"command": "make"}}}`, "",
		func(r *timed) { r.answers <- true }},
	"a flagged message": {`{"type": "control_request", "request_id": "1", "request": {"subtype": "request_user_dialog", "dialog_kind": "refusal_fallback_prompt"}}`, "+safeguard",
		func(r *timed) { r.choices <- protocol.SwitchModel }},
}

func TestWhatIsAskedForIsNothingUnknown(t *testing.T) {
	for what, one := range known {
		// The answer comes at any time, also right before Outpost looks again whether something is unknown
		for _, took := range []time.Duration{0, time.Second, soon, grace, late, 2*grace - time.Millisecond, 2*grace + time.Second, time.Hour} {
			t.Run(fmt.Sprint(what, " answered after ", took), func(t *testing.T) {
				onTheClock(t, func(r *timed) {
					r.writes(waits)
					r.after(soon, "")
					r.writes(one.request)
					r.after(took, one.told)
					one.answer(r)
					r.after(soon, one.told)
					r.writes(goesOn)
					r.after(time.Hour, one.told)
				})
			})
		}
	}
}

func TestSomethingUnknownAfterAnAnswer(t *testing.T) {
	for what, one := range known {
		t.Run(what, func(t *testing.T) {
			onTheClock(t, func(r *timed) {
				r.writes(waits)
				r.writes(one.request)
				r.after(time.Second, one.told)
				one.answer(r)
				r.after(late, strings.TrimSpace(one.told+" +unknown"))
				r.writes(goesOn)
				r.after(0, strings.TrimSpace(one.told+" +unknown -unknown"))
			})
		})
	}
}

// When a computer is very busy, what Claude Code waits for can come later than Outpost has patience.
func TestWhatIsAskedForLate(t *testing.T) {
	for what, one := range known {
		t.Run(what, func(t *testing.T) {
			onTheClock(t, func(r *timed) {
				r.writes(waits)
				r.after(late, "+unknown")
				r.writes(one.request)
				r.after(time.Hour, strings.TrimSpace("+unknown -unknown "+one.told))
				one.answer(r)
				r.after(soon, strings.TrimSpace("+unknown -unknown "+one.told))
			})
		})
	}
}

func TestSomethingUnknownThatPasses(t *testing.T) {
	onTheClock(t, func(r *timed) {
		const text = `{"type": "assistant", "message": {"content": [{"type": "text", "text": "Hm"}]}}`
		for _, asks := range []string{waits, `{"type": "control_request", "request_id": "1", "request": {"subtype": "request_user_dialog", "dialog_kind": "another"}}`} {
			for _, goes := range []string{goesOn, text} {
				r.writes(asks)
				r.after(soon, "")
				r.writes(goes)
				r.after(time.Hour, "")
			}
		}
		r.writes(waits)
		r.after(late, "+unknown")
		r.writes(text)
		r.after(0, "+unknown -unknown")
	})
}

func TestWhatSessionsWaitFor(t *testing.T) {
	got, err := states([]byte(`[
		{"pid": 1, "cwd": "/home/sam", "kind": "interactive", "status": "waiting", "waitingFor": "permission prompt", "name": "x"},
		{"pid": 2, "status": "waiting", "waitingFor": "input needed"}, {"pid": 3, "status": "waiting", "waitingFor": "dialog open"},
		{"pid": 4, "status": "waiting", "waitingFor": "worker request"}, {"pid": 5, "status": "waiting"}, {"pid": 6, "status": "busy"},
		{"status": "waiting", "waitingFor": "input needed"}, {"pid": 7, "status": "waiting", "waitingFor": "sandbox request"}]`))
	want := map[int]protocol.Waits{1: "permission", 2: "input", 3: "dialog", 4: "other", 5: "other", 7: "permission"}
	if err != nil || !maps.Equal(got, want) {
		t.Errorf("%v, %v", got, err)
	}
	if _, err := states([]byte("No SECRET sessions")); err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Error(err)
	}
}
