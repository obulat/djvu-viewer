//go:build !darwin

package pdfdoc

import (
	"image"

	djvu "github.com/obulat/go-djvu"
)

// Document is a PDF book; this system opens none.
type Document struct{}

func Open(path string) (*Document, error) { return nil, ErrUnsupported }

func (d *Document) Close()                                  {}
func (d *Document) PageCount() int                          { return 0 }
func (d *Document) PageInfo(i int) (djvu.PageInfo, error)   { return djvu.PageInfo{}, ErrUnsupported }
func (d *Document) Render(i, w, h int) (*image.RGBA, error) { return nil, ErrUnsupported }
func (d *Document) Words(i int) ([]djvu.Word, error)        { return nil, ErrUnsupported }
func (d *Document) Outline() ([]*djvu.Bookmark, error)      { return nil, ErrUnsupported }
func (d *Document) Links(i int) ([]djvu.Link, error)        { return nil, ErrUnsupported }
func (d *Document) Metadata() (map[string]string, error)    { return nil, ErrUnsupported }
func (d *Document) PageOf(url string, from int) (int, bool) { return 0, false }
