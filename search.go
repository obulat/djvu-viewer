package main

import (
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/obulat/djvu-viewer/wordlist"
	djvu "github.com/obulat/go-djvu"

	"github.com/egoist/mygo/ui"
)

// hit is a place the search found: words from..to of a page.
type hit struct {
	page, from, to int
	snippet        string
}

// searchState is the search's: the query, and the hits found so far.
type searchState struct {
	query string
	// asked is the query the hits are of.
	asked   string
	hits    []hit
	current int
	// running is set while pages are being searched; gen tells a search's
	// results from those of one started since.
	running bool
	gen     int
	done    int
	// blank counts the pages searched that have no text at all.
	blank int
	focus bool
	// stop, set, ends the search running.
	stop *atomic.Bool
}

// cancel ends the search running, if any.
func (s *searchState) cancel() {
	if s.stop != nil {
		s.stop.Store(true)
	}
	s.running = false
}

// searches counts the searches started, which tell a search's results
// from those of one started since, in any tab.
var searches int

func nextSearch() int {
	searches++
	return searches
}

// fold makes text comparable whatever its case, and ё as е, as Russian
// readers type it.
func fold(s string) string {
	return strings.ReplaceAll(strings.ToLower(s), "ё", "е")
}

// searchWord is a word of a page as searched: a word broken across lines
// with a hyphen is whole again, spanning both.
type searchWord struct {
	text     string
	from, to int
}

func searchWords(ws []djvu.Word) []searchWord {
	var out []searchWord
	for i := 0; i < len(ws); i++ {
		w := searchWord{text: ws[i].Text, from: i, to: i}
		if stem, ok := strings.CutSuffix(w.text, "-"); ok && i+1 < len(ws) && ws[i+1].Line != ws[i].Line {
			next, _ := utf8.DecodeRuneInString(ws[i+1].Text)
			if unicode.IsLower(next) {
				w.text, w.to = stem+ws[i+1].Text, i+1
				i++
			}
		}
		w.text = fold(wordlist.CleanWord(w.text))
		out = append(out, w)
	}
	return out
}

// findIn returns where query is among a page's words: a word holding it,
// or for several words, words ending with the first, then the middle ones,
// then one starting with the last.
func findIn(ws []djvu.Word, query string) [][2]int {
	q := strings.Fields(fold(query))
	for i := range q {
		q[i] = wordlist.CleanWord(q[i])
	}
	if len(q) == 0 || q[0] == "" {
		return nil
	}
	sw := searchWords(ws)
	var found [][2]int
	for i := range sw {
		if i+len(q) > len(sw) {
			break
		}
		ok := true
		for k, part := range q {
			t := sw[i+k].text
			switch {
			case len(q) == 1:
				ok = strings.Contains(t, part)
			case k == 0:
				ok = strings.HasSuffix(t, part)
			case k == len(q)-1:
				ok = strings.HasPrefix(t, part)
			default:
				ok = t == part
			}
			if !ok {
				break
			}
		}
		if ok {
			found = append(found, [2]int{sw[i].from, sw[i+len(q)-1].to})
		}
	}
	return found
}

// snippet is the words around from..to, for the list of hits.
func snippet(ws []djvu.Word, from, to int) string {
	a, b := max(0, from-5), min(len(ws)-1, to+5)
	ts := make([]wordlist.Token, 0, b-a+1)
	for i := a; i <= b; i++ {
		ts = append(ts, wordlist.Token{Text: ws[i].Text, LineEnd: i+1 < len(ws) && ws[i+1].Line != ws[i].Line})
	}
	s := wordlist.Join(ts)
	if a > 0 {
		s = "…" + s
	}
	if b < len(ws)-1 {
		s += "…"
	}
	return s
}

// startSearch searches every page for the query, on a goroutine, handing
// the hits back page by page.
func (v *viewer) startSearch() {
	s := &v.search
	s.cancel()
	s.gen = nextSearch()
	s.asked, s.hits, s.current, s.done, s.blank = s.query, nil, -1, 0, 0
	if strings.TrimSpace(s.query) == "" || !v.hasBook() {
		s.running = false
		return
	}
	if v.ebook != nil {
		// All the text is at hand: found at once.
		s.running = false
		s.hits = searchEbook(v.ebook, s.query)
		s.done = len(v.ebook.Blocks)
		for i, h := range s.hits {
			if h.page >= v.page {
				v.showHit(i)
				break
			}
		}
		return
	}
	s.running = true
	stop := &atomic.Bool{}
	s.stop = stop
	gen, doc, query, from := s.gen, v.doc, s.query, v.page
	// What was recognized, as it is now: the goroutine reads no state.
	ocrText := map[int][]djvu.Word{}
	for p := range v.recognizer.text.Text {
		ocrText[p] = recognized(v.recognizer.text, p)
	}
	go func() {
		n := doc.PageCount()
		var batch []hit
		blank := 0
		flush := func(done int, last bool) {
			hits, nblank := batch, blank
			batch, blank = nil, 0
			v.post(func() {
				if s.gen != gen {
					return
				}
				s.hits = append(s.hits, hits...)
				s.done = done
				s.blank += nblank
				if last {
					s.running = false
				}
				// Show the first hit from the page being read on,
				// unless the tab is no longer shown.
				if s.current < 0 && s == &v.search {
					for i, h := range s.hits {
						if h.page >= from {
							s.current = i
							v.showHit(i)
							break
						}
					}
				}
			})
		}
		for i := range n {
			if stop.Load() {
				return
			}
			ws, err := doc.Words(i)
			if err == nil && len(ws) == 0 {
				ws = ocrText[i]
			}
			if len(ws) == 0 {
				blank++
			}
			if err == nil {
				for _, f := range findIn(ws, query) {
					batch = append(batch, hit{page: i, from: f[0], to: f[1], snippet: snippet(ws, f[0], f[1])})
				}
			}
			if i%25 == 24 || i == n-1 {
				flush(i+1, i == n-1)
			}
		}
		if n == 0 {
			flush(0, true)
		}
	}()
}

// showHit goes to hit i and selects it, so that ⌘C and ⌘S take it.
func (v *viewer) showHit(i int) {
	s := &v.search
	if i < 0 || i >= len(s.hits) {
		return
	}
	s.current = i
	h := s.hits[i]
	v.goTo(h.page)
	if v.ebook == nil {
		v.sel = selection{page: h.page, anchor: h.from, focus: h.to, active: true}
	} else {
		v.pageRune = h.from // the page holding the hit
	}
}

// stepHit goes to the next hit, or the one before.
func (v *viewer) stepHit(d int) {
	s := &v.search
	if len(s.hits) == 0 {
		return
	}
	v.showHit((s.current + d + len(s.hits)) % len(s.hits))
}

// hitRects returns the boxes of the search's hits on page, in DIPs at s
// DIPs per page pixel.
func (v *viewer) hitRects(page int, s float32) []ui.Rect {
	if v.panel != panelSearch {
		return nil
	}
	ws := v.wordsOf(page)
	var rects []ui.Rect
	for _, h := range v.search.hits {
		if h.page != page || h.to >= len(ws) {
			continue
		}
		for _, b := range highlights(ws, h.from, h.to) {
			b = b.Inset(-2)
			rects = append(rects, ui.Rect{X: float32(b.Min.X) * s, Y: float32(b.Min.Y) * s,
				W: float32(b.Dx()) * s, H: float32(b.Dy()) * s})
		}
	}
	return rects
}
