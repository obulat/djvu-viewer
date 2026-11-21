// Package wordlist keeps the words saved while reading, each with the
// sentence it was met in, and exports them for flashcards. It holds no UI
// and nothing of one platform, for the desktop and phones alike.
package wordlist

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Entry is a word saved while reading.
type Entry struct {
	ID       string `json:"id"`
	Word     string `json:"word"`
	Sentence string `json:"sentence"`
	// Translation and Note are the reader's own, and may be empty. A
	// dictionary could fill Translation in later.
	Translation string `json:"translation,omitempty"`
	Note        string `json:"note,omitempty"`
	// Book is the book's title as shown; Path is its file, when known.
	Book  string    `json:"book"`
	Path  string    `json:"path,omitempty"`
	Page  int       `json:"page"` // counted from 1
	Saved time.Time `json:"saved"`
}

// Store keeps entries. A file is one; a database or a phone's storage can
// be others.
type Store interface {
	// All returns the entries, oldest first.
	All() ([]Entry, error)
	// Add keeps e, giving it an ID and the time if it has none, and
	// returns it as kept.
	Add(e Entry) (Entry, error)
	// Update replaces the entry with e's ID.
	Update(e Entry) error
	// Delete removes the entry with id.
	Delete(id string) error
}

// ErrNotFound is returned for an ID no entry has.
var ErrNotFound = errors.New("wordlist: no such entry")

// File is a Store in one JSON file, written anew on each change. It is
// safe from any goroutine.
type File struct {
	path string
	mu   sync.Mutex
}

// OpenFile returns the store in the file at path, which need not exist
// yet.
func OpenFile(path string) *File { return &File{path: path} }

// fileFormat is the file's content: versioned, for changes to come.
type fileFormat struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

func (f *File) load() ([]Entry, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ff fileFormat
	if err := json.Unmarshal(data, &ff); err != nil {
		return nil, fmt.Errorf("wordlist: %s: %w", f.path, err)
	}
	if ff.Version > 1 {
		return nil, fmt.Errorf("wordlist: %s is version %d, newer than this app", f.path, ff.Version)
	}
	return ff.Entries, nil
}

// save writes entries to a temporary file and renames it over the old,
// so that a crash leaves one or the other whole.
func (f *File) save(entries []Entry) error {
	data, err := json.MarshalIndent(fileFormat{Version: 1, Entries: entries}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".words-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.path)
}

func (f *File) All() ([]Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load()
}

func (f *File) Add(e Entry) (Entry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries, err := f.load()
	if err != nil {
		return Entry{}, err
	}
	if e.ID == "" {
		e.ID = newID()
	}
	if e.Saved.IsZero() {
		e.Saved = time.Now()
	}
	if err := f.save(append(entries, e)); err != nil {
		return Entry{}, err
	}
	return e, nil
}

func (f *File) Update(e Entry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries, err := f.load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(entries, func(x Entry) bool { return x.ID == e.ID })
	if i < 0 {
		return ErrNotFound
	}
	entries[i] = e
	return f.save(entries)
}

func (f *File) Delete(id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	entries, err := f.load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(entries, func(x Entry) bool { return x.ID == id })
	if i < 0 {
		return ErrNotFound
	}
	return f.save(slices.Delete(entries, i, i+1))
}

func newID() string {
	var b [8]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
