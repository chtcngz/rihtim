package spring

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// The settings a program has in its application.yml or .properties, for a service whose Actuator does not
// tell them. What a config server or spring.config.location gives is not seen.

// readFile gives a file by its name, nil when it is not there. The later ones of a list outrank the
// earlier, but a profile's file outranks all without one in the same group (the program's own, then the
// ones beside it), as in Spring Boot.
type readFile func(name string) []byte

var fileKinds = []string{".yaml", ".yml", ".properties"} // the last outranks the others

const (
	appFileMax = 1 << 20
	profileKey = "spring.profiles.active"
)

var indexed = regexp.MustCompile(`(?:\[\d+\])+$`)

// listOf is a setting's name without its place in a list.
func listOf(key string) string { return indexed.ReplaceAllString(key, "") }

// canonical is one name for all the ways Spring lets a setting be written.
func canonical(key string) string {
	return strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(key))
}

// put adds a source over what is there. A list takes the place of the whole list below it.
func put(all, over map[string]string) {
	given := map[string]bool{}
	for k := range over {
		given[canonical(listOf(k))] = true
	}
	for k := range all {
		if given[canonical(listOf(k))] {
			delete(all, k)
		}
	}
	for k, v := range over {
		all[k] = v
	}
}

func projectSettings(groups [][]readFile, command []string, env map[string]string) map[string]string {
	active := givenProfiles(command, env)
	all := map[string]string{}
	load := func(groups [][]readFile, name string) {
		for _, group := range groups {
			for _, read := range group {
				for _, kind := range fileKinds {
					for _, doc := range documents(read(name+kind), kind) {
						if on := conditionOf(doc); on == "" || profileOn(on, active) {
							put(all, doc)
						}
					}
				}
			}
		}
	}
	load(groups, "application")
	if len(active) == 0 {
		active = listIn(all, profileKey, env)
	}
	if len(active) == 0 {
		active = []string{"default"}
	}
	for i := 0; i < len(active) && len(active) < 50; i++ { // a group's profiles come after it
		for _, p := range listIn(all, "spring.profiles.group."+active[i], env) {
			if !slices.Contains(active, p) {
				active = append(active, p)
			}
		}
	}
	// Again: now the documents of these profiles count too.
	clear(all)
	for _, group := range groups {
		load([][]readFile{group}, "application")
		for _, p := range active {
			load([][]readFile{group}, "application-"+p)
		}
	}
	for k, v := range all {
		all[k] = filled(v, all, env, 0)
	}
	byVariables(all, env)
	return all
}

func givenProfiles(command []string, env map[string]string) []string {
	found := env["SPRING_PROFILES_ACTIVE"]
	for _, prefix := range []string{"-D" + profileKey + "=", "--" + profileKey + "="} { // the second outranks
		for _, a := range words(command) {
			if v, ok := strings.CutPrefix(a, prefix); ok {
				found = v
			}
		}
	}
	return split(found)
}

