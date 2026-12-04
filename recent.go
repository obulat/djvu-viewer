package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/obulat/djvu-viewer/library"

	"github.com/egoist/mygo/ui"
)

// recentBooks returns the books opened lately whose files are still there,
// read once until a book is opened.
func (v *viewer) recentBooks() []library.Book {
	if v.library == nil {
		return nil
	}
	if v.recent == nil {
		// With the pages the books were left at, not yet written down.
		v.savePages()
		books, _ := v.library.Recent()
		v.recent = []library.Book{}
		for _, b := range books {
			if _, err := os.Stat(b.Path); err == nil {
				v.recent = append(v.recent, b)
			}
		}
	}
	return v.recent
}

// startScreen is what the window shows without a book: how to open one,
// and the books opened lately.
func (v *viewer) startScreen(c *ui.Context) {
	t := c.Theme()
	books := v.recentBooks()
	ui.Column(c).Grow(1).Center().Padding(24).Gap(16).Children(func() {
		ui.Text(c, "Open a DjVu, PDF or EPUB book with ⌘O, or drop one here.").TextColor(t.TextMuted)
		if len(books) == 0 {
			return
		}
		ui.Column(c).Width(520).Gap(2).Children(func() {
			ui.Text(c, "Recent").Bold().Padding(8)
			var removed string
			for _, b := range books {
				c := c.Key(b.Path)
				row := ui.Row(c).Padding(8).Radius(6).Gap(12).Label(b.Title).Cursor(ui.CursorPointer)
				if row.Hovered() {
					row.Background(t.SurfaceHover)
				}
				if row.Clicked() {
					v.open(b.Path)
				}
				row.ContextMenu(func(m *ui.Menu) {
					if m.Item("Remove from Recent").Chosen() {
						removed = b.Path
					}
				})
				row.Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, b.Title).Bold()
						ui.Text(c, shortDir(filepath.Dir(b.Path))).TextColor(t.TextMuted).FontSize(12)
					})
					if b.Pages > 0 {
						if isEbook(b.Path) {
							// Blocks, not pages: how far through.
							ui.Textf(c, "%d%%", (b.Page+1)*100/max(1, b.Pages)).TextColor(t.TextMuted)
						} else {
							ui.Textf(c, "page %d of %d", b.Page+1, b.Pages).TextColor(t.TextMuted)
						}
					}
				})
			}
			if removed != "" {
				v.library.Remove(removed)
				v.recent = nil
			}
		})
	})
}

// shortDir shows dir with the home folder as ~.
func shortDir(dir string) string {
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(dir, home); ok {
			return "~" + rest
		}
	}
	return dir
}

// editCommand handles the menus' Copy and Select All for the pages' text:
// with a menu bar, ⌘C and ⌘A come as these, not as keys.
func (v *viewer) editCommand(c *ui.Context, ev ui.InputEvent) bool {
	if ev.Kind != ui.InputCommand || v.doc == nil {
		return false
	}
	switch ev.Text {
	case "copy":
		if v.selectedString() == "" {
			return false
		}
		v.copySelection(c)
		return true
	case "selectAll":
		for _, p := range v.spread() {
			if len(v.wordsOf(p)) > 0 {
				v.selectAll(p)
				return true
			}
		}
	}
	return false
}
