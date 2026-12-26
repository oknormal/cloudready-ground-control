// Package fake has a CloudReady, a desktop and agents for tests.
package fake

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/agents"
	"github.com/oknormal/cloudready-outpost/internal/ask"
	"github.com/oknormal/cloudready-outpost/internal/link"
	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Key is one that fits.
const Key = "0123456789abcdef0123456789abcdef"

// patience is how long a test waits for something that should happen.
const patience = 10 * time.Second

// Quick has the times of link.Usual, a hundred times shorter or more.
var Quick = link.Times{
	Pauses:  []time.Duration{5 * time.Millisecond, 10 * time.Millisecond, 20 * time.Millisecond},
	Settled: time.Minute, Alive: 100 * time.Millisecond, Quiet: 500 * time.Millisecond, Wait: 50 * time.Millisecond, Request: time.Second,
	Look: time.Second, Login: 5 * time.Millisecond, Search: 5 * time.Millisecond, First: 2 * time.Millisecond, Measure: 5 * time.Millisecond, Usage: 50 * time.Millisecond,
}

// Eventually waits until something is true.
func Eventually(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(patience); !is(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

// Never makes sure that something stays false for a moment.
func Never(t *testing.T, what string, is func() bool) {
	t.Helper()
	for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if is() {
			t.Fatalf("happened: %s", what)
		}
	}
}

// Server is a CloudReady that does what PROTOCOL.md says.
type Server struct {
	*httptest.Server
	t *testing.T

	mu         sync.Mutex
	credential string // of the one computer that it knows
	refuse     func(*http.Request) int
	mute       bool
	newest     int // the version of the protocol that it speaks, and all before it
	hellos     []protocol.Hello
	line       chan string // what goes to the computer that is connected
	drop       context.CancelFunc
	number     int
	got        []protocol.FromComputer
	alive      int
	login      *protocol.LogIn // a computer that asked to be logged in
	account    string          // who said yes to that
	products   []protocol.ForProduct
	runner     string
	keeps      bool
	keyFor     *protocol.Offered
	gives      bool
	given      int
}

// Product is one of the account.
var Product = protocol.Product{ID: "prod_shop", Name: "Shop"}

// Runs is the person of the account, and Nora is someone else.
var (
	Runs = protocol.Person{ID: "person_sam", Name: "Sam Rivera"}
	Nora = protocol.Person{ID: "person_nora", Name: "Nora Lindqvist"}
)

// Shared is that product with a computer that everyone can use, as the page says it.
var Shared = protocol.ForProduct{ID: Product.ID, Name: Product.Name, Others: protocol.Everyone, People: 4}

func NewServer(t *testing.T) *Server {
	s := &Server{t: t, newest: protocol.Version, runner: Runs.ID, products: whole(protocol.ForProduct{ID: Product.ID, Name: Product.Name, Others: protocol.Nobody})}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(func() {
		s.Drop()
		s.CloseClientConnections()
		s.Close()
	})
	return s
}

// Know makes it accept this credential. An empty one is like "Disconnect".
func (s *Server) Know(credential string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.credential = credential
}

func (s *Server) Known() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.credential
}

// Refuse gives a status for a request, or 0 to answer it as usual. nil is as usual for all.
func (s *Server) Refuse(how func(*http.Request) int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.refuse = how
}

// Speaks makes it a CloudReady of the time when this version of the protocol was the newest.
func (s *Server) Speaks(newest int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.newest = newest
}

// Has changes the products of the computer, and tells it when it is connected.
func (s *Server) Has(products ...protocol.ForProduct) {
	s.t.Helper()
	products = whole(products...)
	s.mu.Lock()
	s.products = products
	there := s.line != nil
	s.mu.Unlock()
	if there {
		s.Send(protocol.Products{Products: products})
	}
}

// whole says what most tests have nothing to say about: that agents of a product start.
func whole(products ...protocol.ForProduct) []protocol.ForProduct {
	all := []protocol.ForProduct{}
	for _, p := range products {
		p.Work = cmp.Or(p.Work, protocol.Open)
		all = append(all, p)
	}
	return all
}

// KeyFor makes the setup key one for this product.
func (s *Server) KeyFor(product protocol.ForProduct) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keyFor = &protocol.Offered{ID: product.ID, Name: product.Name, Others: product.Others, People: product.People}
	s.products = whole(product)
}

// RunBy makes it say that someone else runs the computer, from the next connection on.
func (s *Server) RunBy(person string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runner = person
}

// KeepsPrompt has each Connected from now on say that CloudReady keeps the starting prompt of the computer.
func (s *Server) KeepsPrompt() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keeps = true
}

