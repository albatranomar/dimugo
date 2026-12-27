package store

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// files keeps one JSON file per Discord ID in a folder, and all of them in
// memory. It is safe for concurrent use.
type files[T any] struct {
	dir     string
	initial T // for IDs without a file

	mu    sync.Mutex
	items map[uint64]T
}

// openFiles reads everything stored in dir, which is created if needed.
func openFiles[T any](dir string, initial T) (*files[T], error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating a data folder: %w", err)
	}
	f := &files[T]{dir: dir, initial: initial, items: map[uint64]T{}}
	names, err := fs.Glob(os.DirFS(dir), "*.json")
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		id, err := strconv.ParseUint(strings.TrimSuffix(name, ".json"), 10, 64)
		if err != nil {
			continue // not ours
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("reading saved data: %w", err)
		}
		v := initial
		if err := json.Unmarshal(data, &v); err != nil {
			return nil, fmt.Errorf("%s is damaged; fix or delete it: %w", filepath.Join(dir, name), err)
		}
		f.items[id] = v
	}
	return f, nil
}

// get returns what is stored for id. Slices in it are never modified in place.
func (f *files[T]) get(id uint64) T {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.current(id)
}

func (f *files[T]) current(id uint64) T {
	if v, ok := f.items[id]; ok {
		return v
	}
	return f.initial
}

// update changes what is stored for id and returns the result. Nothing is
// saved if change fails. It must not modify slices in place.
func (f *files[T]) update(id uint64, change func(*T) error) (T, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := f.current(id)
	if err := change(&v); err != nil {
		return f.current(id), err
	}
	return v, f.save(id, v)
}

// save replaces the file in one step, so a crash can't damage it.
func (f *files[T]) save(id uint64, v T) error {
	data, err := json.MarshalIndent(v, "", "\t")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(f.dir, "*.tmp")
	if err != nil {
		return fmt.Errorf("saving data: %w", err)
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(f.dir, fmt.Sprint(id, ".json")))
	}
	if err != nil {
		return fmt.Errorf("saving data: %w", err)
	}
	f.items[id] = v
	return nil
}
