package desktop

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// WSL is what .wslconfig gives WSL 2's machine, which Docker's engine shares with every Linux
// distribution of the computer; empty is WSL's own default.
type WSL struct {
	Processors string `json:"processors"` // all of them by default
	Memory     string `json:"memory"`     // half of the computer's by default
	Swap       string `json:"swap"`       // a quarter of the memory by default; 0 is none
}

var sizeRe = regexp.MustCompile(`(?i)^(\d+)\s*(GB|MB)?$`)

// size writes a size as .wslconfig has it: 8, 8GB and 8192MB are read.
func size(what, s string, zero bool) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" || (zero && s == "0") {
		return s, nil
	}
	m := sizeRe.FindStringSubmatch(s)
	if m == nil {
		return "", fmt.Errorf("%s: a size, such as 8GB", what)
	}
	n, err := strconv.Atoi(m[1])
	unit := strings.ToUpper(m[2])
	if unit == "" {
		unit = "GB"
	}
	if err == nil && n == 0 && zero {
		return "0", nil
	}
	if err != nil || n == 0 || (unit == "MB" && n < 1024 && !zero) {
		return "", fmt.Errorf("%s: at least 1GB", what)
	}
	return strconv.Itoa(n) + unit, nil
}

func megabytes(s string) int {
	m := sizeRe.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	if !strings.EqualFold(m[2], "MB") {
		n *= 1024
	}
	return n
}

// clean checks the values against the computer (0: not known).
func (w WSL) clean(threads, memoryMB int) (WSL, error) {
	w.Processors = strings.TrimSpace(w.Processors)
	if w.Processors != "" {
		n, err := strconv.Atoi(w.Processors)
		if err != nil || n < 1 {
			return w, errors.New("Processors: a number, 1 or more")
		}
		if threads > 0 && n > threads {
			return w, fmt.Errorf("Processors: the computer has %d", threads)
		}
	}
	var err error
	if w.Memory, err = size("Memory", w.Memory, false); err != nil {
		return w, err
	}
	if memoryMB > 0 && megabytes(w.Memory) > memoryMB {
		return w, fmt.Errorf("Memory: the computer has %d GB", memoryMB/1024)
	}
	w.Swap, err = size("Swap", w.Swap, true)
	return w, err
}

func parseWSL(text string) WSL {
	var w WSL
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(strings.Trim(line, "[] \t"))
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || section != "wsl2" {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.ToLower(strings.TrimSpace(k)) {
		case "processors":
			w.Processors = v
		case "memory":
			w.Memory = v
		case "swap":
			w.Swap = v
		}
	}
	return w
}

// editWSL puts the values in .wslconfig's [wsl2] section; the rest of the file stays as it is.
func editWSL(text string, w WSL) string {
	nl := "\n"
	if strings.Contains(text, "\r\n") {
		nl = "\r\n"
	}
	values := map[string]string{"processors": w.Processors, "memory": w.Memory, "swap": w.Swap}
	order := []string{"processors", "memory", "swap"}
	var out []string
	at, section := -1, ""
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	for _, line := range lines {
		t := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if strings.HasPrefix(t, "[") {
			section = strings.ToLower(strings.Trim(t, "[] \t"))
			out = append(out, line)
			if section == "wsl2" && at < 0 {
				at = len(out)
			}
			continue
		}
		if k, _, ok := strings.Cut(t, "="); ok && section == "wsl2" {
			k = strings.ToLower(strings.TrimSpace(k))
			if v, ours := values[k]; ours {
				if v != "" {
					out = append(out, k+"="+v)
					values[k] = ""
				}
				continue
			}
		}
		out = append(out, line)
	}
	var add []string
	for _, k := range order {
		if values[k] != "" {
			add = append(add, k+"="+values[k])
		}
	}
	if len(add) > 0 {
		if at < 0 {
			for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
				out = out[:len(out)-1]
			}
			if len(out) > 0 {
				out = append(out, "")
			}
			out = append(out, "[wsl2]")
			at = len(out)
			add = append(add, "")
		}
		out = append(out[:at], append(add, out[at:]...)...)
	}
	return strings.Join(out, nl)
}