// version is the protocol of the connection that is there.
func (s *Server) version() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.hellos) == 0 {
		return s.newest
	}
	return s.hellos[len(s.hellos)-1].Protocol
}

// Code is the one of each login.
const Code = "KDRT-4821"

// Asked waits for a computer that asks to be logged in.
func (s *Server) Asked() protocol.LogIn {
	s.t.Helper()
	var asked *protocol.LogIn
	Eventually(s.t, "a login", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		asked = s.login
		return asked != nil && s.account == ""
	})
	return *asked
}

// Asking says whether a login waits or was answered with yes.
func (s *Server) Asking() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.login != nil
}

// Answer waits for a login, and says on the page who logs it in. An empty account is a no.
func (s *Server) Answer(account string) {
	s.t.Helper()
	asked := s.Asked()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.account = account; account == "" {
		s.login = nil
	} else {
		s.credential = asked.Credential
	}
}

func (s *Server) logIn(w http.ResponseWriter, r *http.Request, body []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.Method == http.MethodPost {
		m, err := protocol.ReadPlain[protocol.LogIn](body)
		s.login, s.account = &m, ""
		reply(w, protocol.LogInCode{Login: "login_1", Code: Code, Lasts: 600_000}, err, true)
		return
	}
	switch mine := s.login != nil && r.Header.Get("Authorization") == "Bearer "+s.login.Credential; {
	case mine && r.Method == http.MethodDelete:
		if s.credential == s.login.Credential {
			s.credential = ""
		}
		s.login = nil
		w.WriteHeader(http.StatusNoContent)
	case mine && s.account == "":
		w.WriteHeader(http.StatusNoContent)
	case !mine:
		w.WriteHeader(http.StatusNotFound)
	default:
		reply(w, protocol.LoggedInAs{Account: s.account, Computer: "computer_2"}, nil, true)
	}
}

// Mute stops the signs of life.
func (s *Server) Mute(mute bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mute = mute
}

// Drop loses the connection.
func (s *Server) Drop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.drop != nil {
		s.drop()
		s.drop, s.line = nil, nil
	}
}

// GiveKeys gives each agent that asks for a key the next one of KeyNumber from now on, without the test.
func (s *Server) GiveKeys() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gives = true
}

// KeyNumber is the nth key that was given, counted from 1.
func KeyNumber(n int) string { return fmt.Sprintf("%032d", n) }

// Send sends a message.
func (s *Server) Send(m protocol.FromServer) {
	s.t.Helper()
	if m, ok := m.(protocol.Start); ok && m.By.ID == "" { // a test that says nothing about it means the runner
		m.By, m.Own = Runs, true
		s.Send(m)
		return
	}
	data, err := protocol.Write(m, s.version())
	if err != nil {
		s.t.Fatal(err)
	}
	s.Raw("data: " + string(data) + "\n\n")
}

// Raw sends anything.
func (s *Server) Raw(text string) {
	s.t.Helper()
	s.mu.Lock()
	line := s.line
	s.mu.Unlock()
	if line == nil {
		s.t.Fatal("the computer isn't connected")
	}
	line <- text
}

func (s *Server) Hellos() []protocol.Hello {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.hellos)
}

// Got is all that arrived, without the hellos and signs of life.
func (s *Server) Got() []protocol.FromComputer {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.got)
}

func (s *Server) Alive() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.alive
}

// States are what it heard about the agent of a start, such as "waiting starting running failed:crashed".
func (s *Server) States(start string) string {
	var all []string
	for _, m := range s.Got() {
		if a, ok := m.(protocol.Agent); ok && a.Start == start {
			word := string(a.State)
			if a.Reason != "" {
				word += ":" + string(a.Reason)
			}
			all = append(all, word)
		}
	}
	return strings.Join(all, " ")
}

