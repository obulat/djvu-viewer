package main

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/obulat/djvu-viewer/epub"

	"github.com/egoist/mygo/ui"
)

// testEPUB writes a small EPUB of two chapters.
func testEPUB(t *testing.T) string {
	t.Helper()
	files := map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`,
		"c.opf": `<package xmlns="http://www.idpf.org/2007/opf"><metadata xmlns:dc="http://purl.org/dc/elements/1.1/"><dc:title>Память</dc:title></metadata>
<manifest><item id="nav" href="nav.xhtml" properties="nav" media-type="application/xhtml+xml"/>
<item id="a" href="a.xhtml" media-type="application/xhtml+xml"/><item id="b" href="b.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine><itemref idref="a"/><itemref idref="b"/></spine></package>`,
		"nav.xhtml": `<html><body><nav type="toc"><ol><li><a href="a.xhtml">Первая</a></li><li><a href="b.xhtml">Вторая</a></li></ol></nav></body></html>`,
		"a.xhtml":   `<html><body><h1>Первая</h1><p>Он <b>помнил</b> всё. Буквально всё.</p><p>Ещё абзац.</p></body></html>`,
		"b.xhtml":   `<html><body><h1>Вторая</h1><p>Здесь конец книги.</p></body></html>`,
	}
	p := filepath.Join(t.TempDir(), "Память.epub")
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

// An EPUB shows in pages: its chapters, contents and search work, its
// text sizes up and down, and a word double-clicked saves with its
// sentence.
func TestOpenEPUB(t *testing.T) {
	v, tt, pump := newTestViewer(t)
	v.open(testEPUB(t))
	pump()
	if v.openErr != nil || v.ebook == nil || v.doc != nil {
		t.Fatalf("open: %v", v.openErr)
	}
	tt.Frame()
	if !tt.HasText("Ещё абзац.") || !tt.HasText("1 of 1 · Ch. 1 / 2") || tt.HasText("Здесь конец книги.") {
		t.Fatalf("texts %q", tt.Texts())
	}

	// Double-clicking a word selects it; ⌘S saves it with its sentence.
	r, ok := tt.Find("Он помнил всё. Буквально всё.")
	if !ok {
		t.Fatalf("no paragraph: %q", tt.Texts())
	}
	// The second word, three letters in, at 18 DIPs.
	x, y := r.X+3.5*v.textSize, r.Y+v.textSize*0.6
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	tt.Frame()
	v.saveEbookWord()
	if !v.saving.open || v.saving.Word != "помнил" || v.saving.Sentence != "Он помнил всё." || v.saving.Page != 2 {
		t.Fatalf("saving %+v, selection %+v", v.saving, v.ebookSel)
	}
	v.saving.open = false

	if err := tt.Click("Next page"); err != nil {
		t.Fatal(err)
	}
	pump()
	tt.Frame()
	if v.page != v.ebook.Chapters[1].First || !tt.HasText("Здесь конец книги.") || tt.HasText("Ещё абзац.") {
		t.Fatalf("next page: block %d, texts %q", v.page, tt.Texts())
	}

	v.togglePanel(panelContents)
	pump()
	if err := tt.Click("Первая"); err != nil {
		t.Fatal(err)
	}
	pump()
	tt.Frame()
	if v.page != 0 || !tt.HasText("Ещё абзац.") {
		t.Errorf("contents went to block %d", v.page)
	}

	v.search.query = "конец"
	v.startSearch()
	pump()
	tt.Frame()
	if len(v.search.hits) != 1 || v.page != v.search.hits[0].page || !strings.Contains(v.search.hits[0].snippet, "конец книги") || !tt.HasText("конец") {
		t.Errorf("search: hits %+v, at block %d", v.search.hits, v.page)
	}

	size := v.textSize
	tt.Key(ui.Cmd, ui.KeyEqual)
	tt.Frame()
	if v.textSize <= size {
		t.Errorf("text size %v after ⌘=, was %v", v.textSize, size)
	}
	if a, ok := tt.Access("Booklet…"); !ok || !a.Disabled {
		t.Errorf("Booklet for an EPUB: %+v", a)
	}

	// Scrolling shows the whole book in a column.
	v.ebookLayoutName = ebookLayouts[ebookScroll]
	v.goTo(0)
	pump()
	tt.Frame()
	if !tt.HasText("Ещё абзац.") || !tt.HasText("Chapter 1 / 2") {
		t.Errorf("scroll: texts %q", tt.Texts())
	}
}

