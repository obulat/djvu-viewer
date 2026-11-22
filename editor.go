package main

import (
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"djvu-viewer/godjvu"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// knownFields are the metadata the editor always offers, in this order.
var knownFields = []struct{ key, label string }{
	{"title", "Title"},
	{"author", "Author"},
	{"year", "Year"},
	{"publisher", "Publisher"},
}

// field is a metadata key and value being edited.
type field struct {
	key, value string
	known      bool
}

// entry is a row of the contents being edited: a bookmark, at a depth.
type entry struct {
	title string
	page  float64 // from 1; 0 when url leads off the book
	url   string
	depth int
}

// editorState is the Book Info dialog's.
type editorState struct {
	open    bool
	fields  []field
	entries []entry
	saving  bool
	err     error
}

// startEditing opens the Book Info dialog with the book's metadata and
// contents.
func (v *viewer) startEditing() {
	e := &v.editor
	*e = editorState{open: true}
	meta, err := v.doc.Metadata()
	if err != nil {
		e.err = err
	}
	for _, f := range knownFields {
		e.fields = append(e.fields, field{key: f.key, value: meta[f.key], known: true})
	}
	for _, k := range slices.Sorted(maps.Keys(meta)) {
		if !slices.ContainsFunc(knownFields, func(f struct{ key, label string }) bool { return f.key == k }) {
			e.fields = append(e.fields, field{key: k, value: meta[k]})
		}
	}
	var flat func(bs []*godjvu.Bookmark, depth int)
	flat = func(bs []*godjvu.Bookmark, depth int) {
		for _, b := range bs {
			en := entry{title: b.Title, url: b.URL, depth: depth}
			if p, ok := v.doc.PageOf(b.URL, 0); ok && !strings.HasPrefix(b.URL, "#+") && !strings.HasPrefix(b.URL, "#-") {
				en.page = float64(p + 1)
			}
			e.entries = append(e.entries, en)
			flat(b.Children, depth+1)
		}
	}
	flat(v.outline(), 0)
}

// metadata is the fields as the document keeps them: empty ones left out.
func (e *editorState) metadata() map[string]string {
	m := map[string]string{}
	for _, f := range e.fields {
		k, val := strings.TrimSpace(f.key), strings.TrimSpace(f.value)
		if k != "" && val != "" {
			m[k] = val
		}
	}
	return m
}

// outline is the entries as a tree: each under the last one before it
// that is less deep.
func (e *editorState) outline() []*godjvu.Bookmark {
	var top []*godjvu.Bookmark
	var stack []*godjvu.Bookmark
	for _, en := range e.entries {
		b := &godjvu.Bookmark{Title: strings.TrimSpace(en.title), URL: en.url}
		if en.page >= 1 {
			b.URL = fmt.Sprintf("#%d", int(en.page))
		}
		depth := min(en.depth, len(stack))
		stack = stack[:depth]
		if depth == 0 {
			top = append(top, b)
		} else {
			parent := stack[depth-1]
			parent.Children = append(parent.Children, b)
		}
		stack = append(stack, b)
	}
	return top
}

// fixDepths keeps each entry at most one level deeper than the one before.
func (e *editorState) fixDepths() {
	prev := -1
	for i := range e.entries {
		e.entries[i].depth = max(0, min(e.entries[i].depth, prev+1))
		prev = e.entries[i].depth
	}
}

func (v *viewer) editorDialog(c *ui.Context) {
	e := &v.editor
	if v.doc == nil {
		e.open = false
		return
	}
	t := c.Theme()
	const width = 560
	ui.Modal(c.Key("editor"), &e.open, func() {
		ui.Text(c, "Book Info").Bold().FontSize(16)

		ui.Text(c, "Metadata").Bold()
		ui.Column(c).Gap(6).Width(width).Children(func() {
			for i := range e.fields {
				f := &e.fields[i]
				c := c.Key(i)
				ui.Row(c).Gap(8).Children(func() {
					if f.known {
						label := f.key
						for _, k := range knownFields {
							if k.key == f.key {
								label = k.label
							}
						}
						ui.Text(c, label).Width(110)
					} else {
						ui.TextInput(c.Key("key"), &f.key).Label("Field name").Placeholder("Field").Width(110)
					}
					ui.TextInput(c.Key("value"), &f.value).Label(f.key).Grow(1)
				})
			}
			if ui.Button(c.Key("add-field"), "Add Field").Clicked() {
				e.fields = append(e.fields, field{})
			}
		})

		ui.Text(c, "Contents").Bold()
		ui.Scroll(c).Width(width).MaxHeight(320).Children(func() {
			ui.Column(c).Gap(4).Children(func() {
				if len(e.entries) == 0 {
					ui.Text(c, "No entries.").TextColor(t.TextMuted)
				}
				var moved, removed = -1, -1
				var dir int
				for i := range e.entries {
					en := &e.entries[i]
					c := c.Key(i)
					ui.Row(c).Gap(4).Children(func() {
						ui.Box(c).Width(16 * float32(en.depth)).Shrink(0)
						ui.TextInput(c.Key("title"), &en.title).Label(fmt.Sprintf("Entry %d", i+1)).Grow(1)
						if en.page >= 1 || en.url == "" {
							ui.NumberInput(c.Key("page"), &en.page, 1, float64(v.doc.PageCount()), 1).
								Label(fmt.Sprintf("Page of entry %d", i+1)).Width(96)
						} else {
							ui.Text(c, en.url).TextColor(t.TextMuted).Width(96).SingleLine()
						}
						for _, b := range []struct {
							text, label string
							d           int
							off         bool
						}{
							{"↑", "Move up", -1, i == 0},
							{"↓", "Move down", 1, i == len(e.entries)-1},
							{"←", "Outdent", -2, en.depth == 0},
							{"→", "Indent", 2, i == 0 || en.depth > e.entries[i-1].depth},
						} {
							if ui.Button(c.Key(b.label), b.text).Label(fmt.Sprintf("%s entry %d", b.label, i+1)).
								Width(32).Disabled(b.off || e.saving).Clicked() {
								moved, dir = i, b.d
							}
						}
						if ui.Button(c.Key("remove"), "✕").Label(fmt.Sprintf("Remove entry %d", i+1)).Width(32).Clicked() {
							removed = i
						}
					})
				}
				switch {
				case removed >= 0:
					e.entries = slices.Delete(e.entries, removed, removed+1)
					e.fixDepths()
				case moved >= 0 && (dir == -1 || dir == 1):
					j := moved + dir
					e.entries[moved], e.entries[j] = e.entries[j], e.entries[moved]
					e.fixDepths()
				case moved >= 0:
					e.entries[moved].depth += dir / 2
					e.fixDepths()
				}
			})
		})
		if ui.Button(c.Key("add-entry"), fmt.Sprintf("Add Page %d", v.page+1)).Clicked() {
			depth := 0
			if n := len(e.entries); n > 0 {
				depth = e.entries[n-1].depth
			}
			e.entries = append(e.entries, entry{title: fmt.Sprintf("Page %d", v.page+1), page: float64(v.page + 1), depth: depth})
		}

		switch {
		case e.saving:
			ui.Row(c).Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "Saving…")
			})
		case e.err != nil:
			ui.Text(c, e.err.Error()).TextColor(t.Danger).Width(width)
		}
		ui.Row(c).Gap(8).Justify(ui.End).Width(width).Children(func() {
			if ui.Button(c.Key("cancel"), "Cancel").Disabled(e.saving).Clicked() {
				e.open = false
			}
			if ui.Button(c.Key("save-as"), "Save As…").Disabled(e.saving).Clicked() {
				v.saveBookAs()
			}
			if ui.PrimaryButton(c.Key("save-book"), "Save").Disabled(e.saving).Clicked() {
				v.saveBook(v.path)
			}
		})
	}).Gap(10).Padding(20)
	if !e.open && e.saving {
		e.open = true // until the book is written
	}
}

// saveBook writes the book with the dialog's changes to path, on a
// goroutine, and opens what it wrote.
func (v *viewer) saveBook(path string) {
	e := &v.editor
	meta, outline := e.metadata(), e.outline()
	dj, ok := v.doc.(djvuDocument)
	if !ok {
		e.err = errors.New("only DjVu books can be saved")
		return
	}
	e.saving, e.err = true, nil
	go func() {
		err := dj.WriteFile(path, godjvu.Changes{Outline: &outline, Metadata: &meta})
		v.post(func() {
			e.saving = false
			if err != nil {
				e.err = err
				return
			}
			e.open = false
			v.notice = "Saved " + filepath.Base(path)
			v.reopen(path)
		})
	}()
}

// saveBookAs asks where to write the book with the dialog's changes.
func (v *viewer) saveBookAs() {
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      v.win,
			Title:       "Save Book As",
			DefaultPath: filepath.Base(v.path),
		})
		if err != nil || path == "" {
			return
		}
		v.post(func() { v.saveBook(path) })
	}()
}
