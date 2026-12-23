// Package fault is the way a chaos test puts in front of a service: a relay that passes TCP
// connections on, and makes them slow or cuts them for a limited time. The service itself is never
// touched, and once the time is over the relay passes everything on as it is.
package fault

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

// Limits of a fault, and the connections a relay holds at once.
const (
	MaxSeconds = 300
	MaxDelayMS = 10000
	MaxKiB     = 1 << 20
	maxConns   = 1024
)

// Fault is what happens to the connections for Seconds. The zero Fault is none.
type Fault struct {
	Seconds    int
	DelayMS    int  // before a new connection is passed on
	KiB        int  // a second, for each connection and direction; 0 is no limit
	Disconnect bool // open connections are closed, new ones refused
}

func (f Fault) Valid() bool {
	return f.Seconds >= 1 && f.Seconds <= MaxSeconds && f.DelayMS >= 0 && f.DelayMS <= MaxDelayMS &&
		f.KiB >= 0 && f.KiB <= MaxKiB && (f.Disconnect || f.KiB > 0 || f.DelayMS > 0)
}

// Relay passes the connections made to a listener on to one address.
type Relay struct {
	ln     net.Listener
	target string

	mu      sync.Mutex
	fault   Fault
	until   time.Time
	changed chan struct{} // closed by each Set: what waits looks again
	conns   map[net.Conn]bool
	closed  bool
	wg      sync.WaitGroup
}

// NewRelay takes ln over; Serve runs it.
func NewRelay(ln net.Listener, target string) *Relay {
	return &Relay{ln: ln, target: target, changed: make(chan struct{}), conns: map[net.Conn]bool{}}
}

// Set begins a fault, in the place of the one under way; the zero Fault ends it. Its time is kept
// here: it ends by itself, whoever asked for it.
func (r *Relay) Set(f Fault) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fault, r.until = f, time.Now().Add(time.Duration(f.Seconds)*time.Second)
	close(r.changed)
	r.changed = make(chan struct{})
	if f.Disconnect {
		r.closeConns()
	}
}

// now is the fault in force, how long it still is, and what tells that it changed.
func (r *Relay) now() (Fault, time.Duration, <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	left := time.Until(r.until)
	if left <= 0 {
		return Fault{}, 0, r.changed
	}
	return r.fault, left, r.changed
}

func (r *Relay) closeConns() {
	for c := range r.conns {
		c.Close()
	}
}

// Serve runs until Close, and returns once every connection is over.
func (r *Relay) Serve() {
	for {
		c, err := r.ln.Accept()
		if errors.Is(err, net.ErrClosed) {
			break
		}
		if err != nil { // out of file descriptors, say: the relay goes on when there are some
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if !r.add(c) {
			c.Close()
			continue
		}
		go func() {
			defer r.wg.Done()
			defer r.drop(c)
			r.pass(c)
		}()
	}
	r.wg.Wait()
}

// add takes a client's connection, unless the relay is closed, cuts, or is full.
func (r *Relay) add(c net.Conn) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.cuts() || len(r.conns) >= 2*maxConns {
		return false
	}
	r.conns[c] = true
	r.wg.Add(1)
	return true
}

func (r *Relay) cuts() bool { return r.fault.Disconnect && time.Now().Before(r.until) }

func (r *Relay) drop(c net.Conn) {
	r.mu.Lock()
	delete(r.conns, c)
	r.mu.Unlock()
	c.Close()
}

// Close ends the connections and Serve.
func (r *Relay) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	r.closed = true
	r.ln.Close()
	close(r.changed)
	r.changed = make(chan struct{})
	r.closeConns()
}

func (r *Relay) isClosed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

func (r *Relay) pass(client net.Conn) {
	// A delay set or ended while the connection waits counts from when it came.
	came := time.Now()
	for {
		f, left, changed := r.now()
		wait := min(time.Duration(f.DelayMS)*time.Millisecond-time.Since(came), left)
		if r.isClosed() {
			return
		}
		if wait <= 0 {
			break
		}
		sleep(wait, changed)
	}
	upstream, err := net.DialTimeout("tcp", r.target, 5*time.Second)
	if err != nil {
		return
	}
	r.mu.Lock()
	if r.closed || r.cuts() {
		r.mu.Unlock()
		upstream.Close()
		return
	}
	r.conns[upstream] = true
	r.mu.Unlock()
	defer r.drop(upstream)

	done := make(chan struct{})
	go func() {
		defer close(done)
		r.copy(upstream, client)
	}()
	r.copy(client, upstream)
	<-done
}

// copy passes one direction on. Its end closes that direction only, as a client that has sent all
// still reads the answer; a failure closes both.
func (r *Relay) copy(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		size := len(buf)
		if f, _, _ := r.now(); f.KiB > 0 {
			size = min(size, max(f.KiB*1024/10, 1))
		}
		n, err := src.Read(buf[:size])
		if n > 0 {
			r.throttle(n)
			if _, werr := dst.Write(buf[:n]); werr != nil {
				err = werr
			}
		}
		if err == nil {
			continue
		}
		if half, ok := dst.(interface{ CloseWrite() error }); ok && errors.Is(err, io.EOF) {
			half.CloseWrite()
			return
		}
		dst.Close()
		src.Close()
		return
	}
}

// throttle waits as long as n bytes take, or until there is no limit any more.
func (r *Relay) throttle(n int) {
	start := time.Now()
	for {
		f, left, changed := r.now()
		if f.KiB == 0 || r.isClosed() {
			return
		}
		wait := min(time.Second*time.Duration(n)/time.Duration(f.KiB*1024)-time.Since(start), left)
		if wait <= 0 {
			return
		}
		sleep(wait, changed)
	}
}

func sleep(d time.Duration, changed <-chan struct{}) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-changed:
	}
}

// Run is the relay inside a client's container (kafka-agent relay): it tells its address on out,
// then reads a fault a line from in. The end of in, which is the end of the Rıhtım that started it
// however it ended, ends the relay.
func Run(ctx context.Context, in io.Reader, out io.Writer, target string) error {
	if _, _, err := net.SplitHostPort(target); err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	r := NewRelay(ln, target)
	defer context.AfterFunc(ctx, r.Close)()
	if _, err := fmt.Fprintln(out, ln.Addr()); err != nil {
		r.Close()
		return err
	}
	go func() {
		defer r.Close()
		lines := bufio.NewScanner(in)
		for lines.Scan() {
			var f Fault
			if json.Unmarshal(lines.Bytes(), &f) != nil || f != (Fault{}) && !f.Valid() {
				return
			}
			r.Set(f)
			fmt.Fprintln(out, "ok")
		}
	}()
	r.Serve()
	return nil
}