// Connected waits for the nth connection.
func (s *Server) Connected(n int) protocol.Hello {
	s.t.Helper()
	Eventually(s.t, fmt.Sprintf("connection %d", n), func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.hellos) >= n && s.line != nil
	})
	return s.Hellos()[n-1]
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	refuse, known, newest, keyFor := s.refuse, s.credential, s.newest, s.keyFor
	s.mu.Unlock()
	if refuse != nil {
		if status := refuse(r); status != 0 {
			w.WriteHeader(status)
			if status == http.StatusConflict {
				fmt.Fprintf(w, `{"speaks":[%d]}`, protocol.Version+1)
			}
			return
		}
	}
	path, ok := strings.CutPrefix(r.URL.Path, "/api/outpost")
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch path {
	case "/setup/look":
		m, err := protocol.ReadPlain[protocol.Look](body)
		if m.Protocol > newest {
			err = errors.New("another version")
		}
		reply(w, protocol.Looked{Account: "sam@example.com", Product: keyFor}, err, m.Key == Key)
		return
	case "/setup":
		m, err := protocol.ReadPlain[protocol.Connect](body)
		fits := m.Key == Key && (known == "" || known == m.Credential)
		if fits && err == nil {
			s.Know(m.Credential)
		}
		reply(w, protocol.ConnectedAs{Computer: "computer_1"}, err, fits)
		return
	case "/login":
		s.logIn(w, r, body)
		return
	}
	if known == "" || r.Header.Get("Authorization") != "Bearer "+known {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch {
	case path == "/computer" && r.Method == http.MethodDelete:
		s.Know("")
		w.WriteHeader(http.StatusNoContent)
	case path == "/connection":
		s.connect(w, r, body)
	case strings.HasPrefix(path, "/connection/"):
		s.message(w, strings.TrimPrefix(path, "/connection/"), body)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func reply[T protocol.Plain](w http.ResponseWriter, m T, err error, found bool) {
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !found {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	data, err := protocol.WritePlain(m)
	if err != nil {
		panic(err)
	}
	w.Write(data)
}

func (s *Server) connect(w http.ResponseWriter, r *http.Request, body []byte) {
	m, err := protocol.ReadFromComputer(body, protocol.Version)
	hello, ok := m.(protocol.Hello)
	if err != nil || !ok {
		s.t.Errorf("a hello that doesn't fit: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	newest := s.newest
	s.mu.Unlock()
	if hello.Protocol > newest {
		w.WriteHeader(http.StatusConflict)
		var speaks protocol.Speaks
		for version := 1; version <= newest; version++ {
			speaks.Speaks = append(speaks.Speaks, version)
		}
		data, _ := protocol.WritePlain(speaks)
		w.Write(data)
		return
	}
	s.Drop() // one connection for each computer
	ctx, drop := context.WithCancel(r.Context())
	defer drop()
	line := make(chan string, 100)
	s.mu.Lock()
	s.number++
	id := fmt.Sprintf("connection_%d", s.number)
	s.hellos, s.line, s.drop = append(s.hellos, hello), line, drop
	for _, a := range hello.Agents { // it counts as a message about each: one that was lost with the connection before isn't sent again
		if m := protocol.Agent(a); s.last(a.Start) != m {
			s.got = append(s.got, m)
		}
	}
	begin := []protocol.FromServer{protocol.Connected{Connection: id, Name: "office-desktop", Runner: s.runner, PromptKept: s.keeps}}
	if hello.Protocol >= protocol.Sharing {
		begin = append(begin, protocol.Products{Products: s.products})
	}
	s.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	for _, m := range begin {
		data, _ := protocol.Write(m, hello.Protocol)
		fmt.Fprintf(w, "data: %s\n\n", data)
	}
	w.(http.Flusher).Flush()
	keep := time.NewTicker(50 * time.Millisecond)
	defer keep.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case text := <-line:
			io.WriteString(w, text)
		case <-keep.C:
			s.mu.Lock()
			mute := s.mute
			s.mu.Unlock()
			if mute {
				continue
			}
			io.WriteString(w, ": keep-alive\n\n")
		}
		w.(http.Flusher).Flush()
	}
}

// last is what it heard last about the agent of a start.
func (s *Server) last(start string) (found protocol.Agent) {
	for _, m := range s.got {
		if a, ok := m.(protocol.Agent); ok && a.Start == start {
			found = a
		}
	}
	return found
}

func (s *Server) message(w http.ResponseWriter, id string, body []byte) {
	m, err := protocol.ReadFromComputer(body, s.version())
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case s.line == nil || id != fmt.Sprintf("connection_%d", s.number):
		w.WriteHeader(http.StatusNotFound)
	case err != nil:
		s.t.Errorf("a message that doesn't fit: %v", err)
		w.WriteHeader(http.StatusBadRequest)
	case s.newest < protocol.Needing && (is[protocol.Needs](m) || is[protocol.Blocked](m)):
		s.t.Errorf("an older CloudReady doesn't know %#v", m)
		w.WriteHeader(http.StatusBadRequest)
	case s.newest < protocol.Waking && is[protocol.Wake](m):
		s.t.Errorf("an older CloudReady doesn't know %#v", m)
		w.WriteHeader(http.StatusBadRequest)
	default:
		if _, alive := m.(protocol.Alive); alive {
			s.alive++
		} else {
			s.got = append(s.got, m)
		}
		if asks, ok := m.(protocol.NewKey); ok && s.gives {
			s.given++
			data, _ := protocol.Write(protocol.Key{Start: asks.Start, Key: KeyNumber(s.given), Lasts: 600_000}, s.newest)
			go func(line chan string) {
				select {
				case line <- "data: " + string(data) + "\n\n":
				case <-s.t.Context().Done():
				}
			}(s.line)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func is[T protocol.FromComputer](m protocol.FromComputer) bool {
	_, ok := m.(T)
	return ok
}

// Person answers questions as the test says.
type Person struct {
	mu      sync.Mutex
	asked   []ask.Question
	open    int
	Answers chan ask.Answer
}

func NewPerson() *Person { return &Person{Answers: make(chan ask.Answer, 10)} }

func (p *Person) Ask(ctx context.Context, q ask.Question) (ask.Answer, error) {
	p.count(1, q)
	defer p.count(-1)
	select {
	case answer := <-p.Answers:
		return answer, nil
	case <-ctx.Done():
		return ask.None, nil
	}
}

func (p *Person) count(by int, asked ...ask.Question) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.open += by
	p.asked = append(p.asked, asked...)
}

func (p *Person) Asked() []ask.Question {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.asked)
}

// Open is how many questions are on the screen now.
func (p *Person) Open() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.open
}

// Machine is a computer that is as a test says.
type Machine struct {
	mu      sync.Mutex
	has     protocol.Computer
	used    protocol.Usage
	broken  error
	hangs   chan struct{}
	folders []string
}

// NewMachine gives one that does little.
func NewMachine() *Machine {
	return &Machine{
		has: protocol.Computer{System: "Ubuntu 24.04", CPU: "Ryzen 9 7950X", Cores: 16, Memory: 1000, Storage: 1000, Graphics: []protocol.Graphics{{Name: "NVIDIA RTX 4090", Memory: 100}},
			Docker: true, Browser: true},
		used: protocol.Usage{CPU: 10, Memory: 200, Storage: 300},
	}
}

// Has is what it has from now on.
func (m *Machine) Has(c protocol.Computer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.has = c
}

// Does is how busy it is from now on, and Broken that this can't be measured.
func (m *Machine) Does(u protocol.Usage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.used, m.broken = u, nil
}

func (m *Machine) Broken(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.broken = err
}

// Hangs makes looks wait until the function is called that it gives.
func (m *Machine) Hangs() (on func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	hangs := make(chan struct{})
	m.hangs = hangs
	return func() { close(hangs) }
}

// Folders are those that it was asked about.
func (m *Machine) Folders() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.folders)
}

