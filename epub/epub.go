// Package epub reads EPUB books (2 and 3) as the viewer shows them: their
// chapters' text as one run of blocks, paragraphs and headings with their
// bold, italic and links, and pictures; the table of contents; and the
// metadata. It lays nothing out and holds nothing of a platform.
package epub

import (
	"archive/zip"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"path"
	"strings"
	"sync"
)

// Kind is what a block is.
type Kind int

const (
	Para Kind = iota
	Heading
	Item
	Quote
	Pre
	Picture
	Rule
)

// Span is a run of a block's text in one style.
type Span struct {
	Text         string
	Bold, Italic bool
	Mono, Small  bool
	// Link is where the span leads: "#12" for block 12, counted from 1,
	// or a web address.
	Link string
}

// Block is a paragraph, a heading, a list item, a picture, ….
type Block struct {
	Kind Kind
	// Level is a heading's, 1 to 6, or a list item's or quote's depth.
	Level int
	Spans []Span
	// Image is a picture's file in the book.
	Image string
	// Chapter is the index of the chapter, in Book.Chapters, it is of.
	Chapter int
}

// Text returns the block's text.
func (b *Block) Text() string {
	var s strings.Builder
	for _, sp := range b.Spans {
		s.WriteString(sp.Text)
	}
	return s.String()
}

// Chapter is a document of the book's reading order.
type Chapter struct {
	File string
	// First is the index of its first block.
	First int
}

// Entry is an entry of the table of contents, leading to block Block.
type Entry struct {
	Title    string
	Block    int
	Children []*Entry
}

// Book is an EPUB book.
type Book struct {
	Metadata map[string]string
	Chapters []Chapter
	Blocks   []Block
	Contents []*Entry
	// Fixed is set for a book of fixed pages, as picture books are made,
	// its text placed on them: reflowed, it may read oddly.
	Fixed bool

	mu  sync.Mutex
	zip *zip.ReadCloser
	// files are the book's files by name, anchors the blocks of the
	// chapters' ids, "file#id", and of the chapters, "file".
	files   map[string]*zip.File
	anchors map[string]int
}

// maxFile bounds a file read from the book, against archives that would
// unpack to gigabytes.
const maxFile = 64 << 20

// Open reads the book at path: its metadata, contents and the text of all
// its chapters. Pictures are read when asked for.
func Open(p string) (*Book, error) {
	z, err := zip.OpenReader(p)
	if err != nil {
		return nil, fmt.Errorf("epub: %w", err)
	}
	b := &Book{zip: z, files: map[string]*zip.File{}, anchors: map[string]int{}, Metadata: map[string]string{}}
	for _, f := range z.File {
		b.files[f.Name] = f
	}
	if err := b.read(); err != nil {
		z.Close()
		return nil, err
	}
	return b, nil
}

// Close closes the book's file.
func (b *Book) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.zip == nil {
		return nil
	}
	err := b.zip.Close()
	b.zip = nil
	return err
}

func (b *Book) file(name string) ([]byte, error) {
	f := b.files[name]
	if f == nil {
		return nil, fmt.Errorf("epub: no %s in the book", name)
	}
	if f.UncompressedSize64 > maxFile {
		return nil, fmt.Errorf("epub: %s is %d bytes", name, f.UncompressedSize64)
	}
	r, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, maxFile))
}

// decoder reads XML as books write it, XHTML's entities and all.
func decoder(data []byte) *xml.Decoder {
	d := xml.NewDecoder(strings.NewReader(string(data)))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil }
	return d
}

func attr(se xml.StartElement, name string) string {
	for _, a := range se.Attr {
		if a.Name.Local == name {
			return a.Value
		}
	}
	return ""
}

type manifestItem struct{ href, media, props string }

