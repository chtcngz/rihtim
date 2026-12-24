package snapshot

import (
	"encoding/binary"
	"encoding/json"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The check value of Redis' CRC-64 (crc64.c).
func TestRDBCRC(t *testing.T) {
	if got := rdbCRC(0, []byte("123456789")); got != 0xe9c6d914c4b8d9ca {
		t.Errorf("%x", got)
	}
}

func TestRDBCheck(t *testing.T) {
	body := append([]byte("REDIS0012"), make([]byte, 5000)...)
	for i := range body[9:] {
		body[9+i] = byte(rand.Uint32())
	}
	body = append(body, 0xff)
	whole := binary.LittleEndian.AppendUint64(slices.Clone(body), rdbCRC(0, body))
	unsummed := append(slices.Clone(body), make([]byte, 8)...)
	mark := []byte(strings.Repeat("m", rdbMark))
	bent := slices.Clone(whole)
	bent[2000] ^= 1
	small := append([]byte("VALKEY080"), 0xff)
	small = binary.LittleEndian.AppendUint64(small, rdbCRC(0, small))
	cases := map[string]struct {
		in   []byte
		size int
	}{
		"whole":              {whole, len(whole)},
		"with a mark":        {slices.Concat(whole, mark), len(whole)},
		"no checksum":        {unsummed, len(unsummed)},
		"no checksum, mark":  {slices.Concat(unsummed, mark), len(unsummed)},
		"empty database":     {small, len(small)},
		"empty, with a mark": {slices.Concat(small, mark), len(small)},
		"cut":                {whole[:len(whole)-1], 0},
		"cut in the mark":    {slices.Concat(whole, mark[:20]), 0},
		"a bit changed":      {bent, 0},
		"an error's text":    {[]byte("-NOAUTH Authentication required."), 0},
		"nothing":            {nil, 0},
	}
	for name, c := range cases {
		for _, step := range []int{1, 7, 48, 49, 50, 1 << 20} {
			var r rdbCheck
			for p := range slices.Chunk(c.in, step) {
				_, _ = r.Write(p)
			}
			if size, ok := r.end(); ok != (c.size > 0) || size != int64(c.size) {
				t.Errorf("%s, %d bytes at a time: %d %v, want %d", name, step, size, ok, c.size)
			}
		}
	}
}

func TestRestoreCommands(t *testing.T) {
	b := Backup{Kind: "postgres", Container: "shop-db-1", User: "app", Files: []BackupFile{{Name: "1-a_b.dump", Database: `a b;"x`}}}
	got := b.RestoreCommands("/b c")
	want := []string{
		`docker cp "` + filepath.Join("/b c", "1-a_b.dump") + `" shop-db-1:/tmp/1-a_b.dump`,
		"docker exec -i shop-db-1 createdb -U app -T template0 a_b_x_restored",
		"docker exec -i shop-db-1 pg_restore -U app --exit-on-error -d a_b_x_restored /tmp/1-a_b.dump",
	}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
	b.User = "x; reboot"
	if all := strings.Join(b.RestoreCommands("/b"), "\n"); strings.Contains(all, "reboot") || !strings.Contains(all, "-U USER") {
		t.Error("a name that needs quoting is given as it is:", all)
	}
	if got = (Backup{Kind: "redis", Container: "c", Image: "redis:7@sha256:00"}).RestoreCommands("/b"); len(got) != 3 || got[0] != "docker create --name c-restored redis:7@sha256:00" {
		t.Errorf("%q", got)
	}
}

func TestListBackups(t *testing.T) {
	s, root := workspace(t, "listed")
	if list, err := s.ListBackups(); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	write := func(id string, files ...BackupFile) {
		data, _ := json.Marshal(Backup{Version: version, Kind: "redis", Container: "c", Files: files})
		put(t, filepath.Join(s.BackupFolder(id), manifestName), string(data))
	}
	const old, newer, cut, outside = "20261224-100000.000-db", "20261224-110000.000-db", "20261224-120000.000-db", "20261224-130000.000-db"
	for _, id := range []string{old, newer, cut} {
		write(id, BackupFile{Name: "dump.rdb", Bytes: 3})
		put(t, filepath.Join(s.BackupFolder(id), "dump.rdb"), "abc")
	}
	put(t, filepath.Join(s.BackupFolder(cut), "dump.rdb"), "a")
	write(outside, BackupFile{Name: "../../x", Bytes: 1})
	put(t, filepath.Join(s.Base, databasesDir, "other", "x"), "")

	list, err := s.ListBackups()
	if err != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
	for i, want := range []Backup{{ID: outside, Broken: true}, {ID: cut, Broken: true}, {ID: newer}, {ID: old}} {
		if list[i].ID != want.ID || list[i].Broken != want.Broken || (len(list[i].Restore) > 0) == want.Broken {
			t.Errorf("%d: %+v", i, list[i])
		}
	}
	if shots, err := s.List(); err != nil || len(shots) != 0 {
		t.Error("a database's backup is listed as a snapshot:", shots, err)
	}
	if s.DeleteBackup("../x") == nil || s.DeleteBackup("") == nil {
		t.Error("anything can be deleted")
	}
	if err = s.DeleteBackup(old); err != nil || get(t, filepath.Join(s.BackupFolder(old), "dump.rdb")) != "-" {
		t.Error("not deleted:", err)
	}
	if err = DeleteAll(root); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(s.Base); !os.IsNotExist(err) {
		t.Error("the backups stay after the workspace:", err)
	}
}

// Not under an interrupted restore, nor of a variant; none is left behind by a refusal.
func TestBackUpRefused(t *testing.T) {
	s, root := workspace(t, "refused")
	c := load(t, root)
	if _, err := s.BackUp(t.Context(), c, Database{Kind: "mysql"}, nil); err == nil {
		t.Error("an unknown database")
	}
	put(t, filepath.Join(s.Base, "restore.json"), `{"Root":"x","Project":"p"}`)
	if _, err := s.BackUp(t.Context(), c, Database{Kind: "redis"}, nil); err == nil {
		t.Error("backed up under an interrupted restore")
	}
	if left, _ := filepath.Glob(filepath.Join(s.Base, ".pending-*")); len(left) != 0 {
		t.Error("left:", left)
	}
}
