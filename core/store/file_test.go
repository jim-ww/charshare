package store

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
)

func open(t *testing.T, dir string) *File {
	t.Helper()
	f, err := OpenFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func contents(t *testing.T, f *File) map[string]string {
	t.Helper()
	keys, err := f.Keys()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, key := range keys {
		data, err := f.Get(key)
		if err != nil {
			t.Fatal(err)
		}
		out[key] = string(data)
	}
	return out
}

// A crash at any disk operation must leave either all of a batch or none.
func TestBatchSurvivesACrashAnywhere(t *testing.T) {
	before := map[string]string{"charshare:a": "1", "charshare:b": "2", "charshare:c": "3"}
	after := map[string]string{"charshare:a": `{"x":1}`, "charshare:b": "2", "charshare:d": "4"}
	crash := errors.New("crash")
	sawOld, sawNew := false, false
	for step := 0; ; step++ {
		dir := t.TempDir()
		f := open(t, dir)
		for key, data := range before {
			if err := f.Write(Batch{Put: map[string][]byte{key: []byte(data)}}); err != nil {
				t.Fatal(err)
			}
		}
		n := 0
		f.beforeStep = func() error {
			if n++; n > step {
				return crash
			}
			return nil
		}
		err := f.Write(Batch{Put: map[string][]byte{"charshare:a": []byte(`{"x":1}`), "charshare:d": []byte("4")}, Delete: []string{"charshare:c"}})
		f.Close()
		f = open(t, dir)
		got := contents(t, f)
		f.Close()
		isOld, isNew := maps.Equal(got, before), maps.Equal(got, after)
		if !isOld && !isNew || err == nil && !isNew {
			t.Fatalf("crash at step %d (write returned %v): %v", step, err, got)
		}
		sawOld, sawNew = sawOld || isOld, sawNew || isNew
		if n <= step {
			break
		}
	}
	if !sawOld || !sawNew {
		t.Error("crashes didn't cover both sides of the commit")
	}
}

func TestReadsNeverSeeAPartlyAppliedBatch(t *testing.T) {
	f := open(t, t.TempDir())
	defer f.Close()
	n := 0
	f.beforeStep = func() error {
		if n++; n == 4 {
			return errors.New("disk full")
		}
		return nil
	}
	if err := f.Write(Batch{Put: map[string][]byte{"charshare:a": []byte("1"), "charshare:b": []byte("2")}}); err != nil {
		t.Fatal(err)
	}
	if got := contents(t, f); got["charshare:a"] != "1" || got["charshare:b"] != "2" {
		t.Errorf("got %v", got)
	}
}

func TestOnlyOneAppAtATime(t *testing.T) {
	dir := t.TempDir()
	f := open(t, dir)
	if _, err := OpenFile(dir); !errors.Is(err, ErrInUse) {
		t.Errorf("got %v", err)
	}
	f.Close()
	open(t, dir).Close()
}

func TestRejectsBadInput(t *testing.T) {
	f := open(t, t.TempDir())
	defer f.Close()
	for _, key := range []string{"", "chats", "charshare:", "charshare:../x", "charshare:a/b", "charshare:A"} {
		if err := f.Write(Batch{Put: map[string][]byte{key: []byte("1")}}); !errors.Is(err, errKey) {
			t.Errorf("%q: %v", key, err)
		}
	}
	if err := f.Write(Batch{Put: map[string][]byte{"charshare:a": []byte("{")}}); err == nil {
		t.Error("invalid JSON accepted")
	}
	if data, err := f.Get("charshare:missing"); data != nil || err != nil {
		t.Errorf("%q, %v", data, err)
	}
}

func TestFilesArePrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	f := open(t, dir)
	defer f.Close()
	f.Write(Batch{Put: map[string][]byte{"charshare:keyring": []byte("1")}})
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "keyring.json"): 0o600} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", path, info.Mode(), err)
		}
	}
}

// The caller sees an error, so the batch must not show up later.
func TestFailedJournalIsNotAppliedLater(t *testing.T) {
	dir := t.TempDir()
	f := open(t, dir)
	sync := f.sync
	f.sync = func() error { return errors.New("I/O error") }
	if err := f.Write(Batch{Put: map[string][]byte{"charshare:a": []byte("1"), "charshare:b": []byte("2")}}); err == nil {
		t.Fatal("no error")
	}
	f.sync = sync
	if got := contents(t, f); len(got) != 0 {
		t.Errorf("got %v", got)
	}
	f.Close()
	f = open(t, dir)
	defer f.Close()
	if got := contents(t, f); len(got) != 0 {
		t.Errorf("after reopening: %v", got)
	}
}
