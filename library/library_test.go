package library

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestLibrary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.json")
	f := OpenFile(path)
	if books, err := f.Recent(); err != nil || len(books) != 0 {
		t.Fatalf("a new list has %v, %v", books, err)
	}
	if b, err := f.Opened("/a.djvu", "a", 90); err != nil || b.Page != 0 {
		t.Fatalf("first opening: %+v, %v", b, err)
	}
	f.Opened("/b.djvu", "b", 10)
	if err := f.SetPage("/a.djvu", 41); err != nil {
		t.Fatal(err)
	}
	f.SetPage("/not-opened.djvu", 3)

	// Opening a again brings it first, at its page.
	b, err := OpenFile(path).Opened("/a.djvu", "a", 90)
	if err != nil || b.Page != 41 {
		t.Fatalf("reopened at %+v, %v", b, err)
	}
	books, _ := f.Recent()
	if len(books) != 2 || books[0].Path != "/a.djvu" || books[1].Path != "/b.djvu" {
		t.Fatalf("order %+v", books)
	}
	// A book now shorter than its page starts over.
	if b, _ := f.Opened("/a.djvu", "a", 40); b.Page != 0 {
		t.Fatalf("page %d of 40", b.Page)
	}
	if err := f.SetRecognition("/a.djvu", Recognition{Languages: []string{"ru", "en"}, Auto: true}); err != nil {
		t.Fatal(err)
	}
	if b, _ := f.Opened("/a.djvu", "a", 40); b.Recognition == nil || b.Recognition.Languages[1] != "en" || !b.Recognition.Auto {
		t.Fatalf("recognition %+v", b.Recognition)
	}
	if err := f.Remove("/b.djvu"); err != nil {
		t.Fatal(err)
	}
	for i := range MaxBooks + 5 {
		f.Opened(fmt.Sprintf("/%d.djvu", i), "", 1)
	}
	if books, _ := f.Recent(); len(books) != MaxBooks || books[0].Path != fmt.Sprintf("/%d.djvu", MaxBooks+4) {
		t.Fatalf("%d books, first %q", len(books), books[0].Path)
	}
}

func TestTabs(t *testing.T) {
	f := OpenFile(filepath.Join(t.TempDir(), "library.json"))
	if tabs, _, err := f.Tabs(); err != nil || tabs != nil {
		t.Fatalf("no tabs yet: %v, %v", tabs, err)
	}
	f.Opened("/a.djvu", "a", 9)
	if err := f.SetTabs([]string{"/a.djvu", "/b.djvu"}, 1); err != nil {
		t.Fatal(err)
	}
	// Books and tabs are kept apart.
	f.SetPage("/a.djvu", 4)
	tabs, active, err := f.Tabs()
	if err != nil || len(tabs) != 2 || tabs[1] != "/b.djvu" || active != 1 {
		t.Fatalf("tabs %v, %d, %v", tabs, active, err)
	}
	if books, _ := f.Recent(); len(books) != 1 || books[0].Page != 4 {
		t.Fatalf("books %+v", books)
	}
}
