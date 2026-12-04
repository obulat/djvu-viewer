package main

import (
	"errors"
	"fmt"
	"image"
	"slices"
	"strings"

	"github.com/obulat/djvu-viewer/library"
	"github.com/obulat/djvu-viewer/ocr"
	djvu "github.com/obulat/go-djvu"

	"github.com/egoist/mygo/ui"
)

// ocrSide is the longest side, in pixels, pages are recognized at: enough
// for print, without the time of a full 600-dpi scan.
const ocrSide = 3000

// recognizer is the state of recognizing the open book's text.
type recognizer struct {
	// settings are the book's, set says whether the reader chose them.
	settings library.Recognition
	set      bool
	text     *ocr.BookText

	// queue holds the pages to recognize; busy is set while page is.
	queue []int
	busy  bool
	page  int
	// whole counts a run over all pages: done of total. scanning is set
	// while the pages without text are found, before.
	done, total int
	scanning    bool
	stopped     bool
	err         error

	dialog recognizeDialog
}

// recognizeDialog is the Recognize Text dialog's.
type recognizeDialog struct {
	open      bool
	engine    string
	languages []string
	adding    string
	auto      bool
}

// engine returns the engine of the book's settings, or the best there is.
func (v *viewer) engine(name string) (ocr.Engine, error) {
	all := v.engines()
	for _, e := range all {
		if name == "" || e.Name() == name {
			return e, nil
		}
	}
	if len(all) == 0 {
		return nil, ocr.ErrNoEngine
	}
	return all[0], nil
}

// loadRecognition reads the recognized text and settings of t's book.
func (v *viewer) loadRecognition(t *tab, b *library.Book) {
	r := &t.recognizer
	*r = recognizer{}
	if b != nil && b.Recognition != nil {
		r.settings, r.set = *b.Recognition, true
	}
	if v.ocrCache != nil {
		if text, err := v.ocrCache.Load(t.path, t.doc.PageCount()); err == nil {
			r.text = text
		}
	}
	if r.text == nil {
		r.text = &ocr.BookText{Version: 1, Path: t.path, Pages: t.doc.PageCount(), Text: map[int]*ocr.PageText{}}
	}
}

// recognized returns a page's recognized words as page words, nil if none.
func recognized(t *ocr.BookText, page int) []djvu.Word {
	if t == nil {
		return nil
	}
	pt := t.Text[page]
	if pt == nil {
		return nil
	}
	ws := make([]djvu.Word, 0, len(pt.Words))
	for _, w := range pt.Words {
		text := strings.TrimSpace(strings.Map(func(r rune) rune {
			if r < ' ' {
				return -1
			}
			return r
		}, w.Text))
		if text != "" {
			ws = append(ws, djvu.Word{Text: text, Box: w.Box, Line: w.Line})
		}
	}
	return ws
}

// recognize queues pages of the tab shown for recognition with the
// dialog's settings.
func (v *viewer) recognize(pages []int) { v.recognizeIn(v.tab, pages) }

func (v *viewer) recognizeIn(t *tab, pages []int) {
	r := &t.recognizer
	for _, p := range pages {
		if !slices.Contains(r.queue, p) && !(r.busy && r.page == p) {
			r.queue = append(r.queue, p)
		}
	}
	v.recognizeNextIn(t)
}

// recognizeAll queues the pages of the tab shown that have no text, found
// on a goroutine: reading every page's text layer takes a while.
func (v *viewer) recognizeAll() {
	t := v.tab
	r := &t.recognizer
	doc := t.doc
	done := make(map[int]bool, len(r.text.Text))
	for p := range r.text.Text {
		done[p] = true
	}
	r.scanning = true
	go func() {
		var todo []int
		for p := range doc.PageCount() {
			if ws, _ := doc.Words(p); !done[p] && len(ws) == 0 {
				todo = append(todo, p)
			}
		}
		v.post(func() {
			r.scanning = false
			if doc != t.doc {
				return
			}
			r.done, r.total = 0, len(todo)
			if len(todo) == 0 {
				v.notice = "Every page has text already"
			}
			v.recognizeIn(t, todo)
		})
	}()
}

// recognizeNext recognizes the next page of the queue of the tab shown
// on a goroutine, and goes on through the queue in that tab whichever is
// shown.
func (v *viewer) recognizeNext() { v.recognizeNextIn(v.tab) }

