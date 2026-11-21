package main

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"

	"djvu-viewer/godjvu"
	"djvu-viewer/library"
	"djvu-viewer/ocr"
	"djvu-viewer/wordlist"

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
	maxCache = 8
	// pageGap is the space between the pages of a spread, in DIPs.
	pageGap = 8
)

// renderKey names one rendering of a page.
type renderKey struct {
	doc        *godjvu.Document
	page       int
	mode       zoomMode
	scale      float32 // DIPs per page pixel, for custom
	boxW, boxH int     // the room for the page, in DIPs, for the fit modes
}

// pageNotShown marks a page of a spread that has no rendering yet.
var pageNotShown = &rendered{}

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

	path    string
	doc     *godjvu.Document
	loading bool
	openErr error

	// page is the first page of the spread shown.
	page       int
	layoutName string
	mode       zoomMode
	scale      float32

	cache  map[renderKey]*rendered
	busy   bool
	scroll ui.ScrollState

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
	panel    panel
	contents contentsState
	search   searchState
	// confirmURL is a web address the reader clicked, to ask about.
	confirmURL string
	editor     editorState

	// recognizer recognizes the text of pages without any; engines lists
	// the system's engines, ocrCache keeps what they found.
	recognizer recognizer
	engines    func() []ocr.Engine
	ocrCache   *ocr.Cache

	// words and links hold the open book's pages' words and links, by
	// page, once read.
	words    map[int][]godjvu.Word
	links    map[int][]godjvu.Link
	sel      selection
	pressing *press

	// post runs a change of the state on the main thread and redraws the
	// window. Tests replace it, having no app loop.
	post func(func())
}

func newViewer() *viewer {
	v := &viewer{
		cache:      map[renderKey]*rendered{},
		words:      map[int][]godjvu.Word{},
		links:      map[int][]godjvu.Link{},
		layoutName: layoutNames[single],
		engines:    ocr.Engines,
	}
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

// open opens the book at path on a goroutine, replacing the open one.
func (v *viewer) open(path string) {
	v.post(func() {
		v.loading = true
		v.openErr = nil
	})
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	go func() {
		doc, err := godjvu.Open(path)
		v.post(func() {
			v.loading = false
			if err != nil {
				v.openErr = err
				return
			}
			if v.doc != nil {
				v.doc.Close()
			}
			v.doc, v.path, v.page = doc, path, 0
			var book *library.Book
			if v.library != nil {
				// Back where the book was left; the next frame snaps the
				// page to its spread.
				if b, err := v.library.Opened(path, bookTitle(path), doc.PageCount()); err == nil {
					v.page = b.Page
					book = &b
				}
				v.recent = nil
			}
			v.loadRecognition(book)
			if v.opened != nil {
				v.opened(path)
			}
			clear(v.cache)
			clear(v.words)
			clear(v.links)
			v.sel, v.pressing = selection{}, nil
			v.contents = contentsState{}
			v.search = searchState{query: v.search.query, gen: v.search.gen + 1}
			if v.panel == panelContents && len(v.outline()) == 0 {
				v.panel = panelNone
			}
			v.scroll.X, v.scroll.Y = 0, 0
			if v.win != nil {
				v.win.SetTitle(filepath.Base(path))
			}
		})
	}()
}

func (v *viewer) chooseFile() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:  v.win,
			Title:   "Open DjVu",
			Filters: []mygo.FileFilter{{Name: "DjVu", Extensions: []string{"djvu", "djv"}}},
		})
		if err == nil && len(paths) > 0 {
			v.open(paths[0])
		}
	}()
}

// openDropped opens the first DjVu file of files dropped on the window.
func (v *viewer) openDropped(files []string) {
	for _, f := range files {
		switch strings.ToLower(filepath.Ext(f)) {
		case ".djvu", ".djv":
			v.open(f)
			return
		}
	}
	v.openErr = fmt.Errorf("%s is not a DjVu file", filepath.Base(files[0]))
}

func (v *viewer) layout() layout { return layoutNamed(v.layoutName) }

// spread returns the pages shown now.
func (v *viewer) spread() []int {
	if v.doc == nil {
		return nil
	}
	return v.layout().spread(v.page, v.doc.PageCount())
}

