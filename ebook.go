package main

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/obulat/djvu-viewer/epub"
	"github.com/obulat/djvu-viewer/wordlist"
	djvu "github.com/obulat/go-djvu"

	"github.com/egoist/mygo/ui"
)

// The text of reflowed books: a serif that has Cyrillic, at textSize DIPs,
// in a column about textMeasure ems wide, as books set it.
const (
	bookFont    = "Georgia"
	monoFont    = "Menlo"
	textMeasure = 36
	defaultText = 18
)

// picture is a book's picture, decoded for the view.
type picture struct {
	bitmap  *ui.Bitmap
	w, h    int
	loading bool
	err     error
}

// hasBook reports whether the tab shown holds a book, of pages or
// reflowed.
func (v *viewer) hasBook() bool { return v.tab != nil && (v.doc != nil || v.ebook != nil) }

// isEbook reports whether path names a reflowed book.
func isEbook(path string) bool { return strings.EqualFold(pathExt(path), "epub") }

// chapterOf returns the chapter, of the open reflowed book, that block is
// in.
func (v *viewer) chapterOf(block int) int {
	if block < 0 || block >= len(v.ebook.Blocks) {
		return 0
	}
	return v.ebook.Blocks[block].Chapter
}

// goToBlock scrolls the reflowed book to block.
func (v *viewer) goToBlock(block int) {
	b := v.ebook
	block = max(0, min(block, len(b.Blocks)-1))
	v.setPage(block)
	v.pageRune = 0
	v.jump = block
	v.lines.ScrollTo(block, ui.Start)
}

// stepChapter goes to the start of the next chapter, or of the one
// before; back from inside a chapter goes to its start.
func (v *viewer) stepChapter(d int) {
	b := v.ebook
	ch := v.chapterOf(v.page)
	if d < 0 && v.page > b.Chapters[ch].First {
		v.goToBlock(b.Chapters[ch].First)
		return
	}
	if next := ch + d; next >= 0 && next < len(b.Chapters) {
		v.goToBlock(b.Chapters[next].First)
	}
}

// ebookOutline is the book's contents as bookmarks to blocks, "#12" for
// block 12, counted from 1.
func ebookOutline(es []*epub.Entry) []*djvu.Bookmark {
	var out []*djvu.Bookmark
	for _, e := range es {
		out = append(out, &djvu.Bookmark{Title: e.Title, URL: fmt.Sprintf("#%d", e.Block+1), Children: ebookOutline(e.Children)})
	}
	return out
}

// ebookView shows the reflowed book in a column of text, scrolling, and
// follows the block read.
func (v *viewer) ebookView(c *ui.Context) {
	t := c.Theme()
	b := v.ebook
	size := v.textSize
	col := max(200, min(v.viewW-2*pageMargin-24, size*textMeasure))
	hits := v.ebookHits()
	list := ui.List(c.Key("ebook"), &v.lines, len(b.Blocks), func(i int) {
		c := c.Key(i)
		ui.Row(c).Justify(ui.Center).Children(func() {
			ui.Column(c).Width(col).Children(func() {
				v.ebookBlock(c, &b.Blocks[i], col, hits[i])
			})
		})
	}).Grow(1).Background(t.Background).Selectable().Padding(pageMargin*2, pageMargin).Gap(size * 0.7).
		Font(bookFont).FontSize(size).LineHeight(1.45).Label("Book text")
	v.ebookSel = list.SelectedTexts()
	// The block read is the first shown as the reader scrolls, once a
	// jump has come into view: at the end of a book, the block jumped to
	// may show below the first.
	first, last := v.lines.Visible()
	switch {
	case last < first:
	case v.jump >= 0:
		if first <= v.jump && v.jump <= last {
			v.jump, v.firstShown = -1, first
		}
	case first != v.firstShown:
		v.firstShown = first
		v.setPage(first)
		v.pageRune = 0
		c.Invalidate()
	}
}

// ebookBlock shows a block, its search hits, as rune ranges, highlighted.
func (v *viewer) ebookBlock(c *ui.Context, bl *epub.Block, col float32, hits [][2]int) {
	t := c.Theme()
	size := v.textSize
	switch bl.Kind {
	case epub.Rule:
		ui.Row(c).Justify(ui.Center).Padding(size/2, 0).Children(func() {
			ui.Box(c).Size(col/4, 1).Background(t.Border)
		})
		return
	case epub.Picture:
		v.ebookPicture(c, bl.Image, col)
		return
	case epub.Item:
		ui.Row(c).Gap(size/2).Padding(0, 0, 0, size*1.2*float32(bl.Level-1)).Children(func() {
			ui.Text(c, "•").Unselectable()
			ui.RichText(c).Grow(1).Shrink(1).Children(func() { v.ebookSpans(c, bl.Spans, hits) })
		})
		return
	}
	text := ui.RichText(c).Children(func() {
		v.ebookSpans(c, bl.Spans, hits)
	})
	switch bl.Kind {
	case epub.Heading:
		text.FontSize(size * max(1.05, 1.7-0.15*float32(bl.Level-1))).FontWeight(700).LineHeight(1.25)
		if bl.Level <= 2 {
			text.Padding(size, 0, size/3, 0)
		}
	case epub.Quote:
		text.Padding(0, 0, 0, size*1.5*float32(bl.Level)).TextColor(t.TextMuted)
	case epub.Pre:
		text.Font(monoFont).FontSize(size * 0.8).Background(t.Surface).Padding(size / 2)
	}
}

