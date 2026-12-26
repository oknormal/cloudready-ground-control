package claude

import (
	"context"
	"encoding/json/jsontext"
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/commands"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// An agent asks for a login of this computer in the first line of a command, by its name:
//
//	# outpost-login: AWS
//	npx cdk deploy
//
// So it is one step for it, and the command starts right after the yes, with everything else that its shell tool can do. Without Outpost it is only a
// comment. The line is taken away: the rest is exactly what the person sees, and what runs.

const loginLine = "# outpost-login:"

var (
	firstLine = regexp.MustCompile(`^\s*#\s*outpost-login\s*:([^\n]*)(?:\n|$)`)
	anyLine   = regexp.MustCompile(`(?mi)^\s*#\s*outpost-logins?\b`)
)

// loginsFor takes the names of the logins off a command. There are none when it doesn't ask for any. `why` is for the agent, when that isn't clear.
func loginsFor(command string) (names []string, rest, why string) {
	m := firstLine.FindStringSubmatch(command)
	if m != nil {
		rest = command[len(m[0]):]
	}
	if anyLine.MatchString(rest) || m == nil && anyLine.MatchString(command) {
		return nil, "", "To ask for a login, the first line has to be such as \"" + loginLine + " AWS\", and the command comes below it, with several names in that one line."
	}
	if m == nil {
		return nil, command, ""
	}
	if rest = strings.TrimSpace(rest); rest == "" {
		return nil, "", "The command is missing. It comes in the lines below \"" + loginLine + "\"."
	}
	all := settings.LoginNames()
	for name := range strings.SplitSeq(m[1], ",") {
		name = strings.TrimSpace(name)
		i := slices.IndexFunc(all, func(one string) bool { return strings.EqualFold(one, name) })
		if i < 0 {
			return nil, "", "Outpost has no login with that name. Possible are: " + strings.Join(all, ", ") + ". Several go with commas between them. For Git, use the tools of " + own + "."
		}
		if !slices.Contains(names, all[i]) {
			names = append(names, all[i])
		}
	}
	if len(names) > protocol.MaxLogins {
		return nil, "", "These are too many logins for one command."
	}
	return names, rest, ""
}

// withLogins asks whether one command may read logins of this computer, and has it run apart from everything else of the agent then. What the settings
// never allow was refused before.
func (s *session) withLogins(ctx context.Context, tool string, fields map[string]jsontext.Value, names []string, command string, f commands.Found, reasons []protocol.Why) verdict {
	called := strings.Join(names, " and ")
	switch {
	case tool == "Monitor":
		return no("A login is only for a command of Bash. Start it there, in the background when it takes long.")
	case s.box == nil:
		return no("There is no sandbox here, so commands have the logins of the computer already. Run it without the line \"%s\".", loginLine)
	case !internet(s.job):
		return s.notAllowed("the internet")
	}
	find := func() (all []string, err error) {
		for _, name := range names {
			paths, err := s.runner.Store.LoginsOf(s.job.Settings, name)
			if errors.Is(err, settings.ErrNoLogin) {
				return nil, &missing{name}
			}
			if err != nil {
				return nil, err
			}
			all = append(all, paths...)
		}
		return all, nil
	}
	read, err := find()
	if v, ok := s.cantOpen(err); !ok {
		return v
	}
	if s.host.May().Permissions.Deploy == protocol.Allow && !slices.ContainsFunc(read, func(p string) bool {
		return !slices.ContainsFunc(s.job.Logins, func(has string) bool { return within(p, has) })
	}) {
		return no("All your commands can read the login for %s already. Run it without the line \"%s\".", called, loginLine)
	}
	folder, who := s.project.now(), "The person"
	if s.job.By != "" {
		who = runs
	}
	said, err := s.host.AskLogins(ctx, names, command, folder, reasons...)
	switch {
	case errors.Is(err, agents.ErrLoginsClosed):
		return no("On this computer, an answer in the chat doesn't open logins, so nobody was asked. %s", insteadOf(names[0]))
	case errors.Is(err, agents.ErrNotAllowed):
		return s.notAllowed("open a login for a command")
	case errors.Is(err, agents.ErrCantAsk):
		return no("This CloudReady is too old to ask for a login, so nobody was asked. %s", insteadOf(names[0]))
	}
	v := heard(who, said, err)
	if !v.allow {
		return v
	}
	if !v.logins {
		return no("%s allowed the command, but not the login: that is only opened by an answer on the computer itself, and not in CloudReady. So it didn't run. Say so in the chat.", who)
	}
	for of, now := range s.required(f, true) { // so can the permission, while it was asked
		if now == protocol.Never {
			return s.notAllowed(label(of))
		}
	}
	// It can have gone or lead elsewhere since the question
	if read, err = find(); err != nil {
		v, _ := s.cantOpen(err)
		return v
	}
	text, err := s.box.Lend(command, folder, read)
	if err != nil {
		s.host.Log("The login for %s couldn't be opened for a command: %v", called, err)
		return no("The login for this couldn't be opened.")
	}
	s.host.Log("Opened the login for %s for this command only, in %s: %s", called, settings.Show(folder), command)
	return instead(fields, text)
}

type missing struct{ name string }

func (m *missing) Error() string { return "no login for " + m.name }

// cantOpen says why a login can't be opened. ok is that it can.
func (s *session) cantOpen(err error) (v verdict, ok bool) {
	if err == nil {
		return verdict{}, true
	}
	var none *missing
	if errors.As(err, &none) {
		return no("This computer has no login for %s, so nobody was asked. %s", none.name, insteadOf(none.name)), false
	}
	s.host.Log("A login that a command asked for stays closed: %v", err)
	return no("This login can't be opened here. Why is in the log of Outpost on the computer. Say so in the chat."), false
}

// insteadOf is what the agent does without the login.
func insteadOf(name string) string {
	const never = "Never ask for a key, and never ask them to run a command."
	if name == "AWS" {
		return "Offer in the chat that GitHub deploys instead, with ask and one option \"Set that up\": it needs one press on a page of AWS, and no login on the computer. Then use connect_aws of cloudready. " + never
	}
	return "Say so in the chat, and that GitHub can deploy instead of this computer. " + never
}
