package epub

import (
	"encoding/xml"
	"path"
	"strconv"
	"strings"
	"unicode"
)

// blockKinds are the elements that make blocks, and what of.
var blockKinds = map[string]Kind{
	"p": Para, "div": Para, "section": Para, "article": Para, "aside": Para,
	"header": Para, "footer": Para, "main": Para, "body": Para, "figure": Para,
	"figcaption": Para, "caption": Para, "dt": Para, "dd": Quote, "td": Para,
	"th": Para, "tr": Para, "address": Para, "center": Para,
	"h1": Heading, "h2": Heading, "h3": Heading, "h4": Heading, "h5": Heading, "h6": Heading,
	"li": Item, "blockquote": Quote, "pre": Pre,
}

// skipped are the elements whose content is not text to read.
var skipped = map[string]bool{"head": true, "script": true, "style": true, "title": true, "svg:title": true}

// style is the inline style of the text being read.
type style struct {
	bold, italic, mono, small bool
	link                      string
}

// reader turns a chapter's elements into blocks.
type reader struct {
	b       *Book
	file    string
	dir     string
	chapter int
	cur     *Block
	kind    []Kind // the block elements open
	level   int    // lists and quotes open
	// headingLevel is the level of the heading open, if one is.
	headingLevel int
	styles       []style
	// space is set when the text read last ended in white space.
	space bool
	pre   int
	skip  int
}

// chapter reads the chapter in file and adds its blocks.
func (b *Book) chapter(file string) {
	data, err := b.file(file)
	if err != nil {
		return
	}
	first := len(b.Blocks)
	b.anchors[file] = first
	r := &reader{b: b, file: file, dir: path.Dir(file), chapter: len(b.Chapters), styles: []style{{}}}
	d := decoder(data)
	// HTML's elements without content, as <br>, written so in a chapter
	// that is not XML; packages' <meta> have content.
	d.AutoClose = xml.HTMLAutoClose
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			r.start(t)
		case xml.EndElement:
			r.end(t.Name.Local)
		case xml.CharData:
			if r.skip == 0 {
				r.text(string(t))
			}
		}
	}
	r.flush()
	b.Chapters = append(b.Chapters, Chapter{File: file, First: first})
	if len(b.Blocks) == first {
		// An empty chapter, as a cover's page: a rule keeps its place.
		b.Blocks = append(b.Blocks, Block{Kind: Rule, Chapter: r.chapter})
	}
}

// resolveLinks turns the links into the book, read as "book:file#id",
// into "#n", once every chapter is read: a link may lead ahead.
func (b *Book) resolveLinks() {
	for i := range b.Blocks {
		for k := range b.Blocks[i].Spans {
			sp := &b.Blocks[i].Spans[k]
			ref, ok := strings.CutPrefix(sp.Link, "book:")
			if !ok {
				continue
			}
			sp.Link = ""
			file, frag, _ := strings.Cut(ref, "#")
			n, found := b.anchors[ref]
			if !found || frag == "" {
				n, found = b.anchors[file]
			}
			if found {
				sp.Link = "#" + strconv.Itoa(n+1)
			}
		}
	}
}

func (r *reader) top() style { return r.styles[len(r.styles)-1] }

func (r *reader) start(t xml.StartElement) {
	name := strings.ToLower(t.Name.Local)
	if r.skip > 0 || skipped[name] {
		r.skip++
		return
	}
	if id := attr(t, "id"); id != "" {
		// The block the element's text goes to: the one being read, or
		// else the next, which is added at the same index.
		r.b.anchors[r.file+"#"+id] = len(r.b.Blocks)
	}
	s := r.top()
	switch name {
	case "b", "strong":
		s.bold = true
	case "i", "em", "cite", "var", "dfn":
		s.italic = true
	case "code", "tt", "kbd", "samp":
		s.mono = true
	case "small", "sup", "sub":
		s.small = true
	case "a":
		if href := attr(t, "href"); href != "" {
			switch {
			case strings.Contains(href, "://") || strings.HasPrefix(href, "mailto:"):
				s.link = href
			case strings.HasPrefix(href, "#"):
				s.link = "book:" + r.file + href
			default:
				file, frag, _ := strings.Cut(href, "#")
				s.link = "book:" + resolve(r.dir, file)
				if frag != "" {
					s.link += "#" + frag
				}
			}
		}
	case "br":
		r.text("\n")
	case "hr":
		r.flush()
		r.b.Blocks = append(r.b.Blocks, Block{Kind: Rule, Chapter: r.chapter})
	case "img", "image":
		src := attr(t, "src")
		if src == "" {
			src = attr(t, "href") // svg's image, xlink:href
		}
		if src != "" {
			r.flush()
			r.b.Blocks = append(r.b.Blocks, Block{Kind: Picture, Image: resolve(r.dir, src), Chapter: r.chapter})
		}
	case "ul", "ol", "blockquote", "dl":
		r.level++
	}
	if k, ok := blockKinds[name]; ok {
		r.flush()
		r.kind = append(r.kind, k)
		if k == Heading {
			r.headingLevel = int(name[1] - '0')
		}
		if k == Pre {
			r.pre++
		}
	}
	r.styles = append(r.styles, s)
}

