package main

import (
	"fmt"
	"maps"
	"math"
	"path/filepath"
	"slices"

	"github.com/obulat/djvu-viewer/epub"
	"github.com/obulat/djvu-viewer/library"
	"github.com/obulat/djvu-viewer/ocr"
	"github.com/obulat/djvu-viewer/wordlist"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// zoomMode is how a page is sized in the window.
type zoomMode int

const (
	fitPage zoomMode = iota
	fitWidth
	custom
)

const (
	// pixelsPerDIP renders pages sharp on Retina screens.
	pixelsPerDIP = 2
	// pageMargin is the space around the page, and an allowance for the
	// toolbar above it, in DIPs.
	pageMargin  = 16
	toolbarRoom = 52
	// boxStep rounds the window's size, so that resizing it renders anew
	// only every so many DIPs.
	boxStep  = 32
	zoomStep = 1.25
	maxCache = 16
	// maxViewPixels bounds a page's rendering, against pages of absurd
	// sizes: far beyond any screen.
	maxViewPixels = 1 << 26
	// pageGap is the space between the pages of a spread, in DIPs.
	pageGap = 8
)

// renderKey names one rendering of a page.
type renderKey struct {
	doc        document
	page       int
	mode       zoomMode
	scale      float32 // DIPs per page pixel, for custom
	boxW, boxH int     // the room for the page, in DIPs, for the fit modes
}

// pageSize is a page's size in pixels, and its resolution.
type pageSize struct{ w, h, dpi int }

// rendered is a page drawn for a renderKey.
type rendered struct {
	bitmap *ui.Bitmap
	w, h   float32 // shown size in DIPs
	scale  float32 // DIPs per page pixel
	dpi    int
	err    error
}

// viewer is the window's state. Everything in it is read and written on the
// main thread; renders run on a goroutine and hand their results back through
// Window.Update.
type viewer struct {
	win *mygo.Window

	// tab is the tab shown, one of tabs; there is always one, which
	// shows the start screen until a book opens in it. used counts the
	// tabs shown, to unload those shown longest ago.
	*tab
	tabs []*tab
	used int

	layoutName string
	mode       zoomMode
	scale      float32
	// viewW and viewH are the room for the pages.
	viewW, viewH float32

	// textSize is the size of reflowed books' text, in DIPs; ebookSel is
	// the text selected in the one shown, as of the last frame.
	textSize float32
	ebookSel []ui.SelectedText
	// ebookLayoutName is how reflowed books show, of ebookLayouts; paged
	// is the one shown cut into pages, ebookAt its page shown, and
	// pieceIDs the paragraphs shown by their elements' IDs, as the
	// selection names them.
	ebookLayoutName string
	swipe           swipe
	paged           *pagination
	ebookAt         pageAt
	pieceIDs        map[uint64]piece

	// busy is set while a page renders, of the book rendering.
	busy      bool
	renderDoc document

	booklet bookletState
	// notice is shown as a toast once.
	notice string

	// library remembers the books opened and their pages; nil remembers
	// none. recent is its list for the start screen, read once.
	library *library.File
	recent  []library.Book
	// opened tells the system of a book opened, for its recent documents;
	// nil tells none.
	opened func(path string)

	// store keeps the saved words; nil saves none.
	store  wordlist.Store
	saving saveForm
	saved  wordsPanel

	// panel is what the sidebar shows, if anything.
	panel panel
	// confirmURL is a web address the reader clicked, to ask about.
	confirmURL string
	editor     editorState

	// engines lists the system's engines for recognizing text, ocrCache
	// keeps what they found.
	engines  func() []ocr.Engine
	ocrCache *ocr.Cache
	saver    saver

	// post runs a change of the state on the main thread and redraws the
	// window. Tests replace it, having no app loop.
	post func(func())
}

func newViewer() *viewer {
	v := &viewer{
		layoutName:      layoutNames[single],
		engines:         ocr.Engines,
		textSize:        defaultText,
		ebookLayoutName: ebookLayouts[ebookSingle],
	}
	v.tab = newTab("")
	v.tabs = []*tab{v.tab}
	v.booklet.init()
	v.post = func(fn func()) {
		mygo.RunOnMain(func() {
			fn()
			if v.win != nil {
				v.win.Invalidate()
			}
		})
	}
	return v
}

// open shows the book at path: its tab, if it has one, else a tab of its
// own, or the tab showing the start screen.
func (v *viewer) open(path string) {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	v.post(func() {
		if i := slices.IndexFunc(v.tabs, func(t *tab) bool { return t.path == path }); i >= 0 {
			v.show(i)
			return
		}
		t := v.tab
		if t.path != "" || t.loading {
			t = newTab(path)
			v.tabs = slices.Insert(v.tabs, v.index()+1, t)
			v.show(v.index() + 1)
		}
		t.path = path
		v.load(t, false)
	})
}

// load opens t's book on a goroutine, at the page it was left at. Again,
// for a tab that was unloaded, it is no new opening of the book: at the
// tab's page, the recent books as they are.
func (v *viewer) load(t *tab, again bool) {
	t.loading, t.openErr = true, nil
	path := t.path
	go func() {
		var doc document
		var ebook *epub.Book
		var sizes []pageSize
		var err error
		if isEbook(path) {
			ebook, err = epub.Open(path)
		} else if doc, err = openDocument(path); err == nil {
			sizes = pageSizes(doc)
		}
		v.post(func() {
			t.loading = false
			if t.path != path || !slices.Contains(v.tabs, t) {
				// The tab closed, or another book opened in it.
				if doc != nil {
					doc.Close()
				}
				if ebook != nil {
					ebook.Close()
				}
				return
			}
			if err != nil {
				t.openErr = err
				return
			}
			t.reset()
			t.doc, t.sizes, t.ebook = doc, sizes, ebook
			pages := len(sizes)
			if ebook != nil {
				pages = len(ebook.Blocks)
			}
			var book *library.Book
			switch {
			case again && v.library != nil:
				if books, err := v.library.Recent(); err == nil {
					if i := slices.IndexFunc(books, func(b library.Book) bool { return b.Path == path }); i >= 0 {
						book = &books[i]
					}
				}
			case v.library != nil:
				// Back where the book was left; the next frame snaps the
				// page to its spread.
				v.savePages()
				if b, err := v.library.Opened(path, bookTitle(path), pages); err == nil {
					t.page = b.Page
					book = &b
				}
				v.recent = nil
			}
			if !again && v.opened != nil {
				v.opened(path)
			}
			if ebook != nil {
				if ebook.Fixed && !again {
					v.notice = "This EPUB is made of fixed pages, as picture books are: its text is shown reflowed, and may read oddly."
				}
				t.page = max(0, min(t.page, pages-1))
				t.jump = t.page
				t.lines.ScrollTo(t.page, ui.Start)
				if t == v.tab {
					v.shown()
				}
				return
			}
			v.loadRecognition(t, book)
			t.page = v.layout().spread(t.page, doc.PageCount())[0]
			t.shownLayout = v.layout()
			t.scrollToPage(v.layout())
			if t == v.tab {
				v.shown()
			}
		})
	}()
}

func (v *viewer) chooseFile() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   v.win,
			Title:    "Open Books",
			Filters:  []mygo.FileFilter{{Name: "Books", Extensions: bookExtensions}},
			Multiple: true,
		})
		if err == nil {
			// Each in a tab of its own.
			for _, p := range paths {
				v.open(p)
			}
		}
	}()
}

