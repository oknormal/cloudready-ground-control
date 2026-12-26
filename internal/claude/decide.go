package claude

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// verdict is the answer to what an agent wants to do. The zero value is a no.
type verdict struct {
	allow bool
	input jsontext.Value // what runs in place of what it asked for
	why   string         // for the agent, when it is a no
	// logins says that a command which was asked about can get the logins for deploying.
	logins bool
}

func no(format string, values ...any) verdict { return verdict{why: fmt.Sprintf(format, values...)} }

const (
	never  = "The person doesn't allow this on their computer (%s). Don't look for another way. Say in the chat what you couldn't do."
	never2 = "Who runs this computer doesn't allow this to agents of others (%s). Don't look for another way. Say in the chat what you couldn't do."
)

// notAllowed is the answer when a permission says Never.
func (s *session) notAllowed(what string) verdict {
	if s.job.By != "" {
		return no(never2, what)
	}
	return no(never, what)
}

// decide says whether a tool may do that. All that isn't allowed in the settings of Claude Code comes here, and what isn't known is refused.
func (s *session) decide(ctx context.Context, tool string, input jsontext.Value) verdict {
	switch tool {
	case "Bash", "PowerShell", "Monitor":
		return s.command(ctx, tool, input)
	case "Read", "Glob", "Grep":
		return s.file(ctx, input, false)
	case "Edit", "Write", "NotebookEdit":
		return s.file(ctx, input, true)
	case "WebFetch", "WebSearch":
		if internet(s.job) {
			return verdict{allow: true}
		}
		return s.notAllowed("the internet")
	case "Task", "Agent", "TaskStop", "TaskOutput", "ToolSearch":
		return verdict{allow: true}
	}
	if strings.HasPrefix(tool, "mcp__cloudready__") {
		return verdict{allow: true}
	}
	if name, ok := strings.CutPrefix(tool, "mcp__"+own+"__"); ok {
		return s.allowTool(ctx, name, input)
	}
	return no("Agents of Outpost don't have the tool %s.", tool)
}

// permitted goes by one permission, and asks the person when that is Ask. The answer is for this one time.
func (s *session) permitted(ctx context.Context, of protocol.Asked, exact, folder string, why ...protocol.Why) verdict {
	may, name := s.host.May(), label(of)
	switch may.Of(of) {
	case protocol.Allow:
		return verdict{allow: true}
	case protocol.Ask:
		who := "The person"
		if agents.AsksRunner(s.job.By, may, of) {
			who = runs
		}
		said, err := s.host.Ask(ctx, of, exact, folder, why...)
		if errors.Is(err, agents.ErrNotAllowed) {
			return s.notAllowed(name)
		}
		return heard(who, said, err)
	}
	return s.notAllowed(name)
}

const runs = "Who runs this computer"

// heard is what the agent gets to hear after a question.
func heard(who string, said agents.Answer, err error) verdict {
	switch {
	case errors.Is(err, agents.ErrTooLong):
		return no("%s has to allow this, and it is too long to show them. Put it in a file in your folder, and run that.", who)
	case err != nil:
		return no("%s couldn't be asked.", who)
	case !said.Allow:
		return no("%s said no. Don't look for another way.", who)
	}
	return verdict{allow: true, logins: said.Logins}
}

func label(of protocol.Asked) string {
	return map[protocol.Asked]string{
		protocol.AskedEdit: "read and edit files", protocol.AskedCommands: "run commands", protocol.AskedCommit: "create branches and commits",
		protocol.AskedPullRequest: "push branches and create pull requests", protocol.AskedPushMain: "push to main or master, and merge", protocol.AskedDeploy: "deploy",
	}[of]
}

// look reads a command as the shell of the tool does. Which one Monitor takes on Windows depends on what is installed, so it is read as both there.
func look(tool, command string) commands.Found {
	switch {
	case tool == "PowerShell":
		return commands.LookPowerShell(command)
	case tool == "Monitor" && runtime.GOOS == "windows":
		return commands.LookEither(command)
	}
	return commands.Look(command)
}

func (s *session) command(ctx context.Context, tool string, input jsontext.Value) verdict {
	var fields map[string]jsontext.Value
	var command string
	if err := json.Unmarshal(input, &fields); err != nil || json.Unmarshal(fields["command"], &command) != nil || strings.TrimSpace(command) == "" {
		return no("There is no command in it.")
	}
	if s.wasHanded(command) {
		return verdict{allow: true}
	}
	names, command, why := loginsFor(command)
	if why != "" {
		return no("%s", why)
	}
	f := look(tool, command)
	use := "Use the tool %s of " + own + " for this. In a command it has no login."
	if s.box == nil {
		use = "Use the tool %s of " + own + " for this. It goes by what the person allows, and a command doesn't."
	}
	switch {
	case f.Push:
		return no(use, "push")
	case f.PullRequest:
		return no(use, "pull_request")
	case f.Merge:
		return no(use, "merge")
	}
	is := s.required(f, names != nil)
	order := []protocol.Asked{protocol.AskedDeploy, protocol.AskedCommands, protocol.AskedCommit}
	for _, of := range order {
		if now, needed := is[of]; needed && now != protocol.Allow && now != protocol.Ask {
			return s.notAllowed(label(of))
		}
	}
	// The question says every permission that it is asked for, what matters most first
	var reasons []protocol.Why
	for _, of := range order {
		if is[of] == protocol.Ask {
			found := map[protocol.Asked][]string{protocol.AskedDeploy: f.Deploys, protocol.AskedCommit: f.Commits}[of]
			// What is all of the command says nothing next to it
			found = slices.DeleteFunc(slices.Clone(found), func(part string) bool { return part == strings.TrimSpace(command) })
			reasons = append(reasons, protocol.Why{Permission: of, Found: found[:min(len(found), protocol.MaxFound)]})
		}
	}
	if names != nil {
		return s.withLogins(ctx, tool, fields, names, command, f, reasons)
	}
	// One question for all of it, about what matters most: the person sees the whole command
	logins := false
	if i := slices.IndexFunc(order, func(of protocol.Asked) bool { return is[of] == protocol.Ask }); i >= 0 {
		v := s.permitted(ctx, order[i], command, s.project.now(), reasons...)
		if !v.allow {
			return v
		}
		if !maps.Equal(is, s.required(f, false)) { // something else that it needs was taken away while it was asked
			return s.command(ctx, tool, input)
		}
		logins = v.logins
	}
	if f.Deploy && s.box != nil && is[protocol.AskedDeploy] == protocol.Ask && logins && len(s.job.Logins) > 0 {
		once, err := s.box.Once(command)
		if err != nil {
			s.host.Log("The login couldn't be opened for a command: %v", err)
			return no("The login for this couldn't be opened.")
		}
		return instead(fields, once)
	}
	return verdict{allow: true}
}