// longEPUB writes an EPUB of a chapter long enough for many pages: a
// heading, then paragraphs of numbered sentences, a heading partway.
func longEPUB(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("<html><body><h1>Long</h1>")
	for i := range 60 {
		if i == 30 {
			b.WriteString("<h2>Middle part</h2>")
		}
		b.WriteString("<p>")
		for k := range 6 {
			fmt.Fprintf(&b, "Sentence %d.%d of the long chapter, which runs on a while. ", i, k)
		}
		b.WriteString("</p>")
	}
	b.WriteString("</body></html>")
	files := map[string]string{
		"META-INF/container.xml": `<container><rootfiles><rootfile full-path="c.opf"/></rootfiles></container>`,
		"c.opf":                  `<package xmlns="http://www.idpf.org/2007/opf"><metadata/><manifest><item id="a" href="a.xhtml" media-type="application/xhtml+xml"/></manifest><spine><itemref idref="a"/></spine></package>`,
		"a.xhtml":                b.String(),
	}
	p := filepath.Join(t.TempDir(), "long.epub")
	f, _ := os.Create(p)
	z := zip.NewWriter(f)
	for name, data := range files {
		w, _ := z.Create(name)
		w.Write([]byte(data))
	}
	z.Close()
	f.Close()
	return p
}

// A long chapter cuts into pages that hold every word once, in order, no
// page fuller than it is high; paragraphs cut between lines; a heading
// never ends a page; two pages show side by side and turn together.
func TestEPUBPages(t *testing.T) {
	v, tt, pump := newTestViewer(t)
	v.open(longEPUB(t))
	pump()
	tt.Frame()
	w, h, _ := v.ebookPageSize()
	p := v.paginate(w, h)
	pages := v.chapterPages(p, 0)
	if len(pages) < 5 {
		t.Fatalf("%d pages for 60 long paragraphs", len(pages))
	}
	b := v.ebook
	next := map[int]int{} // the rune each block's next piece starts at
	cutParas := 0
	for i, pg := range pages {
		for k, pc := range pg {
			if pc.from != next[pc.block] {
				t.Fatalf("page %d: block %d from %d, want %d", i+1, pc.block, pc.from, next[pc.block])
			}
			if pc.from > 0 {
				cutParas++
			}
			next[pc.block] = pc.to
			if k == len(pg)-1 && i < len(pages)-1 && b.Blocks[pc.block].Kind == epub.Heading {
				t.Errorf("page %d ends with a heading", i+1)
			}
		}
	}
	for i, bl := range b.Blocks {
		if n := len([]rune(bl.Text())); next[i] != n {
			t.Fatalf("block %d covered to %d of %d", i, next[i], n)
		}
	}
	if cutParas == 0 {
		t.Error("no paragraph cut across pages")
	}
	// What shows fits the page: on each of the first pages, its last
	// paragraph ends above the page's bottom.
	for i := range 4 {
		v.ebookAt = pageAt{0, i}
		pc := pages[i][0]
		v.setPage(pc.block)
		v.pageRune = pc.from
		tt.Frame()
		tt.Frame()
		box, ok := tt.Find(fmt.Sprintf("Page %d of chapter 1", i+1))
		last := pages[i][len(pages[i])-1]
		text, ok2 := tt.Find(string([]rune(b.Blocks[last.block].Text())[last.from:last.to]))
		if !ok || !ok2 {
			t.Fatalf("page %d or its last paragraph not found: %v %v", i+1, ok, ok2)
		}
		if text.Y+text.H > box.Y+box.H+0.5 {
			t.Errorf("page %d: text to %v, page to %v", i+1, text.Y+text.H, box.Y+box.H)
		}
	}
	v.setPage(0)
	v.pageRune = 0
	tt.Frame()
	if !tt.HasText("1 of " + fmt.Sprint(len(pages)) + " · Ch. 1 / 1") {
		t.Errorf("label, texts %q", tt.Texts())
	}

	// Two pages side by side, turning two at a time.
	v.ebookLayoutName = ebookLayouts[ebookTwo]
	tt.Frame()
	tt.Frame()
	if !tt.HasText("1–2 of ") {
		t.Fatalf("two pages, texts %q", tt.Texts())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	tt.Frame()
	if v.ebookAt.page != 2 || !tt.HasText("3–4 of ") {
		t.Errorf("turned to page %d", v.ebookAt.page+1)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Frame()
	if v.ebookAt.page != 0 {
		t.Errorf("turned back to page %d", v.ebookAt.page+1)
	}

	// A swipe of a trackpad turns one spread, however far it and its
	// momentum go; one up turns back. A wheel's notch turns one.
	v.ebookLayoutName = ebookLayouts[ebookSingle]
	tt.Frame()
	at := func() int { tt.Frame(); tt.Frame(); return v.ebookAt.page }
	for range 6 {
		tt.Scroll(500, 500, 0, 40)
		tt.Advance(16 * time.Millisecond)
	}
	if p := at(); p != 1 {
		t.Fatalf("a swipe down went to page %d", p+1)
	}
	tt.Advance(time.Second)
	for range 3 {
		tt.Scroll(500, 500, -40, 0)
		tt.Advance(16 * time.Millisecond)
	}
	if p := at(); p != 0 {
		t.Fatalf("a swipe to the right went to page %d", p+1)
	}
	tt.Advance(time.Second)
	tt.Wheel(500, 500, 0, 40)
	tt.Wheel(500, 500, 0, 40)
	if p := at(); p != 2 {
		t.Errorf("two notches went to page %d", p+1)
	}
}