// openDropped opens the books of files dropped on the window, each in a
// tab of its own.
func (v *viewer) openDropped(files []string) {
	opened := false
	for _, f := range files {
		if isBook(f) {
			v.open(f)
			opened = true
		}
	}
	if !opened {
		// A toast: the tab's book, if any, stays shown.
		v.notice = fmt.Sprintf("%s is not a book this app opens", filepath.Base(files[0]))
	}
}

func (v *viewer) layout() layout { return layoutNamed(v.layoutName) }

// spread returns the pages shown now.
func (v *viewer) spread() []int {
	if v.doc == nil {
		return nil
	}
	return v.layout().spread(v.page, v.doc.PageCount())
}

// goTo scrolls to the spread holding page, or of a reflowed book, to
// block page.
func (v *viewer) goTo(page int) {
	if v.ebook != nil {
		v.goToBlock(page)
		return
	}
	if v.doc == nil {
		return
	}
	page = v.layout().spread(page, v.doc.PageCount())[0]
	if page != v.page {
		v.sel, v.pressing = selection{}, nil
	}
	v.setPage(page)
	v.scrollToPage()
}

// setPage makes page the one read, as the reader goes or scrolls there.
func (v *viewer) setPage(page int) {
	if page == v.page {
		return
	}
	v.page = page
	v.rememberPage(v.path, page)
}

