package epub

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// write makes an EPUB of files in a temporary folder.
func write(t *testing.T, files map[string]string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "book.epub")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	for name, data := range files {
		w, _ := z.Create(name)
		w.Write([]byte(data))
	}
	z.Close()
	f.Close()
	return p
}

const container = `<?xml version="1.0"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`

func pngData() string {
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.String()
}

func book3(t *testing.T) string {
	return write(t, map[string]string{
		"mimetype":               "application/epub+zip",
		"META-INF/container.xml": container,
		"OEBPS/content.opf": `<?xml version="1.0"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
<metadata xmlns:dc="http://purl.org/dc/elements/1.1/">
<dc:title>Маленькая книжка</dc:title><dc:creator>А. Р. Лурия</dc:creator><dc:creator>Editor</dc:creator>
<dc:language>ru</dc:language><dc:date>1968-01-01</dc:date>
</metadata>
<manifest>
<item id="nav" href="nav.xhtml" media-type="application/xhtml+xml" properties="nav"/>
<item id="c1" href="text/one.xhtml" media-type="application/xhtml+xml"/>
<item id="c2" href="text/two%20b.xhtml" media-type="application/xhtml+xml"/>
<item id="pic" href="img/p.png" media-type="image/png"/>
</manifest>
<spine><itemref idref="c1"/><itemref idref="c2"/></spine>
</package>`,
		"OEBPS/nav.xhtml": `<html xmlns="http://www.w3.org/1999/xhtml" xmlns:epub="http://www.idpf.org/2007/ops"><body>
<nav epub:type="toc"><ol>
<li><a href="text/one.xhtml">Глава первая</a>
  <ol><li><a href="text/one.xhtml#s2">Раздел</a></li></ol></li>
<li><a href="text/two%20b.xhtml">Chapter Two</a></li>
</ol></nav></body></html>`,
		"OEBPS/text/one.xhtml": `<?xml version="1.0" encoding="utf-8"?>
<html xmlns="http://www.w3.org/1999/xhtml"><head><title>skip me</title><style>p{}</style></head><body>
<h1>Глава   первая</h1>
<p>Он  <b>помнил</b> всё,
   <i>буквально</i> всё&nbsp;&mdash; <a href="two%20b.xhtml#end">дальше</a>.</p>
<p id="s2">Second<br/>line</p>
<ul><li>one</li><li>two <ul><li>nested</li></ul></li></ul>
<img src="../img/p.png" alt=""/>
<pre>  keep
    spaces</pre>
<hr/>
<p>See <a href="https://example.com/x">the site</a>.</p>
</body></html>`,
		"OEBPS/text/two b.xhtml": `<html><body><h2>Chapter Two</h2><p>Middle.</p><p id="end">The end.</p></body></html>`,
		"OEBPS/img/p.png":        pngData(),
	})
}

func texts(b *Book) []string {
	var out []string
	for _, bl := range b.Blocks {
		out = append(out, bl.Text())
	}
	return out
}

func TestEPUB3(t *testing.T) {
	b, err := Open(book3(t))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Metadata["title"] != "Маленькая книжка" || b.Metadata["author"] != "А. Р. Лурия and Editor" || b.Metadata["year"] != "1968" || b.Metadata["language"] != "ru" {
		t.Errorf("metadata %q", b.Metadata)
	}
	want := []string{
		"Глава первая",
		"Он помнил всё, буквально всё — дальше.",
		"Second\nline",
		"one", "two", "nested",
		"",
		"  keep\n    spaces",
		"",
		"See the site.",
		"Chapter Two", "Middle.", "The end.",
	}
	got := texts(b)
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("blocks\n%q\nwant\n%q", got, want)
	}
	bl := b.Blocks
	if bl[0].Kind != Heading || bl[0].Level != 1 || bl[10].Level != 2 {
		t.Errorf("headings %+v %+v", bl[0], bl[10])
	}
	if sp := bl[1].Spans; len(sp) != 7 || !sp[1].Bold || !sp[3].Italic || sp[3].Text != "буквально" || sp[5].Link == "" {
		t.Errorf("spans %+v", sp)
	}
	// The link to the next chapter's paragraph leads to block 13.
	for _, sp := range bl[1].Spans {
		if sp.Text == "дальше" {
			if n, ok := b.BlockOf(sp.Link); !ok || n != 12 {
				t.Errorf("link %q leads to %d, %v", sp.Link, n, ok)
			}
		}
	}
	if bl[5].Kind != Item || bl[5].Level != 2 || bl[3].Level != 1 {
		t.Errorf("list levels %d %d", bl[3].Level, bl[5].Level)
	}
	if bl[6].Kind != Picture || bl[6].Image != "OEBPS/img/p.png" || bl[7].Kind != Pre || bl[8].Kind != Rule {
		t.Errorf("picture, pre, rule %+v %+v %+v", bl[6], bl[7], bl[8])
	}
	if sp := bl[9].Spans; len(sp) != 3 || sp[1].Link != "https://example.com/x" {
		t.Errorf("web link %+v", sp)
	}
	if w, h, err := b.ImageSize(bl[6].Image); err != nil || w != 4 || h != 3 {
		t.Errorf("image size %dx%d, %v", w, h, err)
	}
	img, err := b.Image(bl[6].Image)
	if err != nil || img.Bounds().Dx() != 4 {
		t.Errorf("image %v, %v", img, err)
	}
	if len(b.Chapters) != 2 || b.Chapters[1].First != 10 || bl[11].Chapter != 1 {
		t.Errorf("chapters %+v", b.Chapters)
	}
	c := b.Contents
	if len(c) != 2 || c[0].Title != "Глава первая" || c[0].Block != 0 || len(c[0].Children) != 1 || c[0].Children[0].Block != 2 || c[1].Block != 10 {
		t.Errorf("contents %+v", c)
	}
}

