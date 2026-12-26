// Package link is the connection with CloudReady, as PROTOCOL.md says: one outgoing request whose answer stays open, and small requests for what this
// computer says. It opens no port. What the messages mean, it doesn't know: that is up to the Side.
package link

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"mime"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oknormal/cloudready-outpost/internal/protocol"
)

// Side is this end of the connection. Its functions have to come back soon: nothing is read meanwhile.
type Side interface {
	// Hello gives the first message for a new connection. In the same moment it has to restart the Outbox with the requests that are still open, so
	// that nothing gets lost or comes twice. `version` is the protocol of this connection: nothing goes in the Outbox that it doesn't have.
	// When CloudReady doesn't speak it, there is another Hello right away.
	Hello(version int) protocol.Hello
	// Opened says that CloudReady has that Hello, and what it answered.
	Opened(protocol.Hello, protocol.Connected)
	// Received is something that CloudReady asks for.
	Received(protocol.FromServer)
	// Arrived says that CloudReady has this message.
	Arrived(protocol.FromComputer)
	// Changed says how the connection is now.
	Changed(Status)
	// Log is for the log on this computer. There is never a key in it.
	Log(format string, values ...any)
}

type State string

const (
	Connecting State = "connecting"
	Connected  State = "connected"
	// Pausing: there is no connection, and it is tried again.
	Pausing State = "pausing"
	// LoggedOut: this computer has no credential, or its credential doesn't count any more.
	LoggedOut State = "logged-out"
	// TooOld: CloudReady only speaks with newer versions of Outpost.
	TooOld State = "too-old"
)

type Status struct {
	State State `json:"state"`
	// Why there is no connection, in words for the person. Empty in other states.
	Why string `json:"why"`
}

var (
	// ErrLoggedOut says that the credential doesn't count any more. Trying again is no use.
	ErrLoggedOut = errors.New("this computer isn't logged in any more")
	// ErrTooOld says that this version can't speak with CloudReady any more.
	ErrTooOld = errors.New("there is a newer version of Outpost, and CloudReady needs it")
)

// Reasons to connect anew at once.
var (
	errRenew = errors.New("something in the hello is different")
	errWoke  = errors.New("the computer was asleep")
)

// Times are how long everything takes. Tests have shorter ones.
type Times struct {
	Pauses  []time.Duration // before each try. The last one counts for all that follow
	Settled time.Duration   // a connection that was there this long starts the pauses from the beginning
	Alive   time.Duration   // without another message for this long, the computer says that it is there
	Quiet   time.Duration   // a connection that says nothing for this long is dead
	Wait    time.Duration   // after "too much" that doesn't say how long, and when CloudReady is about to be updated
	Request time.Duration   // for one message
	Look    time.Duration   // how often it looks whether the computer was asleep or has another network
	Login   time.Duration   // how often it asks whether the person said yes to a login
	Search  time.Duration   // how often it looks for agents in terminals, while it is connected
	First   time.Duration   // how long it measures for the first time how busy the computer is, so that CloudReady hears it soon
	Measure time.Duration   // and how long each time after that
	Usage   time.Duration   // how far back the mean of that goes, and how long CloudReady hears nothing new about it at least
}

var Usual = Times{
	Pauses:  []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, time.Minute},
	Settled: time.Minute, Alive: 20 * time.Second, Quiet: 45 * time.Second, Wait: time.Minute, Request: 15 * time.Second, Look: 5 * time.Second,
	Login: 2 * time.Second, Search: 10 * time.Second, First: 3 * time.Second, Measure: 15 * time.Second, Usage: time.Minute,
}

// longestWait is the most that CloudReady can make this computer wait.
const longestWait = time.Hour

// Link keeps one connection.
type Link struct {
	client *Client
	side   Side
	out    *Outbox
	times  Times
	renew  chan struct{}
	// addresses says which network this computer has.
	addresses func() string
}

func New(client *Client, side Side, out *Outbox, times Times) *Link {
	return &Link{client: client, side: side, out: out, times: times, renew: make(chan struct{}, 1), addresses: addresses}
}