func (b *Book) read() error {
	data, err := b.file("META-INF/container.xml")
	if err != nil {
		return err
	}
	var opf string
	for d := decoder(data); ; {
		tok, err := d.Token()
		if err != nil {
			break
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "rootfile" {
			opf = attr(se, "full-path")
			break
		}
	}
	if opf == "" {
		return errors.New("epub: the container names no package")
	}
	data, err = b.file(opf)
	if err != nil {
		return err
	}
	dir := path.Dir(opf)
	manifest := map[string]manifestItem{}
	var spine []string
	var ncx, nav string
	var field string
	d := decoder(data)
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "item":
				it := manifestItem{href: resolve(dir, attr(t, "href")), media: attr(t, "media-type"), props: attr(t, "properties")}
				manifest[attr(t, "id")] = it
				if strings.Contains(" "+it.props+" ", " nav ") {
					nav = it.href
				}
			case "itemref":
				if attr(t, "linear") != "no" {
					spine = append(spine, attr(t, "idref"))
				}
			case "spine":
				ncx = attr(t, "toc")
			case "meta":
				switch {
				case attr(t, "property") == "rendition:layout":
					field = "layout"
				case attr(t, "name") == "fixed-layout" && attr(t, "content") == "true":
					b.Fixed = true
				}
			case "title", "creator", "language", "publisher", "date", "description", "identifier", "subject", "contributor":
				if t.Name.Space != "" && !strings.Contains(t.Name.Space, "purl.org/dc") {
					break
				}
				field = t.Name.Local
			}
		case xml.CharData:
			switch v := collapse(string(t)); {
			case field == "layout":
				b.Fixed = b.Fixed || v == "pre-paginated"
			case field != "" && v != "":
				b.addMeta(field, v)
			}
		case xml.EndElement:
			field = ""
		}
	}
	for _, id := range spine {
		it, ok := manifest[id]
		if !ok || !strings.Contains(it.media, "html") && it.media != "" {
			continue
		}
		b.chapter(it.href)
	}
	if b.Fixed {
		b.joinLetters()
	}
	b.resolveLinks()
	if len(b.Chapters) == 0 {
		return errors.New("epub: the book has no chapters")
	}
	switch {
	case nav != "":
		b.Contents = b.readNav(nav)
	}
	if len(b.Contents) == 0 && ncx != "" {
		if it, ok := manifest[ncx]; ok {
			b.Contents = b.readNCX(it.href)
		}
	}
	return nil
}

// resolve returns href, relative to dir, as a file of the book.
func resolve(dir, href string) string {
	href, _, _ = strings.Cut(href, "#")
	if href == "" {
		return ""
	}
	href = strings.ReplaceAll(href, "%20", " ")
	return path.Clean(path.Join(dir, href))
}

// target returns the block a link of a file in dir leads to: a chapter, or
// an element of it.
func (b *Book) target(dir, href string) (int, bool) {
	file, frag, _ := strings.Cut(href, "#")
	if file == "" {
		return 0, false
	}
	file = resolve(dir, file)
	if frag != "" {
		if i, ok := b.anchors[file+"#"+frag]; ok {
			return i, true
		}
	}
	i, ok := b.anchors[file]
	return i, ok
}

// readNav reads an EPUB 3 navigation document's table of contents.
func (b *Book) readNav(file string) []*Entry {
	data, err := b.file(file)
	if err != nil {
		return nil
	}
	dir := path.Dir(file)
	var root []*Entry
	stack := []*[]*Entry{&root}
	var cur *Entry
	inTOC, depth := false, 0
	var title strings.Builder
	d := decoder(data)
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "nav":
				if !inTOC && (attr(t, "type") == "toc" || len(root) == 0 && attr(t, "type") == "") {
					inTOC, depth = true, 0
				}
			case "ol":
				if inTOC && cur != nil {
					stack = append(stack, &cur.Children)
				}
				depth++
			case "a", "span":
				if inTOC {
					title.Reset()
					cur = &Entry{Block: -1}
					if i, ok := b.target(dir, attr(t, "href")); ok {
						cur.Block = i
					}
				}
			}
		case xml.CharData:
			if inTOC && cur != nil {
				title.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "a", "span":
				if inTOC && cur != nil && cur.Title == "" {
					cur.Title = collapse(title.String())
					if cur.Title != "" {
						*stack[len(stack)-1] = append(*stack[len(stack)-1], cur)
					}
				}
			case "ol":
				depth--
				if len(stack) > 1 && depth >= 0 {
					stack = stack[:len(stack)-1]
				}
			case "nav":
				if inTOC {
					return prune(root)
				}
			}
		}
	}
	return prune(root)
}

