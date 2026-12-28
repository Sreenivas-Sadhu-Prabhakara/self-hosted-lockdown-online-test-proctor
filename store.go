package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// Store keeps everything in memory and on disk in one JSON file, with the
// webcam images in a folder beside it (<data file>.snapshots/).
//
// Writes go to a temporary file in the same directory and are renamed over the
// old one, so a crash or a full disk leaves the previous good file intact. Both
// the file and the images are readable by the account running the tool and by
// nobody else (mode 0600 / 0700).
type Store struct {
	mu   sync.RWMutex
	path string
	data *Data
}

// OpenStore loads the data file or starts a new one. A new store is saved at
// once, because it holds the proctor key that must survive a restart.
func OpenStore(path string) (*Store, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("data file %s: %w", path, err)
	}
	s := &Store{path: absolute}
	raw, err := os.ReadFile(absolute)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.data = &Data{Version: 1, ProctorKey: randomHex(16), Papers: []*Paper{}}
		if err := s.save(s.data); err != nil {
			return nil, err
		}
		return s, nil
	case err != nil:
		return nil, fmt.Errorf("could not read the data file %s: %w", absolute, err)
	case len(raw) == 0:
		// An empty file is a cut-off one, not a new centre. Opening it as new would hide the loss.
		return nil, fmt.Errorf("the data file %s is empty: put your backup copy in its place, or delete the file to start afresh", absolute)
	}
	loaded := &Data{}
	if err := json.Unmarshal(raw, loaded); err != nil {
		return nil, fmt.Errorf("the data file %s is damaged and was not opened (%v): restore your backup copy, or move the file aside to start afresh", absolute, err)
	}
	if loaded.ProctorKey == "" || loaded.Version != 1 {
		return nil, fmt.Errorf("the data file %s is not this tool's (no proctor key, or version %d): check the -data path", absolute, loaded.Version)
	}
	if loaded.Papers == nil {
		loaded.Papers = []*Paper{}
	}
	s.data = loaded
	return s, nil
}

// Path is where the data file lives.
func (s *Store) Path() string { return s.path }

// Read runs fn under a read lock. fn must not keep or change what it is given.
func (s *Store) Read(fn func(d *Data)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s.data)
}

// Write runs fn against a copy, saves the copy, and only then makes it the
// data. If fn or the save fails, memory and disk both keep what they had.
func (s *Store) Write(fn func(d *Data) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, err := json.Marshal(s.data)
	if err != nil {
		return fmt.Errorf("could not copy the data: %w", err)
	}
	next := &Data{}
	if err := json.Unmarshal(raw, next); err != nil {
		return fmt.Errorf("could not copy the data: %w", err)
	}
	if err := fn(next); err != nil {
		return err
	}
	if err := s.save(next); err != nil {
		return err
	}
	s.data = next
	return nil
}

func (s *Store) save(d *Data) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return fmt.Errorf("could not encode the data: %w", err)
	}
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("could not create %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, filepath.Base(s.path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("could not write beside %s: %w", s.path, err)
	}
	name := tmp.Name()
	defer os.Remove(name) // harmless once renamed
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("could not set permissions on %s: %w", name, err)
	}
	if _, err := tmp.Write(append(raw, '\n')); err != nil {
		tmp.Close()
		return fmt.Errorf("could not write %s: %w", name, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("could not flush %s: %w", name, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("could not close %s: %w", name, err)
	}
	if err := os.Rename(name, s.path); err != nil {
		return fmt.Errorf("could not replace %s: %w", s.path, err)
	}
	return nil
}

// snapshotDir is where one candidate's webcam images live. Paper and candidate
// ids are random hex the tool made itself, never names or roll numbers, so no
// identifier appears in a path.
func (s *Store) snapshotDir(paperID, candID string) string {
	return filepath.Join(s.path+".snapshots", paperID, candID)
}

func (s *Store) snapshotPath(paperID, candID string, n int) string {
	return filepath.Join(s.snapshotDir(paperID, candID), strconv.Itoa(n)+".jpg")
}

// writeSnapshot saves one image. It is called before the event that records
// it, and the caller removes it again if that record fails.
func (s *Store) writeSnapshot(paperID, candID string, n int, img []byte) (string, error) {
	dir := s.snapshotDir(paperID, candID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", fmt.Errorf("could not create the snapshot folder: %w", err)
	}
	p := s.snapshotPath(paperID, candID, n)
	if err := os.WriteFile(p, img, 0o600); err != nil {
		return "", fmt.Errorf("could not save the snapshot: %w", err)
	}
	return p, nil
}
