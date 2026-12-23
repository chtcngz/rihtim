package natsstudio

import (
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nats-io/nats.go"
	js "github.com/nats-io/nats.go/jetstream"
)

// Row is one record as the panel lists it. Numbers are decimal text, and the
// body is a preview: Cut and Binary say when it is not the whole content.
type Row struct {
	Seq       string `json:"seq,omitempty"`
	Subject   string `json:"subject"`
	Time      string `json:"time"`
	Operation string `json:"operation,omitempty"`
	Headers   string `json:"headers,omitempty"`
	// Why the headers above are not all of them: "cut" or "binary".
	HeaderNote string `json:"headerNote,omitempty"`
	Body       string `json:"body"`
	Size       string `json:"size"`
	Binary     bool   `json:"binary,omitempty"`
	Cut        bool   `json:"cut,omitempty"`
}

// Fact is one value of the server's answer, unchanged and under its own name.
type Fact struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Cut   bool   `json:"cut,omitempty"`
}

const listedBody = 1000

func (r *Row) fill(data []byte, max int) {
	r.Size = strconv.Itoa(len(data))
	text := textOf(data)
	if text == nil {
		r.Binary = true
		return
	}
	r.Body, r.Cut = beginning(*text, max)
}

func (r *Row) head(lines string) {
	var cut bool
	if !utf8.ValidString(lines) {
		r.HeaderNote = "binary"
	} else if r.Headers, cut = beginning(lines, listedBody); cut {
		r.HeaderNote = "cut"
	}
}

func headerLines(h nats.Header) string {
	var lines []string
	for _, k := range slices.Sorted(maps.Keys(h)) {
		for _, v := range h[k] {
			lines = append(lines, k+": "+v)
		}
	}
	return strings.Join(lines, "\r\n")
}

func beginning(text string, max int) (string, bool) {
	if len(text) <= max {
		return text, false
	}
	n := 0
	for i := range text {
		if n == max {
			return strings.Clone(text[:i]), true
		}
		n++
	}
	return text, false
}

func (m stored) row(max int) Row {
	r := Row{Seq: strconv.FormatUint(m.Seq, 10), Subject: m.Subject, Time: m.Time.UTC().Format(time.RFC3339Nano), Operation: m.Operation}
	if h := m.HeaderText; h != nil {
		_, lines, _ := strings.Cut(*h, "\r\n")
		r.head(strings.TrimSuffix(lines, "\r\n\r\n"))
	} else if len(m.Headers) > 0 {
		r.HeaderNote = "binary"
	}
	r.fill(m.Data, max)
	return r
}

func objectRow(info *js.ObjectInfo, data []byte) Row {
	r := Row{Subject: info.Name, Time: info.ModTime.UTC().Format(time.RFC3339Nano)}
	r.fill(data, maxShown)
	if info.Deleted {
		r.Operation = "DEL"
	}
	return r
}

var streamFacts = []string{"config.subjects", "state.messages", "state.bytes", "state.first_seq", "state.last_seq", "state.consumer_count",
	"config.storage", "config.retention", "config.num_replicas", "cluster.leader", "config.max_msgs", "config.max_bytes", "config.max_age", "config.description"}
var consumerFacts = []string{"num_pending", "num_ack_pending", "num_redelivered", "num_waiting", "delivered.stream_seq", "delivered.consumer_seq",
	"ack_floor.stream_seq", "ack_floor.consumer_seq", "paused", "config.filter_subject", "config.ack_policy", "config.max_ack_pending", "config.ack_wait", "cluster.leader", "config.description"}

// facts reads the listed values without converting any number. A value the
// server did not send is left out, never shown as zero.
func facts(data json.RawMessage, keys []string) []Fact {
	var list []Fact
	for _, key := range keys {
		at := data
		for _, part := range strings.Split(key, ".") {
			var fields map[string]json.RawMessage
			if json.Unmarshal(at, &fields) != nil {
				at = nil
				break
			}
			at = fields[part]
		}
		if len(at) == 0 {
			continue
		}
		value := string(at)
		var text string
		var many []string
		if json.Unmarshal(at, &text) == nil {
			value = text
		} else if json.Unmarshal(at, &many) == nil {
			value = strings.Join(many, ", ")
		}
		if value != "" && value != "null" {
			value, cut := beginning(value, listedBody)
			list = append(list, Fact{Key: key, Value: value, Cut: cut})
		}
	}
	return list
}