func (r *reader) end(name string) {
	name = strings.ToLower(name)
	if r.skip > 0 {
		r.skip--
		return
	}
	if _, ok := blockKinds[name]; ok {
		r.flush()
		if len(r.kind) > 0 {
			if r.kind[len(r.kind)-1] == Pre {
				r.pre--
			}
			r.kind = r.kind[:len(r.kind)-1]
		}
	}
	switch name {
	case "ul", "ol", "blockquote", "dl":
		r.level = max(0, r.level-1)
	}
	if len(r.styles) > 1 {
		r.styles = r.styles[:len(r.styles)-1]
	}
}

// text adds text to the block being read, its white space collapsed
// outside pre.
func (r *reader) text(s string) {
	if r.pre == 0 && s != "\n" {
		var b strings.Builder
		for _, c := range s {
			if unicode.IsSpace(c) && c != 0xa0 {
				if !r.space {
					b.WriteByte(' ')
				}
				r.space = true
				continue
			}
			r.space = false
			b.WriteRune(c)
		}
		s = b.String()
		if r.cur == nil || len(r.cur.Spans) == 0 {
			s = strings.TrimLeft(s, " ")
		}
	} else if s == "\n" {
		r.space = true
	}
	if s == "" {
		return
	}
	if r.cur == nil {
		k := Para
		if len(r.kind) > 0 {
			k = r.kind[len(r.kind)-1]
		}
		r.cur = &Block{Kind: k, Chapter: r.chapter}
		switch k {
		case Heading:
			r.cur.Level = r.headingLevel
		case Item, Quote:
			r.cur.Level = max(1, r.level)
		}
	}
	st := r.top()
	sp := Span{Text: s, Bold: st.bold || r.cur.Kind == Heading, Italic: st.italic, Mono: st.mono || r.cur.Kind == Pre, Small: st.small, Link: st.link}
	if n := len(r.cur.Spans); n > 0 {
		last := &r.cur.Spans[n-1]
		if last.Bold == sp.Bold && last.Italic == sp.Italic && last.Mono == sp.Mono && last.Small == sp.Small && last.Link == sp.Link {
			last.Text += s
			return
		}
	}
	r.cur.Spans = append(r.cur.Spans, sp)
}

// flush ends the block being read, keeping it if it has text.
func (r *reader) flush() {
	if r.cur == nil {
		return
	}
	b := r.cur
	r.cur, r.space = nil, false
	if n := len(b.Spans); n > 0 && b.Kind != Pre {
		b.Spans[n-1].Text = strings.TrimRight(b.Spans[n-1].Text, " ")
	}
	if strings.TrimSpace(b.Text()) == "" {
		return
	}
	r.b.Blocks = append(r.b.Blocks, *b)
}

// joinLetters joins the runs of one-letter blocks of a fixed-layout book,
// where words are set a letter at a time, into one block each. Anchors to
// the blocks after them move up as they close.
func (b *Book) joinLetters() {
	one := func(bl *Block) bool {
		return bl.Kind != Picture && bl.Kind != Rule && len([]rune(strings.TrimSpace(bl.Text()))) == 1
	}
	newIndex := make([]int, len(b.Blocks))
	var out []Block
	for i := range b.Blocks {
		bl := b.Blocks[i]
		if n := len(out); n > 0 && one(&bl) && one(&b.Blocks[i-1]) && out[n-1].Chapter == bl.Chapter {
			last := &out[n-1]
			last.Spans = append(last.Spans, bl.Spans...)
			newIndex[i] = n - 1
			continue
		}
		newIndex[i] = len(out)
		out = append(out, bl)
	}
	b.Blocks = out
	for k, i := range b.anchors {
		if i < len(newIndex) {
			b.anchors[k] = newIndex[i]
		}
	}
	for c := range b.Chapters {
		if f := b.Chapters[c].First; f < len(newIndex) {
			b.Chapters[c].First = newIndex[f]
		}
	}
}