// scrollToPage scrolls the pages to the top of the spread read.
func (v *viewer) scrollToPage() { v.tab.scrollToPage(v.layout()) }

func (v *viewer) nextSpread() {
	if v.ebook != nil {
		v.stepChapter(1)
		return
	}
	s := v.spread()
	if last := s[len(s)-1]; last+1 < v.doc.PageCount() {
		v.goTo(last + 1)
	}
}

func (v *viewer) prevSpread() {
	if v.ebook != nil {
		v.stepChapter(-1)
		return
	}
	v.goTo(v.page - 1)
}

// zoom multiplies the shown size of the pages, or of a reflowed book's
// text, by f.
func (v *viewer) zoom(f float32) {
	if v.ebook != nil {
		v.textSize = max(10, min(v.textSize*f, 48))
		return
	}
	s := v.scaleOf(v.page)
	if s == 0 {
		return
	}
	v.mode = custom
	v.scale = max(0.05, min(s*f, 4))
}

// pageSizes reads the size of every page of doc, the first's for a page
// that tells none.
func pageSizes(doc document) []pageSize {
	sizes := make([]pageSize, doc.PageCount())
	for i := range sizes {
		if info, err := doc.PageInfo(i); err == nil && info.Width > 0 && info.Height > 0 {
			sizes[i] = pageSize{info.Width, info.Height, info.DPI}
		} else if i > 0 {
			sizes[i] = sizes[0]
		}
	}
	for i := range sizes {
		if sizes[i].w == 0 {
			sizes[i] = pageSize{w: 2480, h: 3508, dpi: 300} // A4, until a page tells
		}
	}
	return sizes
}

// keyFor is the rendering of page that the window wants, for a window of
// w×h DIPs showing slots pages side by side.
func (v *viewer) keyFor(page, slots int, w, h float32) renderKey {
	k := renderKey{doc: v.doc, page: page, mode: v.mode}
	if v.mode == custom {
		k.scale = v.scale
		return k
	}
	round := func(x float32) int { return max(boxStep, int(x)/boxStep*boxStep) }
	room := w - 2*pageMargin
	if v.mode == fitWidth {
		room -= 12 // the vertical scroll bar
	}
	k.boxW = round((room - float32(slots-1)*pageGap) / float32(slots))
	k.boxH = round(h - toolbarRoom - 2*pageMargin)
	return k
}

// scaleFor is the DIPs per pixel that k shows a page of pw×ph pixels at.
func scaleFor(k renderKey, pw, ph float32) float32 {
	switch k.mode {
	case fitPage:
		return min(float32(k.boxW)/pw, float32(k.boxH)/ph)
	case fitWidth:
		return float32(k.boxW) / pw
	}
	return k.scale
}

// want is the rendering the window wants of page.
func (v *viewer) want(page int) renderKey { return v.keyFor(page, v.slots(), v.viewW, v.viewH) }

// scaleOf is the DIPs per pixel page is shown at.
func (v *viewer) scaleOf(page int) float32 {
	if page < 0 || page >= len(v.sizes) {
		return 0
	}
	sz := v.sizes[page]
	return scaleFor(v.want(page), float32(sz.w), float32(sz.h))
}

// slots is how many pages side by side the layout makes room for.
func (v *viewer) slots() int {
	if v.layout() == single {
		return 1
	}
	return 2
}

// render draws k's page on a goroutine and keeps it in the cache.
func (v *viewer) render(k renderKey) {
	v.busy, v.renderDoc = true, k.doc
	go func() {
		r := renderPage(k)
		v.post(func() {
			v.busy, v.renderDoc = false, nil
			if k.doc != v.doc {
				return // a book since replaced
			}
			if len(v.cache) >= maxCache {
				lo, hi := v.nearby()
				for old := range v.cache {
					if old.page < lo || old.page > hi || old != v.want(old.page) && v.cache[v.want(old.page)] != nil {
						delete(v.cache, old)
					}
				}
			}
			v.cache[k] = r
		})
	}()
}

