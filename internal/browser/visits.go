package browser

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/pageprobe"
)

const (
	maxFound  = 100
	maxPages  = 30
	maxVisits = 50
)

// request is what the comings of one request share.
func request(x Problem) string { return x.Method + " " + changing.ReplaceAllString(x.URL, "#") }

// ask looks at what the service that is waited for does on the databases.
func (p *Problems) ask(ctx context.Context, x Problem) {
	if p.behind == nil || !p.looks.TryLock() {
		return
	}
	defer p.looks.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b := p.behind(ctx, x.Service, time.Now().Add(-time.Duration(x.MS)*time.Millisecond))
	if b == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := request(x)
	// The answer may have been told by now.
	for _, o := range p.list {
		if o.Kind == "slow" && request(*o) == key && p.now().Sub(o.Last) < 5*time.Second && (o.Behind == nil || b.MS > o.Behind.MS) {
			o.Behind = b
			return
		}
	}
	if old := p.found[key]; old != nil && old.MS > b.MS {
		return
	}
	if p.found == nil || len(p.found) >= maxFound {
		p.found = map[string]*Behind{}
	}
	p.found[key] = b
}

// rebuilt sees, as a page is opened, whether the service runs another build than before.
func (p *Problems) rebuilt(ctx context.Context) {
	if p.built == nil {
		return
	}
	id := p.built(ctx)
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := &p.builds[1]
	switch now.id {
	case id:
	case "":
		now.id = id
	default:
		if len(now.visits) > 0 {
			p.builds[0] = *now
		}
		p.builds[1] = build{id: id}
		p.since = p.now()
		p.maps, p.mapped = map[string]*sourceMap{}, false
	}
}

func (p *Problems) visit(page string, v *pageprobe.Visit) {
	if v == nil || v.Shown <= 0 || v.Load < 0 || v.Requests < 0 || v.Size < 0 || v.Frozen < 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	b := &p.builds[1]
	if b.visits == nil {
		b.visits = map[string][]pageprobe.Visit{}
	}
	page = changing.ReplaceAllString(page, "#")
	if len(b.visits[page]) == 0 && len(b.visits) >= maxPages {
		return
	}
	b.visits[page] = append(b.visits[page], *v)
	if n := len(b.visits[page]); n > maxVisits {
		b.visits[page] = b.visits[page][n-maxVisits:]
	}
}

// compare has the pages opened since the last build. p.mu is held.
func (p *Problems) compare() []Visits {
	out := []Visits{}
	for page, l := range p.builds[1].visits {
		v := Visits{Page: page, Count: len(l), Now: middle(l)}
		if before := p.builds[0].visits[page]; len(before) > 0 {
			m := middle(before)
			v.Before = &m
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b Visits) int { return strings.Compare(a.Page, b.Page) })
	return out
}

func middle(l []pageprobe.Visit) pageprobe.Visit {
	of := func(get func(pageprobe.Visit) int) int {
		n := make([]int, len(l))
		for i, v := range l {
			n[i] = get(v)
		}
		slices.Sort(n)
		return n[len(n)/2]
	}
	return pageprobe.Visit{
		Shown:    of(func(v pageprobe.Visit) int { return v.Shown }),
		Load:     of(func(v pageprobe.Visit) int { return v.Load }),
		Requests: of(func(v pageprobe.Visit) int { return v.Requests }),
		Size:     of(func(v pageprobe.Visit) int { return v.Size }),
		Frozen:   of(func(v pageprobe.Visit) int { return v.Frozen }),
	}
}
