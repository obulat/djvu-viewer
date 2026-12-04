package main

import (
	"os"
	"path/filepath"
	"slices"

	"github.com/obulat/djvu-viewer/epub"
	"github.com/obulat/djvu-viewer/library"
	djvu "github.com/obulat/go-djvu"

	"github.com/egoist/mygo/ui"
)

// maxLoaded is how many tabs keep their books open. The others keep their
// path alone, and open their book again when shown.
const maxLoaded = 5

// tab is a book open in the window, or the start screen when it has no
// path: the document, and all that was read or shown of it.
type tab struct {
	path    string
	doc     document
	loading bool
	openErr error

	// page is the first page of the spread shown.
	page int
	// sizes are the pages' sizes, read as the book opens.
	sizes []pageSize
	// pages scrolls through the spreads, one row each. jump is the row a
	// goTo scrolls to, -1 once the list shows it; shownLayout is the
	// layout the rows are of.
	pages       ui.ListState
	jump        int
	shownLayout layout

	cache map[renderKey]*rendered
	// words and links hold the book's pages' words and links, by page,
	// once read.
	words    map[int][]djvu.Word
	links    map[int][]djvu.Link
	sel      selection
	pressing *press

	contents   contentsState
	search     searchState
	recognizer recognizer

	// ebook is the tab's book when it is reflowed, as EPUB, rather than of
	// pages: doc is nil, and page is the block read. lines scrolls through
	// its blocks; pictures are its pictures as shown.
	ebook    *epub.Book
	lines    ui.ListState
	pictures map[string]*picture
	// firstShown is the first block shown when the reader last scrolled;
	// pageRune the rune of the block read that the page shown holds.
	firstShown int
	pageRune   int

	// used is when the tab was last shown, of the viewer's count.
	used int
}

func newTab(path string) *tab {
	t := &tab{path: path}
	t.reset()
	return t
}

// reset forgets all that was read of the book, keeping its path, its page
// and its search.
func (t *tab) reset() {
	t.search.cancel()
	t.doc, t.sizes = nil, nil
	t.ebook, t.lines, t.pictures = nil, ui.ListState{}, map[string]*picture{}
	t.cache = map[renderKey]*rendered{}
	t.words = map[int][]djvu.Word{}
	t.links = map[int][]djvu.Link{}
	t.sel, t.pressing = selection{}, nil
	t.pages, t.jump = ui.ListState{}, -1
	t.contents = contentsState{}
	t.recognizer = recognizer{}
	t.search = searchState{query: t.search.query, gen: nextSearch()}
}

// scrollToPage scrolls the pages to the top of the spread read.
func (t *tab) scrollToPage(l layout) {
	t.jump = l.row(t.page)
	t.pages.ScrollTo(t.jump, ui.Start)
}

// loaded reports whether the tab's book is open.
func (t *tab) loaded() bool { return t.doc != nil || t.ebook != nil }

// closeBook closes the tab's book, unless a page of it is rendering: that
// frees it when done.
func (t *tab) closeBook(v *viewer) {
	if t.doc != nil && v.renderDoc != t.doc {
		t.doc.Close()
	}
	if t.ebook != nil {
		t.ebook.Close()
	}
}

// title is what the tab bar and the window call the tab.
func (t *tab) title() string {
	if t.path == "" {
		return "New Tab"
	}
	return bookTitle(t.path)
}

// busy reports whether work on the book is under way that unloading it
// would lose or break.
func (t *tab) working(v *viewer) bool {
	r := &t.recognizer
	return t.loading || r.busy || len(r.queue) > 0 || t.search.running || v.renderDoc == t.doc
}

// index returns the index of the tab shown.
func (v *viewer) index() int { return slices.Index(v.tabs, v.tab) }

// show shows tab i, opening its book again if it was unloaded.
func (v *viewer) show(i int) {
	if i < 0 || i >= len(v.tabs) {
		return
	}
	t := v.tabs[i]
	v.used++
	t.used = v.used
	if t == v.tab {
		return
	}
	v.tab = t
	if !t.loaded() && t.path != "" && !t.loading && t.openErr == nil {
		v.load(t, true)
	}
	v.shown()
}

// shown fits the window to the tab now shown.
func (v *viewer) shown() {
	if v.panel == panelContents && v.doc != nil && len(v.outline()) == 0 {
		v.panel = panelNone
	}
	if v.win != nil {
		title := "DjVu Viewer"
		if v.path != "" {
			title = filepath.Base(v.path)
		}
		v.win.SetTitle(title)
	}
}

// newTab shows a tab of its own with the start screen.
func (v *viewer) newTab() {
	v.tabs = slices.Insert(v.tabs, v.index()+1, newTab(""))
	v.show(v.index() + 1)
	v.recent = nil
}

// closeTab closes tab i: the window keeps one tab, with the start screen.
func (v *viewer) closeTab(i int) {
	if i < 0 || i >= len(v.tabs) {
		return
	}
	t := v.tabs[i]
	t.closeBook(v)
	t.doc, t.ebook = nil, nil
	t.search.cancel()
	v.tabs = slices.Delete(v.tabs, i, i+1)
	if len(v.tabs) == 0 {
		v.tabs = []*tab{newTab("")}
		v.recent = nil
	}
	if t != v.tab {
		return
	}
	// The tab shown before it, as browsers go back to.
	next := max(0, min(i, len(v.tabs)-1))
	if i > 0 {
		next = i - 1
	}
	v.tab = nil
	v.show(next)
}

