// Package browser is what Rıhtım knows of a web page while it is open in the developer's browser: the
// errors its script meets and the requests that fail, each once, with the line of the source it comes
// from. The pages tell them through a relay in front of their service (internal/pageprobe).
package browser

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chtcngz/rihtim/internal/pageprobe"
)

// Problem is an error, a failed request or something slow, however often it came.
type Problem struct {
	ID     int    `json:"id"`
	Kind   string `json:"kind"` // code | http | load, and of the speed repeat | slow | image | freeze
	Text   string `json:"text"` // the error's; for load, what did not load (img, script…)
	Method string `json:"method"`
	URL    string `json:"url"`    // on the page's own origin, the path alone
	Status int    `json:"status"` // 0: no answer
	MS     int    `json:"ms"`     // the longest wait for the failure
	Count  int    `json:"count"`

	Times    int    `json:"times"`    // repeat: the most at once,
	Distinct int    `json:"distinct"` // and of how many addresses
	Wait     int    `json:"wait"`     // slow: until the longest one's answer began
	Size     int    `json:"size"`
	Natural  string `json:"natural"`
	Shown    string `json:"shown"`

	// Service is whom the gateway leads the request to, "" when it is not known.
	Service string  `json:"service"`
	Behind  *Behind `json:"behind"` // slow: what it did meanwhile
	Old     bool    `json:"old"`    // it did not come since the service has a new build

	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
	Page  string    `json:"page"` // where it came last
	// Places are the developer's lines it went through, the innermost first; none when no map tells
	// them, and Stack has the script's own positions.
	Places []Place `json:"places"`
	Stack  string  `json:"stack"`

	key string
}

// Behind is the query a service ran on a database while a request to it was waited for.
type Behind struct {
	DB    string `json:"db"` // the database's service
	Query string `json:"query"`
	MS    int64  `json:"ms"`   // how long it ran by then
	Lock  bool   `json:"lock"` // it waited for another one's lock,
	By    string `json:"by"`   // this service's
}

// Problems are kept in memory only, the latest maxProblems.
type Problems struct {
	mu     sync.Mutex
	list   []*Problem
	next   int
	pages  int // opened since the collecting began
	mapped bool
	maps   map[string]*sourceMap // by script; nil: it has none
	get    func(ctx context.Context, path string) ([]byte, error)
	now    func() time.Time

	leads  func(path string) string // to which service the gateway leads a path; nil: not known
	behind func(ctx context.Context, service string, since time.Time) *Behind
	looks  sync.Mutex         // one look at the databases at a time
	found  map[string]*Behind // by request, for when it is told as slow

	built  func(ctx context.Context) string // the service's build now
	builds [2]build                         // the one before, and this one
	since  time.Time                        // this one was first seen; zero: it is the first
}

// build is what opening its pages took, by page.
type build struct {
	id     string
	visits map[string][]pageprobe.Visit
}

const (
	maxProblems = 200
	maxPlaces   = 5
	maxMaps     = 40
	// What a script says of a failed request comes right after the request.
	echo = 3 * time.Second
)

// NewProblems reads the scripts and their maps with get, by the path the page has them at.
func NewProblems(get func(ctx context.Context, path string) ([]byte, error)) *Problems {
	return &Problems{get: get, now: time.Now, maps: map[string]*sourceMap{}}
}

// Seen is what the tab shows.
type Seen struct {
	Pages    int       `json:"pages"`
	NoMap    bool      `json:"noMap"` // a script's source map was looked for and not found, and none was found
	Problems []Problem `json:"problems"`
	Visits   []Visits  `json:"visits"`
}

// Visits is what opening a page took, half of the times less and half more.
type Visits struct {
	Page   string           `json:"page"`
	Count  int              `json:"count"`
	Now    pageprobe.Visit  `json:"now"`
	Before *pageprobe.Visit `json:"before"` // with the build before
}

// Seen lists the problems, the latest first.
func (p *Problems) Seen() Seen {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := Seen{Pages: p.pages, NoMap: len(p.maps) > 0 && !p.mapped, Problems: make([]Problem, 0, len(p.list)), Visits: p.compare()}
	for _, x := range p.list {
		y := *x
		y.Old = x.Last.Before(p.since)
		out.Problems = append(out.Problems, y)
	}
	slices.SortStableFunc(out.Problems, func(a, b Problem) int { return b.Last.Compare(a.Last) })
	return out
}

// Clear forgets the problems.
func (p *Problems) Clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.list = nil
}

// Forget drops the maps read so far: the service runs another build.
func (p *Problems) Forget() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.maps, p.mapped = map[string]*sourceMap{}, false
}

