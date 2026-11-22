//go:build !darwin

package pdfdoc

import (
	"image"

	"djvu-viewer/godjvu"
)

// Document is a PDF book; this system opens none.
type Document struct{}

func Open(path string) (*Document, error) { return nil, ErrUnsupported }

func (d *Document) Close()                                  {}
func (d *Document) PageCount() int                          { return 0 }
func (d *Document) PageInfo(i int) (godjvu.PageInfo, error) { return godjvu.PageInfo{}, ErrUnsupported }
func (d *Document) Render(i, w, h int) (*image.RGBA, error) { return nil, ErrUnsupported }
func (d *Document) Words(i int) ([]godjvu.Word, error)      { return nil, ErrUnsupported }
func (d *Document) Outline() ([]*godjvu.Bookmark, error)    { return nil, ErrUnsupported }
func (d *Document) Links(i int) ([]godjvu.Link, error)      { return nil, ErrUnsupported }
func (d *Document) Metadata() (map[string]string, error)    { return nil, ErrUnsupported }
func (d *Document) PageOf(url string, from int) (int, bool) { return 0, false }