// ebookSpans builds a paragraph's spans, cut where search hits start and
// end, links following their targets.
func (v *viewer) ebookSpans(c *ui.Context, spans []epub.Span, hits [][2]int) {
	t := c.Theme()
	found := ui.RGBA(255, 200, 0, 0.45)
	at := 0
	for k, sp := range spans {
		runes := []rune(sp.Text)
		for _, part := range cut(at, len(runes), hits) {
			s := string(runes[part.from-at : part.to-at])
			el := ui.Text(c.Key(k*1000+part.from-at), s)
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
		at += len(runes)
	}
}

type part struct {
	from, to int
	hit      bool
}

// cut divides the runes from..from+n of a paragraph at the edges of hits.
func cut(from, n int, hits [][2]int) []part {
	to := from + n
	parts := []part{{from, to, false}}
	for _, h := range hits {
		var out []part
		for _, p := range parts {
			lo, hi := max(p.from, h[0]), min(p.to, h[1])
			if p.hit || lo >= hi {
				out = append(out, p)
				continue
			}
			if p.from < lo {
				out = append(out, part{p.from, lo, false})
			}
			out = append(out, part{lo, hi, true})
			if hi < p.to {
				out = append(out, part{hi, p.to, false})
			}
		}
		parts = out
	}
	return parts
}

// followEbook goes where a link of the book leads: a block of it, or a
// web address once the reader agrees.
func (v *viewer) followEbook(link string) {
	if n, ok := v.ebook.BlockOf(link); ok {
		v.goToBlock(n)
		return
	}
	web, ok := webAddress(link)
	if !ok {
		v.notice = "The link is not to a web page, and is not opened: " + link
		return
	}
	v.confirmURL = web
}

// picture returns a picture of the book, decoding it on a goroutine the
// first time.
func (v *viewer) picture(name string) *picture {
	p := v.pictures[name]
	if p == nil {
		p = &picture{loading: true}
		v.pictures[name] = p
		b, pics := v.ebook, v.pictures
		go func() {
			img, err := b.Image(name)
			var bm *ui.Bitmap
			var w, h int
			if err == nil {
				bm, w, h = ui.NewBitmap(img), img.Bounds().Dx(), img.Bounds().Dy()
			}
			v.post(func() {
				q := pics[name]
				q.bitmap, q.w, q.h, q.err, q.loading = bm, w, h, err, false
			})
		}()
	}
	return p
}

// ebookPictureSized shows a picture of the book w×h DIPs.
func (v *viewer) ebookPictureSized(c *ui.Context, name string, w, h float32) {
	p := v.picture(name)
	ui.Row(c).Justify(ui.Center).Height(h).Children(func() {
		box := ui.Box(c).Size(w, h)
		switch {
		case p.loading:
			box.Center().Children(func() { ui.Spinner(c) })
		case p.bitmap != nil:
			box.Draw(func(pt *ui.Painter, r ui.Rect) { pt.Image(p.bitmap, r, ui.FillBox) })
		}
	})
}

// ebookPicture shows a picture of the book at most col wide.
func (v *viewer) ebookPicture(c *ui.Context, name string, col float32) {
	p := v.picture(name)
	switch {
	case p.loading:
		ui.Box(c).Size(col, col*0.6).Center().Children(func() { ui.Spinner(c) })
	case p.err != nil || p.w == 0:
		// A picture the book lacks, or cannot be read, takes no room.
	default:
		// At its size in DIPs, as a browser shows it, but no wider than
		// the column, nor higher than most of the window.
		s := min(1, col/float32(p.w), v.viewH*0.8/float32(p.h))
		w, h := float32(p.w)*s, float32(p.h)*s
		ui.Row(c).Justify(ui.Center).Children(func() {
			ui.Box(c).Size(w, h).Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Image(p.bitmap, r, ui.FillBox)
			})
		})
	}
}

// ebookHits returns the search's hits in the reflowed book by block, as
// rune ranges of its text, when the search panel shows.
func (v *viewer) ebookHits() map[int][][2]int {
	if v.panel != panelSearch {
		return nil
	}
	out := map[int][][2]int{}
	for _, h := range v.search.hits {
		out[h.page] = append(out[h.page], [2]int{h.from, h.to})
	}
	return out
}

