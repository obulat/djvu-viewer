package main

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/obulat/djvu-viewer/library"
	"github.com/obulat/djvu-viewer/ocr"
	"github.com/obulat/djvu-viewer/wordlist"
	djvu "github.com/obulat/go-djvu"

	"github.com/egoist/mygo/ui"
)

func testFile(t *testing.T) string {
	path := os.Getenv("DJVU_TEST_FILE")
	if path == "" {
		t.Skip("set DJVU_TEST_FILE to a .djvu file")
	}
	return path
}

// newTestViewer returns a viewer whose main-thread work runs as the test
// pumps it, with pump, which runs that work and redraws until nothing is left.
func newTestViewer(t *testing.T) (*viewer, *ui.Tester, func()) {
	work := make(chan func(), 16)
	v := newViewer()
	v.post = func(fn func()) { work <- fn }
	dir := t.TempDir()
	v.store = wordlist.OpenFile(filepath.Join(dir, "words.json"))
	v.library = library.OpenFile(filepath.Join(dir, "library.json"))
	tt := ui.NewTester(v.view, 1100, 1000)
	// pump runs posted work and redraws until nothing renders.
	pump := func() {
		deadline := time.After(60 * time.Second)
		for {
			tt.Frame()
			if !v.loading && !v.busy && !v.booklet.making && len(work) == 0 {
				return
			}
			select {
			case fn := <-work:
				fn()
			case <-deadline:
				t.Fatal("rendering did not finish")
			}
		}
	}
	return v, tt, pump
}

// testViewer opens DJVU_TEST_FILE in a test viewer.
func testViewer(t *testing.T) (*viewer, *ui.Tester, func()) {
	path := testFile(t)
	v, tt, pump := newTestViewer(t)
	v.open(path)
	pump()
	if v.openErr != nil {
		t.Fatal(v.openErr)
	}
	return v, tt, pump
}

func TestViewerShowsPages(t *testing.T) {
	v, tt, pump := testViewer(t)
	if !tt.HasText("1 / ") {
		t.Fatalf("no page counter, texts %q", tt.Texts())
	}
	if _, ok := tt.Access("Page 1"); !ok {
		t.Fatal("page 1 not shown")
	}
	if out := os.Getenv("DJVU_TEST_SHOT"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatal(err)
		}
	}

	if err := tt.Click("Next page"); err != nil {
		t.Fatal(err)
	}
	pump()
	if v.page != 1 {
		t.Fatalf("page %d after Next page", v.page)
	}
	if _, ok := tt.Access("Page 2"); !ok {
		t.Fatal("page 2 not shown")
	}

	if err := tt.Click("Fit Width"); err != nil {
		t.Fatal(err)
	}
	pump()
	k := v.keyFor(v.page, v.slots(), 1100, 1000)
	r := v.cache[k]
	if r == nil || r.err != nil {
		t.Fatalf("fit width rendering %+v", r)
	}
	if r.w < 1000 {
		t.Errorf("fit width shows the page %v DIPs wide in an 1100-DIP window", r.w)
	}
}

// Scrolling goes through the pages one under another: the page counter
// follows, the pages coming into view render, and the book reopens where
// it was scrolled to.
func TestScrollThroughPages(t *testing.T) {
	v, tt, pump := testViewer(t)
	if v.doc.PageCount() < 30 {
		t.Skip("a short book")
	}
	for range 5 {
		tt.Scroll(500, 500, 0, 400)
		pump()
	}
	if v.page == 0 {
		t.Fatal("still at the first page after scrolling down")
	}
	if !tt.HasText(fmt.Sprintf("%d / ", v.page+1)) {
		t.Errorf("page %d, counter %q", v.page+1, tt.Texts())
	}
	if r := v.cache[v.want(v.page)]; r == nil || r.err != nil {
		t.Errorf("page %d scrolled to is not rendered: %+v", v.page+1, r)
	}
	if b, ok := tt.Find(fmt.Sprintf("Page %d", v.page+1)); !ok || b.Y > 1000 || b.Y+b.H < toolbarRoom {
		t.Errorf("page %d not in view: %+v", v.page+1, b)
	}
	v.savePages()
	if books, _ := v.library.Recent(); books[0].Page != v.page {
		t.Errorf("library keeps page %d, at %d", books[0].Page+1, v.page+1)
	}
	back := v.page
	for range 5 {
		tt.Scroll(500, 500, 0, -400)
		pump()
	}
	if v.page >= back {
		t.Errorf("at page %d after scrolling up from %d", v.page+1, back+1)
	}

	// Going to a page far off scrolls there and stays there.
	v.goTo(25)
	pump()
	tt.Frame()
	if v.page != 25 {
		t.Fatalf("at page %d after going to 26", v.page+1)
	}
	if b, ok := tt.Find("Page 26"); !ok || b.Y > 200 {
		t.Errorf("page 26 at %+v", b)
	}
	if err := tt.Click("Next page"); err != nil {
		t.Fatal(err)
	}
	pump()
	tt.Frame()
	if v.page != 26 || !tt.HasText("27 / ") {
		t.Errorf("Next page from 26 went to %d", v.page+1)
	}

	// Zoomed past the window's width, the pages scroll sideways too.
	for range 4 {
		if err := tt.Click("Zoom in"); err != nil {
			t.Fatal(err)
		}
	}
	pump()
	b, _ := tt.Find("Page 27")
	tt.Scroll(500, 500, 300, 0)
	pump()
	if a, _ := tt.Find("Page 27"); a.X >= b.X {
		t.Errorf("page at x %v after scrolling right from %v", a.X, b.X)
	}
	if v.page != 26 {
		t.Errorf("scrolling sideways went to page %d", v.page+1)
	}
}

