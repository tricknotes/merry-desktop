// Package snapshots keeps copies of volumes as files of the user (F-44).
package snapshots

import (
	"bufio"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/tricknotes/merry-desktop/internal/atomicfile"
	"github.com/tricknotes/merry-desktop/internal/i18n"
)

// Volume is the copy of one volume.
type Volume struct {
	// Short is the name in the Compose file. It is the same in every worktree.
	Short string `json:"short"`
	// Image was used by the service that had the volume.
	Image string `json:"image"`
	// Size is what the copy takes on the disk.
	Size int64 `json:"size"`
	// File is relative to the folder of the snapshot.
	File string `json:"file"`
}

// Snapshot is the copy of volumes of one moment.
type Snapshot struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Created time.Time `json:"created"`
	// Key is shared by the worktrees of a repository.
	Key     string `json:"key"`
	Project string `json:"project"`
	Dir     string `json:"dir"`
	// Auto: made before going back, to undo that.
	Auto    bool     `json:"auto"`
	Volumes []Volume `json:"volumes"`
}

// AutoName is what the user reads for a snapshot with Auto.
func AutoName() string { return i18n.T("巻き戻す前", "Before restore") }

// Size is what the snapshot takes on the disk.
func (s Snapshot) Size() (n int64) {
	for _, v := range s.Volumes {
		n += v.Size
	}
	return n
}

// Store keeps the snapshots in a folder. Only the user can read them.
type Store struct{ Dir string }

const (
	metaFile = "snapshot.json"
	partial  = ".partial-"
	// stale: a copy that was given up by a crash.
	stale = 24 * time.Hour
)

func (s *Store) keyDir(key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(s.Dir, hex.EncodeToString(sum[:8]))
}

func (s *Store) folder(x Snapshot) string { return filepath.Join(s.keyDir(x.Key), x.ID) }

// List returns the snapshots of a key, the newest first.
func (s *Store) List(key string) ([]Snapshot, error) {
	return s.read(s.keyDir(key))
}

// All returns the snapshots of all projects.
func (s *Store) All() ([]Snapshot, error) {
	dirs, err := os.ReadDir(s.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	out := []Snapshot{}
	for _, d := range dirs {
		more, err := s.read(filepath.Join(s.Dir, d.Name()))
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out, nil
}

func (s *Store) read(dir string) ([]Snapshot, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	out := []Snapshot{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		var x Snapshot
		data, err := os.ReadFile(filepath.Join(dir, e.Name(), metaFile))
		if err != nil || json.Unmarshal(data, &x) != nil || x.ID != e.Name() {
			continue // not one of ours
		}
		if x.Auto {
			x.Name = AutoName()
		}
		out = append(out, x)
	}
	slices.SortFunc(out, func(a, b Snapshot) int { return b.Created.Compare(a.Created) })
	return out, nil
}

// Remove deletes a snapshot.
func (s *Store) Remove(x Snapshot) error {
	// Out of the list first, so that a half-deleted one never shows.
	gone := filepath.Join(s.keyDir(x.Key), partial+x.ID)
	if err := os.Rename(s.folder(x), gone); err != nil {
		return err
	}
	return os.RemoveAll(gone)
}

// Writer makes a snapshot. It shows up in the store only when it is complete.
type Writer struct {
	store *Store
	x     Snapshot
	dir   string
}

// Create begins a snapshot. x needs no ID.
func (s *Store) Create(x Snapshot) (*Writer, error) {
	x.ID = x.Created.UTC().Format("20060102-150405-") + strings.ToLower(rand.Text()[:6])
	x.Volumes = []Volume{}
	w := &Writer{store: s, x: x, dir: filepath.Join(s.keyDir(x.Key), partial+x.ID)}
	s.sweep(x.Key)
	return w, os.MkdirAll(w.dir, 0o700)
}

// sweep deletes what a crash left behind.
func (s *Store) sweep(key string) {
	entries, _ := os.ReadDir(s.keyDir(key))
	for _, e := range entries {
		if info, err := e.Info(); err == nil && strings.HasPrefix(e.Name(), partial) && time.Since(info.ModTime()) > stale {
			_ = os.RemoveAll(filepath.Join(s.keyDir(key), e.Name()))
		}
	}
}

// Add copies a tar stream into the snapshot. progress hears how much was read.
func (w *Writer) Add(short, image string, tar io.Reader, progress func(read int64)) error {
	v := Volume{Short: short, Image: image, File: fmt.Sprintf("%d.tar.gz", len(w.x.Volumes))}
	f, err := os.OpenFile(filepath.Join(w.dir, v.File), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewWriterLevel(f, gzip.BestSpeed)
	if err != nil {
		return err
	}
	if _, err := io.Copy(z, &counter{r: tar, tell: progress}); err != nil {
		return err
	}
	if err := errors.Join(z.Close(), f.Sync()); err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	v.Size = info.Size()
	w.x.Volumes = append(w.x.Volumes, v)
	return nil
}

// Commit makes the snapshot show up in the store.
func (w *Writer) Commit() (Snapshot, error) {
	data, err := json.MarshalIndent(w.x, "", "  ")
	if err != nil {
		return Snapshot{}, err
	}
	if err := atomicfile.Write(filepath.Join(w.dir, metaFile), data); err != nil {
		return Snapshot{}, err
	}
	return w.x, os.Rename(w.dir, w.store.folder(w.x))
}

// Abort deletes what was written. It does nothing after Commit.
func (w *Writer) Abort() { _ = os.RemoveAll(w.dir) }

// Verify reads the whole copy of a volume and fails if it is damaged.
func (s *Store) Verify(x Snapshot, v Volume) error {
	f, err := s.Open(x, v)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err == nil {
		_, err = io.Copy(io.Discard, z)
	}
	if err != nil {
		return fmt.Errorf(i18n.T("%s の %s の保存ファイルが壊れています: %w", "The saved file of %[2]s in %[1]s is damaged: %[3]w"), x.Name, v.Short, err)
	}
	return nil
}

// Open returns the copy of a volume: a tar file, compressed with gzip.
func (s *Store) Open(x Snapshot, v Volume) (*os.File, error) {
	return os.Open(filepath.Join(s.folder(x), filepath.Base(v.File)))
}

type counter struct {
	r    io.Reader
	n    int64
	tell func(int64)
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	if c.tell != nil {
		c.tell(c.n)
	}
	return n, err
}