// Add takes what a page told. One batch at a time: the lines of its errors are looked up first.
func (p *Problems) Add(ctx context.Context, b pageprobe.Batch) {
	origin, _ := url.Parse(b.Origin)
	if origin == nil {
		origin = &url.URL{}
	}
	for _, r := range b.Reports {
		count := min(max(r.Count, 1), 1_000_000)
		x := Problem{Text: r.Text, Page: b.Page}
		switch r.Kind {
		case "page":
			p.mu.Lock()
			p.pages++
			p.mu.Unlock()
			p.rebuilt(ctx)
			continue
		case "visit":
			p.visit(b.Page, r.Visit)
			continue
		case "error", "promise", "console":
			x.Kind = "code"
		case "http":
			x.Kind, x.Method, x.Status, x.MS = "http", r.Method, r.Status, r.MS
		case "load":
			x.Kind = "load"
		case "wait":
		case "repeat", "slow", "image", "freeze":
			x.Kind, x.Method, x.MS, x.Times, x.Distinct, x.Wait, x.Size, x.Natural, x.Shown = r.Kind, r.Method, r.MS, r.Times, r.Distinct, r.Wait, r.Size, r.Natural, r.Shown
		default:
			continue
		}
		x.URL = r.URL
		if rest, ok := strings.CutPrefix(r.URL, b.Origin); ok && b.Origin != "" && strings.HasPrefix(rest, "/") {
			x.URL = rest
			if p.leads != nil && r.Method != "" {
				path, _, _ := strings.Cut(rest, "?")
				x.Service = p.leads(path)
			}
		}
		if r.Kind == "wait" {
			if x.Method, x.MS = r.Method, r.MS; x.Service != "" {
				go p.ask(ctx, x)
			}
			continue
		}
		var first string
		x.Places, first = p.places(ctx, frames(r.Stack), origin)
		if len(x.Places) == 0 {
			x.Stack = r.Stack
		}
		x.key = key(x, first)
		p.add(x, count)
	}
}

func (p *Problems) add(x Problem, count int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	if x.Kind == "code" && p.echoes(x.Text, now) {
		return
	}
	if x.Kind == "slow" {
		x.Behind = p.found[request(x)]
		delete(p.found, request(x))
	}
	i := slices.IndexFunc(p.list, func(o *Problem) bool { return o.key == x.key })
	if i < 0 {
		p.next++
		x.ID, x.First = p.next, now
		if len(p.list) >= maxProblems {
			oldest := 0
			for i, o := range p.list {
				if o.Last.Before(p.list[oldest].Last) {
					oldest = i
				}
			}
			p.list = slices.Delete(p.list, oldest, oldest+1)
		}
		p.list = append(p.list, &x)
		i = len(p.list) - 1
	}
	o := p.list[i]
	o.Count += count
	// The worst one speaks for all.
	if x.MS > o.MS || x.Times > o.Times {
		o.MS, o.Text, o.Wait, o.Size, o.Times, o.Distinct = x.MS, x.Text, x.Wait, x.Size, x.Times, x.Distinct
	}
	if x.Behind != nil && (o.Behind == nil || x.Behind.MS >= o.Behind.MS) {
		o.Behind = x.Behind
	}
	o.Last, o.Page, o.Service = now, x.Page, x.Service
}

var (
	noAnswer = regexp.MustCompile(`(?i)failed to fetch|networkerror when attempting|load failed|\bnetwork error\b`)
	badCode  = regexp.MustCompile(`(?i)\bstatus code (\d{3})\b`)
)

// echoes tells an error that only repeats a failed request, which is listed with its address.
func (p *Problems) echoes(text string, now time.Time) bool {
	status := 0
	if m := badCode.FindStringSubmatch(text); m != nil {
		status, _ = strconv.Atoi(m[1])
	} else if !noAnswer.MatchString(text) {
		return false
	}
	return slices.ContainsFunc(p.list, func(o *Problem) bool {
		return o.Kind == "http" && o.Status == status && now.Sub(o.Last) < echo
	})
}

// changing is what differs between two comings of one problem: numbers and ids.
var changing = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f-]{27}\b|\b[0-9a-f]{16,}\b|\d+`)

// key is what two comings of one problem share. at is where in the code it is.
func key(x Problem, at string) string {
	same := func(s string) string { return changing.ReplaceAllString(s, "#") }
	switch x.Kind {
	case "http":
		return fmt.Sprintf("http %s %s %d", x.Method, same(x.URL), x.Status)
	case "load", "image":
		return x.Kind + " " + x.URL
	case "repeat", "slow":
		return fmt.Sprintf("%s %s %s", x.Kind, x.Method, same(x.URL))
	case "freeze":
		return "freeze " + at
	}
	return "code " + same(x.Text) + "\n" + at
}

// places are the developer's own lines of a stack, and first where its first own line, or else its
// first line, is: the same in every build when a map tells it.
func (p *Problems) places(ctx context.Context, list []frame, origin *url.URL) (out []Place, first string) {
	out = []Place{} // the page is told a list, never null
	var library []Place
	for i, f := range list {
		if i == 0 {
			first = fmt.Sprintf("%s:%d:%d", f.url.Path, f.line, f.column)
		}
		if f.url.Host != origin.Host || len(out) == maxPlaces {
			continue
		}
		m := p.mapFor(ctx, f.url.Path)
		if m == nil {
			continue
		}
		at, ok := m.find(f.line-1, f.column-1)
		switch {
		case !ok:
		case !at.Own:
			library = append(library, at)
		case len(out) == 0 || out[len(out)-1] != at:
			out = append(out, at)
		}
	}
	if len(out) == 0 {
		out = append(out, library[:min(len(library), 2)]...)
	}
	if len(out) > 0 {
		first = fmt.Sprintf("%s:%d", out[0].File, out[0].Line)
	}
	return out, first
}

// mapFor is a script's map, read once. The page's errors wait for it.
func (p *Problems) mapFor(ctx context.Context, script string) *sourceMap {
	p.mu.Lock()
	m, known := p.maps[script]
	full := len(p.maps) >= maxMaps
	p.mu.Unlock()
	if known || full || p.get == nil {
		return m
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	m, err := mapOf(script, func(path string) ([]byte, error) { return p.get(ctx, path) })
	// Not answered is no answer: it is asked again with the next error.
	if err != nil && errors.Is(err, ErrUnreachable) {
		return nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.maps[script] = m
	p.mapped = p.mapped || m != nil
	return m
}

// ErrUnreachable is get's answer when the service did not answer.
var ErrUnreachable = errors.New("no answer")