func TestDropFileOnWindow(t *testing.T) {
	path := testFile(t)
	v, tt, pump := newTestViewer(t)
	pump()

	tt.DropFiles(450, 500, "/tmp/notes.txt")
	pump()
	if v.doc != nil || !tt.HasText("notes.txt is not a book this app opens") {
		t.Fatalf("dropping a text file: doc %v, texts %q", v.doc, tt.Texts())
	}

	if !tt.DropFiles(450, 500, path) {
		t.Fatal("the window did not take the dropped book")
	}
	pump()
	if v.doc == nil || v.openErr != nil {
		t.Fatalf("dropped book not open: %v", v.openErr)
	}
	if _, ok := tt.Access("Page 1"); !ok {
		t.Fatal("page 1 not shown after the drop")
	}

	// Another text file says so, and the book stays.
	tt.DropFiles(450, 500, "/tmp/more.txt")
	pump()
	if _, ok := tt.Access("Page 1"); !ok || v.openErr != nil || !tt.HasText("more.txt is not a book this app opens") {
		t.Fatalf("dropping a text file on a book: err %v, texts %q", v.openErr, tt.Texts())
	}
}

func TestTwoPagesWithCoverAlone(t *testing.T) {
	v, tt, pump := testViewer(t)
	v.layoutName = layoutNames[coverAlone]
	pump()
	if !tt.HasText("1 / ") {
		t.Fatalf("cover not alone, texts %q", tt.Texts())
	}
	if err := tt.Click("Next page"); err != nil {
		t.Fatal(err)
	}
	pump()
	for _, label := range []string{"Page 2", "Page 3"} {
		if _, ok := tt.Access(label); !ok {
			t.Errorf("%s not shown, texts %q", label, tt.Texts())
		}
	}
	if !tt.HasText("2–3 / ") {
		t.Errorf("counter, texts %q", tt.Texts())
	}

	// Pairing from the first page moves the spread to 1–2.
	v.layoutName = layoutNames[twoPages]
	pump()
	if v.page != 0 || !tt.HasText("1–2 / ") {
		t.Errorf("after switching to two pages: page %d, texts %q", v.page, tt.Texts())
	}
}

func TestBookletDialog(t *testing.T) {
	v, tt, pump := testViewer(t)
	if err := tt.Click("Booklet…"); err != nil {
		t.Fatal(err)
	}
	pump()
	sheets := (v.doc.PageCount() + 3) / 4
	if want := fmt.Sprintf("%d pages on %d sheets", v.doc.PageCount(), sheets); !tt.HasText(want) {
		t.Fatalf("no %q, texts %q", want, tt.Texts())
	}

	out := filepath.Join(t.TempDir(), "booklet.pdf")
	made := false
	v.makeBooklet(out, func() { made = true })
	pump()
	if !made || v.booklet.err != nil || v.booklet.open {
		t.Fatalf("made %v, err %v, dialog open %v", made, v.booklet.err, v.booklet.open)
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		t.Fatalf("booklet file: %v", err)
	}
}

