package enginecopy

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/chtcngz/rihtim/internal/docker"
	"github.com/chtcngz/rihtim/internal/snapshot"
)

// A volume is read and written through a container that is made and never started: the engine opens its
// volume for the archive all the same. So no image has to be there, nor the network. Its image has
// nothing in it.

const (
	emptyImage = "rihtim-copy:empty"
	// helperLabel marks those containers, so that ones a crash left behind are found.
	helperLabel, helperValue = "rihtim.helper", "engine-copy"
	// at is the volume's folder in the container.
	at = "/data"
)

func makeEmptyImage(ctx context.Context, cl *docker.Client) error {
	var nothing bytes.Buffer
	if err := tar.NewWriter(&nothing).Close(); err != nil {
		return err
	}
	resp, err := cl.Send(ctx, http.MethodPost, "/images/create?fromSrc=-&repo=rihtim-copy&tag=empty", "application/x-tar", &nothing)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	return saidError(resp.Body)
}

// with calls do with the ID of a container that has the volume at its folder.
func with(ctx context.Context, cl *docker.Client, volume string, do func(id string) error) error {
	body := map[string]any{"Image": emptyImage, "Cmd": []string{"none"}, "Labels": map[string]string{helperLabel: helperValue},
		"HostConfig": map[string]any{"NetworkMode": "none", "Mounts": []any{map[string]any{"Type": "volume", "Source": volume, "Target": at,
			"VolumeOptions": map[string]any{"NoCopy": true}}}}}
	var made struct{ ID string }
	err := cl.DoJSON(ctx, http.MethodPost, "/containers/create", body, &made)
	var refused *docker.APIError
	if errors.As(err, &refused) && refused.Status == http.StatusNotFound {
		if err = makeEmptyImage(ctx, cl); err == nil {
			err = cl.DoJSON(ctx, http.MethodPost, "/containers/create", body, &made)
		}
	}
	if err != nil {
		return err
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if err := removeContainer(ctx, cl, made.ID); err != nil {
			log.Warn("a helper container stays behind", "err", err)
		}
	}()
	return do(made.ID)
}

func removeContainer(ctx context.Context, cl *docker.Client, id string) error {
	return cl.DoJSON(ctx, http.MethodDelete, "/containers/"+id+"?force=1", nil, nil)
}

// ReadVolume writes what a volume holds to w, as a tar whose names begin with "data/".
func ReadVolume(ctx context.Context, cl *docker.Client, volume string, w io.Writer) error {
	return with(ctx, cl, volume, func(id string) error {
		// The folder itself, not what is in it ("/data/."): its owner and mode come along.
		resp, err := cl.DoRaw(ctx, http.MethodGet, "/containers/"+id+"/archive?path="+url.QueryEscape(at), nil)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		_, err = io.Copy(w, resp.Body)
		return err
	})
}

// WriteVolume puts such a tar into a volume.
func WriteVolume(ctx context.Context, cl *docker.Client, volume string, r io.Reader) error {
	return with(ctx, cl, volume, func(id string) error {
		resp, err := cl.Send(ctx, http.MethodPut, "/containers/"+id+"/archive?path=%2F&copyUIDGID=1", "application/x-tar", r)
		if err != nil {
			return err
		}
		return resp.Body.Close()
	})
}

// treeOf reads a volume and tells what is in it.
func treeOf(ctx context.Context, cl *docker.Client, volume string, count io.Writer) (snapshot.Tree, error) {
	h := hashing()
	err := ReadVolume(ctx, cl, volume, io.MultiWriter(h.in, count))
	return h.end(err)
}

// hash is a ReadTree of what is written to in.
type hash struct {
	in   *io.PipeWriter
	tree snapshot.Tree
	err  error
	over chan struct{}
}

func hashing() *hash {
	r, w := io.Pipe()
	h := &hash{in: w, over: make(chan struct{})}
	go func() {
		defer close(h.over)
		h.tree, h.err = snapshot.ReadTree(r)
		if h.err != nil {
			r.CloseWithError(h.err)
		}
	}()
	return h
}

// end gives the tree; err is why nothing more comes, nil at the archive's end.
func (h *hash) end(err error) (snapshot.Tree, error) {
	h.in.CloseWithError(err)
	<-h.over
	if err != nil {
		return snapshot.Tree{}, err
	}
	return h.tree, h.err
}

var errEnough = errors.New("the archive was read to its end")

// lenient takes what the engine leaves unread after an archive's end.
type lenient struct{ w *io.PipeWriter }

func (l lenient) Write(p []byte) (int, error) {
	if n, err := l.w.Write(p); err != nil && !errors.Is(err, errEnough) {
		return n, err
	}
	return len(p), nil
}

// copyVolume fills the volume of the target, which is empty, and reads it back.
func copyVolume(ctx context.Context, from, to *docker.Client, volume string, count io.Writer) (snapshot.Tree, error) {
	h := hashing()
	r, w := io.Pipe()
	wrote := make(chan error, 1)
	go func() {
		err := WriteVolume(ctx, to, volume, r)
		if err != nil {
			r.CloseWithError(err)
		} else {
			r.CloseWithError(errEnough)
		}
		wrote <- err
	}()
	err := ReadVolume(ctx, from, volume, io.MultiWriter(h.in, lenient{w}, count))
	w.CloseWithError(err)
	if e := <-wrote; err == nil {
		err = e
	}
	was, err := h.end(err)
	if err != nil {
		return was, err
	}
	is, err := treeOf(ctx, to, volume, count)
	if err != nil {
		return was, err
	}
	if is.ID != was.ID {
		return was, fmt.Errorf("what was written to the volume %s does not read back the same", volume)
	}
	return was, nil
}

// saidError reads the lines an engine answers with, and gives the error among them.
func saidError(r io.Reader) error {
	dec := json.NewDecoder(r)
	for {
		var line struct{ Error string }
		if err := dec.Decode(&line); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if line.Error != "" {
			return errors.New(line.Error)
		}
	}
}
