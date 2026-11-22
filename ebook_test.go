package main

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

// An EPUB reflows in a column of text: its chapters, contents and search
// work, its text sizes up and down, and a word double-clicked saves with
// its sentence.
func TestOpenEPUB(t *testing.T) {
	v, tt, pump := newTestViewer(t)
	v.open(testEPUB(t))
	pump()
	if v.openErr != nil || v.ebook == nil || v.doc != nil {
		t.Fatalf("open: %v", v.openErr)
	}
	tt.Frame()
	if !tt.HasText("Ещё абзац.") || !tt.HasText("Chapter 1 / 2") {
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

	if err := tt.Click("Next chapter"); err != nil {
		t.Fatal(err)
	}
	pump()
	tt.Frame()
	if v.page != v.ebook.Chapters[1].First || !tt.HasText("Chapter 2 / 2") {
		t.Fatalf("next chapter: block %d", v.page)
	}

	v.togglePanel(panelContents)
	pump()
	if err := tt.Click("Первая"); err != nil {
		t.Fatal(err)
	}
	pump()
	if v.page != 0 {
		t.Errorf("contents went to block %d", v.page)
	}

	v.search.query = "конец"
	v.startSearch()
	pump()
	if len(v.search.hits) != 1 || v.page != v.search.hits[0].page || !strings.Contains(v.search.hits[0].snippet, "конец книги") {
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
}