// goTo shows the spread holding page.
func (v *viewer) goTo(page int) {
	if v.doc == nil {
		return
	}
	page = v.layout().spread(page, v.doc.PageCount())[0]
	if page != v.page {
		v.page = page
		v.scroll.X, v.scroll.Y = 0, 0
		v.sel, v.pressing = selection{}, nil
		if v.library != nil {
			v.library.SetPage(v.path, page)
		}
	}
}

func (v *viewer) nextSpread() {
	s := v.spread()
	if last := s[len(s)-1]; last+1 < v.doc.PageCount() {
		v.goTo(last + 1)
	}
}

func (v *viewer) prevSpread() { v.goTo(v.page - 1) }

// zoom multiplies the shown size of the page by f.
func (v *viewer) zoom(f float32, current *rendered) {
	if current == nil || current.scale == 0 {
		return
	}
	v.mode = custom
	v.scale = max(0.05, min(current.scale*f, 4))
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

// slots is how many pages side by side the layout makes room for.
func (v *viewer) slots() int {
	if v.layout() == single {
		return 1
	}
	return 2
}

// render draws k's page on a goroutine and keeps it in the cache.
func (v *viewer) render(k renderKey) {
	v.busy = true
	go func() {
		r := renderPage(k)
		v.post(func() {
			v.busy = false
			if k.doc != v.doc {
				return // a book since replaced
			}
			if len(v.cache) >= maxCache {
				for old := range v.cache {
					if old.page < v.page-2 || old.page > v.page+3 || old.mode != v.mode {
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
	var s float32
	switch k.mode {
	case fitPage:
		s = min(float32(k.boxW)/pw, float32(k.boxH)/ph)
	case fitWidth:
		s = float32(k.boxW) / pw
	default:
		s = k.scale
	}
	w, h := pw*s, ph*s
	// Render at the screen's pixels, but no finer than the scan itself.
	px := min(float64(pixelsPerDIP*s), 1)
	img, err := k.doc.Render(k.page,
		max(1, int(math.Round(float64(pw)*px))),
		max(1, int(math.Round(float64(ph)*px))))
	if err != nil {
		return &rendered{err: err}
	}
	return &rendered{bitmap: ui.NewBitmap(img), w: w, h: h, scale: s, dpi: info.DPI}
}

func (v *viewer) view(c *ui.Context) {
	t := c.Theme()
	w, h := c.Size()

	if v.doc != nil {
		v.goTo(v.page) // after a change of layout
	}
	// The pages fit in what the sidebar leaves.
	pw := w
	if v.panel != panelNone && v.doc != nil {
		pw -= sidebarWidth
	}
	pages := v.spread()
	shown := v.request(pages, pw, h)
	if v.doc != nil {
		v.autoRecognize(pages)
	}
	var cur *rendered
	if len(shown) > 0 && shown[0] != pageNotShown {
		cur = shown[0]
	}

	v.shortcuts(c, cur)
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
		v.toolbar(c, cur)
		switch {
		case v.loading:
			ui.Column(c).Grow(1).Center().Children(func() { ui.Spinner(c) })
		case v.openErr != nil:
			message(c, v.openErr.Error(), t.Danger)
		case v.doc == nil:
			v.startScreen(c)
		default:
			// Stretched, so that the sidebar is as high as the window and
			// its lists scroll within it.
			ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
				if v.panel != panelNone {
					v.sidebar(c)
				}
				ui.ScrollBoth(c).TrackScroll(&v.scroll).Grow(1).Background(t.Surface).Children(func() {
					ui.Row(c).MinWidth(pw).MinHeight(h - toolbarRoom).Padding(pageMargin).Gap(pageGap).
						Center().Children(func() {
						for i, r := range shown {
							v.showPage(c.Key(pages[i]), pages[i], r, pw, h)
						}
					})
				})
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

// request returns the renderings of pages, pageNotShown for those not ready,
// and starts rendering the first one missing, or else the next spread.
func (v *viewer) request(pages []int, w, h float32) []*rendered {
	slots := v.slots()
	shown := make([]*rendered, len(pages))
	var missing []renderKey
	for i, p := range pages {
		k := v.keyFor(p, slots, w, h)
		if r := v.cache[k]; r != nil {
			shown[i] = r
			continue
		}
		missing = append(missing, k)
		// Keep showing an older rendering of the page while a new size
		// renders, as after resizing the window.
		shown[i] = pageNotShown
		for old, r := range v.cache {
			if old.page == p && old.doc == v.doc && r.err == nil {
				shown[i] = r
				break
			}
		}
	}
	if len(pages) > 0 && len(missing) == 0 {
		// Read ahead.
		if last := pages[len(pages)-1]; last+1 < v.doc.PageCount() {
			for _, p := range v.layout().spread(last+1, v.doc.PageCount()) {
				if k := v.keyFor(p, slots, w, h); v.cache[k] == nil {
					missing = append(missing, k)
				}
			}
		}
	}
	if !v.busy && len(missing) > 0 {
		v.render(missing[0])
	}
	return shown
}

func (v *viewer) showPage(c *ui.Context, page int, r *rendered, w, h float32) {
	t := c.Theme()
	switch {
	case r == pageNotShown:
		ui.Column(c).Size(w*0.4, h*0.6).Center().Children(func() { ui.Spinner(c) })
	case r.err != nil:
		ui.Column(c).Size(w*0.4, h*0.3).Center().Children(func() {
			ui.Text(c, r.err.Error()).TextColor(t.Danger)
		})
	default:
		tint, found := t.Selection, ui.RGBA(255, 200, 0, 0.35)
		marks := v.highlightRects(page, r.scale)
		hits := v.hitRects(page, r.scale)
		box := ui.Box(c).Size(r.w, r.h).
			Label(fmt.Sprintf("Page %d", page+1)).
			Shadow(0, 1, 6, 0, ui.RGBA(0, 0, 0, 0.25))
		hover := v.pagePointer(c, box, page, r.scale)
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

func (v *viewer) toolbar(c *ui.Context, cur *rendered) {
	open := v.doc != nil
	ui.Toolbar(c, func() {
		if ui.Button(c.Key("open"), "Open…").Clicked() {
			v.chooseFile()
		}
		if ui.Button(c.Key("booklet"), "Booklet…").Disabled(!open).Clicked() {
			v.booklet.open = true
		}
		if ui.Button(c.Key("book-info"), "Book Info…").Disabled(!open).Clicked() {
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
		ui.Spacer(c)
		ui.Select(c.Key("layout"), &v.layoutName, layoutNames).Label("Layout").Disabled(!open)
		if ui.Button(c.Key("fitpage"), "Fit Page").Disabled(!open || v.mode == fitPage).Clicked() {
			v.mode = fitPage
		}
		if ui.Button(c.Key("fitwidth"), "Fit Width").Disabled(!open || v.mode == fitWidth).Clicked() {
			v.mode = fitWidth
		}
		if ui.Button(c.Key("zoomout"), "−").Label("Zoom out").Width(36).Disabled(cur == nil).Clicked() {
			v.zoom(1/zoomStep, cur)
		}
		if cur != nil && cur.dpi > 0 {
			// 100% is the page at its printed size, on a 96-DIP inch.
			ui.Textf(c, "%.0f%%", cur.scale*float32(cur.dpi)/96*100).MinWidth(48)
		}
		if ui.Button(c.Key("zoomin"), "+").Label("Zoom in").Width(36).Disabled(cur == nil).Clicked() {
			v.zoom(zoomStep, cur)
		}
	}).Label("Viewer")
}

func (v *viewer) shortcuts(c *ui.Context, cur *rendered) {
	if c.Shortcut(ui.Cmd, ui.KeyO) {
		v.chooseFile()
	}
	if v.doc == nil {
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
	case c.Shortcut(0, ui.KeyRight), c.Shortcut(0, ui.KeySpace):
		v.nextSpread()
	case c.Shortcut(0, ui.KeyLeft), c.Shortcut(ui.Shift, ui.KeySpace):
		v.prevSpread()
	case c.Shortcut(0, ui.KeyHome):
		v.goTo(0)
	case c.Shortcut(0, ui.KeyEnd):
		v.goTo(v.doc.PageCount() - 1)
	case c.Shortcut(ui.Cmd, ui.KeyEqual):
		v.zoom(zoomStep, cur)
	case c.Shortcut(ui.Cmd, ui.KeyMinus):
		v.zoom(1/zoomStep, cur)
	case c.Shortcut(ui.Cmd, ui.Key0):
		v.mode = fitPage
	case c.Shortcut(ui.Cmd, ui.Key9):
		v.mode = fitWidth
	}
}
