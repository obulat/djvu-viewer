package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/obulat/djvu-viewer/booklet"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

var (
	papers     = []booklet.Paper{booklet.A4, booklet.Letter}
	signatures = []struct {
		name  string
		pages int
	}{
		{"Whole book", 0},
		{"16 pages (4 sheets)", 16},
		{"32 pages (8 sheets)", 32},
		{"48 pages (12 sheets)", 48},
	}
)

// bookletState is the booklet dialog's. Like the viewer's, it changes on the
// main thread only.
type bookletState struct {
	open      bool
	paper     string
	signature string

	making      bool
	done, total int
	err         error
}

func (b *bookletState) init() {
	b.paper = papers[0].Name
	b.signature = signatures[0].name
}

func (b *bookletState) options() booklet.Options {
	o := booklet.Options{Paper: papers[0]}
	for _, p := range papers {
		if p.Name == b.paper {
			o.Paper = p
		}
	}
	for _, s := range signatures {
		if s.name == b.signature {
			o.Signature = s.pages
		}
	}
	return o
}

func (v *viewer) bookletDialog(c *ui.Context) {
	b := &v.booklet
	if v.doc == nil {
		b.open = false
		return
	}
	t := c.Theme()
	if ui.Modal(c.Key("booklet-dialog"), &b.open, func() {
		ui.Text(c, "Print as Booklet").Bold().FontSize(16)
		ui.Text(c, "Two pages go on each side of a landscape sheet. Print double-sided, "+
			"flipping on the short edge, then fold the sheets in half.").
			TextColor(t.TextMuted).Width(380)

		ui.Row(c).Gap(8).Children(func() {
			names := make([]string, len(papers))
			for i, p := range papers {
				names[i] = p.Name
			}
			ui.Select(c.Key("paper"), &b.paper, names).Label("Paper").Disabled(b.making)
			sigs := make([]string, len(signatures))
			for i, s := range signatures {
				sigs[i] = s.name
			}
			ui.Select(c.Key("signature"), &b.signature, sigs).Label("Signatures").Disabled(b.making)
		})

		sides := len(booklet.Impose(v.doc.PageCount(), b.options().Signature))
		ui.Textf(c, "%d pages on %d sheets", v.doc.PageCount(), sides/2).TextColor(t.TextMuted)

		switch {
		case b.making:
			ui.Row(c).Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Textf(c, "Preparing side %d of %d…", b.done, b.total)
			})
		case b.err != nil:
			ui.Text(c, b.err.Error()).TextColor(t.Danger).Width(380)
		}

		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c.Key("cancel"), "Cancel").Disabled(b.making).Clicked() {
				b.open = false
			}
			if ui.Button(c.Key("save"), "Save PDF…").Disabled(b.making).Clicked() {
				v.saveBooklet()
			}
			if ui.PrimaryButton(c.Key("print"), "Print…").Disabled(b.making).Clicked() {
				v.printBooklet()
			}
		})
	}).Gap(12).Padding(20).Dismissed() && b.making {
		b.open = true // keep it open until the booklet is made
	}
}

func (v *viewer) bookletName() string {
	return strings.TrimSuffix(filepath.Base(v.path), filepath.Ext(v.path)) + " (booklet).pdf"
}

// saveBooklet asks where to save the booklet and writes it there.
func (v *viewer) saveBooklet() {
	name := v.bookletName()
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      v.win,
			Title:       "Save Booklet",
			DefaultPath: filepath.Join(filepath.Dir(v.path), name),
			Filters:     []mygo.FileFilter{{Name: "PDF", Extensions: []string{"pdf"}}},
		})
		if err != nil || path == "" {
			return
		}
		v.post(func() {
			v.makeBooklet(path, func() {
				v.notice = "Saved " + filepath.Base(path)
				mygo.Shell.ShowItemInFolder(path)
			})
		})
	}()
}

// printBooklet writes the booklet to a temporary file and opens it in the
// system's PDF viewer, Preview on macOS, to print with its print dialog:
// MyGo's native windows have no printing of their own.
func (v *viewer) printBooklet() {
	path := filepath.Join(os.TempDir(), v.bookletName())
	v.makeBooklet(path, func() {
		if err := mygo.Shell.OpenPath(path); err != nil {
			v.booklet.err = err
			v.booklet.open = true
			return
		}
		v.notice = "Opened in Preview: print with ⌘P, Two-Sided, Short-Edge binding"
	})
}

// makeBooklet writes the open book's booklet to path on a goroutine, then
// closes the dialog and calls done on the main thread.
func (v *viewer) makeBooklet(path string, done func()) {
	b := &v.booklet
	b.making, b.done, b.total, b.err = true, 0, 0, nil
	doc, opts := v.doc, b.options()
	go func() {
		err := writeBooklet(path, doc, opts, func(d, t int) {
			v.post(func() { b.done, b.total = d, t })
		})
		v.post(func() {
			b.making = false
			if err != nil {
				b.err = fmt.Errorf("could not make the booklet: %w", err)
				return
			}
			b.open = false
			done()
		})
	}()
}

func writeBooklet(path string, src booklet.Source, opts booklet.Options, progress func(done, total int)) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := booklet.Write(f, src, opts, progress); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}
	return f.Close()
}
