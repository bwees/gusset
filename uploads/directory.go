package uploads

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/bwees/gusset"
	"github.com/bwees/gusset/apperr"

	tusd "github.com/tus/tusd/v2/pkg/handler"
)

const (
	infoSuffix = ".info"
	doneSuffix = ".done" // the info of an upload that the application saved

	flushSize = 32 << 20
)

var errUnknown = apperr.NotFound("this upload does not exist, or it is too old")

// directory is the store of tusd. It has two files for each upload: its bytes, and its info. After Save, only the info is there,
// under a different name. So a client that did not get the last answer can ask for it.
type directory struct {
	path  string
	keep  time.Duration
	clock *gusset.Clock
}

// info has what does not change.
type info struct {
	Route string `json:"route"`
	Item  []byte `json:"item"`
	Size  int64  `json:"size"`
}

type upload struct {
	info
	id        string
	directory directory
	offset    int64
	finished  bool
	lost      bool // Save moved the file, and then failed
}

func (u *upload) isComplete() bool { return u.offset == u.Size }

func (d directory) create() error { return os.MkdirAll(d.path, 0o700) }

func (d directory) data(id string) string { return filepath.Join(d.path, id) }

func (d directory) add(id string, i info) error {
	content, err := json.Marshal(i)
	if err != nil {
		return err
	}
	data, err := os.Create(d.data(id)) // Save moves this file, so it has the mode of a normal file
	if err != nil {
		return err
	}
	name := d.data(id) + infoSuffix
	return errors.Join(data.Close(), d.touch(d.data(id)), os.WriteFile(name, content, 0o600), d.touch(name))
}

func (d directory) find(id string) (*upload, error) {
	u := &upload{id: id, directory: d}
	content, err := os.ReadFile(d.data(id) + infoSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		content, err = os.ReadFile(d.data(id) + doneSuffix)
		u.finished = err == nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errUnknown
	} else if err != nil {
		return nil, err
	}
	if json.Unmarshal(content, &u.info) != nil { // the process stopped during Create, so nobody knows the ID
		return nil, errUnknown
	}
	if u.finished {
		u.offset = u.Size
		return u, nil
	}
	data, err := os.Stat(d.data(id))
	if errors.Is(err, fs.ErrNotExist) {
		u.lost = true
		return u, nil
	} else if err != nil {
		return nil, err
	}
	u.offset = data.Size()
	return u, nil
}

func (d directory) finish(id string) error {
	if err := os.Rename(d.data(id)+infoSuffix, d.data(id)+doneSuffix); err != nil {
		return err
	}
	return errors.Join(d.touch(d.data(id)+doneSuffix), removeFiles(d.data(id)))
}

func (d directory) remove(id string) error {
	return removeFiles(d.data(id)+infoSuffix, d.data(id)+doneSuffix, d.data(id))
}

func removeFiles(names ...string) error {
	var errs []error
	for _, name := range names {
		if err := os.Remove(name); !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// all lists the IDs of the uploads.
func (d directory) all() ([]string, error) {
	files, err := os.ReadDir(d.path)
	ids := map[string]bool{}
	for _, f := range files {
		if id := strings.TrimSuffix(strings.TrimSuffix(f.Name(), infoSuffix), doneSuffix); validID.MatchString(id) {
			ids[id] = true
		}
	}
	return slices.Sorted(maps.Keys(ids)), err
}

// isOld reports whether the upload has no new byte for the time Keep.
func (d directory) isOld(id string) bool {
	for _, suffix := range []string{"", infoSuffix, doneSuffix} {
		if file, err := os.Stat(d.data(id) + suffix); err == nil && d.clock.Now().Sub(file.ModTime()) < d.keep {
			return false
		}
	}
	return true
}

// touch uses the clock of the application, which a test can move.
func (d directory) touch(name string) error {
	now := d.clock.Now()
	return os.Chtimes(name, now, now)
}

// GetUpload is for tusd.
func (d directory) GetUpload(_ context.Context, id string) (tusd.Upload, error) {
	u, err := d.find(id)
	if errors.Is(err, errUnknown) || err == nil && u.lost {
		return nil, tusd.ErrNotFound
	}
	return u, err
}

var errNotUsed = errors.New("tusd only receives the parts")

func (d directory) NewUpload(context.Context, tusd.FileInfo) (tusd.Upload, error) {
	return nil, errNotUsed
}

func (u *upload) GetReader(context.Context) (io.ReadCloser, error) { return nil, errNotUsed }
func (u *upload) FinishUpload(context.Context) error               { return nil }
func (u *upload) GetInfo(context.Context) (tusd.FileInfo, error) {
	return tusd.FileInfo{ID: u.id, Size: u.Size, Offset: u.offset}, nil
}

// WriteChunk adds the part to the file, and flushes it to the disk regularly. If the operating system keeps all bytes in its
// cache, a container with a small memory limit stops. Bytes that did not reach the disk do not count.
func (u *upload) WriteChunk(_ context.Context, offset int64, part io.Reader) (written int64, err error) {
	name := u.directory.data(u.id)
	file, err := os.OpenFile(name, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return 0, err
	}
	defer func() { err = errors.Join(err, file.Close(), u.directory.touch(name)) }()
	for {
		n, err := io.CopyN(file, part, flushSize)
		if lost := file.Sync(); lost != nil {
			return written, errors.Join(err, lost, file.Truncate(offset+written))
		}
		written += n
		if errors.Is(err, io.EOF) {
			return written, nil
		} else if err != nil {
			return written, err
		}
	}
}
