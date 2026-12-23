package lab

import (
	"context"
	"errors"
	"fmt"
	"github.com/chtcngz/rihtim/internal/fault"
	"net"
	"os"
	"sync"
	"time"
)

type Fault = fault.Fault
type Session struct{ Address, Target, Until, Root, Service, Source, File string }
type Proxy struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	session Session
}

func (p *Proxy) Current() Session {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done != nil {
		select {
		case <-p.done:
		default:
			return p.session
		}
	}
	return Session{}
}

func (p *Proxy) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		p.cancel()
		<-p.done
		p.cancel = nil
	}
}

func (p *Proxy) Start(parent context.Context, root, name string, port int, f Fault) (Session, error) {
	return p.StartRouted(parent, root, name, port, f, nil)
}

func (p *Proxy) StartRouted(parent context.Context, root, name string, port int, f Fault, route func(int) (string, error)) (Session, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.done != nil {
		select {
		case <-p.done:
		default:
			return Session{}, errors.New("stop the current test first")
		}
	}
	if port < 1 || port > 65535 || !f.Valid() {
		return Session{}, errors.New("invalid fault or duration")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return Session{}, err
	}
	target := fmt.Sprintf("127.0.0.1:%d", port)
	if target == ln.Addr().String() {
		ln.Close()
		return Session{}, errors.New("port collision")
	}
	var file string
	if f.Source != "" {
		if route == nil {
			ln.Close()
			return Session{}, errors.New("missing source environment")
		}
		file, err = route(ln.Addr().(*net.TCPAddr).Port)
		if err != nil {
			ln.Close()
			return Session{}, err
		}
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(f.Seconds)*time.Second)
	end, _ := ctx.Deadline()
	done := make(chan struct{})
	p.cancel, p.done = cancel, done
	p.session = Session{ln.Addr().String(), target, end.UTC().Format(time.RFC3339Nano), root, name, f.Source, file}
	go func() {
		defer close(done)
		if file != "" {
			defer os.Remove(file)
		}
		fault.Serve(ctx, ln, target, f)
		cancel()
	}()
	return p.session, nil
}
