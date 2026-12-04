package main

import (
	"fmt"
	"slices"
	"time"
	"unicode/utf16"

	"github.com/obulat/djvu-viewer/epub"

	"github.com/egoist/mygo/ui"
)

// The layouts of reflowed books: pages to turn, one or two side by side,
// or the whole book as one column to scroll.
var ebookLayouts = []string{"Single Page", "Two Pages", "Scroll"}

const (
	ebookSingle = iota
	ebookTwo
	ebookScroll
)

func (v *viewer) ebookLayout() int {
	if i := slices.Index(ebookLayouts, v.ebookLayoutName); i >= 0 {
		return i
	}
	return ebookSingle
}

// blockStyle is how a block is set: its text, and the room around it. The
// view draws blocks with it, and the pages are cut by measuring with it,
// so that what is measured is what shows.
type blockStyle struct {
	font        string
	size        float32
	weight      int
	lineHeight  float32
	muted, pre  bool
	bullet      bool
	top, bottom float32
	left, right float32
}

func (v *viewer) styleOf(bl *epub.Block) blockStyle {
	size := v.textSize
	st := blockStyle{font: bookFont, size: size, weight: 400, lineHeight: 1.45}
	switch bl.Kind {
	case epub.Heading:
		st.size = size * max(1.05, 1.7-0.15*float32(bl.Level-1))
		st.weight, st.lineHeight = 700, 1.25
		if bl.Level <= 2 {
			st.top, st.bottom = size, size/3
		}
	case epub.Item:
		st.bullet = true
		st.left = size*1.2*float32(bl.Level-1) + size*1.5
	case epub.Quote:
		st.left, st.muted = size*1.5*float32(bl.Level), true
	case epub.Pre:
		st.font, st.size, st.pre = monoFont, size*0.8, true
		st.top, st.bottom, st.left, st.right = size/2, size/2, size/2, size/2
	}
	return st
}

// font is the text's font as the layout shapes it.
func (st blockStyle) shapeFont() ui.Font {
	return ui.Font{Family: st.font, Size: st.size, Weight: st.weight, LineHeight: st.lineHeight}
}

// shapeSpans are a block's spans, runes from..to, as the layout shapes them.
func (v *viewer) shapeSpans(spans []epub.Span, from, to int) []ui.Span {
	var out []ui.Span
	at := 0
	for _, sp := range spans {
		runes := []rune(sp.Text)
		lo, hi := max(from-at, 0), min(to-at, len(runes))
		at += len(runes)
		if lo >= hi {
			continue
		}
		s := ui.Span{Text: string(runes[lo:hi]), Italic: sp.Italic}
		if sp.Bold {
			s.Weight = 700
		}
		if sp.Mono {
			s.Font, s.Size = monoFont, v.textSize*0.85
		}
		if sp.Small {
			s.Size = v.textSize * 0.75
		}
		out = append(out, s)
	}
	return out
}

// piece is the part of a block a page holds: runes from..to of its text,
// or all of a picture or rule.
type piece struct {
	block, from, to int
}

// ebookPage is a page of a reflowed book: the pieces of blocks on it.
type ebookPage []piece

// pagination is a reflowed book cut into pages of one size, chapter by
// chapter as they are asked for: a chapter starts a page.
type pagination struct {
	book     *epub.Book
	w, h     float32
	size     float32
	chapters map[int][]ebookPage
	// sizes are the pictures' sizes, read once.
	sizes map[string][2]int
}

// paginate returns the pagination of the reflowed book shown, for pages of
// w×h DIPs, cut anew when they or the text size change.
func (v *viewer) paginate(w, h float32) *pagination {
	p := v.paged
	if p == nil || p.book != v.ebook || p.w != w || p.h != h || p.size != v.textSize {
		sizes := map[string][2]int{}
		if p != nil && p.book == v.ebook {
			sizes = p.sizes
		}
		p = &pagination{book: v.ebook, w: w, h: h, size: v.textSize, chapters: map[int][]ebookPage{}, sizes: sizes}
		v.paged = p
	}
	return p
}