// readNCX reads an EPUB 2 table of contents.
func (b *Book) readNCX(file string) []*Entry {
	data, err := b.file(file)
	if err != nil {
		return nil
	}
	dir := path.Dir(file)
	var root []*Entry
	var stack []*Entry
	inLabel := false
	d := decoder(data)
	for {
		tok, err := d.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "navPoint":
				stack = append(stack, &Entry{Block: -1})
			case "text":
				inLabel = len(stack) > 0
			case "content":
				if len(stack) > 0 {
					if i, ok := b.target(dir, attr(t, "src")); ok {
						stack[len(stack)-1].Block = i
					}
				}
			}
		case xml.CharData:
			if inLabel {
				e := stack[len(stack)-1]
				e.Title += string(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "text":
				inLabel = false
			case "navPoint":
				if len(stack) == 0 {
					break
				}
				e := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				e.Title = collapse(e.Title)
				if len(stack) > 0 {
					p := stack[len(stack)-1]
					p.Children = append(p.Children, e)
				} else {
					root = append(root, e)
				}
			}
		}
	}
	return prune(root)
}

// prune drops entries leading nowhere that have no children, and lets
// those with children lead to their first child's block.
func prune(es []*Entry) []*Entry {
	out := es[:0]
	for _, e := range es {
		e.Children = prune(e.Children)
		if e.Block < 0 && len(e.Children) > 0 {
			e.Block = e.Children[0].Block
		}
		if e.Block >= 0 {
			out = append(out, e)
		}
	}
	return out
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }

// addMeta records a Dublin Core field of the package as the viewer's
// metadata keys, BibTeX's: the creators joined as authors, the subjects as
// keywords, the date as its year; of other fields, the first.
func (b *Book) addMeta(field, v string) {
	switch field {
	case "creator":
		if old := b.Metadata["author"]; old != "" {
			v = old + " and " + v
		}
		b.Metadata["author"] = v
	case "subject":
		if old := b.Metadata["keywords"]; old != "" {
			v = old + ", " + v
		}
		b.Metadata["keywords"] = v
	case "date":
		if _, ok := b.Metadata["year"]; !ok && len(v) >= 4 {
			b.Metadata["year"] = v[:4]
		}
	default:
		if _, ok := b.Metadata[field]; !ok {
			b.Metadata[field] = v
		}
	}
}

// ImageSize returns the size of the picture in the book's file name,
// reading no more of it than its header.
func (b *Book) ImageSize(name string) (int, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	f := b.files[name]
	if f == nil || b.zip == nil {
		return 0, 0, fmt.Errorf("epub: no %s in the book", name)
	}
	r, err := f.Open()
	if err != nil {
		return 0, 0, err
	}
	defer r.Close()
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return 0, 0, fmt.Errorf("epub: %s: %w", name, err)
	}
	return cfg.Width, cfg.Height, nil
}

// Image decodes the picture in the book's file name.
func (b *Book) Image(name string) (image.Image, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.zip == nil {
		return nil, errors.New("epub: book closed")
	}
	data, err := b.file(name)
	if err != nil {
		return nil, err
	}
	cfg, _, err := image.DecodeConfig(strings.NewReader(string(data)))
	if err != nil {
		return nil, fmt.Errorf("epub: %s: %w", name, err)
	}
	if cfg.Width*cfg.Height > 1<<26 {
		return nil, fmt.Errorf("epub: %s is %dx%d pixels", name, cfg.Width, cfg.Height)
	}
	img, _, err := image.Decode(strings.NewReader(string(data)))
	return img, err
}

// BlockOf returns the block a link leads to, as Span.Link has it: "#12"
// for block 12, counted from 1.
func (b *Book) BlockOf(link string) (int, bool) {
	ref, ok := strings.CutPrefix(link, "#")
	if !ok {
		return 0, false
	}
	var n int
	if _, err := fmt.Sscanf(ref, "%d", &n); err != nil || n < 1 || n > len(b.Blocks) {
		return 0, false
	}
	return n - 1, true
}
