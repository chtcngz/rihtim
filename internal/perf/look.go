package perf

import (
	"cmp"
	"net/netip"
	"slices"
)

// Kinds of a Peer.
const (
	Service = "service" // one of the workspace's
	Pool    = "pool"    // a connection pooler that several services use
	Tool    = "tool"    // datacc, or a psql in the server's own container
	Host    = "host"    // a program outside Docker
	Other   = "other"   // a container of something else
)

// Peer is who opened a connection.
type Peer struct {
	Name string   `json:"name"`
	Kind string   `json:"kind"`
	IDE  bool     `json:"ide,omitempty"`
	Via  string   `json:"via,omitempty"`  // the pooler it comes through
	Uses []string `json:"uses,omitempty"` // Pool, Host: who may be behind it
}

// Who tells whose an address is.
type Who struct {
	Addr map[string]Peer
	Self Peer // no address, or its loopback: from inside the server's container
	Host Peer // an address of no container
}

// Address writes an IP one way: ::ffff:172.18.0.4 is 172.18.0.4.
func Address(s string) string {
	a, err := netip.ParseAddr(s)
	if err != nil {
		return s
	}
	return a.Unmap().WithZone("").String()
}

func (w Who) of(addr string) Peer {
	if addr = Address(addr); addr == "" || addr == "127.0.0.1" || addr == "::1" {
		return w.Self
	}
	if p, ok := w.Addr[addr]; ok {
		return p
	}
	return w.Host
}

// Unknown tells whether some connection comes from no container.
func (w Who) Unknown(a Activity) bool {
	return slices.ContainsFunc(a.Rows, func(r row) bool { return w.of(r.Addr).Kind == Host })
}

// States of an Op.
const (
	Running = "running"
	Waiting = "waiting" // for a lock
	Open    = "open"    // between two queries of a transaction
	Left    = "left"    // its transaction stays open, and nothing runs in it
)

// Op is a connection that runs something or holds a transaction open.
type Op struct {
	PID     int    `json:"pid"`
	Who     string `json:"who"`
	State   string `json:"state"`
	MS      int64  `json:"ms"`      // the transaction's age
	QueryMS int64  `json:"queryMs"` // its query's
	DB      string `json:"db"`
	User    string `json:"user"`
	App     string `json:"app"`
	Addr    string `json:"addr"`
	Query   string `json:"query"`
	Cut     bool   `json:"cut"` // the server keeps only the start of a query this long
	By      []int  `json:"by"`  // whom it waits for
}

type Group struct {
	Peer
	Total   int `json:"total"`
	Active  int `json:"active"`
	Idle    int `json:"idle"`
	Tx      int `json:"tx"`      // transactions with nothing running
	Left    int `json:"left"`    // of them, left open
	Longest int `json:"longest"` // the PID of its longest Op, 0 for none
}

// Alert is the one thing to look at.
type Alert struct {
	Kind  string `json:"kind"` // blocked | full | left
	Who   string `json:"who"`
	Other string `json:"other"` // blocked: who waits
	PID   int    `json:"pid"`
	MS    int64  `json:"ms"`
	State string `json:"state"`
	Count int    `json:"count"` // full: of Who's connections, those idle
}

// View is a server's Activity with each connection given to who opened it.
type View struct {
	Total  int     `json:"total"`
	Max    int     `json:"max"`
	Groups []Group `json:"groups"`
	Ops    []Op    `json:"ops"`
	Alert  *Alert  `json:"alert"`
}

const (
	leftAfter  = 5_000  // a transaction with nothing running this long is not between two queries
	leftAlert  = 60_000 // told on its own
	waitAlert  = 3_000
	fullPart   = 80 // of 100
	shownOps   = 200
	shownQuery = 20_000
)

// Look puts an Activity together. values: the queries keep their values.
func Look(a Activity, who Who, values bool) View {
	v := View{Total: len(a.Rows), Max: a.Max, Groups: []Group{}, Ops: []Op{}}
	at := map[string]int{}
	longest := map[string]int64{}
	for _, r := range a.Rows {
		p := who.of(r.Addr)
		key := p.Kind + "\n" + p.Name + "\n" + p.Via
		i, ok := at[key]
		if !ok {
			i = len(v.Groups)
			at[key] = i
			v.Groups = append(v.Groups, Group{Peer: p})
		}
		g := &v.Groups[i]
		g.Total++
		op := Op{PID: r.PID, Who: p.Name, MS: max(r.Tx, 0), QueryMS: max(r.Query, 0), DB: r.DB, User: r.User, App: r.App, Addr: Address(r.Addr), By: r.By}
		if op.By == nil {
			op.By = []int{}
		}
		switch r.State {
		case "active", "fastpath function call":
			g.Active++
			op.State = Running
			if r.Waits {
				op.State = Waiting
			}
			op.MS = max(op.MS, op.QueryMS)
		case "idle in transaction", "idle in transaction (aborted)":
			g.Tx++
			op.State = Open
			if r.Since >= leftAfter {
				op.State = Left
				g.Left++
			}
		default:
			g.Idle++
			continue
		}
		op.Cut = a.Size > 0 && len(r.Text) >= a.Size-4 // whole characters only, so it may be a little shorter
		text := r.Text
		if len(text) > shownQuery {
			text, op.Cut = text[:shownQuery], true
		}
		if op.Query = text; !values {
			op.Query = Mask(text)
		}
		if g.Longest == 0 || op.MS > longest[key] {
			g.Longest, longest[key] = op.PID, op.MS
		}
		v.Ops = append(v.Ops, op)
	}
	slices.SortFunc(v.Ops, func(a, b Op) int { return cmp.Or(cmp.Compare(b.MS, a.MS), cmp.Compare(a.PID, b.PID)) })
	slices.SortFunc(v.Groups, func(a, b Group) int {
		return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.Name, b.Name), cmp.Compare(a.Via, b.Via))
	})
	v.Alert = v.alert()
	if len(v.Ops) > shownOps {
		v.Ops = v.Ops[:shownOps]
	}
	return v
}

func (v View) alert() *Alert {
	ops := make(map[int]Op, len(v.Ops))
	for _, o := range v.Ops {
		ops[o.PID] = o
	}
	var wait *Op
	for i, o := range v.Ops {
		if o.State == Waiting && o.QueryMS >= waitAlert && (wait == nil || o.QueryMS > wait.QueryMS) {
			wait = &v.Ops[i]
		}
	}
	if wait != nil {
		if root, ok := holder(ops, *wait); ok {
			return &Alert{Kind: "blocked", Who: root.Who, Other: wait.Who, PID: root.PID, MS: root.MS, State: root.State}
		}
	}
	if v.Max > 0 && v.Total*100 >= v.Max*fullPart {
		g := v.Groups[0]
		return &Alert{Kind: "full", Who: g.Name, Count: g.Idle}
	}
	for _, o := range v.Ops {
		if o.State == Left && o.MS >= leftAlert {
			return &Alert{Kind: "left", Who: o.Who, PID: o.PID, MS: o.MS, State: o.State}
		}
	}
	return nil
}

// holder is whom a waiting one waits for in the end: the one it waits for may wait too.
func holder(ops map[int]Op, o Op) (Op, bool) {
	seen := map[int]bool{o.PID: true}
	for {
		var next *Op
		for _, pid := range o.By {
			if b, ok := ops[pid]; ok && !seen[pid] {
				next = &b
				break
			}
		}
		if next == nil {
			return o, len(seen) > 1
		}
		seen[next.PID] = true
		if o = *next; len(o.By) == 0 {
			return o, true
		}
	}
}
