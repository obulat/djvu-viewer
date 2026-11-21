package ocr

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"sync"
)

// Cache keeps the words recognized in books, a file to a book in a
// folder, so that a page is recognized once. It is safe from any
// goroutine.
type Cache struct {
	dir string
	mu  sync.Mutex
}

// NewCache returns the cache in the folder dir, made when first written.
func NewCache(dir string) *Cache { return &Cache{dir: dir} }

// PageText is what was recognized on a page: its words, in the page's
// pixels as shown, and how.
type PageText struct {
	Engine    string   `json:"engine"`
	Languages []string `json:"languages,omitempty"`
	Words     []Word   `json:"words"`
}

// BookText is what was recognized in a book, by page from 0.
type BookText struct {
	Version int               `json:"version"`
	Path    string            `json:"path"`
	Pages   int               `json:"pages"`
	Text    map[int]*PageText `json:"text"`
}

func (w Word) MarshalJSON() ([]byte, error) {
	return json.Marshal(struct {
		T string `json:"t"`
		B [4]int `json:"b"`
		L int    `json:"l"`
	}{w.Text, [4]int{w.Box.Min.X, w.Box.Min.Y, w.Box.Max.X, w.Box.Max.Y}, w.Line})
}

func (w *Word) UnmarshalJSON(data []byte) error {
	var v struct {
		T string `json:"t"`
		B [4]int `json:"b"`
		L int    `json:"l"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	*w = Word{Text: v.T, Box: image.Rect(v.B[0], v.B[1], v.B[2], v.B[3]), Line: v.L}
	return nil
}

func (c *Cache) file(path string) string {
	sum := sha256.Sum256([]byte(path))
	return filepath.Join(c.dir, hex.EncodeToString(sum[:12])+".json")
}

// Load returns what was recognized in the book at path, of pages pages;
// nothing if it was another book of that path, with other pages.
func (c *Cache) Load(path string, pages int) (*BookText, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	empty := &BookText{Version: 1, Path: path, Pages: pages, Text: map[int]*PageText{}}
	data, err := os.ReadFile(c.file(path))
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return nil, err
	}
	var b BookText
	if err := json.Unmarshal(data, &b); err != nil {
		return nil, fmt.Errorf("ocr: %s: %w", c.file(path), err)
	}
	if b.Version != 1 || b.Path != path || b.Pages != pages || b.Text == nil {
		return empty, nil
	}
	return &b, nil
}

// Save writes b, through a temporary file renamed over the old.
func (c *Cache) Save(b *BookText) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.dir, ".ocr-*.json")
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
	return os.Rename(tmp.Name(), c.file(b.Path))
}