// Dragging across a page's words selects them, ⌘C copies them, a click
// clears the selection, a double click selects a word, ⌘A the page, and
// the page's menu copies.
func TestSelectAndCopy(t *testing.T) {
	v, tt, pump := testViewer(t)
	page := -1
	for i := range v.doc.PageCount() {
		if len(v.wordsOf(i)) >= 12 {
			page = i
			break
		}
	}
	if page < 0 {
		t.Skip("the book has no text")
	}
	v.goTo(page)
	pump()
	box, ok := tt.Find(fmt.Sprintf("Page %d", page+1))
	if !ok {
		t.Fatal("page not shown")
	}
	info, err := v.doc.PageInfo(page)
	if err != nil {
		t.Fatal(err)
	}
	s := box.W / float32(info.Width)
	ws := v.wordsOf(page)
	at := func(i int) (float32, float32) {
		b := ws[i].Box
		return box.X + float32(b.Min.X+b.Max.X)/2*s, box.Y + float32(b.Min.Y+b.Max.Y)/2*s
	}

	from, to := 2, 10
	x, y := at(from)
	tt.Press(x, y)
	tt.Move(x+10, y+2)
	x, y = at(to)
	tt.Move(x, y)
	tt.Release(x, y)
	tt.Key(ui.Cmd, ui.KeyC)
	if want := selectedText(ws, from, to); tt.Clipboard() != want {
		t.Fatalf("dragging over words %d to %d copied %q, want %q", from, to, tt.Clipboard(), want)
	}

	x, y = at(5)
	tt.ClickAt(x, y)
	if v.sel.active {
		t.Fatal("a click left the selection")
	}

	// Past the double-click interval, so that the click above doesn't
	// count with these.
	tt.Advance(time.Second)
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	if f, l := v.sel.span(); !v.sel.active || f != 5 || l != 5 {
		t.Fatalf("a double click selected %+v, want word 5", v.sel)
	}
	tt.RightClickAt(x, y)
	if err := tt.ChooseMenuItem("Copy"); err != nil {
		t.Fatal(err)
	}
	if tt.Clipboard() != ws[5].Text {
		t.Fatalf("Copy copied %q, want %q", tt.Clipboard(), ws[5].Text)
	}

	tt.Key(ui.Cmd, ui.KeyA)
	tt.Key(ui.Cmd, ui.KeyC)
	if want := selectedText(ws, 0, len(ws)-1); tt.Clipboard() != want {
		t.Fatalf("⌘A copied %q, want the page", tt.Clipboard())
	}
	tt.Key(0, ui.KeyEscape)
	if v.sel.active {
		t.Fatal("Escape left the selection")
	}
}

func TestSelectedText(t *testing.T) {
	ws := []djvu.Word{
		{Text: "a", Line: 0}, {Text: "b", Line: 0}, {Text: "c", Line: 1}, {Text: "d", Line: 1},
	}
	if got := selectedText(ws, 1, 3); got != "b\nc d" {
		t.Errorf("got %q", got)
	}
	ws[0].Box, ws[1].Box = image.Rect(0, 0, 5, 5), image.Rect(8, 1, 12, 6)
	ws[2].Box, ws[3].Box = image.Rect(0, 10, 4, 15), image.Rect(6, 10, 9, 14)
	if got := highlights(ws, 0, 2); len(got) != 2 || got[0] != image.Rect(0, 0, 12, 6) || got[1] != ws[2].Box {
		t.Errorf("highlights %v", got)
	}
	if i := nearestWord(ws, 13, 3); i != 1 {
		t.Errorf("nearest to the right of b is %d", i)
	}
	if i := nearestWord(ws, 2, 9); i != 2 {
		t.Errorf("nearest just above c is %d", i)
	}
}

// textPage opens the test book at its first page with at least n words,
// and returns where the page is in the window and its words' centers.
func textPage(t *testing.T, n int) (*viewer, *ui.Tester, int, func(i int) (float32, float32)) {
	v, tt, pump := testViewer(t)
	page := -1
	for i := range v.doc.PageCount() {
		if len(v.wordsOf(i)) >= n {
			page = i
			break
		}
	}
	if page < 0 {
		t.Skip("the book has no text")
	}
	v.goTo(page)
	pump()
	box, ok := tt.Find(fmt.Sprintf("Page %d", page+1))
	if !ok {
		t.Fatal("page not shown")
	}
	info, err := v.doc.PageInfo(page)
	if err != nil {
		t.Fatal(err)
	}
	s := box.W / float32(info.Width)
	ws := v.wordsOf(page)
	return v, tt, page, func(i int) (float32, float32) {
		b := ws[i].Box
		return box.X + float32(b.Min.X+b.Max.X)/2*s, box.Y + float32(b.Min.Y+b.Max.Y)/2*s
	}
}

