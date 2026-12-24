package docker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chtcngz/rihtim/internal/run"
)

// What is done with an image beyond pulling and removing it: named again, pushed, looked into layer by
// layer, saved to a file and loaded from one.

// TagImage names the image src (a name or an id) as ref too.
func TagImage(ctx context.Context, src, ref string) error {
	for _, r := range []string{src, ref} {
		if err := CheckRef(r); err != nil {
			return err
		}
	}
	if strings.Contains(ref, "@") {
		return errors.New("a new name has no digest (@sha256:…) in it")
	}
	c, err := engineClient(ctx)
	if err != nil {
		return err
	}
	return c.ImageTag(ctx, src, ref)
}

// PushImage pushes an image to the registry its name says, with the login docker keeps for it. The CLI
// does it: it knows every way a login can be kept, Docker Hub's included.
func PushImage(ctx context.Context, out io.Writer, ref string) error {
	if err := CheckRef(ref); err != nil {
		return err
	}
	return run.Stream(ctx, "", out, "docker", "push", ref)
}

// Layer is a step of an image's history, the newest first.
type Layer struct {
	ID        string   `json:"id"` // "" where the step was made elsewhere (<missing>)
	Created   int64    `json:"created"`
	CreatedBy string   `json:"createdBy"`
	Size      int64    `json:"size"`
	Empty     bool     `json:"empty"` // it only sets something (ENV, CMD…)
	Comment   string   `json:"comment"`
	Tags      []string `json:"tags"`
}

func ImageHistory(ctx context.Context, ref string) ([]Layer, error) {
	if err := CheckRef(ref); err != nil {
		return nil, err
	}
	c, err := engineClient(ctx)
	if err != nil {
		return nil, err
	}
	var raw []struct {
		ID        string `json:"Id"`
		Created   int64
		CreatedBy string
		Size      int64
		Comment   string
		Tags      []string
	}
	if err := c.DoJSON(ctx, http.MethodGet, "/images/"+ref+"/history", nil, &raw); err != nil {
		return nil, err
	}
	out := make([]Layer, 0, len(raw))
	for _, r := range raw {
		id := r.ID
		if id == "<missing>" {
			id = ""
		}
		out = append(out, Layer{
			ID: id, Created: r.Created, CreatedBy: instruction(r.CreatedBy), Size: r.Size, Empty: r.Size == 0,
			Comment: r.Comment, Tags: orEmpty(r.Tags),
		})
	}
	return out, nil
}

// instruction is a history line as its Dockerfile had it: the classic builder wraps each in a shell
// call ("/bin/sh -c #(nop)  CMD [...]"), BuildKit marks its own ("… # buildkit").
func instruction(s string) string {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "# buildkit"))
	if rest, ok := strings.CutPrefix(s, "/bin/sh -c "); ok {
		if nop, ok := strings.CutPrefix(rest, "#(nop)"); ok {
			return strings.TrimSpace(nop)
		}
		return "RUN " + strings.TrimSpace(rest)
	}
	if rest, ok := strings.CutPrefix(s, "RUN /bin/sh -c "); ok {
		return "RUN " + rest
	}
	return s
}

// SaveImages is Client.SaveImages on the engine in use.
func SaveImages(ctx context.Context, refs []string, to string, as Compression, progress func(int64)) error {
	c, err := engineClient(ctx)
	if err != nil {
		return err
	}
	return c.SaveImages(ctx, refs, to, as, progress)
}

// SaveImages writes images, with their names and layers, into one archive (docker save),
// compressed as told. It is written beside the file and takes its name once whole: a save that fails
// leaves what was there. progress is told the bytes the engine sent so far, about twice a second.
func (c *Client) SaveImages(ctx context.Context, refs []string, to string, as Compression, progress func(int64)) error {
	if len(refs) == 0 {
		return errors.New("no image to save")
	}
	q := url.Values{}
	for _, r := range refs {
		if err := CheckRef(r); err != nil {
			return err
		}
		q.Add("names", r)
	}
	resp, err := c.DoRaw(ctx, http.MethodGet, "/images/get?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.CreateTemp(filepath.Dir(to), ".rihtim-save-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // nothing there any more once it is renamed
	var end tail
	w, err := as.compressor(f)
	if err == nil {
		_, err = io.Copy(io.MultiWriter(w, &end), &tellingReader{r: resp.Body, tell: progress})
		if cerr := w.Close(); err == nil {
			err = cerr
		}
	}
	if err == nil {
		err = wholeArchive(end)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("save: %w", err)
	}
	return os.Rename(f.Name(), to)
}

// tail keeps the last bytes written to it.
type tail []byte

const tailSize = 8 << 10

func (t *tail) Write(p []byte) (int, error) {
	if len(p) >= tailSize {
		*t = append((*t)[:0], p[len(p)-tailSize:]...)
		return len(p), nil
	}
	if over := len(*t) + len(p) - tailSize; over > 0 {
		*t = append((*t)[:0], (*t)[over:]...)
	}
	*t = append(*t, p...)
	return len(p), nil
}

// wholeArchive checks the end of a saved archive. The engine answers 200 before it reads
// the layers: when it fails later it writes the error, as JSON, where the archive's end belongs, and
// the answer ends as a good one does. A tar ends with 1024 zero bytes.
func wholeArchive(end []byte) error {
	if len(end) >= 1024 && len(bytes.Trim(end[len(end)-1024:], "\x00")) == 0 {
		return nil
	}
	if i := bytes.LastIndex(end, []byte(`{"errorDetail"`)); i >= 0 {
		var msg struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(bytes.NewReader(end[i:])).Decode(&msg) == nil && msg.Error != "" {
			return errors.New(msg.Error)
		}
	}
	return errors.New("the archive the engine sent is not whole")
}

// LoadImages is Client.LoadImages on the engine in use.
func LoadImages(ctx context.Context, from string, progress func(int64)) ([]string, error) {
	c, err := engineClient(ctx)
	if err != nil {
		return nil, err
	}
	return c.LoadImages(ctx, from, progress)
}

// LoadImages loads an archive of docker save (OpenArchive: compressed or not)
// and returns the images in it. progress is told the bytes of the file read so far.
func (c *Client) LoadImages(ctx context.Context, from string, progress func(int64)) ([]string, error) {
	f, err := os.Open(from)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	r, err := OpenArchive(&tellingReader{r: f, tell: progress})
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return c.ImageLoad(ctx, r)
}

// tellingReader tells how much went through it.
type tellingReader struct {
	r    io.Reader
	n    int64
	last time.Time
	tell func(int64)
}

func (t *tellingReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.n += int64(n)
	if t.tell != nil && time.Since(t.last) > 500*time.Millisecond {
		t.last = time.Now()
		t.tell(t.n)
	}
	return n, err
}
