package booklet

import (
	"bytes"
	"image"
	"image/color"
	"os"
	"regexp"
	"strconv"
	"testing"

	djvu "github.com/obulat/go-djvu"
)

// fakeBook has pages of one size, gray or colored.
type fakeBook struct {
	pages int
	color bool
}

func (f fakeBook) PageCount() int { return f.pages }

func (f fakeBook) PageInfo(int) (djvu.PageInfo, error) {
	return djvu.PageInfo{Width: 500, Height: 800, DPI: 100}, nil
}

func (f fakeBook) Render(_, w, h int) (*image.RGBA, error) {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	c := color.RGBA{200, 200, 200, 255}
	if f.color {
		c = color.RGBA{200, 50, 50, 255}
	}
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return img, nil
}

func TestWrite(t *testing.T) {
	var out bytes.Buffer
	var calls []int
	err := Write(&out, fakeBook{pages: 6}, Options{}, func(done, total int) {
		calls = append(calls, done)
		if total != 4 {
			t.Errorf("total %d sides, want 4", total)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	pdf := out.Bytes()

	if n := len(regexp.MustCompile(`/Type /Page /`).FindAll(pdf, -1)); n != 4 {
		t.Errorf("%d PDF pages, want 4 sides of 2 sheets", n)
	}
	// 6 pages on 8 positions: two are blank.
	if n := bytes.Count(pdf, []byte("/Subtype /Image")); n != 6 {
		t.Errorf("%d images, want 6", n)
	}
	if !bytes.Contains(pdf, []byte("/DeviceGray")) {
		t.Error("gray pages not written as gray")
	}
	if len(calls) != 4 || calls[3] != 4 {
		t.Errorf("progress calls %v", calls)
	}

	// Each cross-reference entry points at its object.
	m := regexp.MustCompile(`startxref\n(\d+)`).FindSubmatch(pdf)
	if m == nil {
		t.Fatal("no startxref")
	}
	xref, _ := strconv.Atoi(string(m[1]))
	entries := regexp.MustCompile(`(\d{10}) 00000 n `).FindAllSubmatch(pdf[xref:], -1)
	for i, e := range entries {
		off, _ := strconv.Atoi(string(e[1]))
		want := strconv.Itoa(i+1) + " 0 obj"
		if !bytes.HasPrefix(pdf[off:], []byte(want)) {
			t.Errorf("xref entry %d points at %q", i+1, pdf[off:min(off+12, len(pdf))])
		}
	}
}

func TestWriteKeepsColor(t *testing.T) {
	var out bytes.Buffer
	if err := Write(&out, fakeBook{pages: 2, color: true}, Options{Paper: Letter}, nil); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out.Bytes(), []byte("/DeviceGray")) {
		t.Error("colored pages written as gray")
	}
	if !bytes.Contains(out.Bytes(), []byte("/MediaBox [0 0 792.00 612.00]")) {
		t.Error("Letter sheets are not landscape 792×612 points")
	}
}

// DJVU_BOOKLET_OUT=out.pdf with DJVU_TEST_FILE writes a real book's booklet
// to look at.
func TestWriteRealBook(t *testing.T) {
	path, out := os.Getenv("DJVU_TEST_FILE"), os.Getenv("DJVU_BOOKLET_OUT")
	if path == "" || out == "" {
		t.Skip("set DJVU_TEST_FILE and DJVU_BOOKLET_OUT")
	}
	doc, err := djvu.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := Write(f, doc, Options{}, nil); err != nil {
		t.Fatal(err)
	}
}