// A long press of a finger on a word opens Save Word with the word and its
// sentence; saving keeps it, and the Words dialog lists and deletes it. A
// mouse's long press does nothing: the desktop double-clicks.
func TestTouchLongPressSavesWord(t *testing.T) {
	v, tt, page, at := textPage(t, 100)
	ws := v.wordsOf(page)
	// A word of letters, alone under its center.
	i := -1
	for k := 10; k < len(ws) && i < 0; k++ {
		c := ws[k].Box.Min.Add(ws[k].Box.Max).Div(2)
		if len([]rune(wordlist.CleanWord(ws[k].Text))) >= 4 && wordAt(ws, c.X, c.Y) == k {
			i = k
		}
	}
	if i < 0 {
		t.Skip("no clear word on the page")
	}
	x, y := at(i)
	tt.Press(x, y)
	tt.Advance(longPress + 50*time.Millisecond)
	tt.Release(x, y)
	if v.saving.open || v.sel.active {
		t.Fatal("a mouse's long press opened Save Word")
	}
	tt.Advance(time.Second)
	tt.UsePointer(ui.PointerTouch, 0.5)
	tt.Press(x, y)
	tt.Advance(longPress + 50*time.Millisecond)
	tt.Release(x, y)
	tt.UsePointer(ui.PointerMouse, 0)
	if !v.saving.open {
		t.Fatal("a finger's long press did not open Save Word")
	}
	want := wordlist.CleanWord(ws[i].Text)
	if v.saving.Word != want || !strings.Contains(strings.Join(strings.Fields(v.saving.Sentence), " "), want) {
		t.Fatalf("Save Word has %q in %q, want %q", v.saving.Word, v.saving.Sentence, want)
	}
	if v.saving.Page != page+1 || v.saving.Book == "" {
		t.Fatalf("source %q page %d", v.saving.Book, v.saving.Page)
	}
	v.saving.Translation = "  a test  "
	tt.Frame()
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	if v.saving.open {
		t.Fatal("Save left the dialog open")
	}
	all, err := v.store.All()
	if err != nil || len(all) != 1 || all[0].Word != want || all[0].Translation != "a test" {
		t.Fatalf("saved %+v, %v", all, err)
	}

	if err := tt.Click("Words"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(want) {
		t.Fatalf("the Words dialog does not list %q: %q", want, tt.Texts())
	}
	if err := tt.Click("Delete " + want); err != nil {
		t.Fatal(err)
	}
	if all, _ := v.store.All(); len(all) != 0 {
		t.Fatalf("Delete left %+v", all)
	}
}

// A double click selects a word and ⌘S saves it, as on the desktop.
func TestDoubleClickThenSave(t *testing.T) {
	v, tt, page, at := textPage(t, 12)
	x, y := at(4)
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	tt.Key(ui.Cmd, ui.KeyS)
	ws := v.wordsOf(page)
	if want := wordlist.CleanWord(ws[4].Text); !v.saving.open || (want != "" && v.saving.Word != want) {
		t.Fatalf("open %v, word %q, want %q", v.saving.open, v.saving.Word, want)
	}
}

// ⌘S saves the selection, a phrase across words.
func TestSaveSelection(t *testing.T) {
	v, tt, page, at := textPage(t, 12)
	x, y := at(3)
	tt.Press(x, y)
	tt.Move(x+10, y)
	x, y = at(4)
	tt.Move(x, y)
	tt.Release(x, y)
	tt.Key(ui.Cmd, ui.KeyS)
	ws := v.wordsOf(page)
	if want := wordlist.CleanWord(wordlist.Join(tokens(ws)[3:5])); !v.saving.open || v.saving.Word != want {
		t.Fatalf("⌘S: open %v, word %q, want %q", v.saving.open, v.saving.Word, want)
	}
}

func TestTrimPageNumbers(t *testing.T) {
	ws := []djvu.Word{{Text: "12", Line: 0}, {Text: "a", Line: 1}, {Text: "b", Line: 1}, {Text: "7", Line: 2}, {Text: "13", Line: 3}}
	got := trimPageNumbers(ws)
	if len(got) != 3 || got[0].Text != "a" || got[2].Text != "7" {
		t.Errorf("got %v", got)
	}
	if got := trimPageNumbers(ws[1:3]); len(got) != 2 {
		t.Errorf("a page without numbers lost words: %v", got)
	}
}

// Headings and other short lines without punctuation end sentences; a
// paragraph's short last line does not.
func TestTokensBreakAtHeadings(t *testing.T) {
	line := func(n, x0, x1 int, texts ...string) []djvu.Word {
		var ws []djvu.Word
		step := (x1 - x0) / len(texts)
		for i, s := range texts {
			ws = append(ws, djvu.Word{Text: s, Line: n, Box: image.Rect(x0+i*step, 10*n, x0+(i+1)*step-2, 10*n+8)})
		}
		return ws
	}
	var ws []djvu.Word
	ws = append(ws, line(0, 300, 400, "Замысел")...)
	ws = append(ws, line(1, 0, 400, "Эта", "маленькая", "книжка", "о")...)
	ws = append(ws, line(2, 0, 400, "большой", "памяти", "имеет", "длинную")...)
	ws = append(ws, line(3, 0, 120, "историю.")...)
	ws = append(ws, line(4, 0, 400, "Потом", "были", "другие", "книги.")...)
	ts := tokens(ws)
	if got := wordlist.Sentence(ts, 6, 6); got != "Эта маленькая книжка о большой памяти имеет длинную историю." {
		t.Errorf("got %q", got)
	}
	if !ts[0].Break || ts[9].Break {
		t.Errorf("breaks: heading %v, paragraph end %v", ts[0].Break, ts[9].Break)
	}
}

// A book opens again at the page it was left at, from the start screen's
// list of recent books, which can drop it.
func TestRecentBooks(t *testing.T) {
	v, tt, pump := testViewer(t)
	v.goTo(5)
	pump()
	v.savePages()
	path := v.path

	w, tt, pump := newTestViewer(t)
	w.library, w.recent = v.library, nil
	pump()
	title := bookTitle(path)
	if !tt.HasText(title) || !tt.HasText(fmt.Sprintf("page 6 of %d", v.doc.PageCount())) {
		t.Fatalf("the start screen does not list the book: %q", tt.Texts())
	}
	if err := tt.Click(title); err != nil {
		t.Fatal(err)
	}
	pump()
	if w.doc == nil || w.page != 5 {
		t.Fatalf("opened at page %d", w.page)
	}

	x, xt, xpump := newTestViewer(t)
	x.library, x.recent = v.library, nil
	xpump()
	if err := xt.RightClick(title); err != nil {
		t.Fatal(err)
	}
	if err := xt.ChooseMenuItem("Remove from Recent"); err != nil {
		t.Fatal(err)
	}
	xpump()
	if xt.HasText(title) {
		t.Fatal("Remove from Recent left the book")
	}
}

// With a menu bar, ⌘C and ⌘A come as the menus' edit commands.
func TestEditCommands(t *testing.T) {
	v, tt, page, at := textPage(t, 12)
	ws := v.wordsOf(page)
	x, y := at(2)
	tt.ClickAt(x, y)
	tt.Advance(time.Second)
	tt.ClickAt(x, y)
	tt.ClickAt(x, y)
	tt.Command("copy")
	if tt.Clipboard() != ws[2].Text {
		t.Fatalf("copy copied %q, want %q", tt.Clipboard(), ws[2].Text)
	}
	tt.Command("selectAll")
	tt.Command("copy")
	if want := selectedText(ws, 0, len(ws)-1); tt.Clipboard() != want {
		t.Fatal("selectAll did not select the page")
	}
}

func TestFindIn(t *testing.T) {
	var ws []djvu.Word
	for i, l := range []string{"Эта маленькая книжка о боль-", "шой Памяти, имеет ёлку", "и память."} {
		for _, w := range strings.Fields(l) {
			ws = append(ws, djvu.Word{Text: w, Line: i})
		}
	}
	for q, want := range map[string][][2]int{
		"памят":           {{6, 6}, {10, 10}},
		"большой":         {{4, 5}},
		"книжка о":        {{2, 3}},
		"большой памяти,": {{4, 6}},
		"елку":            {{8, 8}},
		"нет":             nil,
		"  ":              nil,
	} {
		if got := findIn(ws, q); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: %v, want %v", q, got, want)
		}
	}
	if got := snippet(ws, 4, 5); got != "Эта маленькая книжка о большой Памяти, имеет ёлку и память." {
		t.Errorf("snippet %q", got)
	}
}

