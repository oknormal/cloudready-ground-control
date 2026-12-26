package control

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/moves"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
	"github.com/oknormal/cloudready-outpost/internal/settings"
)

// Moving is what could come along from the folder that products share into the new folder of one of them. Only the person at this computer is asked about
// it, and nothing moves before they say so.
type Moving struct {
	ID      string `json:"id"` // for Move
	Product string `json:"product"`
	Name    string `json:"name"`
	From    string `json:"from"` // as people see them
	To      string `json:"to"`
	// Projects are the exact list. Those that are Chosen are the suggestion.
	Projects []moves.Project `json:"projects"`
	// Stay are projects that can't move.
	Stay []moves.Stays `json:"stay"`
	// Cant is why nothing can move, as a sentence, or empty.
	Cant string `json:"cant"`
}

// Asks says whether there is anything to ask or say about it. Otherwise the product just gets its folder.
func (m Moving) Asks() bool { return len(m.Projects) > 0 }

func (m Moving) Title() string { return fmt.Sprintf("Move the projects of %s?", m.Name) }

// Question asks what comes along: Yes moves what is chosen, and No starts with an empty folder. Without a window nobody can choose, so the text names what is
// suggested.
func (m Moving) Question() ask.Question {
	const empty = "Start empty"
	if m.Cant != "" {
		return ask.Question{Title: "No projects can move along", Text: m.Cant, Yes: empty, No: "Cancel"}
	}
	list := &ask.Items{Text: fmt.Sprintf("From %s to %s. Nothing moves before you press Move.", m.From, m.To), Yes: "Move", Note: moveNote}
	if stay := m.Stays(); stay != "" {
		list.Note = stay + " " + list.Note
	}
	var chosen []string
	for _, one := range m.Projects {
		item := ask.Item{Name: protocol.Line(one.ID, 200), About: one.About(), Chosen: one.Chosen}
		list.List = append(list.List, item)
		if one.Chosen {
			chosen = append(chosen, strings.TrimSpace(item.Name+" "+item.About))
		}
	}
	names := "These would move: " + strings.Join(chosen, ", ") + ". To choose others, run: outpost folders"
	if len(chosen) == 0 {
		names = "Outpost isn't sure whose the projects there are. To choose some, run: outpost folders"
	}
	return ask.Question{Title: m.Title(), Text: list.Text + "\n\n" + names + "\n\n" + list.Note, Yes: "Move", No: empty, Items: list}
}

// MoveTrouble says why nothing was moved, and asks whether to try it again.
func MoveTrouble(reasons []string) ask.Question {
	return ask.Question{Title: "Nothing was moved", Text: strings.Join(reasons, " "), Yes: "Try again", No: "Close"}
}

// halfTrouble is the same for projects that are still only partly moved.
func halfTrouble(reasons []string) ask.Question {
	q := MoveTrouble(reasons)
	q.Title = "Projects are only partly moved"
	return q
}

// Question asks whether to undo it.
func (m Moved) Question() ask.Question {
	return ask.Question{Title: fmt.Sprintf("Move the projects of %s back?", m.Name), Yes: "Move back", No: "Cancel",
		Text: fmt.Sprintf("From %s to %s: %s. What came into the folder since then stays there.", m.To, m.From, strings.Join(m.Projects, ", "))}
}

// Stays names those that can't move, or gives nothing.
func (m Moving) Stays() string {
	var stay []string
	for _, one := range m.Stay {
		if len(stay) == 3 {
			stay = append(stay, fmt.Sprintf("%d more", len(m.Stay)-3))
			break
		}
		stay = append(stay, fmt.Sprintf("%s (%s)", one.Name, one.Why))
	}
	if len(stay) == 0 {
		return ""
	}
	return "Can’t move: " + strings.Join(stay, ", ") + "."
}

// moveNote is what the person has to know before they press Move.
const moveNote = "Terminals, editors and scripts that have the old paths need the new ones. You can undo it later in Outpost."

// Note is what the person has to know before they say yes.
func (m Moving) Note() string { return moveNote }

// Moved is a move that can be undone.
type Moved struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"` // of the product
	From     string    `json:"from"` // where they were, as people see it, and where Undo brings them
	To       string    `json:"to"`
	Projects []string  `json:"projects"`
	At       time.Time `json:"at"`
}

// planned is the last PlanMove. Only what the person saw can move.
type planned struct {
	id, before string
	plan       moves.Plan
}

func (c *Control) journal() moves.Journal {
	return moves.Journal{File: c.config.Store.Moves(), Settle: c.settle}
}