func TestEPUB2(t *testing.T) {
	p := write(t, map[string]string{
		"META-INF/container.xml": container,
		"OEBPS/content.opf": `<package xmlns="http://www.idpf.org/2007/opf" version="2.0">
<metadata><dc:title xmlns:dc="http://purl.org/dc/elements/1.1/">Old</dc:title></metadata>
<manifest><item id="ncx" href="toc.ncx" media-type="application/x-dtbncx+xml"/>
<item id="a" href="a.html" media-type="application/xhtml+xml"/></manifest>
<spine toc="ncx"><itemref idref="a"/></spine></package>`,
		"OEBPS/toc.ncx": `<ncx><navMap>
<navPoint><navLabel><text>Part I</text></navLabel><content src="a.html"/>
  <navPoint><navLabel><text> Inner </text></navLabel><content src="a.html#x"/></navPoint>
</navPoint></navMap></ncx>`,
		"OEBPS/a.html": `<html><body><p>first</p><div><span id="x">second</span></div></body></html>`,
	})
	b, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if b.Metadata["title"] != "Old" || len(b.Blocks) != 2 {
		t.Fatalf("metadata %q, blocks %q", b.Metadata, texts(b))
	}
	c := b.Contents
	if len(c) != 1 || c[0].Title != "Part I" || len(c[0].Children) != 1 || c[0].Children[0].Title != "Inner" || c[0].Children[0].Block != 1 {
		t.Errorf("contents %+v %+v", c, c[0].Children)
	}
}

func TestNotEPUB(t *testing.T) {
	if _, err := Open(write(t, map[string]string{"a.txt": "x"})); err == nil {
		t.Error("opened a zip without a container")
	}
}

// EPUB_TEST_DIR, if set, opens up to 40 of its books, timing them.
func TestCorpus(t *testing.T) {
	dir := os.Getenv("EPUB_TEST_DIR")
	if dir == "" {
		t.Skip("set EPUB_TEST_DIR")
	}
	n, failed := 0, 0
	var slowest time.Duration
	filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if n >= 40 || err != nil || !strings.EqualFold(filepath.Ext(p), ".epub") {
			return nil
		}
		n++
		start := time.Now()
		b, err := Open(p)
		slowest = max(slowest, time.Since(start))
		if err != nil {
			failed++
			t.Logf("%s: %v", filepath.Base(p), err)
			return nil
		}
		if len(b.Blocks) < 3 {
			t.Logf("%s: %d blocks", filepath.Base(p), len(b.Blocks))
		}
		b.Close()
		return nil
	})
	t.Logf("%d books, %d failed, slowest %v", n, failed, slowest)
}

// A fixed-layout book's words set a letter at a time read as words.
func TestFixedLayout(t *testing.T) {
	p := write(t, map[string]string{
		"META-INF/container.xml": container,
		"OEBPS/content.opf": `<package xmlns="http://www.idpf.org/2007/opf" version="3.0">
<metadata><meta property="rendition:layout">pre-paginated</meta></metadata>
<manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine><itemref idref="a"/></spine></package>`,
		"OEBPS/a.xhtml": `<html><body><div>E</div><div>N</div><div>D</div><p id="x">Normal text.</p></body></html>`,
	})
	b, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if !b.Fixed || strings.Join(texts(b), "|") != "END|Normal text." {
		t.Fatalf("fixed %v, blocks %q", b.Fixed, texts(b))
	}
	if i := b.anchors["OEBPS/a.xhtml#x"]; i != 1 {
		t.Errorf("anchor at %d", i)
	}
}