func split(list string) []string {
	var out []string
	for _, p := range strings.Split(list, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// listIn reads a list, written with commas or one by one.
func listIn(all map[string]string, key string, env map[string]string) []string {
	if v, ok := all[key]; ok {
		return split(filled(v, all, env, 0))
	}
	var out []string
	for i := 0; ; i++ {
		v, ok := all[fmt.Sprintf("%s[%d]", key, i)]
		if !ok {
			return out
		}
		out = append(out, split(filled(v, all, env, 0))...)
	}
}

func conditionOf(doc map[string]string) string {
	for _, k := range []string{"spring.config.activate.on-profile", "spring.profiles"} { // the second before 2.4
		if list := listIn(doc, k, nil); len(list) > 0 {
			return strings.Join(list, ",")
		}
	}
	return ""
}

// profileOn reads "a, b" (either), "a | b", "a & b" and "!a".
func profileOn(condition string, active []string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(condition, func(r rune) bool { return r == ',' || r == '|' }), func(all string) bool {
		return !slices.ContainsFunc(strings.Split(all, "&"), func(one string) bool {
			name, not := strings.CutPrefix(strings.Trim(one, " ()"), "!")
			return slices.Contains(active, strings.TrimSpace(name)) == not
		})
	})
}

func documents(data []byte, kind string) []map[string]string {
	var out []map[string]string
	if kind == ".properties" {
		return properties(string(data))
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	for {
		var doc map[string]any
		if err := d.Decode(&doc); err != nil {
			return out // its end, or one that is not readable
		}
		flat := map[string]string{}
		flatten("", doc, flat)
		out = append(out, flat)
	}
}

func properties(text string) []map[string]string {
	out := []map[string]string{{}}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "#---" || line == "!---" {
			out = append(out, map[string]string{})
			continue
		}
		if line == "" || line[0] == '#' || line[0] == '!' {
			continue
		}
		for strings.HasSuffix(line, `\`) && i+1 < len(lines) {
			i++
			line = strings.TrimSuffix(line, `\`) + strings.TrimSpace(lines[i])
		}
		at := strings.IndexAny(line, "=: \t")
		if at < 0 {
			at = len(line)
		}
		value := strings.TrimLeft(line[at:], " \t")
		if value != "" && (value[0] == '=' || value[0] == ':') {
			value = strings.TrimSpace(value[1:])
		}
		out[len(out)-1][line[:at]] = value
	}
	return out
}

var placeholder = regexp.MustCompile(`\$\{([^${}:]+)(?::([^${}]*))?\}`)

// filled puts the values in the places of ${NAME} and ${NAME:default}; one nobody gives stays as written.
func filled(v string, all, env map[string]string, deep int) string {
	if deep > 8 || !strings.Contains(v, "${") {
		return v
	}
	next := placeholder.ReplaceAllStringFunc(v, func(whole string) string {
		m := placeholder.FindStringSubmatch(whole)
		if x, ok := env[m[1]]; ok {
			return x
		}
		if x, ok := env[variableOf(m[1])]; ok {
			return x
		}
		if x, ok := all[m[1]]; ok && x != v {
			return x
		}
		if strings.Contains(whole, ":") {
			return m[2]
		}
		return whole
	})
	if next == v {
		return v
	}
	return filled(next, all, env, deep+1)
}

// variableOf is the name of the variable that sets a setting.
func variableOf(key string) string {
	return strings.ToUpper(strings.NewReplacer("-", "", ".", "_", "[", "_", "]", "").Replace(key))
}

// byVariables gives what the container's variables say over the files.
func byVariables(all, env map[string]string) {
	names := map[string]string{} // the variable, by the list it is for
	for k := range all {
		names[listOf(k)] = variableOf(listOf(k))
	}
	for key, name := range names {
		over := map[string]string{}
		if v, ok := env[name]; ok {
			over[key] = v
		} else {
			for i := 0; ; i++ {
				v, ok := env[indexVariable(env, name, i)]
				if !ok {
					break
				}
				over[key+"["+strconv.Itoa(i)+"]"] = v
			}
		}
		if len(over) > 0 {
			put(all, over)
		}
	}
}

// indexVariable: a list's variables are A_0 or A_0_.
func indexVariable(env map[string]string, name string, i int) string {
	short := name + "_" + strconv.Itoa(i)
	if _, ok := env[short+"_"]; ok {
		return short + "_"
	}
	return short
}

// inFolder reads from a folder of the container, and from config below it.
func inFolder(files programFiles, dir string) []readFile {
	read := func(dir string) readFile {
		return func(name string) []byte {
			b, _ := files.Read(path.Join(dir, name), appFileMax)
			return b
		}
	}
	return []readFile{read(dir), read(path.Join(dir, "config"))}
}

// inMap reads from files found before, by their path below the program's classes.
func inMap(found map[string][]byte) []readFile {
	return []readFile{func(n string) []byte { return found[n] }, func(n string) []byte { return found["config/"+n] }}
}

var appFile = regexp.MustCompile(`^(?:(?:BOOT|WEB)-INF/classes/)?((?:config/)?application(?:-[^/]+)?\.(?:ya?ml|properties))$`)

func zippedAppFiles(z *zip.Reader) map[string][]byte {
	out := map[string][]byte{}
	for _, e := range z.File {
		if m := appFile.FindStringSubmatch(e.Name); m != nil {
			if r, err := e.Open(); err == nil {
				out[m[1]], _ = io.ReadAll(io.LimitReader(r, appFileMax))
				r.Close()
			}
		}
	}
	return out
}

// jarPicker takes the application files out of a jar that goes by, without keeping the jar.
type jarPicker struct {
	found map[string][]byte
	rest  []byte
}

var localHeader = []byte("PK\x03\x04")

func (j *jarPicker) Write(p []byte) (int, error) {
	j.rest = append(j.rest, p...)
	j.pick(false)
	return len(p), nil
}

func (j *jarPicker) pick(end bool) {
	const head = 30
	data := j.rest
	for {
		at := bytes.Index(data, localHeader)
		if at < 0 {
			data = data[max(0, len(data)-len(localHeader)+1):]
			break
		}
		data = data[at:]
		if len(data) < head {
			break
		}
		name, extra := int(binary.LittleEndian.Uint16(data[26:])), int(binary.LittleEndian.Uint16(data[28:]))
		if len(data) < head+name {
			break
		}
		m := appFile.FindSubmatch(data[head : head+name])
		if m == nil || !bytes.Contains(m[0], []byte("-INF/")) {
			data = data[len(localHeader):]
			continue
		}
		// Its size may stand only after it; compressed data tells its own end.
		size := int(binary.LittleEndian.Uint32(data[18:]))
		if size == 0 || size > appFileMax {
			size = appFileMax
		}
		from := head + name + extra
		if len(data) < from+size && !end {
			break
		}
		body := data[min(from, len(data)):min(from+size, len(data))]
		switch binary.LittleEndian.Uint16(data[8:]) {
		case 0:
			j.found[string(m[1])] = slices.Clone(body)
		case 8:
			if b, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(body)), appFileMax)); err == nil {
				j.found[string(m[1])] = b
			}
		}
		data = data[len(localHeader):]
	}
	j.rest = slices.Clone(data)
}