// chapter returns chapter ch's pages, cutting them the first time.
func (v *viewer) chapterPages(p *pagination, ch int) []ebookPage {
	if pages, ok := p.chapters[ch]; ok {
		return pages
	}
	b := p.book
	first := b.Chapters[ch].First
	end := len(b.Blocks)
	if ch+1 < len(b.Chapters) {
		end = b.Chapters[ch+1].First
	}
	gap := v.textSize * 0.7
	var pages []ebookPage
	var page ebookPage
	y := float32(0)
	newPage := func() {
		if len(page) > 0 {
			pages = append(pages, page)
		}
		page, y = nil, 0
	}
	room := func() float32 {
		if len(page) == 0 {
			return p.h
		}
		return p.h - y - gap
	}
	add := func(pc piece, h float32) {
		if len(page) > 0 {
			y += gap
		}
		page = append(page, pc)
		y += h
	}
	for i := first; i < end; i++ {
		bl := &b.Blocks[i]
		switch bl.Kind {
		case epub.Rule:
			if room() < v.textSize {
				newPage()
			}
			add(piece{i, 0, 0}, v.textSize)
			continue
		case epub.Picture:
			_, h := v.pictureSize(p, bl.Image)
			if h == 0 {
				continue
			}
			if h > room() {
				newPage()
			}
			add(piece{i, 0, 0}, h)
			continue
		}
		st := v.styleOf(bl)
		lines := v.measureLines(bl, st, p.w-st.left-st.right)
		if len(lines) == 0 {
			continue
		}
		// A heading keeps with two lines of what follows it.
		if bl.Kind == epub.Heading {
			if need := lines[len(lines)-1].bottom + st.top + st.bottom + gap + 2*v.textSize*1.45; need > room() && len(page) > 0 {
				newPage()
			}
		}
		from := 0
		for from < len(lines) {
			top := lines[from].top
			// As many lines as fit; at least one on an empty page.
			to := from
			for to < len(lines) && lines[to].bottom-top+st.top+st.bottom <= room() {
				to++
			}
			if to == from {
				if len(page) > 0 {
					newPage()
					continue
				}
				to = from + 1
			}
			add(piece{i, lines[from].start, lines[to-1].end}, lines[to-1].bottom-top+st.top+st.bottom)
			if to < len(lines) {
				newPage()
			}
			from = to
		}
	}
	newPage()
	if len(pages) == 0 {
		pages = []ebookPage{{piece{first, 0, 0}}}
	}
	p.chapters[ch] = pages
	return pages
}

// line is a line of a block as laid out: its top and bottom, and the runes
// it holds.
type line struct {
	top, bottom float32
	start, end  int
}

// measureLines lays out a block's text w DIPs wide, and returns its lines.
func (v *viewer) measureLines(bl *epub.Block, st blockStyle, w float32) []line {
	runes := []rune(bl.Text())
	if len(runes) == 0 {
		return nil
	}
	layout := ui.ShapeRichText(v.shapeSpans(bl.Spans, 0, len(runes)), st.shapeFont(), max(w, 40))
	// From UTF-16 offsets, as the layout counts, to runes.
	toRune := make([]int, len(utf16.Encode(runes))+1)
	u := 0
	for i, r := range runes {
		n := utf16.RuneLen(r)
		for k := 0; k < n; k++ {
			toRune[u+k] = i
		}
		u += n
	}
	toRune[u] = len(runes)
	var out []line
	for _, l := range layout.Lines() {
		out = append(out, line{top: l.Rect.Y, bottom: l.Rect.Y + l.Rect.H, start: toRune[min(l.Start, u)], end: toRune[min(l.End, u)]})
	}
	if len(out) > 0 {
		out[len(out)-1].end = len(runes)
	}
	return out
}

// pictureSize is the size a picture shows at on a page: at its size, but
// no wider than the page, nor higher.
func (v *viewer) pictureSize(p *pagination, name string) (float32, float32) {
	sz, ok := p.sizes[name]
	if !ok {
		w, h, err := p.book.ImageSize(name)
		if err != nil {
			w, h = 0, 0
		}
		sz = [2]int{w, h}
		p.sizes[name] = sz
	}
	if sz[0] == 0 || sz[1] == 0 {
		return 0, 0
	}
	s := min(1, p.w/float32(sz[0]), p.h/float32(sz[1]))
	return float32(sz[0]) * s, float32(sz[1]) * s
}

// pageAt is a page of the book: its chapter, and its index there.
type pageAt struct{ chapter, page int }

// pageOfBlock returns the page holding rune at of block.
func (v *viewer) pageOfBlock(p *pagination, block, at int) pageAt {
	ch := v.chapterOf(block)
	pages := v.chapterPages(p, ch)
	for i, pg := range pages {
		for _, pc := range pg {
			if pc.block == block && (at < pc.to || pc.to == pc.from) {
				return pageAt{ch, i}
			}
			if pc.block > block {
				return pageAt{ch, max(0, i-1)}
			}
		}
	}
	return pageAt{ch, len(pages) - 1}
}

