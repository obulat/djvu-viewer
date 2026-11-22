//go:build darwin

package main

import (
	"path/filepath"
	"testing"
)

// A PDF opens as a DjVu book does: its page shows, its words select and
// search, and Book Info, which writes DjVu alone, is off.
func TestOpenPDF(t *testing.T) {
	path, _ := filepath.Abs("pdfdoc/testdata/hello.pdf")
	v, tt, pump := newTestViewer(t)
	v.open(path)
	pump()
	if v.openErr != nil || v.doc == nil || v.doc.PageCount() != 1 {
		t.Fatalf("open: %v", v.openErr)
	}
	if _, ok := tt.Access("Page 1"); !ok {
		t.Fatalf("page not shown, texts %q", tt.Texts())
	}
	if r := v.cache[v.want(0)]; r == nil || r.err != nil {
		t.Fatalf("page not rendered: %+v", r)
	}
	if ws := v.wordsOf(0); len(ws) < 6 || ws[0].Text != "Hello" {
		t.Fatalf("words %+v", ws)
	}
	v.selectAll(0)
	if s := v.selectedString(); len(s) < 20 {
		t.Errorf("selected %q", s)
	}
	v.search.query = "книжка"
	v.startSearch()
	pump()
	for v.search.running {
		pump()
	}
	if len(v.search.hits) != 1 {
		t.Errorf("search found %+v", v.search.hits)
	}
	if a, ok := tt.Access("Book Info…"); !ok || !a.Disabled {
		t.Errorf("Book Info for a PDF: %+v", a)
	}
}