// recover finishes a move that was stopped in the middle, or takes it back. Until that worked, no agent starts in its folders.
func (c *Control) recover(ctx context.Context) error {
	journal := c.journal()
	r, err := journal.Recover(ctx)
	switch {
	case err != nil && r == nil: // the list can't be read, so nobody knows whether there is one
		c.log("%v", err)
	case err != nil:
		c.log("Projects of %s are only partly moved from %s to %s: %v", r.Name, settings.Show(r.From), settings.Show(r.To), err)
	case r != nil && r.State == moves.Done:
		c.log("Finished moving projects of %s from %s to %s", r.Name, settings.Show(r.From), settings.Show(r.To))
	case r != nil:
		c.log("Moving projects of %s was stopped in the middle, so they are in %s again", r.Name, settings.Show(r.From))
	}
	half, unread := journal.Unfinished()
	past, _ := journal.Past()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.past, c.half, c.halfWhy = past, half, nil
	if half != nil || unread != nil {
		c.halfWhy = cmp.Or(err, unread, errors.New("it was stopped in the middle"))
	}
	return c.halfWhy
}

// halfMoved says why no agent can start in a folder: some of what is in it, or should be, is elsewhere.
func (c *Control) halfMoved(folder string) error {
	if c.halfWhy == nil {
		return nil
	}
	if c.half != nil && !around(folder, c.half.From) && !around(folder, c.half.To) {
		return nil
	}
	return fmt.Errorf("projects were only partly moved: %w. Run \"outpost folders\"", c.halfWhy)
}

// around says whether one of two folders is in the other.
func around(a, b string) bool { return under(a, b) || under(b, a) }