func (v *viewer) recognizeNextIn(t *tab) {
	r := &t.recognizer
	if r.busy || len(r.queue) == 0 || t.doc == nil {
		return
	}
	page := r.queue[0]
	r.queue = r.queue[1:]
	r.busy, r.page = true, page
	doc, settings, text := t.doc, r.settings, r.text
	go func() {
		pt, err := recognizePage(doc, page, settings, v)
		v.post(func() {
			r.busy = false
			if doc != t.doc {
				return // a book since replaced
			}
			if err != nil {
				r.err, r.queue = err, nil
				return
			}
			text.Text[page] = pt
			delete(t.words, page)
			if r.total > 0 {
				r.done++
			}
			// Saved now and then in a run over the book, at once
			// otherwise.
			if len(r.queue) == 0 || r.done%10 == 0 {
				v.saveText(text, func(err error) { r.err = err })
			}
			if len(r.queue) == 0 && r.total > 0 {
				v.notice = fmt.Sprintf("Recognized the text of %d pages", r.done)
				r.done, r.total = 0, 0
			}
			v.recognizeNextIn(t)
		})
	}()
}

// recognizePage renders a page at most ocrSide pixels long and recognizes
// it, its words' boxes in the page's pixels.
func recognizePage(doc document, page int, s library.Recognition, v *viewer) (*ocr.PageText, error) {
	e, err := v.engine(s.Engine)
	if err != nil {
		return nil, err
	}
	info, err := doc.PageInfo(page)
	if err != nil {
		return nil, err
	}
	scale := min(1, float64(ocrSide)/float64(max(info.Width, info.Height)))
	w, h := max(1, int(float64(info.Width)*scale)), max(1, int(float64(info.Height)*scale))
	img, err := doc.Render(page, w, h)
	if err != nil {
		return nil, err
	}
	words, err := e.Recognize(img, s.Languages)
	if err != nil && !errors.Is(err, ocr.ErrUnavailable) {
		// Once more: Vision can fail while it readies a language's model.
		words, err = e.Recognize(img, s.Languages)
	}
	if err != nil {
		return nil, err
	}
	sx, sy := float64(info.Width)/float64(w), float64(info.Height)/float64(h)
	for i, wd := range words {
		b := wd.Box
		words[i].Box = image.Rect(int(float64(b.Min.X)*sx), int(float64(b.Min.Y)*sy),
			int(float64(b.Max.X)*sx+0.5), int(float64(b.Max.Y)*sy+0.5)).Intersect(image.Rect(0, 0, info.Width, info.Height))
	}
	return &ocr.PageText{Engine: e.Name(), Languages: s.Languages, Words: words}, nil
}

// autoRecognize queues the pages shown that have no text, when the book
// recognizes pages as they are shown.
func (v *viewer) autoRecognize(pages []int) {
	r := &v.recognizer
	if !r.set || !r.settings.Auto || r.err != nil {
		return
	}
	var todo []int
	for _, p := range pages {
		if r.text.Text[p] == nil && !slices.Contains(r.queue, p) && !(r.busy && r.page == p) && len(v.wordsOf(p)) == 0 {
			todo = append(todo, p)
		}
	}
	if len(todo) > 0 {
		v.recognize(todo)
	}
}

// startRecognizing opens the Recognize Text dialog.
func (v *viewer) startRecognizing() {
	r := &v.recognizer
	d := &r.dialog
	d.open, d.adding = true, ""
	d.engine, d.languages, d.auto = r.settings.Engine, slices.Clone(r.settings.Languages), r.settings.Auto
	if !r.set {
		d.auto = true
		e, err := v.engine("")
		if err == nil {
			d.engine = e.Name()
			langs, _ := e.Languages()
			// The title's scripts tell the likely languages.
			for _, tag := range ocr.Guess(bookTitle(v.path)) {
				if slices.ContainsFunc(langs, func(l ocr.Language) bool { return l.Tag == tag }) {
					d.languages = append(d.languages, tag)
				}
			}
		}
	}
	r.err = nil
}

// applyRecognition keeps the dialog's settings for the book.
func (v *viewer) applyRecognition() {
	r := &v.recognizer
	d := &r.dialog
	r.settings = library.Recognition{Engine: d.engine, Languages: slices.Clone(d.languages), Auto: d.auto}
	r.set = true
	if v.library != nil {
		v.library.SetRecognition(v.path, r.settings)
	}
}

