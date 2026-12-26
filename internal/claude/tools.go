package claude

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/remote"
)

// The tools that Outpost gives an agent. They are answered over the same pipe as everything else, so they need no port and no other program, and
// they run outside of the sandbox. What comes from the agent is only ever a name, a number or a text.

type property struct {
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Enum        []string `json:"enum,omitzero"`
}

type tool struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Input       struct {
		Type       string              `json:"type"`
		Properties map[string]property `json:"properties"`
		Required   []string            `json:"required"`
		More       bool                `json:"additionalProperties"`
	} `json:"inputSchema"`
}

func describe(name, about string, required []string, properties map[string]property) tool {
	properties["folder"] = property{Type: "string", Description: "Full path of any folder in the repository. Leave it out for the project you are in."}
	properties["remote"] = property{Type: "string", Description: "Name of the remote. Leave it out for origin."}
	t := tool{Name: name, Description: about}
	t.Input.Type, t.Input.Properties, t.Input.Required = "object", properties, required
	return t
}

var ownTools = []tool{
	describe("push", "Pushes one branch with the login of the person. The only way to push here. Hooks before a push don't run. Then run the command that it gives, so that git knows about it.",
		[]string{"branch"}, map[string]property{
			"branch":  {Type: "string", Description: "Name of the branch, here and on the remote."},
			"replace": {Type: "boolean", Description: "Replace the branch on the remote, such as after a rebase. Only works when you have fetched what is there."},
		}),
	describe("fetch", "Gets all branches and tags of a remote with the login of the person. Only needed when git fetch wants a login. Then run the command that it gives, and merge or rebase as usual.",
		[]string{}, map[string]property{}),
	describe("pull_request", "Creates a pull request on GitHub for a branch that was pushed.",
		[]string{"branch", "title", "body"}, map[string]property{
			"branch": {Type: "string", Description: "Name of the branch."},
			"base":   {Type: "string", Description: "Name of the branch that it should go into. Leave it out for the default one."},
			"title":  {Type: "string", Description: "Title."},
			"body":   {Type: "string", Description: "Description, in Markdown."},
			"draft":  {Type: "boolean", Description: "As a draft."},
		}),
	describe("merge", "Merges a pull request on GitHub.",
		[]string{"number"}, map[string]property{
			"number": {Type: "integer", Description: "Number of the pull request."},
			"how":    {Type: "string", Description: "How. Leave it out for merge.", Enum: []string{"merge", "squash", "rebase"}},
		}),
	projectTool,
}

