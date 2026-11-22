package main

import (
	"fmt"
	"image"
	neturl "net/url"
	"strings"

	"djvu-viewer/godjvu"

	"github.com/egoist/mygo/ui"
)

// panel is what the sidebar shows.
type panel int

const (
	panelNone panel = iota
	panelContents
	panelSearch
)

const sidebarWidth = 300

// contentsState is the table of contents': the document's outline, read
// once, and the tree's state.
type contentsState struct {
	read     bool
	outline  []*godjvu.Bookmark
	tree     ui.OutlineState[*godjvu.Bookmark]
	row      int
	shownRow int
}

// outline returns the open book's table of contents, reading it once.
func (v *viewer) outline() []*godjvu.Bookmark {
	t := &v.contents
	if !t.read && v.hasBook() {
		t.read = true
		if v.ebook != nil {
			t.outline = ebookOutline(v.ebook.Contents)
		} else {
			t.outline, _ = v.doc.Outline()
		}
		t.tree = ui.OutlineState[*godjvu.Bookmark]{}
		t.row, t.shownRow = -1, -1
		t.tree.List.Selected = &t.row
		// Every chapter open, as a book's contents page shows them.
		var open func([]*godjvu.Bookmark)
		open = func(bs []*godjvu.Bookmark) {
			for _, b := range bs {
				if len(b.Children) > 0 {
					t.tree.Open.Add(b)
					open(b.Children)
				}
			}
		}
		open(t.outline)
	}
	return t.outline
}

// togglePanel shows p in the sidebar, or hides the sidebar if it shows p.
func (v *viewer) togglePanel(p panel) {
	if v.panel == p {
		v.panel = panelNone
		return
	}
	v.panel = p
	if p == panelSearch {
		v.search.focus = true
	}
}

func (v *viewer) sidebar(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Width(sidebarWidth).Shrink(0).Background(t.Surface).Padding(8).Gap(8).Children(func() {
		switch v.panel {
		case panelContents:
			v.contentsPanel(c)
		case panelSearch:
			v.searchPanel(c)
		}
	})
}

func (v *viewer) contentsPanel(c *ui.Context) {
	t := c.Theme()
	cs := &v.contents
	outline := v.outline()
	if len(outline) == 0 {
		ui.Text(c, "This book has no table of contents.").TextColor(t.TextMuted).Padding(8)
		return
	}
	ui.Outline(c.Key("contents"), &cs.tree, outline, func(b *godjvu.Bookmark) []*godjvu.Bookmark {
		return b.Children
	}, func(b *godjvu.Bookmark) {
		ui.Row(c).Gap(8).Grow(1).Children(func() {
			ui.Text(c, b.Title).Grow(1).SingleLine()
			if p, ok := v.pageOf(b.URL, v.page); ok && v.ebook == nil {
				ui.Textf(c, "%d", p+1).TextColor(t.TextMuted)
			}
		})
	}).Grow(1).Label("Contents")
	// Choosing an entry, by a click or the keys, goes to it.
	if cs.row != cs.shownRow && cs.row >= 0 && cs.row < cs.tree.Rows() {
		cs.shownRow = cs.row
		v.follow(cs.tree.Item(cs.row).URL, v.page)
	}
}

