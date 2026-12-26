package perf

import (
	"maps"
	"net/url"
	"slices"
	"strings"
)

// Account is what the query statistics are kept by; they do not know who connected.
type Account struct{ User, Database string }

// Owners is who was seen to use which account of a server.
type Owners map[Account]map[string]string // name: Kind

// See adds what an Activity shows.
func (o Owners) See(a Activity, who Who) {
	for _, r := range a.Rows {
		if r.User == "" || r.DB == "" {
			continue
		}
		p := who.of(r.Addr)
		if len(p.Uses) == 0 {
			o.Add(Account{r.User, r.DB}, p.Name, p.Kind)
			continue
		}
		for _, name := range p.Uses {
			kind := Service
			if name == "" {
				kind = Host
			}
			o.Add(Account{r.User, r.DB}, name, kind)
		}
	}
}

func (o Owners) Add(a Account, name, kind string) {
	if o[a] == nil {
		o[a] = map[string]string{}
	}
	o[a][name] = kind
}

// Split tells whether a service's queries can be told from the others'.
type Split struct {
	Exact bool     `json:"exact"`
	By    string   `json:"by"`   // user | database: what is its own
	With  []string `json:"with"` // who uses its account too
	Also  []string `json:"also"` // tools that do: what was asked through them is in the list as well
	// Its accounts.
	Accounts []Account `json:"-"`
}

func (o Owners) Of(service string) Split {
	s := Split{With: []string{}, Also: []string{}}
	own := map[string]bool{}
	for a, users := range o {
		if users[service] != Service {
			continue
		}
		s.Accounts = append(s.Accounts, a)
		own[a.User] = true
		for name, kind := range users {
			switch {
			case name == service:
			case kind == Tool:
				s.Also = append(s.Also, name)
			default:
				s.With = append(s.With, name)
			}
		}
	}
	slices.Sort(s.With)
	slices.Sort(s.Also)
	s.With, s.Also = slices.Compact(s.With), slices.Compact(s.Also)
	slices.SortFunc(s.Accounts, func(a, b Account) int {
		return strings.Compare(a.User+"\n"+a.Database, b.User+"\n"+b.Database)
	})
	if s.Exact = len(s.Accounts) > 0 && len(s.With) == 0; s.Exact {
		s.By = "user"
		for a, users := range o {
			for name, kind := range users {
				if own[a.User] && name != service && kind != Tool {
					s.By = "database"
				}
			}
		}
	}
	return s
}

// Name is the one service that uses an account, "" where there are more or none.
func (o Owners) Name(a Account) string {
	name := ""
	for n, kind := range o[a] {
		if kind == Tool {
			continue
		}
		if kind != Service || name != "" {
			return ""
		}
		name = n
	}
	return name
}

// Clone is a copy to add to.
func (o Owners) Clone() Owners {
	out := Owners{}
	for a, users := range o {
		out[a] = maps.Clone(users)
	}
	return out
}

// UserIn is the database user a service's setting names, "" where it names none.
func UserIn(key, value string) string {
	if _, rest, ok := strings.Cut(value, "://"); ok {
		rest, query, _ := strings.Cut(rest, "?")
		if i := strings.LastIndexByte(rest, '@'); i >= 0 {
			user, _, _ := strings.Cut(rest[:i], ":")
			if u, err := url.PathUnescape(user); err == nil {
				user = u
			}
			return user
		}
		// jdbc:postgresql://db/shop?user=shop
		q, _ := url.ParseQuery(query)
		return q.Get("user")
	}
	// host=db user=shop
	for _, f := range strings.FieldsFunc(value, func(r rune) bool { return r == ' ' || r == ';' }) {
		if k, v, ok := strings.Cut(f, "="); ok && strings.EqualFold(strings.TrimSpace(k), "user") {
			return strings.Trim(v, "'")
		}
	}
	if key = strings.ToUpper(key); strings.HasSuffix(key, "USER") || strings.HasSuffix(key, "USERNAME") || strings.HasSuffix(key, "USER_NAME") {
		return value
	}
	return ""
}