// step returns the page d pages after at, as far as the book goes.
func (v *viewer) step(p *pagination, at pageAt, d int) pageAt {
	for ; d > 0; d-- {
		if at.page+1 < len(v.chapterPages(p, at.chapter)) {
			at.page++
		} else if at.chapter+1 < len(p.book.Chapters) {
			at = pageAt{at.chapter + 1, 0}
		}
	}
	for ; d < 0; d++ {
		if at.page > 0 {
			at.page--
		} else if at.chapter > 0 {
			at = pageAt{at.chapter - 1, len(v.chapterPages(p, at.chapter-1)) - 1}
		}
	}
	return at
}

// pageSize is the size of a page of the reflowed book shown, and how many
// pages show side by side.
func (v *viewer) ebookPageSize() (w, h float32, n int) {
	n = 1
	if v.ebookLayout() == ebookTwo {
		n = 2
	}
	room := v.viewW - 2*pageMargin*2 - float32(n-1)*pageMargin*3
	w = max(200, min(room/float32(n), v.textSize*textMeasure))
	h = v.viewH - toolbarRoom - pageMargin*4
	if len(v.tabs) > 1 {
		h -= 36 // the tab bar
	}
	return w, max(h, v.textSize*4), n
}

// spreadAt is the pages shown from at: it alone, or it and the next.
func (v *viewer) spreadAt(p *pagination, at pageAt, n int) []pageAt {
	out := []pageAt{at}
	if n == 2 {
		if next := v.step(p, at, 1); next != at {
			out = append(out, next)
		}
	}
	return out
}

// ebookPagesView shows the pages of the reflowed book read, one or two.
func (v *viewer) ebookPagesView(c *ui.Context) {
	t := c.Theme()
	w, h, n := v.ebookPageSize()
	p := v.paginate(w, h)
	at := v.pageOfBlock(p, v.page, v.pageRune)
	v.ebookAt = at
	hits := v.ebookHits()
	shown := v.spreadAt(p, at, n)
	v.pieceIDs = map[uint64]piece{}
	sheet := ui.Row(c.Key("sheet")).Grow(1).Background(t.Background).Justify(ui.Center).
		AlignItems(ui.Start).Padding(pageMargin*2, pageMargin*2).Gap(pageMargin * 3).
		Selectable().Font(bookFont).FontSize(v.textSize).LineHeight(1.45).Label("Book pages")
	sheet.Children(func() {
		for _, pa := range shown {
			c := c.Key(fmt.Sprintf("page-%d-%d", pa.chapter, pa.page))
			pages := v.chapterPages(p, pa.chapter)
			ui.Column(c).Width(w).Height(h).Gap(v.textSize * 0.7).Clip().
				Label(fmt.Sprintf("Page %d of chapter %d", pa.page+1, pa.chapter+1)).Children(func() {
				for _, pc := range pages[pa.page] {
					v.ebookPiece(c.Key(pc.block), pc, w, hits[pc.block])
				}
			})
		}
	})
	sheet.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputScroll || ev.Mods&ui.Cmd != 0 {
			return false
		}
		v.scrollTurn(ev)
		return true
	})
	v.ebookSel = sheet.SelectedTexts()
	// A click on the page's side, or a swipe, turns it, as books do.
	if sheet.Clicked() {
		if x, _, ok := sheet.PointerPosition(); ok {
			if x < v.viewW/4 {
				v.turnPage(-1)
			} else if x > v.viewW*3/4 {
				v.turnPage(1)
			}
		}
	}
}

// ebookPiece shows a piece of a block on a page.
func (v *viewer) ebookPiece(c *ui.Context, pc piece, w float32, hits [][2]int) {
	t := c.Theme()
	b := v.ebook
	bl := &b.Blocks[pc.block]
	switch bl.Kind {
	case epub.Rule:
		ui.Row(c).Justify(ui.Center).Height(v.textSize).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(w/4, 1).Background(t.Border)
		})
		return
	case epub.Picture:
		pw, ph := v.pictureSize(v.paged, bl.Image)
		v.ebookPictureSized(c, bl.Image, pw, ph)
		return
	}
	st := v.styleOf(bl)
	text := v.ebookText(c, bl, st, pc.from, pc.to, hits)
	v.pieceIDs[text.ID()] = pc
}

