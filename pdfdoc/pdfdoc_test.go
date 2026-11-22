//go:build darwin

package pdfdoc

import (
	"os"
	"strings"
	"testing"
	"time"
)

// testdata/hello.pdf is a text file printed by cupsfilter: four lines,
// one of them Russian, on a Letter page.
func TestHello(t *testing.T) {
	d, err := Open("testdata/hello.pdf")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if d.PageCount() != 1 {
		t.Fatalf("%d pages", d.PageCount())
	}
	info, err := d.PageInfo(0)
	if err != nil || info.Width != 2550 || info.Height != 3300 || info.DPI != DPI {
		t.Fatalf("info %+v, %v", info, err)
	}
	ws, err := d.Words(0)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, w := range ws {
		texts = append(texts, w.Text)
	}
	if got := strings.Join(texts, " "); !strings.Contains(got, "Hello PDF world Second line") || !strings.Contains(got, "Маленькая книжка") {
		t.Fatalf("words %q", got)
	}
	// Words on a line share it, and are left to right; lines go down.
	if ws[0].Line != ws[2].Line || ws[3].Line == ws[0].Line || ws[1].Box.Min.X <= ws[0].Box.Max.X-1 || ws[3].Box.Min.Y <= ws[0].Box.Min.Y {
		t.Fatalf("layout %+v", ws[:4])
	}
	// The words are where the ink is.
	img, err := d.Render(0, info.Width/2, info.Height/2)
	if err != nil {
		t.Fatal(err)
	}
	b := ws[0].Box
	dark := 0
	for y := b.Min.Y / 2; y < b.Max.Y/2; y++ {
		for x := b.Min.X / 2; x < b.Max.X/2; x++ {
			if img.RGBAAt(x, y).R < 128 {
				dark++
			}
		}
	}
	if dark < 20 {
		t.Errorf("no ink in %q's box %v", ws[0].Text, b)
	}
	if c := img.RGBAAt(5, 5); c.R != 255 || c.A != 255 {
		t.Errorf("corner %v, want white", c)
	}
	if _, err := d.Render(0, 70000, 70000); err == nil {
		t.Error("rendered 70000x70000")
	}
}

// PDF_TEST_FILE, if set, opens and renders quickly, outline and all.
func TestBook(t *testing.T) {
	path := os.Getenv("PDF_TEST_FILE")
	if path == "" {
		t.Skip("set PDF_TEST_FILE")
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	info, _ := d.PageInfo(0)
	start := time.Now()
	for i := range min(d.PageCount(), 5) {
		if _, err := d.Render(i, info.Width/3, info.Height/3); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d pages, %dx%d; 5 renders at a third in %v", d.PageCount(), info.Width, info.Height, time.Since(start))
	o, _ := d.Outline()
	m, _ := d.Metadata()
	ws, _ := d.Words(min(d.PageCount()-1, 3))
	t.Logf("outline %d entries, metadata %v, %d words on page 4", len(o), m, len(ws))
}