// Renew connects anew with another Hello, such as after a folder was added. While it pauses, it tries at once.
func (l *Link) Renew() {
	select {
	case l.renew <- struct{}{}:
	default:
	}
}

// Run stays connected until ctx ends, or until there is no use in trying again: ErrLoggedOut or ErrTooOld.
func (l *Link) Run(ctx context.Context) error {
	woke, network := l.watch(ctx)
	for tries := 0; ; {
		l.side.Changed(Status{State: Connecting})
		lasted, err := l.once(ctx, woke)
		l.client.http.CloseIdleConnections() // otherwise the next try could take a line that is dead
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrLoggedOut) || errors.Is(err, ErrTooOld) {
			return err
		}
		if lasted >= l.times.Settled {
			tries = 0
		}
		if errors.Is(err, errRenew) || errors.Is(err, errWoke) {
			continue
		}
		pause := l.times.Pauses[min(tries, len(l.times.Pauses)-1)]
		pause = time.Duration(float64(pause) * (0.5 + rand.Float64())) // so that not all computers come back in the same second
		tries++
		var wait waitError
		if fixed := errors.As(err, &wait); fixed {
			pause = wait.pause
		}
		l.side.Log("No connection with CloudReady: %v. Trying again in %v", err, pause.Round(time.Second/10))
		l.side.Changed(Status{State: Pausing, Why: err.Error()})
		again := time.After(pause)
		for drain(network); ; {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-again:
			case <-l.renew:
			case <-woke:
			case <-network:
				if wait.pause > 0 {
					continue // another network changes nothing about what CloudReady said
				}
			}
			break
		}
	}
}

func drain(c <-chan struct{}) {
	select {
	case <-c:
	default:
	}
}

// waitError is a refusal that says how long to wait.
type waitError struct {
	why   string
	pause time.Duration
}

func (w waitError) Error() string { return w.why }

// once makes one connection and stays until it is over. It says how long the connection was there.
func (l *Link) once(above context.Context, woke <-chan struct{}) (time.Duration, error) {
	ctx, end := context.WithCancelCause(above)
	defer end(nil)
	quiet := time.AfterFunc(l.times.Quiet, func() { end(fmt.Errorf("nothing was heard for %v", l.times.Quiet)) })
	defer quiet.Stop()
	drain(l.renew) // the Hello that comes now has it already
	// The newest one each time, because CloudReady can be updated between two connections
	hello, answer, err := l.greet(ctx, protocol.Version)
	if older := olderError(0); errors.As(err, &older) {
		hello, answer, err = l.greet(ctx, int(older))
	}
	if err != nil {
		return 0, cause(ctx, err)
	}
	defer answer.Body.Close()
	events := reader{in: bufio.NewReader(answer.Body), heard: func() { quiet.Reset(l.times.Quiet) }}
	// Only while this waits for something: what CloudReady sends meanwhile is read later, so the connection isn't dead because this computer is slow
	next := func() ([]byte, error) {
		quiet.Reset(l.times.Quiet)
		defer quiet.Stop()
		return events.next()
	}
	first, err := next()
	if err != nil {
		return 0, cause(ctx, err)
	}
	m, err := protocol.ReadFromServer(first, hello.Protocol)
	if err != nil {
		return 0, fmt.Errorf("the first message doesn't fit: %w", err)
	}
	connected, ok := m.(protocol.Connected)
	if !ok {
		return 0, errors.New("the first message isn't \"connected\"")
	}
	start := time.Now()
	l.side.Opened(hello, connected)
	l.side.Changed(Status{State: Connected})

	var both sync.WaitGroup
	both.Go(func() { end(l.say(ctx, connected.Connection, hello.Protocol)) })
	both.Go(func() {
		select {
		case <-l.renew:
			end(errRenew)
		case <-woke:
			end(errWoke)
		case <-ctx.Done():
		}
	})
	for {
		data, err := next()
		if errors.Is(err, errTooLarge) {
			l.side.Log("Refused a message from CloudReady: %v", err)
			continue
		}
		if err != nil {
			err = cause(ctx, err)
			end(err)
			both.Wait() // so that nothing of this connection is sent on the next one
			return time.Since(start), err
		}
		m, err := protocol.ReadFromServer(data, hello.Protocol)
		if _, again := m.(protocol.Connected); again {
			err = errors.New("\"connected\" in the middle of a connection")
		}
		if err != nil {
			l.side.Log("Refused a message from CloudReady: %v", err)
			continue
		}
		l.side.Received(m)
	}
}

