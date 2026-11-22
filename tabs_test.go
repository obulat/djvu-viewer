package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// corpusBooks returns n DjVu books of DJVU_CORPUS with over 20 pages.
func corpusBooks(t *testing.T, n int) []string {
	t.Helper()
	dir := os.Getenv("DJVU_CORPUS")
	if dir == "" {
		t.Skip("set DJVU_CORPUS")
	}
	var found []string
	filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if len(found) == n {
			return filepath.SkipAll
		}
		if err == nil && !e.IsDir() && !strings.Contains(p, "/.caltrash/") && strings.EqualFold(filepath.Ext(p), ".djvu") {
			if info, err := e.Info(); err == nil && info.Size() > 200_000 {
				found = append(found, p)
			}
		}
		return nil
	})
	if len(found) < n {
		t.Skipf("DJVU_CORPUS has %d books, not %d", len(found), n)
	}
	return found
}

// Books open in tabs of their own; opening one already open shows its tab,
// and each tab keeps its page.
func TestTabs(t *testing.T) {
	books := corpusBooks(t, 2)
	v, tt, pump := newTestViewer(t)
	v.open(books[0])
	pump()
	if len(v.tabs) != 1 || v.path != books[0] {
		t.Fatalf("first book: %d tabs, showing %q", len(v.tabs), v.path)
	}
	if _, ok := tt.Access("Close " + bookTitle(books[0])); ok {
		t.Error("a tab bar for one tab")
	}
	v.goTo(10)
	pump()

	v.open(books[1])
	pump()
	if len(v.tabs) != 2 || v.path != books[1] || v.doc == nil {
		t.Fatalf("second book: %d tabs, showing %q", len(v.tabs), v.path)
	}
	if _, ok := tt.Access("Close " + bookTitle(books[0])); !ok {
		t.Fatalf("no tab bar for %q, texts %q", bookTitle(books[0]), tt.Texts())
	}

	v.open(books[0])
	pump()
	if len(v.tabs) != 2 || v.path != books[0] || v.page != 10 {
		t.Fatalf("reopening the first: %d tabs, showing %q at page %d", len(v.tabs), v.path, v.page+1)
	}

	// Clicking a tab shows it; its close button closes it.
	if err := tt.Click(bookTitle(books[1])); err != nil {
		t.Fatal(err)
	}
	pump()
	if v.path != books[1] {
		t.Fatalf("clicked the second tab, showing %q", v.path)
	}
	if err := tt.Click("Close " + bookTitle(books[1])); err != nil {
		t.Fatal(err)
	}
	pump()
	if len(v.tabs) != 1 || v.path != books[0] {
		t.Fatalf("closed the second: %d tabs, showing %q", len(v.tabs), v.path)
	}

	// A new tab shows the start screen, and a book opens in it.
	v.newTab()
	pump()
	if len(v.tabs) != 2 || v.doc != nil || !tt.HasText(bookTitle(books[0])) {
		t.Fatalf("new tab: %d tabs, doc %v", len(v.tabs), v.doc)
	}
	v.open(books[1])
	pump()
	if len(v.tabs) != 2 || v.path != books[1] {
		t.Fatalf("opened in the new tab: %d tabs, showing %q", len(v.tabs), v.path)
	}

	// Closing every tab leaves the start screen.
	v.closeTab(0)
	v.closeTab(0)
	pump()
	if len(v.tabs) != 1 || v.path != "" || v.doc != nil {
		t.Fatalf("all closed: %d tabs, showing %q", len(v.tabs), v.path)
	}
}

// Past maxLoaded tabs, those shown longest ago close their books, keeping
// their places, and open them again when shown.
func TestTabsUnload(t *testing.T) {
	books := corpusBooks(t, maxLoaded+2)
	v, _, pump := newTestViewer(t)
	for i, b := range books {
		v.open(b)
		pump()
		v.goTo(i + 3)
		pump()
	}
	loaded := 0
	for _, tb := range v.tabs {
		if tb.doc != nil {
			loaded++
		}
	}
	if loaded != maxLoaded {
		t.Fatalf("%d books open in %d tabs", loaded, len(v.tabs))
	}
	if v.tabs[0].doc != nil || v.tabs[1].doc != nil || v.tabs[0].path != books[0] {
		t.Fatalf("the first tabs kept their books: %v, %v", v.tabs[0].doc, v.tabs[1].doc)
	}
	if len(v.tabs[0].cache) != 0 || len(v.tabs[0].sizes) != 0 {
		t.Error("an unloaded tab keeps its pages")
	}

	v.show(0)
	pump()
	if v.doc == nil || v.path != books[0] || v.page != 3 {
		t.Fatalf("shown again: doc %v, %q at page %d", v.doc, v.path, v.page+1)
	}
	if r := v.cache[v.want(v.page)]; r == nil || r.err != nil {
		t.Errorf("page %d not rendered again", v.page+1)
	}
	loaded = 0
	for _, tb := range v.tabs {
		if tb.doc != nil {
			loaded++
		}
	}
	if loaded != maxLoaded || v.tabs[2].doc != nil {
		t.Errorf("%d books open after showing the first; the third open: %v", loaded, v.tabs[2].doc != nil)
	}
}

// The tabs open when the app quits open again when it starts, at their
// pages, the one shown then shown and the others unloaded; a book opened
// as the app starts, as from Finder, comes after them, shown.
func TestRestoreTabs(t *testing.T) {
	books := corpusBooks(t, 3)
	v, _, pump := newTestViewer(t)
	v.restoreTabs() // none yet: from here on, the tabs are written down
	for i, b := range books {
		v.open(b)
		pump()
		v.goTo(i + 2)
		pump()
	}
	v.show(1)
	pump()
	v.savePages()

	w, _, wpump := newTestViewer(t)
	w.library = v.library
	w.restoreTabs()
	wpump()
	if len(w.tabs) != 3 || w.path != books[1] || w.page != 3 || w.doc == nil {
		t.Fatalf("restored %d tabs, showing %q at page %d", len(w.tabs), w.path, w.page+1)
	}
	if w.tabs[0].doc != nil || w.tabs[2].doc != nil || w.tabs[2].path != books[2] {
		t.Fatal("tabs not shown were opened")
	}
	w.show(2)
	wpump()
	if w.path != books[2] || w.page != 4 {
		t.Fatalf("third tab at %q, page %d", w.path, w.page+1)
	}

	x, _, xpump := newTestViewer(t)
	x.library = v.library
	x.open(books[2])
	xpump()
	x.restoreTabs()
	xpump()
	if len(x.tabs) != 3 || x.path != books[2] || x.tabs[0].path != books[0] {
		t.Fatalf("with a book opened at launch: %d tabs, showing %q", len(x.tabs), x.path)
	}
}
