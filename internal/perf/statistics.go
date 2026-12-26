package perf

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
)

// Setup is what turning the query statistics on or off depends on.
type Setup struct {
	Lib       string
	Source    string // where the server took shared_preload_libraries from
	Super     bool
	Available bool // the image brings the library: without it the server would not start again
	Auto      *string
	File      *string
	Ours      bool // the extension was added from here
}

// addedBy marks the extension as one that turning the statistics off may take away again.
const addedBy = "added by Rıhtım"

const setupSQL = `select ` + ours + ` json_build_object(
 'Lib', (select setting from pg_settings where name = 'shared_preload_libraries'),
 'Source', (select source from pg_settings where name = 'shared_preload_libraries'),
 'Super', current_setting('is_superuser') = 'on',
 'Available', exists (select from pg_available_extensions where name = 'pg_stat_statements'),
 'Auto', (select setting from pg_file_settings where name = 'shared_preload_libraries' and sourcefile like '%postgresql.auto.conf' order by seqno desc limit 1),
 'File', (select setting from pg_file_settings where name = 'shared_preload_libraries' and sourcefile not like '%postgresql.auto.conf' order by seqno desc limit 1),
 'Ours', exists (select from pg_extension e join pg_description d on d.objoid = e.oid and d.classoid = 'pg_extension'::regclass
  where extname = 'pg_stat_statements' and description = '` + addedBy + `'))`

// ReadSetup asks for what Changes needs.
func ReadSetup(ctx context.Context, exec Exec, l Login) (Setup, error) {
	var s Setup
	err := l.ask(ctx, exec, setupSQL, &s)
	return s, err
}

// Switch is how the statistics are turned on or off: Before the restart, then After it.
type Switch struct {
	Before, After []string
	Restart       bool
}

func list(libs []string) string {
	out := make([]string, len(libs))
	for i, l := range libs {
		out[i] = "'" + strings.ReplaceAll(l, "'", "''") + "'"
	}
	return strings.Join(out, ", ")
}

// clearSums forgets what was counted. The server writes it into its data folder as it stops, and would
// count on from there once the statistics are on again.
const clearSums = `do $$ declare place text; begin
 select quote_ident(nspname) into place from pg_extension e join pg_namespace n on n.oid = e.extnamespace where extname = 'pg_stat_statements';
 if place is not null and current_setting('shared_preload_libraries') like '%pg_stat_statements%' then execute 'select ' || place || '.pg_stat_statements_reset()'; end if; end $$`

const setLibraries = "alter system set shared_preload_libraries = "

// On is how the statistics are turned on, beside the libraries the server loads already.
func (s Setup) On() (Switch, error) {
	create := []string{`do $$ begin if not exists (select from pg_extension where extname = 'pg_stat_statements') then
 create extension pg_stat_statements; comment on extension pg_stat_statements is '` + addedBy + `'; end if; end $$`}
	switch {
	case !s.Super:
		return Switch{}, errors.New("the login found for this PostgreSQL may not change its settings")
	case !s.Available:
		return Switch{}, errors.New("this PostgreSQL image does not bring pg_stat_statements")
	case hasLibrary(s.Lib):
		return Switch{After: create}, nil
	case s.Source == "command line":
		return Switch{}, errors.New("shared_preload_libraries is given in the service's command: add pg_stat_statements there")
	}
	return Switch{Before: []string{setLibraries + list(append(libraries(s.Lib), extension))}, After: create, Restart: true}, nil
}

// CanTurnOff: the library is loaded by our setting alone, not by the project's own.
func (s Setup) CanTurnOff() bool {
	return s.Super && s.Source != "command line" && s.Auto != nil && hasLibrary(*s.Auto) && !(s.File != nil && hasLibrary(*s.File))
}

// Off takes back what On did, and leaves an extension the project made itself.
func (s Setup) Off() (Switch, error) {
	if !s.CanTurnOff() {
		return Switch{}, errors.New("the statistics are turned on by the project's own settings: turn them off there")
	}
	var out Switch
	if s.Ours {
		out.Before = append(out.Before, clearSums, "drop extension if exists pg_stat_statements")
	}
	rest := slices.DeleteFunc(libraries(*s.Auto), func(l string) bool { return hasLibrary(l) })
	file := []string{}
	if s.File != nil {
		file = libraries(*s.File)
	}
	if slices.Equal(rest, file) || len(rest) == 0 {
		out.Before = append(out.Before, "alter system reset shared_preload_libraries")
	} else {
		out.Before = append(out.Before, setLibraries+list(rest))
	}
	out.Restart = true
	return out, nil
}

// Apply runs one side of a Switch. ALTER SYSTEM takes no transaction, so each goes on its own.
func Apply(ctx context.Context, exec Exec, l Login, sql []string) error {
	for _, q := range sql {
		if err := l.change(ctx, exec, q); err != nil {
			return err
		}
	}
	return nil
}

// Ready waits until the server answers.
func Ready(ctx context.Context, exec Exec, l Login) error {
	for {
		a, err := Read(ctx, exec, l)
		if err == nil && a.Max > 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			if err == nil {
				err = ctx.Err()
			}
			return err
		case <-time.After(500 * time.Millisecond):
		}
	}
}
