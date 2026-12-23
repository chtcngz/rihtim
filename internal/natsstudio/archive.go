package natsstudio

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/nats-io/nats.go"
	js "github.com/nats-io/nats.go/jetstream"
)

// Only native file dialogs supply paths. Never accept a path in a webview command.
func (m *Manager) RunFile(id string, c Command, path string) (Result, error) {
	if c.Op != "snapshot" && c.Op != "restore" || path == "" {
		return Result{}, invalid
	}
	c.file = path
	return m.Run(id, c)
}

const archiveMagic = "RIHTIM-NATS-1\n"
const maxArchive = 64 << 20

// Snapshots are compressed, so a larger stream can still fit.
var maxSnapshot uint64 = 4 * maxArchive

type archiveMeta struct {
	Config json.RawMessage `json:"config"`
	State  json.RawMessage `json:"state"`
}

func (a archiveMeta) valid(name string) bool {
	var conf struct{ Name string }
	var state struct {
		Msgs *uint64 `json:"messages"`
	}
	return json.Unmarshal(a.Config, &conf) == nil && conf.Name == name && json.Unmarshal(a.State, &state) == nil && state.Msgs != nil
}

func (s *session) snapshot(ctx context.Context, c Command) (Result, error) {
	if !token.MatchString(c.Stream) || c.file == "" {
		return Result{}, invalid
	}
	before, e := s.streamStamp(ctx, c.Stream)
	if e != nil {
		return Result{}, e
	}
	// The server reads the whole stream before it sends the first byte. Do not
	// put it through that for a snapshot that cannot fit.
	var stored struct{ Bytes uint64 }
	if json.Unmarshal([]byte(before.State), &stored) != nil {
		return Result{}, invalid
	}
	if stored.Bytes > maxSnapshot {
		return Result{}, limit
	}
	consumers, e := s.positions(ctx, c.Stream)
	if e != nil {
		return Result{}, e
	}
	file, e := os.OpenFile(c.file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return Result{}, invalid
	}
	saved := false
	defer func() {
		file.Close()
		if !saved {
			os.Remove(c.file)
		}
	}()
	inbox := nats.NewInbox()
	sub, e := s.nc.SubscribeSync(inbox)
	if e != nil {
		return Result{}, e
	}
	defer sub.Unsubscribe()
	if e = sub.SetPendingLimits(1024, 16<<20); e != nil {
		return Result{}, e
	}
	raw, e := s.api(ctx, "STREAM.SNAPSHOT."+c.Stream, map[string]any{"deliver_subject": inbox, "jsck": true, "chunk_size": 65536})
	if e != nil {
		return Result{}, e
	}
	var meta archiveMeta
	if json.Unmarshal(raw, &meta) != nil || !meta.valid(c.Stream) {
		return Result{}, invalid
	}
	b, e := json.Marshal(meta)
	if e != nil {
		return Result{}, e
	}
	hash := sha256.New()
	out := io.MultiWriter(file, hash)
	if _, e = io.WriteString(out, archiveMagic); e != nil {
		return Result{}, e
	}
	if e = binary.Write(out, binary.BigEndian, uint32(len(b))); e != nil {
		return Result{}, e
	}
	if _, e = out.Write(b); e != nil {
		return Result{}, e
	}
	size := 0
	for index := 1; ; index++ {
		m, e := sub.NextMsgWithContext(ctx)
		if e != nil {
			return Result{}, e
		}
		status := m.Header.Get("Status")
		if status != "" && status != "204" {
			return Result{}, invalid
		}
		if len(m.Data) == 0 {
			break
		}
		size += len(m.Data)
		if size+len(b)+128 > maxArchive {
			return Result{}, limit
		}
		if _, e = out.Write(m.Data); e != nil {
			return Result{}, e
		}
		if m.Reply != "" {
			if !strings.HasPrefix(m.Reply, "$JS.SNAPSHOT.ACK."+c.Stream+".") || !strings.HasSuffix(m.Reply, "."+strconv.Itoa(len(m.Data))+"."+strconv.Itoa(index)) {
				return Result{}, invalid
			}
			if e = m.Respond(nil); e != nil {
				return Result{}, e
			}
		}
	}
	dropped, e := sub.Dropped()
	if size == 0 || dropped != 0 || e != nil {
		return Result{}, invalid
	}
	sum := hash.Sum(nil)
	if _, e = file.Write(sum); e != nil {
		return Result{}, e
	}
	if e = file.Sync(); e != nil {
		return Result{}, e
	}
	if e = file.Close(); e != nil {
		return Result{}, e
	}
	after, e := s.streamStamp(ctx, c.Stream)
	if e != nil || before != after {
		return Result{}, changed
	}
	still, e := s.positions(ctx, c.Stream)
	if e != nil {
		return Result{}, e
	}
	for name, pos := range still {
		if consumers[name] != pos {
			delete(still, name)
		}
	}
	old := s.backup
	s.backup = &backupReceipt{c.file, hex.EncodeToString(sum), before, still}
	if _, e = s.checkBackup(ctx, c.Stream); e != nil {
		s.backup = old
		if e == needBackup {
			// Written to since the comparison above.
			e = changed
		}
		return Result{}, e
	}
	saved = true
	return result(map[string]any{"snapshot_bytes": size, "sha256": hex.EncodeToString(sum), "stream": c.Stream, "state": meta.State})
}