// unloadOld closes the books of the tabs shown longest ago, past the
// maxLoaded shown last, keeping their paths and pages.
func (v *viewer) unloadOld() {
	var loaded []*tab
	for _, t := range v.tabs {
		if t.loaded() && t != v.tab {
			loaded = append(loaded, t)
		}
	}
	slices.SortFunc(loaded, func(a, b *tab) int { return a.used - b.used })
	for len(loaded) > maxLoaded-1 {
		t := loaded[0]
		loaded = loaded[1:]
		if t.working(v) {
			continue
		}
		t.closeBook(v)
		t.reset()
	}
}

// tabBar shows the tabs when there is more than one.
func (v *viewer) tabBar(c *ui.Context) {
	if len(v.tabs) < 2 {
		return
	}
	t := c.Theme()
	selected := v.index()
	bar := ui.TabsBase(c.Key("tabs"), &selected, len(v.tabs))
	closed := -1
	bar.List.Gap(2).Padding(4, 8).Background(t.Surface).Children(func() {
		for i, tb := range v.tabs {
			c := c.Key(tb)
			// The close button beside the tab, not in it: a tab's content
			// is its name alone to assistive technology.
			item := ui.Row(c).Width(220).MinWidth(64).Shrink(1).Radius(6).Padding(0, 4, 0, 0).AlignItems(ui.Center)
			switch {
			case tb == v.tab:
				item.Background(t.Background)
			case item.Hovered():
				item.Background(t.SurfaceHover)
			}
			item.Children(func() {
				el := bar.Tab(i).Padding(6, 4, 6, 10).Gap(4).Grow(1).Shrink(1).MinWidth(0).Label(tb.title())
				el.Tooltip(tb.path)
				el.Children(func() {
					text := ui.Text(c, tb.title()).SingleLine().Grow(1).Shrink(1).MinWidth(0).FontSize(12)
					if !tb.loaded() && tb.path != "" && !tb.loading {
						text.TextColor(t.TextMuted)
					}
					if tb.loading {
						ui.Spinner(c).Size(12, 12)
					}
				})
				if ui.Button(c.Key("close"), "✕").Label("Close " + tb.title()).
					Width(22).Height(20).Padding(0).FontSize(10).Clicked() {
					closed = i
				}
			})
		}
	})
	if closed >= 0 {
		v.closeTab(closed)
	} else if bar.List.Changed() {
		v.show(selected)
	}
}

// tabShortcuts goes from tab to tab: ⌃Tab and ⌃⇧Tab, ⌘⇧] and ⌘⇧[, and
// ⌘1 to ⌘9, the last tab for ⌘9.
func (v *viewer) tabShortcuts(c *ui.Context) {
	n := len(v.tabs)
	switch {
	case c.Shortcut(ui.Ctrl, ui.KeyTab), c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBracketRight):
		v.show((v.index() + 1) % n)
	case c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab), c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBracketLeft):
		v.show((v.index() + n - 1) % n)
	}
	for k := range 9 {
		if c.Shortcut(ui.Cmd, ui.Key1+ui.Key(k)) {
			if k == 8 {
				v.show(n - 1)
			} else {
				v.show(k)
			}
		}
	}
}

// reopen opens the book at path again in its tab, as it is on disk now,
// or in a tab of its own.
func (v *viewer) reopen(path string) {
	i := slices.IndexFunc(v.tabs, func(t *tab) bool { return t.path == path })
	if i < 0 {
		v.open(path)
		return
	}
	t := v.tabs[i]
	t.closeBook(v)
	t.reset()
	v.show(i)
	v.load(t, false)
}

// restoreTabs opens the tabs of the last run again, before any opened
// since: the one shown then is shown, and the others keep their path alone
// until shown. A book that is gone is left out.
func (v *viewer) restoreTabs() {
	v.saver.restored = true
	if v.library == nil {
		return
	}
	paths, active, err := v.library.Tabs()
	if err != nil || len(paths) == 0 {
		return
	}
	books, _ := v.library.Recent()
	var restored []*tab
	shown := -1
	for i, p := range paths {
		if _, err := os.Stat(p); err != nil || slices.ContainsFunc(v.tabs, func(t *tab) bool { return t.path == p }) {
			continue
		}
		if i == active {
			shown = len(restored)
		}
		t := newTab(p)
		// At the page it was left at; the book, once open, snaps it to
		// its spread.
		if j := slices.IndexFunc(books, func(b library.Book) bool { return b.Path == p }); j >= 0 {
			t.page = books[j].Page
		}
		restored = append(restored, t)
	}
	if len(restored) == 0 {
		return
	}
	// The start screen's tab gives way; a book opened at launch stays
	// shown.
	opened := slices.DeleteFunc(slices.Clone(v.tabs), func(t *tab) bool { return t.path == "" && !t.loading })
	v.tabs = append(restored, opened...)
	switch {
	case len(opened) > 0:
		v.tab = opened[len(opened)-1]
		v.show(slices.Index(v.tabs, v.tab))
	default:
		v.tab = nil
		v.show(max(shown, 0))
	}
}
