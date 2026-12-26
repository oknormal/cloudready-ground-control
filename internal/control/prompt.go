package control

import (
	"context"
	"errors"
	"fmt"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// The starting prompt has two parts: what Outpost tells each agent, and what the person who runs this computer wrote for all of them. CloudReady keeps the second,
// and sends it in each Start. Outpost keeps it in memory for that agent, and never writes it down. Only with a CloudReady before Telling it is the one in the
// settings, which was written there by an earlier version of Outpost.

// Told is what Outpost tells an agent of the runner that starts now for a product, with these settings. Without a product, it is for the folder of all. It is
// also for a command, so it needs no Outpost that runs: of config, it takes Store, Runner, Repositories and NoSandbox.
func Told(ctx context.Context, config Config, s settings.Settings, product string) (string, error) {
	about := protocol.Product{ID: product}
	folder, only := s.CommonFolder, false
	if product != "" {
		p := s.Product(product)
		if p == nil {
			return "", errors.New("this computer isn’t connected to that product")
		}
		about.Name = p.Name
		folder, only = s.FolderOf(product)
	}
	if folder == "" {
		return "", errors.New("no folder is chosen yet, so no agent can start")
	}
	if err := there(folder); err != nil {
		return "", fmt.Errorf("%s isn’t there any more, so no agent can start", settings.Show(folder))
	}
	projects, _ := recallProjects(config.Store.Projects())
	silent := func(string, ...any) {}
	return config.Runner.Told(ctx, config.withLogins(agents.Job{Product: about, Folder: folder, Only: only, Settings: s, Sandbox: config.sandbox(s),
		Project: startsIn(ctx, config, projects.workedIn(product), folder, about, silent)}, "", silent))
}

// Told is that with the settings of now.
func (c *Control) Told(ctx context.Context, product string) (string, error) {
	return Told(ctx, c.config, c.now(), product)
}

// prompt gives an agent the text for all agents: the one of its Start. A CloudReady before Telling sends none, so it is the one in the settings then.
func (c *Control) prompt(a *agent, m protocol.Start) {
	a.prompt = c.settings.Prompt
	if c.speaks >= protocol.Telling {
		a.prompt = m.Prompt
	}
}

// dropPrompt deletes the text from the settings: CloudReady keeps it now.
func (c *Control) dropPrompt() {
	if c.settings.Prompt == "" {
		return
	}
	found, err := c.config.Store.Change(func(s *settings.Settings) error { s.Prompt = ""; return nil })
	if err != nil { // it is tried again with the next connection
		c.log("The settings couldn't be changed: %v", err)
		return
	}
	c.settings, c.prompted = found, ""
	c.log("CloudReady keeps the starting prompt now, so it was taken out of the settings on this computer")
	c.tell()
}

// sandbox is SandboxNone on a system that has none.
func (config Config) sandbox(s settings.Settings) protocol.Sandbox {
	if config.NoSandbox {
		return protocol.SandboxNone
	}
	return s.Sandbox
}

// withLogins gives a job with the logins that are open for it. `who` is for the log.
func (config Config) withLogins(job agents.Job, who string, log func(string, ...any)) agents.Job {
	if job.Settings.NeedsLogins() {
		job.Logins = config.Store.OpenLogins(job.Settings, func(path string, why error) {
			log("The login %s stays closed for %s: %v", settings.Show(path), who, why)
		})
	}
	return job
}
