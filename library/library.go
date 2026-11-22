// Package library remembers the books opened lately and the page each was
// left at. It holds no UI and nothing of one platform.
package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// Book is a book opened lately.
type Book struct {
	Path  string `json:"path"`
	Title string `json:"title"`
	// Page is where the reader left it, counted from 0, of Pages.
	Page   int       `json:"page"`
	Pages  int       `json:"pages"`
	Opened time.Time `json:"opened"`
	// Recognition is how to recognize the text of pages without any:
	// nil until the reader first asks for it.
	Recognition *Recognition `json:"recognition,omitempty"`
}

// Recognition is a book's settings for recognizing text.
type Recognition struct {
	// Engine names the engine; "" for the best there is.
	Engine string `json:"engine,omitempty"`
	// Languages are BCP 47 tags, the most likely first.
	Languages []string `json:"languages,omitempty"`
	// Auto recognizes pages as they are shown.
	Auto bool `json:"auto,omitempty"`
}

// MaxBooks is how many books the list keeps.
const MaxBooks = 30

// File is the list kept in one JSON file. It is safe from any goroutine.
type File struct {
	path string
	mu   sync.Mutex
}

// OpenFile returns the list in the file at path, which need not exist yet.
func OpenFile(path string) *File { return &File{path: path} }

type fileFormat struct {
	Version int    `json:"version"`
	Books   []Book `json:"books"`
	// Tabs are the books open in the window, by path, and Active the
	// index of the one shown.
	Tabs   []string `json:"tabs,omitempty"`
	Active int      `json:"active,omitempty"`
}

func (f *File) load() ([]Book, error) {
	ff, err := f.read()
	return ff.Books, err
}

func (f *File) read() (fileFormat, error) {
	var ff fileFormat
	data, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return ff, nil
	}
	if err != nil {
		return ff, err
	}
	if err := json.Unmarshal(data, &ff); err != nil {
		return fileFormat{}, fmt.Errorf("library: %s: %w", f.path, err)
	}
	if ff.Version > 1 {
		return fileFormat{}, fmt.Errorf("library: %s is version %d, newer than this app", f.path, ff.Version)
	}
	return ff, nil
}

// save writes books to a temporary file and renames it over the old,
// keeping the tabs.
func (f *File) save(books []Book) error {
	ff, err := f.read()
	if err != nil {
		return err
	}
	ff.Books = books
	return f.write(ff)
}

func (f *File) write(ff fileFormat) error {
	ff.Version = 1
	data, err := json.MarshalIndent(ff, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f.path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), ".library-*.json")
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

// Recent returns the books, the last opened first.
func (f *File) Recent() ([]Book, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.load()
}

// Opened puts the book at path first, as opened now, with its title and
// page count, and returns it with the page it was left at.
func (f *File) Opened(path, title string, pages int) (Book, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	books, err := f.load()
	if err != nil {
		return Book{}, err
	}
	b := Book{Path: path}
	if i := slices.IndexFunc(books, func(x Book) bool { return x.Path == path }); i >= 0 {
		b = books[i]
		books = slices.Delete(books, i, i+1)
	}
	b.Title, b.Pages, b.Opened = title, pages, time.Now()
	if b.Page >= pages {
		b.Page = 0
	}
	books = append([]Book{b}, books...)
	if len(books) > MaxBooks {
		books = books[:MaxBooks]
	}
	return b, f.save(books)
}

// SetPage records the page the book at path is at, if it is in the list.
func (f *File) SetPage(path string, page int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	books, err := f.load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(books, func(x Book) bool { return x.Path == path })
	if i < 0 || books[i].Page == page {
		return nil
	}
	books[i].Page = page
	return f.save(books)
}

// SetRecognition records how to recognize the text of the book at path,
// if it is in the list.
func (f *File) SetRecognition(path string, r Recognition) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	books, err := f.load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(books, func(x Book) bool { return x.Path == path })
	if i < 0 {
		return nil
	}
	books[i].Recognition = &r
	return f.save(books)
}

// Remove takes the book at path off the list.
func (f *File) Remove(path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	books, err := f.load()
	if err != nil {
		return err
	}
	return f.save(slices.DeleteFunc(books, func(x Book) bool { return x.Path == path }))
}

// Tabs returns the books that were open in the window, by path, and the
// index of the one shown.
func (f *File) Tabs() ([]string, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	ff, err := f.read()
	return ff.Tabs, ff.Active, err
}

// SetTabs records the books open in the window, by path, and the index of
// the one shown.
func (f *File) SetTabs(paths []string, active int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	ff, err := f.read()
	if err != nil {
		return err
	}
	ff.Tabs, ff.Active = paths, active
	return f.write(ff)
}
