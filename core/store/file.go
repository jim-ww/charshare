//go:build !js

package store

import (
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"charshare/core/jsonx"
)

const (
	extension   = ".json"
	journalName = "journal"
	lockName    = "lock"
	tempSuffix  = ".tmp"

	parallelSyncs = 32
)

// File stores each document in its own file. A batch touching several files
// is first saved to a journal, which is replayed if applying it is cut short.
type File struct {
	dir  string
	lock *os.File

	mu sync.Mutex
	// journaled is set while a committed batch may not be fully applied.
	journaled bool
	// broken stops all access once the state on disk is unknown.
	broken error
	// beforeStep lets tests stop at any disk operation.
	beforeStep func() error
	stepMu     sync.Mutex
	// sync is replaced in tests.
	sync func() error
}

type journal struct {
	Put    map[string]jsontext.Value `json:"put"`
	Delete []string                  `json:"delete"`
}

// OpenFile opens or creates a data folder and locks it until Close.
func OpenFile(dir string) (*File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(lock); err != nil {
		lock.Close()
		return nil, err
	}
	f := &File{dir: dir, lock: lock, journaled: true, beforeStep: func() error { return nil }}
	f.sync = f.syncDir
	if err := f.replay(); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func (f *File) Close() error { return f.lock.Close() }

func (f *File) Get(key string) ([]byte, error) {
	path, err := f.path(key)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.replay(); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return data, err
}

func (f *File) Keys() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.replay(); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), extension)
		if key := Prefix + name; ok && validKey.MatchString(key) {
			keys = append(keys, key)
		}
	}
	return keys, nil
}

func (f *File) Write(batch Batch) error {
	for _, key := range slices.Concat(slices.Collect(maps.Keys(batch.Put)), batch.Delete) {
		if _, err := f.path(key); err != nil {
			return err
		}
	}
	for key, data := range batch.Put {
		if !jsontext.Value(data).IsValid(jsontext.AllowInvalidUTF8(true), jsontext.AllowDuplicateNames(true)) {
			return fmt.Errorf("%s: not valid JSON", key)
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.replay(); err != nil {
		return err
	}
	// Replacing a single file is already atomic.
	if len(batch.Put)+len(batch.Delete) == 1 {
		return f.apply(batch)
	}
	entry := journal{Put: map[string]jsontext.Value{}, Delete: batch.Delete}
	for key, data := range batch.Put {
		entry.Put[key] = data
	}
	data, err := jsonx.Marshal(entry)
	if err != nil {
		return err
	}
	if err := f.replace(f.journalPath(), data); err != nil {
		// The journal may be in place even so. The caller is told that nothing
		// changed, so it must never be applied.
		if removeErr := os.Remove(f.journalPath()); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
			f.broken = fmt.Errorf("restart the app, saving failed: %w", err)
			return f.broken
		}
		return err
	}
	// From here on the batch is saved. If applying it fails, the next
	// operation or start tries again before anything can be read.
	f.journaled = true
	_ = f.replay()
	return nil
}

func (f *File) replay() error {
	if f.broken != nil || !f.journaled {
		return f.broken
	}
	data, err := os.ReadFile(f.journalPath())
	if errors.Is(err, fs.ErrNotExist) {
		f.journaled = false
		return nil
	}
	if err != nil {
		return err
	}
	var entry journal
	if err := jsonx.Unmarshal(data, &entry); err != nil {
		return fmt.Errorf("reading journal: %w", err)
	}
	batch := Batch{Put: map[string][]byte{}, Delete: entry.Delete}
	for key, value := range entry.Put {
		batch.Put[key] = value
	}
	if err := f.apply(batch); err != nil {
		return err
	}
	if err := f.remove(f.journalPath()); err != nil {
		return err
	}
	f.journaled = false
	return nil
}

func (f *File) apply(batch Batch) error {
	if err := f.rewriteAll(batch.Put); err != nil {
		return err
	}
	for _, key := range batch.Delete {
		path, err := f.path(key)
		if err != nil {
			return err
		}
		if err := f.unlink(path); err != nil {
			return err
		}
	}
	// Once for all of them, as the journal stays until this is done.
	return f.sync()
}

// rewriteAll syncs many files at once, as disks are much faster at that.
func (f *File) rewriteAll(put map[string][]byte) error {
	keys := slices.Collect(maps.Keys(put))
	workers := min(parallelSyncs, len(keys))
	failures := make([]error, workers)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(keys) && failures[worker] == nil; i += workers {
				path, err := f.path(keys[i])
				if err == nil {
					err = f.rewrite(path, put[keys[i]])
				}
				failures[worker] = err
			}
		})
	}
	wg.Wait()
	return errors.Join(failures...)
}

func (f *File) step() error {
	f.stepMu.Lock()
	defer f.stepMu.Unlock()
	return f.beforeStep()
}

func (f *File) replace(path string, data []byte) error {
	if err := f.rewrite(path, data); err != nil {
		return err
	}
	return f.sync()
}

// rewrite needs a sync of the folder afterwards, as does unlink.
func (f *File) rewrite(path string, data []byte) error {
	if err := f.step(); err != nil {
		return err
	}
	temp, err := os.OpenFile(path+tempSuffix, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Sync()
	}
	if err := errors.Join(err, temp.Close()); err != nil {
		return err
	}
	if err := f.step(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}

func (f *File) remove(path string) error {
	if err := f.unlink(path); err != nil {
		return err
	}
	return f.sync()
}

func (f *File) unlink(path string) error {
	if err := f.step(); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// syncDir makes renames and removals durable. Windows can't sync folders.
func (f *File) syncDir() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(f.dir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func (f *File) path(key string) (string, error) {
	if !validKey.MatchString(key) {
		return "", fmt.Errorf("%w: %q", errKey, key)
	}
	return filepath.Join(f.dir, strings.TrimPrefix(key, Prefix)+extension), nil
}

// The journal has no .json extension, so it can't clash with a key.
func (f *File) journalPath() string { return filepath.Join(f.dir, journalName) }