func openArchive(c Command) (*os.File, archiveMeta, string, int64, error) {
	var meta archiveMeta
	f, e := os.Open(c.file)
	if e != nil {
		return nil, meta, "", 0, invalid
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > maxArchive {
		return nil, meta, "", 0, limit
	}
	end := st.Size() - sha256.Size
	header := int64(len(archiveMagic) + 4)
	if end <= header {
		return nil, meta, "", 0, invalid
	}
	hash := sha256.New()
	if _, e = io.CopyN(hash, f, end); e != nil {
		return nil, meta, "", 0, invalid
	}
	sum := make([]byte, sha256.Size)
	if _, e = io.ReadFull(f, sum); e != nil || !bytes.Equal(hash.Sum(nil), sum) {
		return nil, meta, "", 0, invalid
	}
	if _, e = f.Seek(0, 0); e != nil {
		return nil, meta, "", 0, invalid
	}
	buf := make([]byte, header)
	if _, e = io.ReadFull(f, buf); e != nil || string(buf[:len(archiveMagic)]) != archiveMagic {
		return nil, meta, "", 0, invalid
	}
	length := int64(binary.BigEndian.Uint32(buf[len(archiveMagic):]))
	if length > 4<<20 || length+header >= end {
		return nil, meta, "", 0, invalid
	}
	b := make([]byte, length)
	if _, e = io.ReadFull(f, b); e != nil || json.Unmarshal(b, &meta) != nil || !meta.valid(c.Stream) {
		return nil, meta, "", 0, invalid
	}
	ok = true
	return f, meta, hex.EncodeToString(sum), end - length - header, nil
}

func (s *session) restoreProof(ctx context.Context, c Command) (string, error) {
	if _, e := s.api(ctx, "STREAM.INFO."+c.Stream, struct{}{}); !errors.Is(e, js.ErrStreamNotFound) {
		return "", changed
	}
	f, meta, sum, _, e := openArchive(c)
	if e != nil {
		return "", e
	}
	f.Close()
	b, e := json.Marshal(map[string]any{"snapshot": meta, "sha256": sum})
	return string(b), e
}

func (s *session) restore(ctx context.Context, c Command) (Result, error) {
	f, meta, sum, size, e := openArchive(c)
	if e != nil {
		return Result{}, e
	}
	defer f.Close()
	if sum != c.Body {
		return Result{}, changed
	}
	raw, e := s.api(ctx, "STREAM.RESTORE."+c.Stream, meta)
	if e != nil {
		return Result{}, e
	}
	var answer struct {
		Delivery string `json:"deliver_subject"`
	}
	if json.Unmarshal(raw, &answer) != nil || !strings.HasPrefix(answer.Delivery, "$JS.SNAPSHOT.RESTORE."+c.Stream+".") || !subject(answer.Delivery, false) {
		return Result{}, invalid
	}
	buf := make([]byte, 65536)
	for size > 0 {
		n := min(size, int64(len(buf)))
		if _, e = io.ReadFull(f, buf[:n]); e != nil {
			return Result{}, e
		}
		ack, e := s.nc.RequestWithContext(ctx, answer.Delivery, buf[:n])
		if e != nil {
			return Result{}, e
		}
		if len(ack.Data) != 0 {
			return Result{}, invalid
		}
		size -= n
	}
	end, e := s.nc.RequestWithContext(ctx, answer.Delivery, nil)
	if e != nil {
		return Result{}, e
	}
	var final struct {
		Type  string
		Error json.RawMessage
	}
	if json.Unmarshal(end.Data, &final) != nil || final.Error != nil || final.Type != "io.nats.jetstream.api.v1.stream_create_response" {
		return Result{}, invalid
	}
	d, e := s.api(ctx, "STREAM.INFO."+c.Stream, struct{}{})
	if e != nil {
		return Result{}, e
	}
	var actual archiveMeta
	if json.Unmarshal(d, &actual) != nil || !actual.valid(c.Stream) {
		return Result{}, invalid
	}
	type state struct {
		Messages uint64 `json:"messages"`
		First    uint64 `json:"first_seq"`
		Last     uint64 `json:"last_seq"`
	}
	var before, after state
	if json.Unmarshal(meta.State, &before) != nil || json.Unmarshal(actual.State, &after) != nil || before != after {
		return Result{}, changed
	}
	return result(d)
}