func renderPage(k renderKey) *rendered {
	info, err := k.doc.PageInfo(k.page)
	if err != nil {
		return &rendered{err: err}
	}
	pw, ph := float32(info.Width), float32(info.Height)
	s := scaleFor(k, pw, ph)
	w, h := pw*s, ph*s
	// Render at the screen's pixels, but no finer than the scan itself,
	// nor past maxViewPixels.
	px := min(float64(pixelsPerDIP*s), 1, math.Sqrt(maxViewPixels/(float64(pw)*float64(ph))))
	img, err := k.doc.Render(k.page,
		max(1, int(math.Round(float64(pw)*px))),
		max(1, int(math.Round(float64(ph)*px))))
	if err != nil {
		return &rendered{err: err}
	}
	return &rendered{bitmap: ui.NewBitmap(img), w: w, h: h, scale: s, dpi: info.DPI}
}

// shownRows returns the rows of spreads the list showed last, or the row
// read before it showed any.
func (v *viewer) shownRows() (first, last int) {
	first, last = v.pages.Visible()
	if last < first || v.jump >= 0 {
		r := v.layout().row(v.page)
		return r, r
	}
	return first, last
}

// nearby returns the pages worth keeping rendered: those shown, and a
// spread or two around them.
func (v *viewer) nearby() (lo, hi int) {
	l, n := v.layout(), v.doc.PageCount()
	first, last := v.shownRows()
	lo = l.first(max(0, first-1))
	end := l.spread(l.first(min(l.rows(n)-1, last+2)), n)
	return lo, end[len(end)-1]
}

func (v *viewer) view(c *ui.Context) {
	t := c.Theme()
	w, h := c.Size()

	// The pages fit in what the sidebar leaves.
	v.viewW, v.viewH = w, h
	if v.panel != panelNone && v.hasBook() {
		v.viewW -= sidebarWidth
	}
	v.unloadOld()
	v.rememberTabs()
	if v.ebook != nil && v.ebookLayout() != ebookScroll {
		// The page shown, before the toolbar counts it.
		w, h, _ := v.ebookPageSize()
		v.ebookAt = v.pageOfBlock(v.paginate(w, h), v.page, v.pageRune)
	}
	if v.doc != nil {
		if l := v.layout(); l != v.shownLayout {
			// Rows of other spreads: back to the one read.
			v.shownLayout = l
			v.page = l.spread(v.page, v.doc.PageCount())[0]
			v.scrollToPage()
		}
		v.request()
		first, last := v.shownRows()
		var shown []int
		for r := first; r <= last; r++ {
			shown = append(shown, v.layout().spread(v.layout().first(r), v.doc.PageCount())...)
		}
		v.autoRecognize(shown)
	}

	v.shortcuts(c)
	if v.notice != "" {
		c.Toast(v.notice)
		v.notice = ""
	}

	root := ui.Column(c).Fill().Background(t.Background)
	root.HandleInput(func(ev ui.InputEvent) bool { return v.editCommand(c, ev) })
	if files := root.DroppedFiles(); files != nil {
		v.openDropped(files)
	}
	if root.FileDragOver() {
		root.Border(3, t.Accent)
	}
	root.Children(func() {
		v.toolbar(c)
		v.tabBar(c)
		switch {
		case v.loading:
			ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c) })
		case v.openErr != nil:
			message(c, v.openErr.Error(), t.Danger)
		case !v.hasBook():
			v.startScreen(c)
		default:
			// Stretched, so that the sidebar is as high as the window and
			// its lists scroll within it.
			ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
				if v.panel != panelNone {
					v.sidebar(c)
				}
				switch {
				case v.ebook != nil && v.ebookLayout() == ebookScroll:
					v.ebookView(c)
				case v.ebook != nil:
					v.ebookPagesView(c)
				default:
					v.pageList(c)
				}
			})
		}
		v.linkDialog(c)
		v.editorDialog(c)
		v.recognizeDialog(c)
		v.bookletDialog(c)
		v.saveDialog(c)
		v.wordsDialog(c)
	})
}

