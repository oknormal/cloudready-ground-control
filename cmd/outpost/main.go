// Outpost starts agents on this computer for chats in CloudReady. PROTOCOL.md has all that CloudReady can ask of it.
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/oknormal/cloudready-outpost/internal/app"
	"github.com/oknormal/cloudready-outpost/internal/apps"
	"github.com/oknormal/cloudready-outpost/internal/background"
	"github.com/oknormal/cloudready-outpost/internal/browser"
	"github.com/oknormal/cloudready-outpost/internal/claude"
	"github.com/oknormal/cloudready-outpost/internal/computer"
	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/desktop"
	"github.com/oknormal/cloudready-outpost/internal/docker"
	"github.com/oknormal/cloudready-outpost/internal/hold"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/newest"
	"github.com/oknormal/cloudready-outpost/internal/private"
	"github.com/oknormal/cloudready-outpost/internal/repositories"
	"github.com/oknormal/cloudready-outpost/internal/sandbox"
	"github.com/oknormal/cloudready-outpost/internal/settings"
	"github.com/oknormal/cloudready-outpost/internal/terminals"
)

// version is set by the build of a release.
var version = "0.2.0-dev"

func main() {
	// These have to be first: this program is also what runs in the sandbox of an agent and of a window, and what holds an agent.
	sandbox.Hook()
	docker.Hook()
	browser.Hook()
	hold.Hook()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "outpost:", err)
		os.Exit(1)
	}
}

func run() error {
	store, err := settings.Place()
	if err != nil {
		return err
	}
	folder, err := os.Getwd()
	if err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	person := &desktop.Desktop{Program: program, Version: version, Folder: filepath.Join(store.Folder, "window")}
	return app.App{
		Version: version, Out: os.Stdout, Store: store, Folder: folder, Program: program, Administrator: private.Administrator(),
		Desktop: person, Icon: person, Open: person.Open, Runner: &claude.Runner{Store: store, Screen: desktop.Screen}, Service: background.AtLogin{}, Apps: apps.OfPerson{Icon: desktop.AppIcon, Folder: store.Folder}, Tell: person.Tell, Times: link.Usual, Problems: sandbox.Problems,
		PageProblems:   func() []sandbox.Problem { return browser.Problems(desktop.Screen()) },
		WindowProblems: person.WindowProblems,
		Edit:           app.Editor,
		Repositories:   repositories.Paths, Together: repositories.Together, Pick: person.ChooseFolder, ChooseLimit: person.ChooseLimit,
		Terminals: func(server string) control.Terminals {
			return &terminals.Finder{Server: server, Program: claude.Installed, States: claude.States}
		},
		Graphics: sandbox.Graphics,
		Machine:  &computer.Machine{Docker: hasDocker, Browser: func() bool { return browser.Supported && len(browser.Problems(desktop.Screen())) == 0 }},
		Newest:   func(ctx context.Context) (string, error) { return newest.Release(ctx, newest.Releases) },
	}.Do(context.Background(), os.Args[1:])
}

// hasDocker says whether agents can use Docker. In the sandbox they have one of their own, and without it that of this computer.
func hasDocker(sandboxed bool) bool {
	if sandboxed {
		return docker.Supported()
	}
	_, err := exec.LookPath("docker")
	return err == nil
}