// cause is why a connection ended, when this side ended it.
func cause(ctx context.Context, err error) error {
	if why := context.Cause(ctx); why != nil {
		return why
	}
	if errors.Is(err, io.EOF) {
		return errors.New("CloudReady closed the connection")
	}
	return err
}

// olderError says that CloudReady doesn't speak protocol.Version, and which one is the newest that both speak.
type olderError int

func (o olderError) Error() string { return fmt.Sprintf("CloudReady speaks version %d", int(o)) }

// greet says hello in one version. Without an error, the connection is there, and what comes over it is in the answer.
func (l *Link) greet(ctx context.Context, version int) (protocol.Hello, *http.Response, error) {
	hello := l.side.Hello(version)
	data, err := protocol.Write(hello, version)
	if err != nil {
		return hello, nil, fmt.Errorf("this computer can't say hello: %w", err)
	}
	answer, err := l.client.post(ctx, "/connection", data)
	if err != nil {
		return hello, nil, err
	}
	if err := l.greeted(answer, version); err != nil {
		answer.Body.Close()
		return hello, nil, err
	}
	return hello, answer, nil
}

// greeted looks at how CloudReady answered the Hello.
func (l *Link) greeted(answer *http.Response, version int) error {
	switch answer.StatusCode {
	case http.StatusOK:
		if kind, _, _ := mime.ParseMediaType(answer.Header.Get("Content-Type")); kind != "text/event-stream" {
			return errors.New("something else than CloudReady answered")
		}
		return nil
	case http.StatusUnauthorized:
		return ErrLoggedOut
	case http.StatusTooManyRequests:
		return waitError{"CloudReady says that it is too much", l.pause(answer)}
	case http.StatusConflict:
		data, err := io.ReadAll(io.LimitReader(answer.Body, protocol.MaxFromServer))
		if err != nil {
			return err
		}
		speaks, err := protocol.ReadPlain[protocol.Speaks](data)
		if err != nil {
			return fmt.Errorf("CloudReady speaks another version, but doesn't say which: %w", err)
		}
		if slices.Contains(speaks.Speaks, version) {
			return errors.New("CloudReady refused a version that it speaks")
		}
		for older := version - 1; version == protocol.Version && older >= protocol.Oldest; older-- {
			if slices.Contains(speaks.Speaks, older) {
				return olderError(older)
			}
		}
		if slices.Max(speaks.Speaks) > protocol.Version {
			return ErrTooOld
		}
		return waitError{"CloudReady is older than this version of Outpost, and is probably about to be updated", l.times.Wait}
	}
	return fmt.Errorf("CloudReady answered with %d", answer.StatusCode)
}

// pause is how long a "too much" says to wait.
func (l *Link) pause(answer *http.Response) time.Duration {
	if seconds, err := strconv.Atoi(answer.Header.Get("Retry-After")); err == nil && seconds > 0 {
		return min(time.Duration(min(seconds, 1_000_000))*time.Second, longestWait)
	}
	return l.times.Wait
}

// say sends what is in the outbox, one after another, and a sign of life when there is nothing. It ends with the connection, and says why when it was
// the one that noticed.
func (l *Link) say(ctx context.Context, connection string, version int) error {
	alive := time.NewTimer(l.times.Alive)
	defer alive.Stop()
	for {
		m, changed := l.out.first()
		if m == nil {
			select {
			case <-changed:
				continue
			case <-ctx.Done():
				return nil
			case <-alive.C:
			}
			if err := l.send(ctx, connection, version, protocol.Alive{}); err != nil {
				return err
			}
		} else {
			if err := l.send(ctx, connection, version, m); err != nil {
				return err
			}
			l.out.done()
		}
		alive.Reset(l.times.Alive)
	}
}

