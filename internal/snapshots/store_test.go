package snapshots

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

func TestStore(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "deep", "snapshots")}
	if l, err := s.List("a"); err != nil || len(l) != 0 {
		t.Fatalf("empty store: %v, %v", l, err)
	}
	made := func(key, name string, at time.Time) Snapshot {
		t.Helper()
		w, err := s.Create(Snapshot{Key: key, Name: name, Created: at})
		if err != nil {
			t.Fatal(err)
		}
		defer w.Abort()
		if err := w.Add("pg", "postgres:17", strings.NewReader("tar of "+name), nil); err != nil {
			t.Fatal(err)
		}
		if l, _ := s.List(key); len(l) > 0 && l[0].Name == name {
			t.Error("it shows before it is complete")
		}
		x, err := w.Commit()
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	now := time.Now()
	old, _, other := made("a", "old", now.Add(-time.Hour)), made("a", "new", now), made("b", "other", now)
	l, err := s.List("a")
	if err != nil || len(l) != 2 || l[0].Name != "new" || l[1].Size() == 0 {
		t.Errorf("list: %+v, %v", l, err)
	}
	if all, err := s.All(); err != nil || len(all) != 3 {
		t.Errorf("all: %+v, %v", all, err)
	}
	if err := s.Verify(old, old.Volumes[0]); err != nil {
		t.Error(err)
	}
	file := filepath.Join(s.folder(other), other.Volumes[0].File)
	data, _ := os.ReadFile(file)
	if err := os.WriteFile(file, data[:len(data)-3], 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Verify(other, other.Volumes[0]); err == nil {
		t.Error("a cut file passes")
	}
	if err := s.Remove(old); err != nil {
		t.Error(err)
	}

	// A copy that breaks off leaves nothing.
	w, err := s.Create(Snapshot{Key: "a", Name: "broken", Created: now})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add("pg", "", io.MultiReader(strings.NewReader("x"), iotest.ErrReader(errors.New("cut"))), nil); err == nil {
		t.Error("no error from a broken stream")
	}
	w.Abort()
	entries, _ := os.ReadDir(s.keyDir("a"))
	if len(entries) != 1 {
		t.Errorf("left: %v", entries)
	}
}
