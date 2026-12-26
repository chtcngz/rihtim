package spring

import "strings"

// Topic is a switch over the loggers of one subject.
type Topic struct {
	ID   string `json:"id"`   // sql | values | web | kafka
	Tool string `json:"tool"` // what writes them, for sql: Hibernate, p6spy…
	On   bool   `json:"on"`
	// The loggers that tell whether it is on, all of them; then the others that go with them.
	names, also []string
	level       string // the least one at which it writes
	silent      string // the one that silences it
}

const dsProxy = "net.ttddyy.dsproxy.listener.logging.SLF4JQueryLoggingListener"

// Topics are the subjects a service has loggers of.
func Topics(loggers []Logger) []Topic {
	level := map[string]string{}
	for _, l := range loggers {
		level[l.Name] = l.Level
	}
	has := func(prefix string) bool {
		for name := range level {
			if name == prefix || strings.HasPrefix(name, prefix+".") {
				return true
			}
		}
		return false
	}
	out := []Topic{}
	add := func(t Topic) {
		t.On = true
		for _, n := range t.names {
			// One not made yet has its nearest parent's level.
			t.On = t.On && rank(levelOf(level, n)) >= rank(t.level)
		}
		out = append(out, t)
	}
	jdbc := []string{"org.springframework.jdbc.core"}
	switch {
	// Its logger is there only when p6spy writes through the log: writing to a file or to the
	// console it has none, and no level would do anything.
	case level["p6spy"] != "":
		add(Topic{ID: "sql", Tool: "p6spy", names: []string{"p6spy"}, level: "INFO", silent: "OFF"})
	case level[dsProxy] != "":
		add(Topic{ID: "sql", Tool: "datasource-proxy", names: []string{dsProxy}, level: "DEBUG", silent: "INFO"})
	case has("org.hibernate"):
		add(Topic{ID: "sql", Tool: "Hibernate", names: []string{"org.hibernate.SQL"}, also: jdbc, level: "DEBUG", silent: "INFO"})
		// The name before Hibernate 6 too: one that is not there does nothing.
		add(Topic{ID: "values", Tool: "Hibernate", names: []string{"org.hibernate.orm.jdbc.bind"},
			also: []string{"org.hibernate.type.descriptor.sql.BasicBinder", "org.springframework.jdbc.core.StatementCreatorUtils"}, level: "TRACE", silent: "INFO"})
	case has("org.springframework.jdbc"):
		add(Topic{ID: "sql", Tool: "JdbcTemplate", names: jdbc, level: "DEBUG", silent: "INFO"})
		add(Topic{ID: "values", Tool: "JdbcTemplate", names: []string{"org.springframework.jdbc.core.StatementCreatorUtils"}, level: "TRACE", silent: "INFO"})
	}
	if has("org.springframework.web") {
		add(Topic{ID: "web", names: []string{"org.springframework.web"}, level: "DEBUG", silent: "INFO"})
	}
	if has("org.springframework.kafka") {
		add(Topic{ID: "kafka", names: []string{"org.springframework.kafka"}, level: "DEBUG", silent: "INFO"})
	}
	return out
}

func levelOf(level map[string]string, name string) string {
	for {
		if l := level[name]; l != "" {
			return l
		}
		at := strings.LastIndex(name, ".")
		if at < 0 {
			return level["ROOT"]
		}
		name = name[:at]
	}
}

func rank(level string) int {
	for i, l := range Levels {
		if l == level {
			return i
		}
	}
	return 0
}
