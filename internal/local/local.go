// Package local is how a command such as "outpost status" talks with Outpost while it runs. It is a socket in the folder of the settings,
// which only the person can open, and not a port. Whoever gets at it could also change the settings, so it has to be closed for agents too.
package local

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/control"
	"github.com/oknormal/cloudready-outpost/internal/moves"
)

// What a command can ask for.
const (
	Look   = "look"
	Reload = "reload"
	// Restart starts the agents again that have earlier settings.
	Restart = "restart"
	Decide  = "decide"
	Answer  = "answer"
	// Connect and Leave are the answers to one of State.Open.
	Connect = "connect"
	Leave   = "leave"
	// PlanMove, Move, UndoMove and FinishMove move projects. Only a person in a terminal is ever asked about that.
	PlanMove   = "plan-move"
	Move       = "move"
	UndoMove   = "undo-move"
	FinishMove = "finish-move"
	// Update updates Outpost now, after the person said yes to that in a terminal or on the desktop.
	Update = "update"
	Quit   = "quit"
	// Front opens the window, or brings it to the front. That is all it does: it is for whoever starts Outpost from the apps while it runs, and it never
	// answers anything.
	Front = "front"
)

type asks struct {
	Do    string `json:"do"`
	About string `json:"about"` // the start for Decide, the request for Answer, the product for Leave and PlanMove, and the id for Move and UndoMove
	Yes   bool   `json:"yes"`
	// Agreed is for Connect.
	Agreed control.Agreed `json:"agreed"`
	// Folder is for PlanMove, and Projects are for Move.
	Folder   string   `json:"folder"`
	Projects []string `json:"projects"`
	// Token is for Front: what the desktop gave to the one that the person pressed, so that the window can come to the front.
	Token string `json:"token"`
}

// Running is the Outpost that answers.
type Running struct {
	Control *control.Control
	// NoIcon says why there is no icon in the taskbar, or nothing.
	NoIcon func() string
	// Front opens the window, and says why when that doesn't work.
	Front func(token string) error
	Quit  func()
}

// Said is the answer.
type Said struct {
	State control.State `json:"state"`
	// Done says that it still waited for the decision.
	Done bool `json:"done"`
	// Failed is why it didn't work, for Restart, Connect, Leave and all that moves projects.
	Failed string `json:"failed"`
	// Reasons are what was in the way, when nothing was moved because of something that the person can change.
	Reasons []string `json:"reasons"`
	// Moving is the answer to PlanMove.
	Moving control.Moving `json:"moving"`
	// NoIcon says why there is no icon in the taskbar. It is empty when there is one.
	NoIcon string `json:"noIcon"`
}

// ErrNotRunning says that Outpost isn't running, so there is nothing to talk with.
var ErrNotRunning = errors.New("Outpost isn't running")

const patience = 5 * time.Second

// moving is how long everything about moving projects can take: all of their files are looked at.
const moving = 15 * time.Minute

// opening is how long the window can take, also when Outpost has just started.
const opening = 50 * time.Second

// Serve answers until ctx ends. Only one program can do that, so Outpost needs the lock before.
func Serve(ctx context.Context, path string, r Running) error {
	os.Remove(path) // left behind by one that crashed
	socket, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" { // there the folder is what is closed
		if err := os.Chmod(path, 0o600); err != nil {
			socket.Close()
			return err
		}
	}
	context.AfterFunc(ctx, func() { socket.Close() })
	go func() {
		for {
			line, err := socket.Accept()
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				time.Sleep(time.Second / 10)
				continue
			}
			go serve(line, r)
		}
	}()
	return nil
}

func serve(line net.Conn, r Running) {
	c := r.Control
	defer line.Close()
	line.SetDeadline(time.Now().Add(patience))
	var asked asks
	if json.UnmarshalRead(io.LimitReader(line, 64<<10), &asked, json.RejectUnknownMembers(true)) != nil {
		return
	}
	var said Said
	switch asked.Do {
	case Look:
	case Reload:
		c.Reload()
	case Restart:
		_, err := c.Restart("in a terminal")
		said.Failed = failed(err)
	case Decide:
		said.Done = c.Decide(asked.About, asked.Yes)
	case Answer:
		said.Done = c.Answer(asked.About, asked.Yes)
	case Connect:
		said.Failed = failed(c.Connect(asked.Agreed))
	case Leave:
		said.Failed = failed(c.Leave(asked.About))
	case PlanMove, Move, UndoMove, FinishMove:
		line.SetDeadline(time.Now().Add(moving))
		var err error
		switch ctx := context.Background(); asked.Do {
		case PlanMove:
			said.Moving, err = c.PlanMove(ctx, asked.About, asked.Folder)
		case Move:
			err = c.Move(ctx, asked.About, asked.Projects)
		case UndoMove:
			err = c.UndoMove(ctx, asked.About)
		default:
			err = c.FinishMove(ctx)
		}
		said.Failed, said.Reasons = failed(err), moves.Reasons(err)
	case Update:
		c.UpdateNow()
	case Quit:
		defer r.Quit()
	case Front:
		line.SetDeadline(time.Now().Add(opening))
		json.MarshalWrite(line, Said{Failed: failed(r.Front(asked.Token))})
		return
	default:
		return
	}
	if asked.Do == Look {
		said.NoIcon = r.NoIcon()
	}
	said.State = c.Look()
	json.MarshalWrite(line, said)
}

func failed(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// Ask asks the one that runs. about and yes are only for Decide, Answer and Leave.
func Ask(path, do, about string, yes bool) (Said, error) {
	return send(path, asks{Do: do, About: about, Yes: yes})
}

// AskToMove is for PlanMove, Move, UndoMove and FinishMove.
func AskToMove(path, do, about, folder string, projects []string) (Said, error) {
	return send(path, asks{Do: do, About: about, Folder: folder, Projects: projects})
}

// Agree is Connect.
func Agree(path string, agreed control.Agreed) (Said, error) {
	return send(path, asks{Do: Connect, Agreed: agreed})
}

// ToFront is Front.
func ToFront(path, token string) error {
	letForward()
	said, err := send(path, asks{Do: Front, Token: token})
	if err == nil && said.Failed != "" {
		err = errors.New(said.Failed)
	}
	return err
}

func send(path string, what asks) (Said, error) {
	var said Said
	line, err := net.DialTimeout("unix", path, patience)
	if err != nil {
		return said, ErrNotRunning
	}
	defer line.Close()
	line.SetDeadline(time.Now().Add(patience))
	if slices.Contains([]string{PlanMove, Move, UndoMove, FinishMove}, what.Do) {
		line.SetDeadline(time.Now().Add(moving))
	} else if what.Do == Front {
		line.SetDeadline(time.Now().Add(opening))
	}
	if err := json.MarshalWrite(line, what); err != nil {
		return said, err
	}
	if half, ok := line.(*net.UnixConn); ok {
		half.CloseWrite() // says that this was all
	}
	return said, json.UnmarshalRead(line, &said)
}
