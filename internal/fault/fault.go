package fault

import (
	"context"
	"io"
	"net"
	"sync"
	"time"
)

type Fault struct {
	Docker                bool
	Source                string
	Seconds, DelayMS, KiB int
	Disconnect            bool
}

func (f Fault) Valid() bool {
	return f.Seconds >= 1 && f.Seconds <= 300 && f.DelayMS >= 0 && f.DelayMS <= 10000 && f.KiB >= 0 && f.KiB <= 1048576 && (f.Disconnect || f.KiB > 0 || f.DelayMS > 0)
}
func Serve(parent context.Context, ln net.Listener, target string, f Fault) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 32)
	context.AfterFunc(ctx, func() { ln.Close() })
	for {
		conn, err := ln.Accept()
		if err != nil {
			break
		}
		if f.Disconnect {
			conn.Close()
			continue
		}
		select {
		case slots <- struct{}{}:
			wg.Add(1)
			go func() { defer wg.Done(); defer func() { <-slots }(); relay(ctx, conn, target, f) }()
		default:
			conn.Close()
		}
	}
	cancel()
	wg.Wait()
}
func pause(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func relay(ctx context.Context, client net.Conn, target string, f Fault) {
	defer client.Close()
	if !pause(ctx, time.Duration(f.DelayMS)*time.Millisecond) {
		return
	}
	upstream, err := (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp4", target)
	if err != nil {
		return
	}
	defer upstream.Close()
	stop := context.AfterFunc(ctx, func() { client.Close(); upstream.Close() })
	defer stop()
	copyStream := func(dst, src net.Conn) {
		defer dst.(*net.TCPConn).CloseWrite()
		if f.KiB == 0 {
			_, _ = io.Copy(dst, src)
			return
		}
		buf := make([]byte, min(16384, f.KiB*1024/10))
		for {
			n, err := src.Read(buf)
			if n > 0 {
				if !pause(ctx, time.Second*time.Duration(n)/time.Duration(f.KiB*1024)) {
					return
				}
				if _, e := dst.Write(buf[:n]); e != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}
	finished := make(chan struct{})
	go func() { copyStream(upstream, client); close(finished) }()
	copyStream(client, upstream)
	<-finished
}