func under(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

// settle is the last step of a move: the settings and the list of projects say where things are now. It can come twice for the same one.
func (c *Control) settle(r moves.Record) error {
	now, err := c.config.Store.Change(func(s *settings.Settings) error { return c.folders().settle(s, r) })
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.settings = now
	if err := c.projects.moved(r.Where); err != nil {
		c.log("The list of projects couldn't be saved: %v", err)
	}
	c.stopOthers()
	c.tellProducts()
	return nil
}

func (f Folders) settle(s *settings.Settings, r moves.Record) error {
	s.Products, s.Logins = slices.Clone(s.Products), slices.Clone(s.Logins)
	for i, path := range s.Logins { // the person agreed to the file, and it is the same
		s.Logins[i] = r.Where(path)
	}
	p := s.Product(r.Product)
	switch {
	case p == nil: // it was disconnected
		return nil
	case r.Undoes == "" && p.Folder == r.To, r.Undoes != "" && p.Folder == r.Before:
		return nil
	case r.Undoes == "":
		return f.Give(s, r.Product, r.To)
	case r.Before != "":
		return f.Give(s, r.Product, r.Before)
	}
	// It goes back among those that share a folder. When that belongs to only one of them by now, this one can't be in it
	p.Folder = ""
	s.CommonFolder = cmp.Or(s.CommonFolder, r.To)
	if s.CommonFolder != r.To {
		return fmt.Errorf("the folder that products share is %s now, and not %s", settings.Show(s.CommonFolder), settings.Show(r.To))
	}
	own := *s
	own.Products = slices.DeleteFunc(slices.Clone(s.Products), func(one settings.Product) bool { return one.Folder == "" && one.ID != p.ID })
	if other := own.Beside(p.ID); other != nil {
		return fmt.Errorf("%s belongs to %s now", settings.Show(r.To), other.Name)
	}
	return nil
}

// PlanMove finds what could come along when a product gets this folder, which has to be there. It changes nothing. When it doesn't Ask anything, the product
// can just have the folder.
func (c *Control) PlanMove(ctx context.Context, product, folder string) (Moving, error) {
	s := c.now()
	p := s.Product(product)
	if p == nil {
		return Moving{}, errors.New("this computer isn't connected to that product any more")
	}
	f := c.folders()
	place, err := f.At(ctx, s, p.ID, p.Name, folder, p.Others == protocol.Yes)
	if err != nil {
		return Moving{}, err
	}
	m := Moving{ID: "move_" + strings.ToLower(rand.Text()), Product: p.ID, Name: p.Name, To: settings.Show(place.Path)}
	if s.CommonFolder == "" || s.CommonFolder == place.Path {
		return m, nil
	}
	from, err := f.Store.Usable(s.CommonFolder)
	if err != nil {
		return m, nil // it isn't there any more, so nothing is in it
	}
	known, _ := recallProjects(f.Store.Projects())
	var others []moves.Product
	for _, other := range s.Products {
		if other.ID != p.ID {
			others = append(others, moves.Product{ID: other.ID, Name: other.Name, Worked: known.workedIn(other.ID)})
		}
	}
	plan, err := moves.Look(ctx, from, place.Path, moves.Product{ID: p.ID, Name: p.Name, Worked: known.workedIn(p.ID)}, others)
	if err != nil {
		return m, err
	}
	m.From, m.Projects, m.Stay, m.Cant = settings.Show(from), plan.Projects, plan.Stay, plan.Cant
	c.mu.Lock()
	defer c.mu.Unlock()
	c.plan = &planned{m.ID, p.Folder, plan}
	return m, nil
}

// Move moves projects of the last PlanMove, by their ids, and gives the product its new folder: all of it, or nothing. moves.Reasons gives what was in the
// way, and then the same can be tried again. What was moved is in State.Moves.
func (c *Control) Move(ctx context.Context, id string, projects []string) error {
	c.mu.Lock()
	plan := c.plan
	c.mu.Unlock()
	if plan == nil || plan.id != id {
		return errAnswered
	}
	return c.moves(func(j moves.Journal) (moves.Record, error) {
		var folders []string
		for _, p := range plan.plan.Projects {
			if slices.Contains(projects, p.ID) {
				folders = append(folders, p.Folders...)
			}
		}
		if err := c.busy(plan.plan.Product.ID, folders, plan.plan.To); err != nil {
			return moves.Record{}, err
		}
		r, err := j.Move(ctx, plan.plan, projects, plan.before)
		if err == nil {
			c.log("Moved %s from %s to %s, because the person asked for it on this computer", strings.Join(r.Projects, ", "), settings.Show(r.From), settings.Show(r.To))
		}
		return r, err
	})
}

// UndoMove brings back what came with one of State.Moves, and the product gets the folder that it had. It fails as Move does.
func (c *Control) UndoMove(ctx context.Context, id string) error {
	return c.moves(func(j moves.Journal) (moves.Record, error) {
		c.mu.Lock()
		i := slices.IndexFunc(c.past, func(r moves.Record) bool { return r.ID == id })
		if i < 0 {
			c.mu.Unlock()
			return moves.Record{}, errAnswered
		}
		was, now := c.past[i], c.settings
		c.mu.Unlock()
		now.Earlier = slices.Clone(now.Earlier)
		back := moves.Record{Product: was.Product, From: was.To, To: was.From, Undoes: was.ID, Before: was.Before}
		if err := c.folders().settle(&now, back); err != nil { // before anything moves
			return back, err
		}
		var folders []string
		for _, f := range was.Folders {
			folders = append(folders, filepath.Join(was.To, f.Path))
		}
		if err := c.busy(was.Product, folders, was.From); err != nil {
			return back, err
		}
		r, err := j.Undo(ctx, id)
		if err == nil {
			c.log("Moved %s back from %s to %s, because the person asked for it on this computer", strings.Join(r.Projects, ", "), settings.Show(r.From), settings.Show(r.To))
		}
		return r, err
	})
}

// FinishMove tries again what State.HalfMoved is about.
func (c *Control) FinishMove(ctx context.Context) error {
	return c.moves(func(moves.Journal) (moves.Record, error) { return moves.Record{}, nil })
}

// moves does something while no agent starts. What was only done in part before comes first.
func (c *Control) moves(do func(moves.Journal) (moves.Record, error)) error {
	c.mu.Lock()
	if c.ending || c.moving != nil {
		c.mu.Unlock()
		return errors.New("projects are being moved already, or Outpost is ending")
	}
	c.moving = make(chan struct{})
	c.working.Add(1)
	c.tell()
	half := c.halfWhy != nil
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		close(c.moving)
		c.moving = nil
		c.tell()
		c.mu.Unlock()
		c.working.Done()
	}()
	if half {
		if err := c.recover(context.Background()); err != nil {
			return err
		}
	}
	_, err := do(c.journal())
	if err != nil {
		c.log("No projects were moved: %v", err)
	}
	if half := c.recover(context.Background()); half != nil { // it is only at work when something couldn't go back
		return half
	}
	return err
}

// busy says which agents are in the way: those that work in one of these folders, those of the product, which know only its folder of before, and those
// that could open the new place, where nothing would be protected from them.
func (c *Control) busy(product string, folders []string, to string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var reasons []string
	for _, a := range c.live {
		if !a.inside {
			continue // it waits until this is over
		}
		who := "An agent"
		if a.by != "" {
			who = Whose(a.by)
		}
		i := slices.IndexFunc(folders, func(folder string) bool { return around(folder, a.project) })
		text := ""
		switch {
		case i >= 0:
			text = fmt.Sprintf("%s works in %s now.", who, filepath.Base(a.project))
		case a.product.ID == product:
			text = fmt.Sprintf("%s works for %s now.", who, a.product.Name)
		case around(a.folder, to):
			text = fmt.Sprintf("%s for %s can open %s now.", who, a.product.Name, settings.Show(to))
		}
		if text != "" && !slices.Contains(reasons, text) {
			reasons = append(reasons, text)
		}
	}
	if len(reasons) == 0 {
		return nil
	}
	return &moves.InTheWay{Reasons: append(reasons, "Stop what is there, or try again when it is done.")}
}