// wanted is what any of them can be given.
type wanted struct {
	Folder  string `json:"folder"`
	Remote  string `json:"remote"`
	Branch  string `json:"branch"`
	Base    string `json:"base"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	How     string `json:"how"`
	Number  int    `json:"number"`
	Replace bool   `json:"replace"`
	Draft   bool   `json:"draft"`
}

// check finds out what a call would do, without doing it. A nil action needs no permission.
func (s *session) check(ctx context.Context, name string, input jsontext.Value) (w wanted, a *remote.Action, err error) {
	if len(input) > 0 {
		if err := json.Unmarshal(input, &w, json.RejectUnknownMembers(true)); err != nil {
			return w, nil, errors.New("something in this call isn't known, or has another form")
		}
	}
	if w.Remote == "" {
		w.Remote = "origin"
	}
	if at := s.project.now(); w.Folder == "" && at != s.job.Folder {
		w.Folder = at
	}
	switch name {
	case "push":
		a, err = s.remotes.Push(ctx, w.Folder, w.Remote, w.Branch, w.Replace)
	case "pull_request":
		a, err = s.remotes.PullRequest(ctx, w.Folder, w.Remote, w.Branch, w.Base, w.Title, w.Body, w.Draft)
	case "merge":
		a, err = s.remotes.Merge(ctx, w.Folder, w.Remote, w.Number, w.How)
	case "fetch":
	default:
		err = fmt.Errorf("there is no tool %q", name)
	}
	return w, a, err
}

// allowTool asks for permission. The call itself comes afterwards, and only runs what was allowed here.
func (s *session) allowTool(ctx context.Context, name string, input jsontext.Value) verdict {
	if name == showPage {
		if _, err := s.wantedPage(input); err != nil {
			return no("%v", err)
		}
		return verdict{allow: true} // the settings say what the window can reach, and that is all there is to allow
	}
	if name == projectTool.Name {
		if _, err := s.wantedProject(input); err != nil {
			return no("%v", err)
		}
		return verdict{allow: true} // the agent can open all of it anyway
	}
	_, a, err := s.check(ctx, name, input)
	if err != nil {
		return no("%v", err)
	}
	if a != nil {
		if v := s.permitted(ctx, a.Permission, a.Exact, a.Folder); !v.allow {
			return v
		}
		s.mu.Lock()
		s.granted = append(s.granted, grantFor(a))
		s.mu.Unlock()
	}
	return verdict{allow: true}
}

// grantFor is what the person allowed. Two repositories can have the same address and branch, so which one it is belongs to it.
func grantFor(a *remote.Action) string { return a.Folder + "\n" + a.Exact }

// use runs a tool. It is checked once more: this doesn't rely on Claude Code having asked.
func (s *session) use(ctx context.Context, name string, input jsontext.Value) (string, error) {
	if name == showPage {
		return s.show(input)
	}
	if name == projectTool.Name {
		return s.goTo(input)
	}
	w, a, err := s.check(ctx, name, input)
	if err != nil {
		return "", err
	}
	var done remote.Done
	if a == nil {
		done, err = s.remotes.Fetch(ctx, w.Folder, w.Remote)
	} else {
		s.mu.Lock()
		i := slices.Index(s.granted, grantFor(a))
		if i >= 0 {
			s.granted = slices.Delete(s.granted, i, i+1)
		}
		s.mu.Unlock()
		if i < 0 || s.host.May().Of(a.Permission) == protocol.Never {
			return "", errors.New("this wasn't allowed")
		}
		s.host.Log("Running for the agent: %s", a.Exact)
		done, err = a.Do(ctx)
	}
	if err != nil {
		s.host.Log("It failed: %v", err)
		return "", err
	}
	if done.Then == "" {
		return done.Text, nil
	}
	s.mu.Lock()
	powershell := s.powershell
	s.mu.Unlock()
	then, quote := done.Then, func(path string) (string, error) { return syntax.Quote(path, syntax.LangBash) }
	if powershell && done.PowerShell != "" {
		then, quote = done.PowerShell, func(path string) (string, error) { return "'" + quotes.Replace(path) + "'", nil }
	}
	if len(done.Files) > 0 {
		s.mu.Lock()
		s.files++
		name := fmt.Sprintf("outpost-%d", s.files)
		s.mu.Unlock()
		if err := done.Put(s.shared, name); err != nil {
			return "", fmt.Errorf("the files couldn't be given to you: %w", err)
		}
		for file := range done.Files {
			seen, err := quote(filepath.ToSlash(filepath.Join(s.seen, name, file)))
			if err != nil {
				return "", err
			}
			then = strings.ReplaceAll(then, "{}/"+file, seen)
		}
	}
	s.hand(then)
	with := ""
	if powershell {
		with = " with the PowerShell tool"
	}
	return fmt.Sprintf("%s\n\nNow run exactly this%s in %s:\n%s", done.Text, with, done.Folder, then), nil
}

// quotes writes what ends a string in single quotes twice, as PowerShell reads it.
var quotes = strings.NewReplacer("'", "''", "‘", "‘‘", "’", "’’", "‚", "‚‚", "‛", "‛‛")

// hand remembers a command that Outpost gave the agent, which needs no permission of its own.
func (s *session) hand(command string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.handed = append(s.handed, command)
}

func (s *session) wasHanded(command string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.handed, strings.TrimSpace(command))
}

// serve answers one message for the MCP server that has these tools. A notification has no id, and needs no answer.
func (s *session) serve(ctx context.Context, message jsontext.Value) any {
	var m struct {
		ID     jsontext.Value `json:"id"`
		Method string         `json:"method"`
		Params struct {
			Protocol  string         `json:"protocolVersion"`
			Name      string         `json:"name"`
			Arguments jsontext.Value `json:"arguments"`
		} `json:"params"`
	}
	if err := json.Unmarshal(message, &m); err != nil {
		return map[string]any{"jsonrpc": "2.0", "id": nil, "error": map[string]any{"code": -32700, "message": "not understood"}}
	}
	if len(m.ID) == 0 {
		return map[string]any{"jsonrpc": "2.0", "id": 0, "result": map[string]any{}}
	}
	result := func(r any) any { return map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": r} }
	switch m.Method {
	case "initialize":
		return result(map[string]any{"protocolVersion": m.Params.Protocol, "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]any{"name": own, "version": "1"}})
	case "ping":
		return result(map[string]any{})
	case "tools/list":
		list := ownTools
		if s.page != nil {
			list = append(slices.Clone(list), pageTool)
		}
		return result(map[string]any{"tools": list})
	case "tools/call":
		text, err := s.use(ctx, m.Params.Name, m.Params.Arguments)
		if err != nil {
			text = err.Error()
		}
		return result(map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}, "isError": err != nil})
	}
	return map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32601, "message": "not known"}}
}
