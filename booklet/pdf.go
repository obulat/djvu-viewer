package booklet

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"

	djvu "github.com/obulat/go-djvu"
)

// Paper is a paper size in PDF points, portrait.
type Paper struct {
	Name          string
	Width, Height float64
}

// Paper sizes.
var (
	A4     = Paper{"A4", 595.28, 841.89}
	Letter = Paper{"Letter", 612, 792}
)

// Source is a book to print: a *djvu.Document.
type Source interface {
	PageCount() int
	PageInfo(i int) (djvu.PageInfo, error)
	Render(i, w, h int) (*image.RGBA, error)
}

// Options configure Write.
type Options struct {
	Paper Paper
	// Signature is the number of pages folded together, as for Impose.
	Signature int
	// DPI is the resolution pages are printed at, no finer than their scans.
	DPI int
	// Margin is the space around each page, in points; the fold gets half.
	Margin float64
	// Quality is the JPEG quality of the pages, 1–100.
	Quality int
}

func (o *Options) defaults() {
	if o.Paper.Width == 0 {
		o.Paper = A4
	}
	if o.DPI == 0 {
		o.DPI = 300
	}
	if o.Margin == 0 {
		o.Margin = 18
	}
	if o.Quality == 0 {
		o.Quality = 85
	}
}

// Write writes the booklet of src as a PDF to w: one landscape page for each
// side of each sheet, to print double-sided, flipping on the short edge.
// progress, if not nil, is called after each side with how many of how many
// are done.
func Write(w io.Writer, src Source, opts Options, progress func(done, total int)) error {
	opts.defaults()
	sides := Impose(src.PageCount(), opts.Signature)
	if len(sides) == 0 {
		return errors.New("booklet: the book has no pages")
	}
	p := newPDFWriter(w)
	sheetW, sheetH := opts.Paper.Height, opts.Paper.Width // landscape
	half := sheetW / 2

	var pageRefs []int
	for n, side := range sides {
		var content bytes.Buffer
		var images []int
		for i, page := range []int{side.Left, side.Right} {
			if page == Blank {
				continue
			}
			// The page's room: its half of the sheet, with half a margin
			// at the fold.
			x0, x1 := opts.Margin, half-opts.Margin/2
			if i == 1 {
				x0, x1 = half+opts.Margin/2, sheetW-opts.Margin
			}
			ref, rect, err := p.pageImage(src, page, x0, opts.Margin, x1-x0, sheetH-2*opts.Margin, opts)
			if err != nil {
				return err
			}
			images = append(images, ref)
			fmt.Fprintf(&content, "q %.2f 0 0 %.2f %.2f %.2f cm /Im%d Do Q\n",
				rect.w, rect.h, rect.x, rect.y, len(images)-1)
		}
		contentRef := p.stream("", content.Bytes())
		var xobjects bytes.Buffer
		for i, ref := range images {
			fmt.Fprintf(&xobjects, "/Im%d %d 0 R ", i, ref)
		}
		pageRefs = append(pageRefs, p.object(fmt.Sprintf(
			"<< /Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Contents %d 0 R /Resources << /XObject << %s>> >> >>",
			pagesRef, sheetW, sheetH, contentRef, xobjects.String())))
		if progress != nil {
			progress(n+1, len(sides))
		}
	}
	return p.finish(pageRefs)
}

type rect struct{ x, y, w, h float64 }

// pageImage renders page to fit a box of w×h points at (x, y), centered, and
// writes it as an image object.
func (p *pdfWriter) pageImage(src Source, page int, x, y, w, h float64, opts Options) (int, rect, error) {
	info, err := src.PageInfo(page)
	if err != nil {
		return 0, rect{}, err
	}
	pw, ph := float64(info.Width), float64(info.Height)
	s := min(w/pw, h/ph)
	r := rect{x: x + (w-pw*s)/2, y: y + (h-ph*s)/2, w: pw * s, h: ph * s}

	// Pixels for opts.DPI on paper, but no more than the scan has.
	px := min(s/72*float64(opts.DPI), 1)
	img, err := src.Render(page, max(1, int(math.Round(pw*px))), max(1, int(math.Round(ph*px))))
	if err != nil {
		return 0, rect{}, err
	}
	var data bytes.Buffer
	var enc image.Image = img
	colorSpace := "/DeviceRGB"
	if g := grayOf(img); g != nil {
		enc, colorSpace = g, "/DeviceGray"
	}
	if err := jpeg.Encode(&data, enc, &jpeg.Options{Quality: opts.Quality}); err != nil {
		return 0, rect{}, err
	}
	b := img.Bounds()
	ref := p.stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace %s /BitsPerComponent 8 /Filter /DCTDecode",
		b.Dx(), b.Dy(), colorSpace), data.Bytes())
	return ref, r, nil
}

// grayOf returns img as gray when all its pixels are, as text scans are, for
// a third of the size; nil otherwise.
func grayOf(img *image.RGBA) *image.Gray {
	for i := 0; i < len(img.Pix); i += 4 {
		if img.Pix[i] != img.Pix[i+1] || img.Pix[i] != img.Pix[i+2] {
			return nil
		}
	}
	g := image.NewGray(img.Bounds())
	for i, j := 0, 0; i < len(img.Pix); i, j = i+4, j+1 {
		g.Pix[j] = img.Pix[i]
	}
	return g
}

// The catalog and the page tree take the first object numbers; the tree is
// written last, once its pages are known.
const (
	catalogRef = 1
	pagesRef   = 2
)

// pdfWriter writes the objects of a PDF as they come, keeping their offsets
// for the cross-reference table.
type pdfWriter struct {
	w       *bufio.Writer
	n       int64
	offsets map[int]int64
	next    int
	err     error
}

func newPDFWriter(w io.Writer) *pdfWriter {
	p := &pdfWriter{w: bufio.NewWriter(w), offsets: map[int]int64{}, next: pagesRef + 1}
	p.write("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	p.objectAt(catalogRef, fmt.Sprintf("<< /Type /Catalog /Pages %d 0 R >>", pagesRef))
	return p
}

func (p *pdfWriter) write(s string) {
	if p.err != nil {
		return
	}
	n, err := p.w.WriteString(s)
	p.n += int64(n)
	p.err = err
}

func (p *pdfWriter) objectAt(ref int, body string) {
	p.offsets[ref] = p.n
	p.write(fmt.Sprintf("%d 0 obj\n%s\nendobj\n", ref, body))
}

func (p *pdfWriter) object(body string) int {
	ref := p.next
	p.next++
	p.objectAt(ref, body)
	return ref
}

// stream writes a stream object whose dictionary holds dict and its length.
func (p *pdfWriter) stream(dict string, data []byte) int {
	ref := p.next
	p.next++
	p.offsets[ref] = p.n
	p.write(fmt.Sprintf("%d 0 obj\n<< %s /Length %d >>\nstream\n", ref, dict, len(data)))
	p.write(string(data))
	p.write("\nendstream\nendobj\n")
	return ref
}

func (p *pdfWriter) finish(pages []int) error {
	var kids bytes.Buffer
	for _, ref := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", ref)
	}
	p.objectAt(pagesRef, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), len(pages)))

	xref := p.n
	p.write(fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", p.next))
	for ref := 1; ref < p.next; ref++ {
		p.write(fmt.Sprintf("%010d 00000 n \n", p.offsets[ref]))
	}
	p.write(fmt.Sprintf("trailer\n<< /Size %d /Root %d 0 R >>\nstartxref\n%d\n%%%%EOF\n", p.next, catalogRef, xref))
	if p.err != nil {
		return p.err
	}
	return p.w.Flush()
}