// searchEbook finds the query in the reflowed book's blocks, its case and
// ё aside, as hits of rune ranges.
func searchEbook(b *epub.Book, query string) []hit {
	q := []rune(fold(strings.TrimSpace(query)))
	if len(q) == 0 {
		return nil
	}
	var hits []hit
	for i := range b.Blocks {
		text := []rune(b.Blocks[i].Text())
		folded := []rune(fold(string(text)))
		if len(folded) != len(text) {
			folded = text // case folding changed lengths: search as written
		}
		for at := 0; at+len(q) <= len(folded); {
			k := index(folded[at:], q)
			if k < 0 {
				break
			}
			from := at + k
			hits = append(hits, hit{page: i, from: from, to: from + len(q), snippet: around(text, from, from+len(q))})
			at = from + len(q)
		}
	}
	return hits
}

func index(s, sub []rune) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if slices.Equal(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}

// around is the text about runes from..to, for the list of hits.
func around(text []rune, from, to int) string {
	a, b := max(0, from-40), min(len(text), to+40)
	for a > 0 && !unicode.IsSpace(text[a-1]) && from-a < 60 {
		a--
	}
	for b < len(text) && !unicode.IsSpace(text[b]) && b-to < 60 {
		b++
	}
	s := strings.Join(strings.Fields(string(text[a:b])), " ")
	if a > 0 {
		s = "…" + s
	}
	if b < len(text) {
		s += "…"
	}
	return s
}

// saveEbookWord opens Save Word for the text selected in the reflowed
// book, with the sentence about it.
func (v *viewer) saveEbookWord() {
	if v.store == nil || len(v.ebookSel) != 1 {
		return
	}
	s := v.ebookSel[0]
	text := []rune(s.Text)
	// A paragraph cut across pages: its offsets in the whole of it.
	if pc, ok := v.pieceIDs[s.ID]; ok && v.ebookLayout() != ebookScroll {
		text = []rune(v.ebook.Blocks[pc.block].Text())
		s.Start, s.End = s.Start+pc.from, s.End+pc.from
		v.setPage(pc.block)
	}
	if s.Start < 0 || s.End > len(text) || s.Start >= s.End {
		return
	}
	word := strings.TrimSpace(string(text[s.Start:s.End]))
	if clean := wordlist.CleanWord(word); clean != "" {
		word = clean
	}
	block := v.page
	if v.ebookLayout() == ebookScroll {
		for i, bl := range v.ebook.Blocks {
			if bl.Text() == s.Text && absInt(i-v.page) < 400 {
				block = i
				break
			}
		}
	}
	v.saving = saveForm{open: true, Entry: wordlist.Entry{
		Word:     word,
		Sentence: sentenceAt(text, s.Start, s.End),
		Book:     bookTitle(v.path),
		Path:     v.path,
		Page:     block + 1,
	}}
}

// sentenceAt returns the sentence of a paragraph holding runes from..to,
// as wordlist reads sentences.
func sentenceAt(text []rune, from, to int) string {
	var ts []wordlist.Token
	first, last := -1, -1
	at := 0
	for _, w := range strings.Fields(string(text)) {
		n := len([]rune(w))
		start := index(text[at:], []rune(w)) + at
		if start+n > from && first < 0 {
			first = len(ts)
		}
		if start < to {
			last = len(ts)
		}
		ts = append(ts, wordlist.Token{Text: w})
		at = start + n
	}
	if first < 0 || last < first {
		return strings.TrimSpace(string(text))
	}
	return wordlist.Sentence(ts, first, last)
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// ebookShortcuts are the keys of a reflowed book: its text selects and
// copies as text does, ⌘C and ⌘A going to it.
func (v *viewer) ebookShortcuts(c *ui.Context) {
	switch {
	case c.Shortcut(ui.Cmd, ui.KeyF):
		v.panel, v.search.focus = panelSearch, true
	case c.Shortcut(ui.Cmd, ui.KeyG):
		v.stepHit(1)
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyG):
		v.stepHit(-1)
	case c.Shortcut(ui.Cmd, ui.KeyS):
		v.saveEbookWord()
	case c.Shortcut(0, ui.KeyRight), c.Shortcut(0, ui.KeyPageDown), c.Shortcut(0, ui.KeySpace) && v.ebookLayout() != ebookScroll:
		v.turnPage(1)
	case c.Shortcut(0, ui.KeyLeft), c.Shortcut(0, ui.KeyPageUp), c.Shortcut(ui.Shift, ui.KeySpace) && v.ebookLayout() != ebookScroll:
		v.turnPage(-1)
	case c.Shortcut(0, ui.KeyHome):
		v.goTo(0)
	case c.Shortcut(0, ui.KeyEnd):
		v.goTo(len(v.ebook.Blocks) - 1)
	case c.Shortcut(ui.Cmd, ui.KeyEqual):
		v.zoom(zoomStep)
	case c.Shortcut(ui.Cmd, ui.KeyMinus):
		v.zoom(1 / zoomStep)
	case c.Shortcut(ui.Cmd, ui.Key0):
		v.textSize = defaultText
	}
}