// pageList shows the book's spreads one under another, scrolling, and
// follows the spread read as the reader scrolls.
func (v *viewer) pageList(c *ui.Context) {
	t := c.Theme()
	l, n := v.layout(), v.doc.PageCount()
	slots := v.slots()
	size := func(page int) (float32, float32, float32) {
		sz := v.sizes[page]
		s := scaleFor(v.keyFor(page, slots, v.viewW, v.viewH), float32(sz.w), float32(sz.h))
		return float32(sz.w) * s, float32(sz.h) * s, s
	}
	// As wide as the widest spread, when zoomed past the window.
	var wide float32
	if v.mode == custom {
		for r := range l.rows(n) {
			var rw float32
			for i, p := range l.spread(l.first(r), n) {
				pw, _, _ := size(p)
				rw += pw + float32(i)*pageGap
			}
			wide = max(wide, rw+2*pageMargin)
		}
	}
	bounds := map[int]ui.Rect{}
	list := ui.List(c.Key("pages"), &v.pages, l.rows(n), func(r int) {
		pages := l.spread(l.first(r), n)
		row := ui.Row(c).Gap(pageGap).Center()
		bounds[r] = row.Bounds()
		row.Children(func() {
			for _, p := range pages {
				pw, ph, s := size(p)
				v.showPage(c.Key(p), p, pw, ph, s)
			}
		})
	}).Grow(1).Background(t.Surface).Padding(pageMargin).Gap(pageMargin).Label("Pages")
	if wide > 0 {
		list.RowWidth(wide - 2*pageMargin)
	}
	v.followScroll(c, list.Bounds(), bounds)
}

// followScroll makes the spread that shows most in view the one read, once
// a goTo's spread has come into view.
func (v *viewer) followScroll(c *ui.Context, view ui.Rect, rows map[int]ui.Rect) {
	if view.H <= 0 {
		return
	}
	l := v.layout()
	if v.jump >= 0 {
		if first, last := v.pages.Visible(); first <= v.jump && v.jump <= last {
			v.jump = -1
		}
		return
	}
	cur := l.row(v.page)
	best, most := cur, float32(-1)
	if b, ok := rows[cur]; ok {
		most = min(b.Y+b.H, view.Y+view.H) - max(b.Y, view.Y)
	}
	// The earliest that shows most, unless the one read shows as much.
	for _, r := range slices.Sorted(maps.Keys(rows)) {
		b := rows[r]
		if shows := min(b.Y+b.H, view.Y+view.H) - max(b.Y, view.Y); b.H > 0 && shows > most+0.5 {
			best, most = r, shows
		}
	}
	if p := l.first(best); most > 0 && p != v.page {
		v.setPage(p)
		c.Invalidate() // for the toolbar, built before the pages
	}
}

// request starts rendering the first page missing of those shown, the
// spread read first, or else of the spreads around them.
func (v *viewer) request() {
	if v.busy {
		return
	}
	l, n := v.layout(), v.doc.PageCount()
	first, last := v.shownRows()
	rows := []int{l.row(v.page)}
	for r := first; r <= last; r++ {
		rows = append(rows, r)
	}
	rows = append(rows, last+1, first-1, last+2)
	for _, r := range rows {
		if r < 0 || r >= l.rows(n) {
			continue
		}
		for _, p := range l.spread(l.first(r), n) {
			if k := v.want(p); v.cache[k] == nil {
				v.render(k)
				return
			}
		}
	}
}

// rendering returns page's rendering for the window, or an older one of
// another size while that renders, as after resizing the window or
// zooming; nil if there is none.
func (v *viewer) rendering(page int) *rendered {
	if r := v.cache[v.want(page)]; r != nil {
		return r
	}
	for k, r := range v.cache {
		if k.page == page && k.doc == v.doc && r.err == nil {
			return r
		}
	}
	return nil
}