// ⌘F searches the book's text: its hits are listed, shown and selected,
// and ⌘G steps through them.
func TestSearch(t *testing.T) {
	v, tt, pump := testViewer(t)
	page, word := -1, ""
	for i := range v.doc.PageCount() {
		for _, w := range v.wordsOf(i) {
			if c := wordlist.CleanWord(w.Text); len([]rune(c)) >= 6 {
				page, word = i, c
				break
			}
		}
		if page >= 0 && i > 3 {
			break
		}
	}
	if page < 0 {
		t.Skip("the book has no text")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type(word)
	tt.Key(0, ui.KeyEnter)
	pump()
	for v.search.running {
		pump()
	}
	if len(v.search.hits) == 0 {
		t.Fatalf("no hits for %q: query %q asked %q panel %d texts %q", word, v.search.query, v.search.asked, v.panel, tt.Texts())
	}
	if !tt.HasText(fmt.Sprintf("%d found · ⌘G next, ⇧⌘G previous", len(v.search.hits))) {
		t.Fatalf("no count: %q", tt.Texts())
	}
	h := v.search.hits[v.search.current]
	if !v.sel.active || v.sel.page != h.page || !slices.Contains(v.spread(), h.page) {
		t.Fatalf("hit %+v not shown: page %d, selection %+v", h, v.page, v.sel)
	}
	before := v.search.current
	tt.Key(ui.Cmd, ui.KeyG)
	if len(v.search.hits) > 1 && v.search.current != (before+1)%len(v.search.hits) {
		t.Fatalf("⌘G went from %d to %d", before, v.search.current)
	}
}

// corpusBook returns a book of DJVU_CORPUS that ok accepts.
func corpusBook(t *testing.T, ok func(*djvu.Document) bool) string {
	dir := os.Getenv("DJVU_CORPUS")
	if dir == "" {
		t.Skip("set DJVU_CORPUS")
	}
	var found string
	filepath.WalkDir(dir, func(p string, e os.DirEntry, err error) error {
		if found != "" || err != nil || e.IsDir() || strings.Contains(p, "/.caltrash/") || !strings.EqualFold(filepath.Ext(p), ".djvu") {
			return nil
		}
		if d, err := djvu.Open(p); err == nil && ok(d) {
			found = p
		}
		return nil
	})
	if found == "" {
		t.Skip("no such book in DJVU_CORPUS")
	}
	return found
}

// The table of contents lists the outline, and choosing an entry goes to
// its page.
func TestContents(t *testing.T) {
	path := corpusBook(t, func(d *djvu.Document) bool {
		o, _ := d.Outline()
		return len(o) >= 3
	})
	v, tt, pump := newTestViewer(t)
	v.open(path)
	pump()
	if err := tt.Click("Contents"); err != nil {
		t.Fatalf("%v: %q", err, tt.Texts())
	}
	pump()
	b := v.outline()[2]
	want, ok := v.doc.PageOf(b.URL, 0)
	if !ok {
		t.Skipf("%q leads to no page", b.URL)
	}
	if err := tt.Click(b.Title); err != nil {
		t.Fatal(err)
	}
	pump()
	if !slices.Contains(v.spread(), want) {
		t.Fatalf("%q went to page %d, want %d", b.Title, v.page+1, want+1)
	}
}

// A click on a web link asks before opening it.
func TestWebLink(t *testing.T) {
	path := corpusBook(t, func(d *djvu.Document) bool {
		a, err := d.Annotations(0)
		return err == nil && len(a.Links) > 0 && !strings.HasPrefix(a.Links[0].URL, "#")
	})
	v, tt, pump := newTestViewer(t)
	v.open(path)
	pump()
	l := v.linksOf(0)[0]
	box, ok := tt.Find("Page 1")
	if !ok {
		t.Fatal("page 1 not shown")
	}
	info, _ := v.doc.PageInfo(0)
	s := box.W / float32(info.Width)
	c := l.Box.Min.Add(l.Box.Max).Div(2)
	tt.ClickAt(box.X+float32(c.X)*s, box.Y+float32(c.Y)*s)
	tt.Frame()
	if v.confirmURL != l.URL || !tt.HasText(l.URL) {
		t.Logf("texts %q", tt.Texts())
		t.Fatalf("clicking %q asked %q", l.URL, v.confirmURL)
	}
	if err := tt.Click("Cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.confirmURL != "" || len(tt.OpenedURLs()) != 0 {
		t.Fatalf("Cancel left %q, opened %v", v.confirmURL, tt.OpenedURLs())
	}
}

func TestEditorTree(t *testing.T) {
	e := editorState{entries: []entry{
		{title: "A", page: 1}, {title: "A1", page: 2, depth: 1}, {title: "A1a", page: 3, depth: 2},
		{title: "B", url: "http://x/", depth: 5}, {title: "B1", page: 9, depth: 1},
	}}
	e.fixDepths()
	if e.entries[3].depth != 3 {
		t.Fatalf("depth kept at %d", e.entries[3].depth)
	}
	e.entries[3].depth = 0
	o := e.outline()
	if len(o) != 2 || o[0].Children[0].Children[0].URL != "#3" || o[1].URL != "http://x/" || o[1].Children[0].Title != "B1" {
		t.Fatalf("outline %+v", o)
	}
	e.fields = []field{{key: "title", value: " T "}, {key: "year"}, {key: "", value: "lost"}}
	if m := e.metadata(); !reflect.DeepEqual(m, map[string]string{"title": "T"}) {
		t.Fatalf("metadata %v", m)
	}
}

// Book Info writes the metadata and contents into the book, which opens
// again where it was, as DjVuLibre reads it.
func TestEditBookInfo(t *testing.T) {
	src := testFile(t)
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "book.djvu")
	os.WriteFile(path, data, 0o644)
	v, tt, pump := newTestViewer(t)
	v.open(path)
	pump()
	v.goTo(4)
	pump()
	if err := tt.Click("Book Info…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	v.editor.fields[0].value = "Маленькая книжка"
	v.editor.fields[1].value = "А. Р. Лурия"
	for range 2 {
		if err := tt.Click("Add Page 5"); err != nil {
			t.Fatalf("%v: %q", err, tt.Texts())
		}
	}
	v.editor.entries[0].title = "Замысел"
	v.editor.entries[1].title, v.editor.entries[1].page = "Дальше", 7
	tt.Frame()
	if err := tt.Click("Indent entry 2"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("Save"); err != nil {
		t.Fatal(err)
	}
	pump()
	for v.editor.saving || v.loading {
		pump()
	}
	if v.editor.err != nil || v.editor.open {
		t.Fatalf("saving: %v, open %v", v.editor.err, v.editor.open)
	}
	want := []*djvu.Bookmark{{Title: "Замысел", URL: "#5", Children: []*djvu.Bookmark{{Title: "Дальше", URL: "#7"}}}}
	if got := v.outline(); !reflect.DeepEqual(got, want) {
		t.Fatalf("outline %v", got)
	}
	meta, _ := v.doc.Metadata()
	if meta["title"] != "Маленькая книжка" || meta["author"] != "А. Р. Лурия" || len(meta) != 2 {
		t.Fatalf("metadata %v", meta)
	}
	if v.page != 4 {
		t.Fatalf("reopened at page %d", v.page+1)
	}
	if _, err := exec.LookPath("djvused"); err == nil {
		out, err := exec.Command("djvused", path, "-e", "print-outline").Output()
		if err != nil || !strings.Contains(string(out), "#7") {
			t.Fatalf("djvused reads %q, %v", out, err)
		}
	}
}

// fakeEngine recognizes the same three words on every page, at fixed
// places of the image.
type fakeEngine struct {
	calls [][]string
}

func (f *fakeEngine) Name() string { return "Fake" }

func (f *fakeEngine) Languages() ([]ocr.Language, error) {
	return []ocr.Language{ocr.NewLanguage("en"), ocr.NewLanguage("ru"), ocr.NewLanguage("hy")}, nil
}

func (f *fakeEngine) Recognize(img image.Image, tags []string) ([]ocr.Word, error) {
	f.calls = append(f.calls, tags)
	b := img.Bounds()
	at := func(x0, y0, x1, y1 float64) image.Rectangle {
		return image.Rect(int(x0*float64(b.Dx())), int(y0*float64(b.Dy())), int(x1*float64(b.Dx())), int(y1*float64(b.Dy())))
	}
	return []ocr.Word{
		{Text: "Кибернетика", Box: at(0.1, 0.1, 0.4, 0.15), Line: 0},
		{Text: "помогает", Box: at(0.45, 0.1, 0.7, 0.15), Line: 0},
		{Text: "учиться.", Box: at(0.1, 0.2, 0.35, 0.25), Line: 1},
	}, nil
}

// Pages without a text layer get one recognized: the words select, save
// and search like a text layer's, the book's languages are kept, pages
// shown later are recognized as they come, and the text is cached.
func TestRecognizeText(t *testing.T) {
	path := corpusBook(t, func(d *djvu.Document) bool {
		ws, _ := d.Words(0)
		ws2, _ := d.Words(1)
		return d.PageCount() > 3 && len(ws) == 0 && len(ws2) == 0
	})
	cache := ocr.NewCache(filepath.Join(t.TempDir(), "ocr"))
	fake := &fakeEngine{}
	v, tt, pump := newTestViewer(t)
	v.ocrCache, v.engines = cache, func() []ocr.Engine { return []ocr.Engine{fake} }
	v.open(path)
	pump()
	v.goTo(0)
	pump()
	if len(v.wordsOf(0)) != 0 {
		t.Fatal("the page has text already")
	}
	box, _ := tt.Find("Page 1")
	tt.RightClickAt(box.X+box.W/2, box.Y+box.H/2)
	if err := tt.ChooseMenuItem("Recognize Text…"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !v.recognizer.dialog.open || !tt.HasText("Recognize Text") {
		t.Fatal("no dialog")
	}
	// Not as they show, yet: page 2 shows under page 1.
	v.recognizer.dialog.languages, v.recognizer.dialog.auto = []string{"ru", "en"}, false
	if err := tt.Click("This Page"); err != nil {
		t.Fatal(err)
	}
	pump()
	for v.recognizer.busy {
		pump()
	}
	if len(fake.calls) != 1 || !reflect.DeepEqual(fake.calls[0], []string{"ru", "en"}) {
		t.Fatalf("engine called %v", fake.calls)
	}
	ws := v.wordsOf(0)
	info, _ := v.doc.PageInfo(0)
	if len(ws) != 3 || ws[2].Line != 1 {
		t.Fatalf("words %+v", ws)
	}
	if b := ws[0].Box; b.Min.X < info.Width/10-2 || b.Min.X > info.Width/10+2 || b.Max.Y > info.Height {
		t.Fatalf("box %v on a page of %dx%d", b, info.Width, info.Height)
	}
	tt.Click("Close")
	tt.Frame()

	// Search finds them.
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	tt.Type("кибер")
	tt.Key(0, ui.KeyEnter)
	pump()
	for v.search.running {
		pump()
	}
	if len(v.search.hits) != 1 || v.search.hits[0].page != 0 {
		t.Fatalf("search found %+v", v.search.hits)
	}
	if want := v.doc.PageCount() - 1; v.search.blank != want || !tt.HasText(fmt.Sprintf("%d of %d pages have no text to search yet.", want, v.doc.PageCount())) {
		t.Fatalf("%d pages without text, want %d", v.search.blank, want)
	}

	// The next page is recognized as it is shown.
	v.recognizer.settings.Auto = true
	v.goTo(1)
	pump()
	for v.recognizer.busy || len(v.recognizer.queue) > 0 {
		pump()
	}
	if len(v.wordsOf(1)) != 3 {
		t.Fatal("page 2 was not recognized as it was shown")
	}

	// Another viewer reads the text and the languages back, without the
	// engine.
	w, _, wpump := newTestViewer(t)
	fake2 := &fakeEngine{}
	w.ocrCache, w.engines, w.library = cache, func() []ocr.Engine { return []ocr.Engine{fake2} }, v.library
	w.open(path)
	wpump()
	w.goTo(0)
	wpump()
	if len(w.wordsOf(0)) != 3 || len(w.wordsOf(1)) != 3 {
		t.Fatal("the text was not cached")
	}
	if !reflect.DeepEqual(w.recognizer.settings.Languages, []string{"ru", "en"}) {
		t.Fatalf("languages %v", w.recognizer.settings.Languages)
	}
}

func TestGuessedLanguages(t *testing.T) {
	v, _, pump := newTestViewer(t)
	v.engines = func() []ocr.Engine { return []ocr.Engine{&fakeEngine{}} }
	v.path = "/books/Маленькая книжка о большой памяти.djvu"
	_ = pump
	v.startRecognizing()
	if !reflect.DeepEqual(v.recognizer.dialog.languages, []string{"ru"}) {
		t.Fatalf("guessed %v", v.recognizer.dialog.languages)
	}
}
