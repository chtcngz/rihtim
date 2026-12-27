// Command pageprobe is the load test of the Frontend tab's collecting (internal/pageprobe,
// internal/browser): how long a page and its files take through the relay and without it, and what a
// page that fails in a loop costs Rıhtım. It runs by itself, without Docker.
//
//	go run ./scripts/perf/pageprobe
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/browser"
	"github.com/chtcngz/rihtim/internal/pageprobe"
)

func main() {
	n := flag.Int("n", 20000, "requests of each kind")
	at := flag.Int("at", 16, "how many at once")
	flag.Parse()
	page := []byte("<!doctype html><html><head><title>x</title></head><body>" + strings.Repeat("<p>text</p>", 1000) + "</body></html>")
	file := make([]byte, 1<<20)
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html")
			w.Write(page)
		case "/file":
			w.Header().Set("Content-Type", "text/javascript")
			w.Write(file)
		default:
			io.WriteString(w, `{"ok":true}`)
		}
	}))
	defer service.Close()
	target, _ := url.Parse(service.URL)
	relay := httptest.NewServer(pageprobe.Handler(target, "/shop", func(pageprobe.Batch) {}))
	defer relay.Close()
	client := http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: *at, DisableCompression: true}}
	load := func(address string, n int) string {
		times := make([]time.Duration, n)
		var wg sync.WaitGroup
		start := time.Now()
		for w := range *at {
			wg.Go(func() {
				for i := w; i < n; i += *at {
					req, _ := http.NewRequest(http.MethodGet, address, nil)
					req.Header.Set("Accept", "text/html")
					t := time.Now()
					resp, err := client.Do(req)
					if err != nil {
						log.Panic(err)
					}
					io.Copy(io.Discard, resp.Body)
					resp.Body.Close()
					times[i] = time.Since(t)
				}
			})
		}
		wg.Wait()
		took := time.Since(start)
		slices.Sort(times)
		return fmt.Sprintf("%7.0f/s  p50 %6.2f ms  p99 %6.2f ms", float64(n)/took.Seconds(), times[n/2].Seconds()*1000, times[n*99/100].Seconds()*1000)
	}
	for _, k := range []struct {
		name, path string
		n          int
	}{{"page, 11 KB", "/", *n}, {"answer, 11 B", "/api", *n}, {"file, 1 MB", "/file", *n / 20}} {
		fmt.Printf("%-13s without  %s\n%-13s through  %s\n", k.name, load(service.URL+k.path, k.n), "", load(relay.URL+k.path, k.n))
	}

	// A page that fails in a loop, each error with a number of its own, and its real source map.
	p := browser.NewProblems(func(_ context.Context, path string) ([]byte, error) {
		if name, ok := strings.CutPrefix(path, "/vite.js"); ok {
			return os.ReadFile("internal/browser/testdata/vite.js" + name)
		}
		return nil, errors.New("404")
	})
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	const batches = 20000
	for i := range batches {
		b := pageprobe.Batch{Origin: "http://localhost", Page: "/"}
		for j := range 8 {
			b.Reports = append(b.Reports, pageprobe.Report{Kind: "error", Text: fmt.Sprintf("error %c no %d", 'a'+j, i), Stack: "at x (http://localhost/vite.js:1:740)", Count: 1})
		}
		p.Add(context.Background(), b)
	}
	took := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&after)
	s := p.Seen()
	if len(s.Problems) != 8 || s.Problems[0].Count != batches {
		log.Panicf("%d problems", len(s.Problems))
	}
	fmt.Printf("%d errors: %d listed, %.1f µs each, %d KB kept\n", batches*8, len(s.Problems), float64(took.Microseconds())/(batches*8), (int64(after.HeapAlloc)-int64(before.HeapAlloc))/1024)
}