// required are the permissions that a command needs, as they are now. With `logins`, it is one that reads a login.
func (s *session) required(f commands.Found, logins bool) map[protocol.Asked]protocol.Permission {
	p := s.host.May().Permissions
	is := map[protocol.Asked]protocol.Permission{}
	if f.Other || logins {
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Commit {
		is[protocol.AskedCommit] = p.Commit
	}
	if f.Work && p.Commit != protocol.Allow { // is a part of making commits, and changes files otherwise
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Read && (s.box == nil || p.Edit != protocol.Allow) { // without the sandbox, it could read everything
		is[protocol.AskedCommands] = p.Commands
	}
	if f.Deploy || logins {
		is[protocol.AskedDeploy] = p.Deploy
	}
	return is
}

// instead has the agent run another text in place of its command.
func instead(fields map[string]jsontext.Value, text string) verdict {
	command, err := json.Marshal(text)
	if err != nil {
		return no("This command can't be passed on.")
	}
	fields["command"] = command
	input, err := json.Marshal(fields)
	if err != nil {
		return no("This command can't be passed on.")
	}
	return verdict{allow: true, input: input}
}

// file is for the tools of the agent that open files. On Linux, those of the runner's agents in the folder mostly don't come here: the settings allow them.
func (s *session) file(ctx context.Context, input jsontext.Value, change bool) verdict {
	var in struct {
		File     string `json:"file_path"`
		Notebook string `json:"notebook_path"`
		Path     string `json:"path"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return no("It isn't clear which file this is about.")
	}
	path := in.File
	for _, other := range []string{in.Notebook, in.Path} {
		if path == "" {
			path = other
		}
	}
	if path == "" && !change {
		path = s.job.Project // where a search starts
	}
	if path == "" {
		return no("It isn't clear which file this is about.")
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(s.job.Project, path)
	}
	path = resolved(filepath.Clean(path))
	// On Windows, the temporary folder of a sandboxed agent is beside the settings of Outpost, and it reads what it wrote there
	if runtime.GOOS == "windows" && s.box != nil && within(path, resolved(s.shared)) {
		return verdict{allow: true}
	}
	if repositories.In(path, resolved(s.runner.Store.Folder)) {
		return no("The settings of Outpost are closed for agents.")
	}
	if change && protected(path) {
		return no("Agents can't change %s, because the person's own programs run what is in it. Tell them what you would change.", path)
	}
	if within(path, s.job.Folder) {
		of := s.host.May().Permissions.Edit
		if of == protocol.Ask && !change { // only changes are asked about
			return verdict{allow: true}
		}
		return s.permitted(ctx, protocol.AskedEdit, settings.Show(path), s.project.now())
	}
	home, err := os.UserHomeDir()
	if s.box != nil && !s.box.Limits().AgentOutside && within(path, "/tmp") && err == nil && !within(path, resolved(home)) { // which is one of its own
		return verdict{allow: true}
	}
	if s.job.Anywhere() {
		if !change && s.host.May().Permissions.Edit == protocol.Ask {
			return verdict{allow: true}
		}
		return s.permitted(ctx, protocol.AskedEdit, settings.Show(path), s.project.now())
	}
	return no("This is outside of your folder, %s.", s.job.Folder)
}

// protected says whether a file is one that runs something outside of the sandbox, in whichever project. Upper and lower case don't count, because they
// don't for some systems, and .GIT is .git there.
func protected(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	for i, part := range parts {
		if runtime.GOOS == "windows" { // where ".git." and ".git::$INDEX_ALLOCATION" are .git too
			part, _, _ = strings.Cut(part, ":")
			parts[i] = strings.TrimRight(part, ". ")
		}
		if strings.EqualFold(parts[i], ".git") {
			return true
		}
	}
	return slices.ContainsFunc(protect, func(name string) bool {
		n := strings.Count(name, "/") + 1
		return len(parts) >= n && strings.EqualFold(strings.Join(parts[len(parts)-n:], "/"), name)
	})
}

// resolved follows the links in a path, as far as it is there.
func resolved(path string) string {
	if to, err := followed(path); err == nil {
		return to
	}
	if above := filepath.Dir(path); above != path {
		// A junction of Windows counts as irregular
		if info, err := os.Lstat(path); err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return string(filepath.Separator) // a link to nowhere: a file would be made there, so it counts as outside
		}
		return filepath.Join(resolved(above), filepath.Base(path))
	}
	return path
}

func within(path, folder string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}