func (m *Machine) Look(ctx context.Context, folder string, _ bool) protocol.Computer {
	m.mu.Lock()
	hangs := m.hangs
	m.mu.Unlock()
	if hangs != nil {
		select {
		case <-hangs:
		case <-ctx.Done():
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.folders = append(m.folders, folder)
	return m.has
}

func (m *Machine) Busy(ctx context.Context, over time.Duration) (float64, error) {
	select {
	case <-time.After(over):
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return float64(m.used.CPU), m.broken
}

func (m *Machine) Used(context.Context, string) (memory, storage int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.used.Memory, m.used.Storage, nil
}

// Runner has agents that do nothing until the test ends them.
type Runner struct {
	mu     sync.Mutex
	agents []*Agent
	before func(context.Context, agents.Job) error
}

// Before is what happens before one runs. With an error it doesn't come up.
func (r *Runner) Before(do func(context.Context, agents.Job) error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.before = do
}

// Agent is one that runs.
type Agent struct {
	Job  agents.Job
	Host agents.Host
	Ctx  context.Context
	end  chan error
}

// End ends it, as if by itself.
func (a *Agent) End(err error) { a.end <- err }

func (r *Runner) Run(ctx context.Context, job agents.Job, host agents.Host) error {
	a := &Agent{job, host, ctx, make(chan error, 1)}
	r.mu.Lock()
	wait, session := r.before, cmp.Or(job.Resume, fmt.Sprintf("session-%d", len(r.agents)+1))
	r.mu.Unlock()
	if wait != nil {
		if err := wait(ctx, job); err != nil {
			return err
		}
	}
	host.Running(session)
	r.mu.Lock()
	r.agents = append(r.agents, a)
	r.mu.Unlock()
	select {
	case err := <-a.end:
		return err
	case <-ctx.Done():
		return nil
	}
}

// Told says what it was asked about.
func (r *Runner) Told(_ context.Context, job agents.Job) (string, error) {
	return fmt.Sprintf("Outpost tells an agent for %s in %s, with deploying on %s", job.Product.Name, job.Project, job.Settings.Permissions.Deploy), nil
}

func (r *Runner) Count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.agents)
}

// Agent waits for the nth.
func (r *Runner) Agent(t *testing.T, n int) *Agent {
	t.Helper()
	Eventually(t, fmt.Sprintf("agent %d", n), func() bool { return r.Count() >= n })
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.agents[n-1]
}