func (v *viewer) searchPanel(c *ui.Context) {
	t := c.Theme()
	s := &v.search
	field := ui.SearchField(c.Key("search"), &s.query).Label("Search the book")
	if s.focus {
		field.Focus()
		s.focus = false
	}
	if field.Submitted() {
		if s.query == s.asked && len(s.hits) > 0 {
			v.stepHit(1)
		} else {
			v.startSearch()
		}
	}
	switch {
	case s.asked == "":
		ui.Text(c, "Press Return to search the book's text.").TextColor(t.TextMuted).FontSize(12)
		return
	case s.running:
		ui.Row(c).Gap(8).Children(func() {
			ui.Spinner(c)
			ui.Textf(c, "%d found, %d of %d pages…", len(s.hits), s.done, v.pageCount()).TextColor(t.TextMuted).FontSize(12)
		})
	case len(s.hits) == 0:
		ui.Text(c, "Not found.").TextColor(t.TextMuted).FontSize(12)
	default:
		ui.Textf(c, "%d found · ⌘G next, ⇧⌘G previous", len(s.hits)).TextColor(t.TextMuted).FontSize(12)
	}
	if !s.running && s.blank > 0 {
		ui.Textf(c, "%d of %d pages have no text to search yet.", s.blank, v.pageCount()).
			TextColor(t.TextMuted).FontSize(12)
		if ui.Button(c.Key("recognize"), "Recognize Text…").Clicked() {
			v.startRecognizing()
		}
	}
	ui.Scroll(c).Grow(1).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			for i, h := range s.hits {
				c := c.Key(i)
				row := ui.Column(c).Padding(6).Radius(6).Gap(2).Cursor(ui.CursorPointer).
					Label(fmt.Sprintf("Page %d: %s", h.page+1, h.snippet))
				switch {
				case i == s.current:
					row.Background(t.Selection)
				case row.Hovered():
					row.Background(t.SurfaceHover)
				}
				if row.Clicked() {
					v.showHit(i)
				}
				row.Children(func() {
					ui.Textf(c, "Page %d", h.page+1).FontSize(12).TextColor(t.TextMuted)
					ui.Text(c, h.snippet).FontSize(13)
				})
			}
		})
	})
}

// pageOf returns the page, or block of a reflowed book, a link leads to
// from page.
func (v *viewer) pageOf(url string, page int) (int, bool) {
	if v.ebook != nil {
		return v.ebook.BlockOf(url)
	}
	return v.doc.PageOf(url, page)
}

// linksOf returns a page's links, reading its annotations once.
func (v *viewer) linksOf(page int) []godjvu.Link {
	if ls, ok := v.links[page]; ok {
		return ls
	}
	ls, _ := v.doc.Links(page)
	v.links[page] = ls
	return ls
}

// linkAt returns the link under (x, y), in page pixels, if any: the last,
// as it is drawn on top.
func linkAt(ls []godjvu.Link, x, y int) (godjvu.Link, bool) {
	for i := len(ls) - 1; i >= 0; i-- {
		if ls[i].Contains(image.Pt(x, y)) {
			return ls[i], true
		}
	}
	return godjvu.Link{}, false
}

// follow goes where url leads from page: a page of the book at once, a
// web address once the reader agrees, since scans carry advertisements
// that cover whole pages.
func (v *viewer) follow(url string, page int) {
	if p, ok := v.pageOf(url, page); ok {
		v.goTo(p)
		return
	}
	if strings.HasPrefix(url, "#") || url == "" {
		v.notice = "The link leads to no page of this book: " + url
		return
	}
	web, ok := webAddress(url)
	if !ok {
		v.notice = "The link is not to a web page, and is not opened: " + url
		return
	}
	v.confirmURL = web
}

// webAddress returns link as an address for the browser, and whether it is
// one: http, https or mailto, or a bare host as "www.example.com". Other
// schemes, as file: or an app's own, could open what a book should not.
func webAddress(link string) (string, bool) {
	u, err := neturl.Parse(strings.TrimSpace(link))
	if err != nil {
		return "", false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https":
		return u.String(), u.Host != ""
	case "mailto":
		return u.String(), u.Opaque != ""
	case "":
		if strings.HasPrefix(strings.ToLower(u.Path), "www.") {
			return "http://" + u.String(), true
		}
	}
	return "", false
}

// linkDialog asks before opening a web address in the browser.
func (v *viewer) linkDialog(c *ui.Context) {
	open := v.confirmURL != ""
	ui.Modal(c.Key("link-dialog"), &open, func() {
		ui.Text(c, "Open Link?").Bold().FontSize(16)
		ui.Text(c, v.confirmURL).Width(380)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c.Key("cancel"), "Cancel").Clicked() {
				open = false
			}
			if ui.PrimaryButton(c.Key("open-link"), "Open in Browser").Clicked() {
				c.OpenURL(v.confirmURL)
				open = false
			}
		})
	}).Gap(12).Padding(20)
	if !open {
		v.confirmURL = ""
	}
}

// pageCount is the open book's number of pages, or of a reflowed book's
// blocks.
func (v *viewer) pageCount() int {
	if v.ebook != nil {
		return len(v.ebook.Blocks)
	}
	if v.doc != nil {
		return v.doc.PageCount()
	}
	return 0
}