// send sends one message until it arrived or was refused. An error means that the connection is over.
func (l *Link) send(ctx context.Context, connection string, version int, m protocol.FromComputer) error {
	data, err := protocol.Write(m, version)
	if err != nil {
		l.side.Log("A message of this computer doesn't fit, so it wasn't sent: %v", err)
		return nil
	}
	for tries := 0; ; tries++ {
		pause := l.times.Pauses[min(tries, len(l.times.Pauses)-1, 4)]
		status, answer := 0, (*http.Response)(nil)
		one, done := context.WithTimeout(ctx, l.times.Request)
		answer, err = l.client.post(one, "/connection/"+connection, data)
		if err == nil {
			status = answer.StatusCode
			io.Copy(io.Discard, io.LimitReader(answer.Body, protocol.MaxFromServer)) // so that the line can be used again
			answer.Body.Close()
		}
		done()
		switch status {
		case http.StatusOK, http.StatusNoContent:
			l.side.Arrived(m)
			return nil
		case http.StatusBadRequest, http.StatusRequestEntityTooLarge:
			l.side.Log("CloudReady refused a message of this computer (%d)", status)
			return nil
		case http.StatusUnauthorized:
			return ErrLoggedOut
		case http.StatusNotFound:
			return errors.New("CloudReady doesn't know this connection any more")
		case http.StatusTooManyRequests:
			pause = l.pause(answer)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(pause):
		}
	}
}

// ---- Reading events

var errTooLarge = errors.New("too large")

// reader reads the data of server-sent events. What CloudReady doesn't send, such as names of events, is passed over.
type reader struct {
	in    *bufio.Reader
	heard func()
}

// next gives the data of one event. An event only counts when it is complete, which an empty line says. errTooLarge is about that one event.
func (r reader) next() ([]byte, error) {
	var data []byte
	large := false
	for {
		line, whole, err := r.line()
		if err != nil {
			return nil, err
		}
		if !whole {
			large = true
			continue
		}
		if len(line) == 0 {
			if large {
				return nil, errTooLarge
			}
			if data != nil {
				return data, nil
			}
			continue
		}
		if value, ok := bytes.CutPrefix(line, []byte("data:")); ok && !large {
			if data != nil {
				data = append(data, '\n')
			}
			data = append(data, bytes.TrimPrefix(value, []byte(" "))...)
			large = len(data) > protocol.MaxFromServer
		}
	}
}

// line reads one, and never keeps more of it than a message can have.
func (r reader) line() (line []byte, whole bool, err error) {
	whole = true
	for {
		part, err := r.in.ReadSlice('\n')
		if len(part) > 0 {
			r.heard()
		}
		if whole && len(line)+len(part) > protocol.MaxFromServer+100 {
			line, whole = nil, false
		}
		if whole {
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return bytes.TrimRight(line, "\r\n"), whole, err
	}
}

// ---- Sleep and the network

// watch says when the computer was asleep, and when it has another network. After either, waiting for the next try makes no sense.
func (l *Link) watch(ctx context.Context) (woke, network <-chan struct{}) {
	w, n := make(chan struct{}, 1), make(chan struct{}, 1)
	go func() {
		look := time.NewTicker(l.times.Look)
		defer look.Stop()
		before, had := time.Now().Round(0), l.addresses() // Round takes away the clock that stands still during sleep
		for {
			select {
			case <-ctx.Done():
				return
			case <-look.C:
			}
			now, has := time.Now().Round(0), l.addresses()
			if now.Sub(before) > 4*l.times.Look {
				tell(w)
			}
			if has != had && has != "" {
				tell(n)
			}
			before, had = now, has
		}
	}()
	return w, n
}

func tell(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

func addresses() string {
	all, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var found []string
	for _, one := range all {
		if ip, ok := one.(*net.IPNet); ok && ip.IP.IsGlobalUnicast() {
			found = append(found, ip.String())
		}
	}
	slices.Sort(found)
	return strings.Join(found, " ")
}