// showPage shows page w×h DIPs, at s DIPs per page pixel.
func (v *viewer) showPage(c *ui.Context, page int, w, h, s float32) {
	t := c.Theme()
	r := v.rendering(page)
	box := ui.Box(c).Size(w, h).
		Label(fmt.Sprintf("Page %d", page+1)).
		Shadow(0, 1, 6, 0, ui.RGBA(0, 0, 0, 0.25))
	switch {
	case r == nil:
		box.Background(ui.RGBA(255, 255, 255, 1)).Center().Children(func() { ui.Spinner(c) })
	case r.err != nil:
		box.Background(ui.RGBA(255, 255, 255, 1)).Center().Padding(16).Children(func() {
			ui.Text(c, r.err.Error()).TextColor(t.Danger)
		})
	default:
		tint, found := t.Selection, ui.RGBA(255, 200, 0, 0.35)
		marks := v.highlightRects(page, s)
		hits := v.hitRects(page, s)
		hover := v.pagePointer(c, box, page, s)
		box.Draw(func(p *ui.Painter, rect ui.Rect) {
			p.Image(r.bitmap, rect, ui.FillBox)
			at := func(m ui.Rect) ui.Rect { return ui.Rect{X: rect.X + m.X, Y: rect.Y + m.Y, W: m.W, H: m.H} }
			for _, m := range hits {
				p.Fill(at(m), found, 2)
			}
			for _, m := range marks {
				p.Fill(at(m), tint, 2)
			}
			if hover != nil {
				// The link under the pointer, as viewers outline it.
				m := at(*hover)
				p.Fill(ui.Rect{X: m.X, Y: m.Y + m.H - 2, W: m.W, H: 2}, t.Accent, 0)
			}
		})
	}
}

func message(c *ui.Context, text string, color ui.Color) {
	ui.Column(c).Grow(1).Center().Padding(24).Children(func() {
		ui.Text(c, text).TextColor(color)
	})
}

func (v *viewer) toolbar(c *ui.Context) {
	// open is set with a book of either kind, paged with a book of pages.
	open, paged := v.hasBook(), v.doc != nil
	ui.Toolbar(c, func() {
		if ui.Button(c.Key("open"), "Open…").Clicked() {
			v.chooseFile()
		}
		if ui.Button(c.Key("booklet"), "Booklet…").Disabled(!paged).Clicked() {
			v.booklet.open = true
		}
		// Book Info writes DjVu files alone.
		_, isDjvu := v.doc.(djvuDocument)
		if ui.Button(c.Key("book-info"), "Book Info…").Disabled(!open || !isDjvu).Clicked() {
			v.startEditing()
		}
		if ui.Button(c.Key("words"), "Words").Disabled(v.store == nil).Clicked() {
			v.saved.open = true
			v.loadWords()
		}
		if ui.Button(c.Key("contents"), "Contents").Disabled(!open).Clicked() {
			v.togglePanel(panelContents)
		}
		if ui.Button(c.Key("search-button"), "Search").Disabled(!open).Clicked() {
			v.togglePanel(panelSearch)
		}
		ui.Spacer(c)
		if v.ebook != nil {
			v.chapterButtons(c)
		} else {
			v.pageButtons(c, paged)
		}
		ui.Spacer(c)
		if v.ebook != nil {
			ui.Select(c.Key("ebook-layout"), &v.ebookLayoutName, ebookLayouts).Label("Layout")
		} else {
			ui.Select(c.Key("layout"), &v.layoutName, layoutNames).Label("Layout").Disabled(!paged)
			if ui.Button(c.Key("fitpage"), "Fit Page").Disabled(!paged || v.mode == fitPage).Clicked() {
				v.mode = fitPage
			}
			if ui.Button(c.Key("fitwidth"), "Fit Width").Disabled(!paged || v.mode == fitWidth).Clicked() {
				v.mode = fitWidth
			}
		}
		if ui.Button(c.Key("zoomout"), "−").Label("Zoom out").Width(36).Disabled(!open).Clicked() {
			v.zoom(1 / zoomStep)
		}
		switch {
		case v.ebook != nil:
			ui.Textf(c, "%.0f%%", v.textSize/defaultText*100).MinWidth(48)
		case paged && v.page < len(v.sizes) && v.sizes[v.page].dpi > 0:
			// 100% is the page at its printed size, on a 96-DIP inch.
			ui.Textf(c, "%.0f%%", v.scaleOf(v.page)*float32(v.sizes[v.page].dpi)/96*100).MinWidth(48)
		}
		if ui.Button(c.Key("zoomin"), "+").Label("Zoom in").Width(36).Disabled(!open).Clicked() {
			v.zoom(zoomStep)
		}
	}).Label("Viewer")
}