// still waits until no projects are moved, and looks again where the agent works then. With `enters`, no project moves away from it after that.
func (c *Control) still(a *agent, enters bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	for c.moving != nil {
		over := c.moving
		c.mu.Unlock()
		select {
		case <-a.ctx.Done():
		case <-over:
		}
		c.mu.Lock()
		if err := a.ctx.Err(); err != nil {
			return err
		}
		if err := c.placed(a); err != nil {
			return err
		}
	}
	a.inside = a.inside || enters
	return nil
}

// placed gives an agent its folder as it is now.
func (c *Control) placed(a *agent) error {
	c.suits()
	folder, only, failure := c.place(a.product, a.by)
	if failure != nil {
		return failure
	}
	a.project = folder
	if a.takes != nil {
		a.project = takesOverIn(folder, a.takes.Folder)
	}
	a.folder, a.only, a.settings = folder, only, c.settingsFor(a.by, a.whose)
	return nil
}

// moved are the moves that can be undone.
func (c *Control) moved() []Moved {
	list := []Moved{}
	for _, r := range c.past {
		list = append(list, Moved{ID: r.ID, Name: r.Name, From: settings.Show(r.From), To: settings.Show(r.To), Projects: r.Projects, At: r.At})
	}
	return list
}

// comesAlong asks on the desktop what moves into the new folder of a product, and moves it. It says whether the product has the folder then, and whether the
// question was closed, so that nothing should change.
func (c *Control) comesAlong(ctx context.Context, product, folder string) (given, closed bool) {
	m, err := c.PlanMove(ctx, product, folder)
	if err != nil {
		c.log("Outpost couldn't look for projects to move: %v", err)
	}
	if err != nil || !m.Asks() {
		return false, false
	}
	q := m.Question()
	answer := c.asksToMove(ctx, q)
	if q.Items == nil {
		return false, answer != ask.Yes
	}
	if answer == ask.No {
		return false, false
	}
	var projects []string
	for i, one := range q.Items.List {
		if one.Chosen {
			projects = append(projects, m.Projects[i].ID)
		}
	}
	if answer != ask.Yes || len(projects) == 0 {
		return false, true
	}
	moved := c.tries(ctx, func() error { return c.Move(ctx, m.ID, projects) })
	return moved, !moved
}

func (c *Control) asksToMove(ctx context.Context, q ask.Question) ask.Answer {
	answer, err := c.config.Desktop.Ask(ctx, q)
	if err != nil && ctx.Err() == nil {
		c.log("The question can't be shown on the desktop: %v. Run \"outpost folders\"", err)
	}
	if err != nil {
		return ask.None
	}
	return answer
}

// tries does something until it worked, or until the person has enough.
func (c *Control) tries(ctx context.Context, do func() error) bool {
	for {
		err := do()
		if err == nil {
			return true
		}
		reasons := moves.Reasons(err)
		if reasons == nil {
			reasons = []string{Sentence(err)}
		}
		trouble := MoveTrouble
		if c.Look().HalfMoved != "" {
			trouble = halfTrouble
		}
		if ctx.Err() != nil || c.asksToMove(ctx, trouble(reasons)) != ask.Yes {
			return false
		}
	}
}

// AskUndoMove asks on the desktop whether one of State.Moves should be undone, and does it. With an empty id it finishes what State.HalfMoved is about,
// without asking first. While it is at that already, it does nothing.
func (c *Control) AskUndoMove(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := c.moved()
	i := slices.IndexFunc(list, func(m Moved) bool { return m.ID == id })
	if c.ending || c.undoing || i < 0 && (id != "" || c.halfWhy == nil) {
		return
	}
	c.undoing = true
	c.working.Go(func() {
		defer func() {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.undoing = false
		}()
		ctx := ask.Pressed(c.life)
		if id == "" {
			c.tries(ctx, func() error { return c.FinishMove(ctx) })
		} else if c.asksToMove(ctx, list[i].Question()) == ask.Yes {
			c.tries(ctx, func() error { return c.UndoMove(ctx, id) })
		}
	})
}