// ebookText shows runes from..to of a block, as st sets it.
func (v *viewer) ebookText(c *ui.Context, bl *epub.Block, st blockStyle, from, to int, hits [][2]int) ui.Element {
	t := c.Theme()
	var text ui.Element
	build := func() {
		text = ui.RichText(c).FontSize(st.size).FontWeight(st.weight).LineHeight(st.lineHeight).Font(st.font).
			Grow(1).Shrink(1).Children(func() { v.ebookSpansFrom(c, bl.Spans, from, to, hits) })
		if st.muted {
			text.TextColor(t.TextMuted)
		}
	}
	left := st.left
	if st.bullet {
		left -= v.textSize * 1.5 // the bullet's room, part of left
	}
	box := ui.Row(c).Padding(st.top, st.right, st.bottom, left)
	if st.pre {
		box.Background(t.Surface)
	}
	box.Children(func() {
		if st.bullet {
			ui.Box(c).Width(v.textSize * 1.5).Shrink(0).Children(func() {
				if from == 0 {
					ui.Text(c, "•").Unselectable()
				}
			})
		}
		build()
	})
	return text
}

// ebookSpansFrom builds runes from..to of a paragraph's spans, cut where
// search hits start and end.
func (v *viewer) ebookSpansFrom(c *ui.Context, spans []epub.Span, from, to int, hits [][2]int) {
	t := c.Theme()
	found := ui.RGBA(255, 200, 0, 0.45)
	at := 0
	for k, sp := range spans {
		runes := []rune(sp.Text)
		lo, hi := max(from, at), min(to, at+len(runes))
		if lo < hi {
			for _, part := range cut(lo, hi-lo, hits) {
				el := ui.Text(c.Key(k*100000+part.from), string(runes[part.from-at:part.to-at]))
				if sp.Bold {
					el.FontWeight(700)
				}
				if sp.Italic {
					el.Italic()
				}
				if sp.Mono {
					el.Font(monoFont).FontSize(v.textSize * 0.85)
				}
				if sp.Small {
					el.FontSize(v.textSize * 0.75)
				}
				if part.hit {
					el.Background(found)
				}
				if sp.Link != "" {
					el.TextColor(t.Accent).Underline().Cursor(ui.CursorPointer).Tooltip(sp.Link)
					if el.Clicked() {
						v.followEbook(sp.Link)
					}
				}
			}
		}
		at += len(runes)
	}
}

// turnPage turns d pages, or spreads, on.
func (v *viewer) turnPage(d int) {
	if v.ebookLayout() == ebookScroll || v.paged == nil {
		v.stepChapter(d)
		return
	}
	_, _, n := v.ebookPageSize()
	p := v.paged
	at := v.step(p, v.ebookAt, d*n)
	pages := v.chapterPages(p, at.chapter)
	if len(pages[at.page]) == 0 {
		return
	}
	pc := pages[at.page][0]
	v.setPage(pc.block)
	v.pageRune = pc.from
}

// pageLabel is the toolbar's count of pages: the page shown of the
// chapter's.
func (v *viewer) pageLabel() string {
	if v.paged == nil {
		return ""
	}
	at := v.ebookAt
	n := len(v.chapterPages(v.paged, at.chapter))
	_, _, side := v.ebookPageSize()
	if side == 2 && at.page+1 < n {
		return fmt.Sprintf("%d–%d of %d", at.page+1, at.page+2, n)
	}
	return fmt.Sprintf("%d of %d", at.page+1, n)
}

// A trackpad's swipe turns a page once it has gone swipeTurn DIPs; a
// gesture ends when no scrolling comes for gestureGap.
const (
	swipeTurn  = 60
	gestureGap = 250 * time.Millisecond
)

// swipe is the scrolling of the gesture under way over the pages.
type swipe struct {
	sum    float32
	last   time.Time
	turned bool
}

// scrollTurn turns pages as the reader scrolls over them: a page for each
// notch of a mouse wheel, and one for each swipe of a trackpad, its
// momentum after the fingers leave turning no more.
func (v *viewer) scrollTurn(ev ui.InputEvent) {
	d := ev.DY
	if abs(ev.DX) > abs(ev.DY) {
		d = ev.DX
	}
	s := &v.swipe
	if ev.Time.Sub(s.last) > gestureGap {
		*s = swipe{}
	}
	s.last = ev.Time
	dir := 1
	if d < 0 {
		dir = -1
	}
	switch {
	case d == 0:
	case !ev.Precise:
		v.turnPage(dir)
	case ev.Momentum || s.turned:
	default:
		s.sum += d
		if abs(s.sum) >= swipeTurn {
			v.turnPage(dir)
			s.turned = true
		}
	}
}