// chapterButtons go between the chapters of a reflowed book.
func (v *viewer) chapterButtons(c *ui.Context) {
	b := v.ebook
	ch := v.chapterOf(v.page)
	if v.ebookLayout() == ebookScroll {
		if ui.Button(c.Key("prev"), "‹").Label("Previous chapter").Width(36).Disabled(v.page == 0).Clicked() {
			v.prevSpread()
		}
		ui.Textf(c, "Chapter %d / %d", ch+1, len(b.Chapters)).MinWidth(110)
		if ui.Button(c.Key("next"), "›").Label("Next chapter").Width(36).Disabled(ch >= len(b.Chapters)-1).Clicked() {
			v.nextSpread()
		}
		return
	}
	if ui.Button(c.Key("prev"), "‹").Label("Previous page").Width(36).Clicked() {
		v.turnPage(-1)
	}
	ui.Textf(c, "%s · Ch. %d / %d", v.pageLabel(), ch+1, len(b.Chapters)).MinWidth(150)
	if ui.Button(c.Key("next"), "›").Label("Next page").Width(36).Clicked() {
		v.turnPage(1)
	}
}

// pageButtons go between the spreads of a book of pages.
func (v *viewer) pageButtons(c *ui.Context, open bool) {
	{
		pages := v.spread()
		if ui.Button(c.Key("prev"), "‹").Label("Previous page").Width(36).
			Disabled(!open || v.page == 0).Clicked() {
			v.prevSpread()
		}
		if open {
			label := fmt.Sprint(pages[0] + 1)
			if len(pages) == 2 {
				label += fmt.Sprintf("–%d", pages[1]+1)
			}
			ui.Textf(c, "%s / %d", label, v.doc.PageCount()).MinWidth(80)
		}
		if ui.Button(c.Key("next"), "›").Label("Next page").Width(36).
			Disabled(!open || pages[len(pages)-1] >= v.doc.PageCount()-1).Clicked() {
			v.nextSpread()
		}
	}
}

func (v *viewer) shortcuts(c *ui.Context) {
	if c.Shortcut(ui.Cmd, ui.KeyO) {
		v.chooseFile()
	}
	v.tabShortcuts(c)
	if !v.hasBook() {
		return
	}
	if v.ebook != nil {
		v.ebookShortcuts(c)
		return
	}
	switch {
	case c.Shortcut(ui.Cmd, ui.KeyF):
		v.panel, v.search.focus = panelSearch, true
	case c.Shortcut(ui.Cmd, ui.KeyG):
		v.stepHit(1)
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG):
		v.stepHit(-1)
	case c.Shortcut(ui.Cmd, ui.KeyC):
		v.copySelection(c)
	case c.Shortcut(ui.Cmd, ui.KeyS):
		v.startSaving()
	case c.Shortcut(ui.Cmd, ui.KeyA):
		for _, p := range v.spread() {
			if len(v.wordsOf(p)) > 0 {
				v.selectAll(p)
				break
			}
		}
	case c.Shortcut(0, ui.KeyEscape):
		v.sel = selection{}
	case c.Shortcut(0, ui.KeyRight), c.Shortcut(0, ui.KeySpace), c.Shortcut(0, ui.KeyPageDown):
		v.nextSpread()
	case c.Shortcut(0, ui.KeyLeft), c.Shortcut(ui.Shift, ui.KeySpace), c.Shortcut(0, ui.KeyPageUp):
		v.prevSpread()
	case c.Shortcut(0, ui.KeyHome):
		v.goTo(0)
	case c.Shortcut(0, ui.KeyEnd):
		v.goTo(v.doc.PageCount() - 1)
	case c.Shortcut(ui.Cmd, ui.KeyEqual):
		v.zoom(zoomStep)
	case c.Shortcut(ui.Cmd, ui.KeyMinus):
		v.zoom(1 / zoomStep)
	case c.Shortcut(ui.Cmd, ui.Key0):
		v.mode = fitPage
	case c.Shortcut(ui.Cmd, ui.Key9):
		v.mode = fitWidth
	}
}
