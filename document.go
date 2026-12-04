package main

import (
	"image"
	"path/filepath"
	"strings"

	"github.com/obulat/djvu-viewer/pdfdoc"
	djvu "github.com/obulat/go-djvu"
)

// document is a book of pages, as DjVu and PDF have: what the viewer
// shows, selects, searches and recognizes of it. It is safe from any
// goroutine.
type document interface {
	PageCount() int
	// PageInfo, Words and Links measure in the page's pixels.
	PageInfo(i int) (djvu.PageInfo, error)
	Render(i, w, h int) (*image.RGBA, error)
	Words(i int) ([]djvu.Word, error)
	Links(i int) ([]djvu.Link, error)
	Outline() ([]*djvu.Bookmark, error)
	PageOf(url string, from int) (int, bool)
	Metadata() (map[string]string, error)
	Close()
}

// djvuDocument is a DjVu book as a document.
type djvuDocument struct{ *djvu.Document }

func (d djvuDocument) Links(i int) ([]djvu.Link, error) {
	a, err := d.Annotations(i)
	if err != nil {
		return nil, err
	}
	return a.Links, nil
}

// bookExtensions are the extensions of the books the viewer opens.
var bookExtensions = []string{"djvu", "djv", "pdf", "epub"}

// pathExt is path's extension, without its dot.
func pathExt(path string) string { return strings.TrimPrefix(filepath.Ext(path), ".") }

// isBook reports whether path names a book the viewer opens.
func isBook(path string) bool {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	for _, e := range bookExtensions {
		if ext == e {
			return true
		}
	}
	return false
}

// openDocument opens the book at path, as its extension says.
func openDocument(path string) (document, error) {
	if strings.EqualFold(filepath.Ext(path), ".pdf") {
		d, err := pdfdoc.Open(path)
		if err != nil {
			return nil, err
		}
		return d, nil
	}
	d, err := djvu.Open(path)
	if err != nil {
		return nil, err
	}
	return djvuDocument{d}, nil
}