func (v *viewer) recognizeDialog(c *ui.Context) {
	r := &v.recognizer
	d := &r.dialog
	if v.doc == nil {
		d.open = false
		return
	}
	t := c.Theme()
	const width = 440
	ui.Modal(c.Key("recognize"), &d.open, func() {
		ui.Text(c, "Recognize Text").Bold().FontSize(16)
		all := v.engines()
		if len(all) == 0 {
			ui.Text(c, "This system has no text recognition. Install Tesseract (brew install tesseract) for it.").
				TextColor(t.TextMuted).Width(width)
			ui.Row(c).Justify(ui.End).Width(width).Children(func() {
				if ui.Button(c.Key("close"), "Close").Clicked() {
					d.open = false
				}
			})
			return
		}
		ui.Text(c, "Pages without a text layer get one, for selecting, saving words and searching. "+
			"The text stays with this app; the book is not changed.").TextColor(t.TextMuted).Width(width)
		if len(all) > 1 {
			names := make([]string, len(all))
			for i, e := range all {
				names[i] = e.Name()
			}
			if !slices.Contains(names, d.engine) {
				d.engine = names[0]
			}
			ui.Select(c.Key("engine"), &d.engine, names).Label("Engine")
		}
		e, err := v.engine(d.engine)
		var langs []ocr.Language
		if err == nil {
			langs, err = e.Languages()
		}
		name := func(tag string) string {
			for _, l := range langs {
				if l.Tag == tag {
					if l.Native != l.Name {
						return l.Name + " · " + l.Native
					}
					return l.Name
				}
			}
			return ocr.NewLanguage(tag).Name
		}

		ui.Text(c, "Languages, the most likely first").Bold()
		ui.Row(c).Gap(6).Wrap().Width(width).Children(func() {
			if len(d.languages) == 0 {
				ui.Text(c, "None: the engine guesses.").TextColor(t.TextMuted)
			}
			removed := -1
			for i, tag := range d.languages {
				if ui.Button(c.Key(tag), name(tag)+"  ✕").Label("Remove " + name(tag)).Clicked() {
					removed = i
				}
			}
			if removed >= 0 {
				d.languages = slices.Delete(d.languages, removed, removed+1)
			}
		})
		if len(langs) > 0 {
			const prompt = "Add a language…"
			options := []string{prompt}
			byName := map[string]string{}
			for _, l := range langs {
				if !slices.Contains(d.languages, l.Tag) {
					n := name(l.Tag)
					options = append(options, n)
					byName[n] = l.Tag
				}
			}
			if d.adding == "" {
				d.adding = prompt
			}
			if ui.Select(c.Key("add-language"), &d.adding, options).Label("Add language").Changed() {
				if tag, ok := byName[d.adding]; ok {
					d.languages = append(d.languages, tag)
				}
				d.adding = prompt
			}
		}
		ui.Checkbox(c.Key("auto"), &d.auto, "Recognize each page without text as I open it")

		switch {
		case r.scanning:
			ui.Row(c).Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Text(c, "Finding the pages without text…")
			})
		case r.total > 0:
			ui.Row(c).Gap(8).Children(func() {
				ui.Spinner(c)
				ui.Textf(c, "Recognizing page %d of %d…", r.done+1, r.total)
			})
		case r.err != nil:
			ui.Text(c, r.err.Error()).TextColor(t.Danger).Width(width)
		case err != nil:
			ui.Text(c, err.Error()).TextColor(t.Danger).Width(width)
		}
		ui.Row(c).Gap(8).Justify(ui.End).Width(width).Children(func() {
			if r.total > 0 {
				if ui.Button(c.Key("stop"), "Stop").Clicked() {
					r.queue, r.done, r.total = nil, 0, 0
				}
			} else if ui.Button(c.Key("close"), "Close").Clicked() {
				d.open = false
			}
			if ui.Button(c.Key("this-page"), "This Page").Disabled(err != nil).Clicked() {
				v.applyRecognition()
				r.err = nil
				v.recognize(v.spread())
			}
			if ui.PrimaryButton(c.Key("all-pages"), "All Pages").Disabled(err != nil || r.total > 0 || r.scanning).Clicked() {
				v.applyRecognition()
				r.err = nil
				v.recognizeAll()
			}
		})
	}).Gap(10).Padding(20)
}
