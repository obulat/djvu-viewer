package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/obulat/djvu-viewer/wordlist"
	djvu "github.com/obulat/go-djvu"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// longPress is how long a finger or a pen holds still on a word to save
// it.
const longPress = 500 * time.Millisecond

// saveForm is the Save Word dialog's: an entry to be, which the reader can
// edit before saving.
type saveForm struct {
	open bool
	wordlist.Entry
}

// wordsPanel is the Words dialog's.
type wordsPanel struct {
	open    bool
	entries []wordlist.Entry
	err     error
}

// tokens returns a page's words as running text, with the line ends. A
// line under half as wide as most and without punctuation at its end, as a
// heading, a signature or a title page's lines, breaks sentences before and
// after it: nothing else would end them. A paragraph's short last line
// ends in a stop, and stays part of its sentence.
func tokens(ws []djvu.Word) []wordlist.Token {
	ts := make([]wordlist.Token, len(ws))
	type line struct{ first, last, width int }
	var lines []line
	for i, w := range ws {
		ts[i] = wordlist.Token{Text: w.Text, LineEnd: i+1 == len(ws) || ws[i+1].Line != w.Line}
		if i == 0 || ws[i-1].Line != w.Line {
			lines = append(lines, line{first: i, last: i})
		}
		l := &lines[len(lines)-1]
		l.last = i
		l.width = ws[i].Box.Max.X - ws[l.first].Box.Min.X
	}
	widths := make([]int, len(lines))
	for i, l := range lines {
		widths[i] = l.width
	}
	slices.Sort(widths)
	if len(widths) < 3 {
		return ts
	}
	median := widths[len(widths)/2]
	for _, l := range lines {
		end := strings.TrimRightFunc(ws[l.last].Text, func(r rune) bool { return strings.ContainsRune(`"'»”’)]`, r) })
		last, _ := utf8.DecodeLastRuneInString(end)
		if 2*l.width < median && !strings.ContainsRune(".!?…,;:-—", last) {
			ts[l.last].Break = true
			if l.first > 0 {
				ts[l.first-1].Break = true
			}
		}
	}
	return ts
}

// pageNumberLine reports whether the words of one line are just a page
// number, as headers and footers print it.
func pageNumberLine(ws []djvu.Word) bool {
	return len(ws) == 1 && strings.IndexFunc(ws[0].Text, func(r rune) bool { return !unicode.IsDigit(r) }) < 0
}

// trimPageNumbers drops a page number on the first or last line of ws.
func trimPageNumbers(ws []djvu.Word) []djvu.Word {
	line := func(at int) (from, to int) {
		from, to = at, at
		for from > 0 && ws[from-1].Line == ws[at].Line {
			from--
		}
		for to+1 < len(ws) && ws[to+1].Line == ws[at].Line {
			to++
		}
		return from, to + 1
	}
	if len(ws) > 0 {
		if f, t := line(0); pageNumberLine(ws[f:t]) {
			ws = ws[t:]
		}
	}
	if len(ws) > 0 {
		if f, t := line(len(ws) - 1); pageNumberLine(ws[f:t]) {
			ws = ws[:f]
		}
	}
	return ws
}

// sentenceAround returns the sentence holding words from..to of page,
// reaching onto the pages before and after it where it runs on.
func (v *viewer) sentenceAround(page, from, to int) string {
	var ts []wordlist.Token
	offset := 0
	if page > 0 {
		prev := tokens(trimPageNumbers(v.wordsOf(page - 1)))
		ts = append(ts, prev...)
		offset = len(prev)
	}
	// Page numbers are left in the page itself, so that from and to still
	// count its words; one in the sentence is rare, and can be edited out.
	ts = append(ts, tokens(v.wordsOf(page))...)
	if page+1 < v.doc.PageCount() {
		ts = append(ts, tokens(trimPageNumbers(v.wordsOf(page+1)))...)
	}
	return wordlist.Sentence(ts, offset+from, offset+to)
}

// bookTitle is the name of the book at path as shown.
func bookTitle(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

// startSaving opens the Save Word dialog for the selection.
func (v *viewer) startSaving() {
	if !v.sel.active || v.store == nil {
		return
	}
	ws := v.wordsOf(v.sel.page)
	from, to := v.sel.span()
	if to >= len(ws) {
		return
	}
	word := wordlist.Join(tokens(ws)[from : to+1])
	// Punctuation alone, as OCR finds in pictures, stays as printed.
	if clean := wordlist.CleanWord(word); clean != "" {
		word = clean
	}
	v.saving = saveForm{open: true, Entry: wordlist.Entry{
		Word:     word,
		Sentence: v.sentenceAround(v.sel.page, from, to),
		Book:     bookTitle(v.path),
		Path:     v.path,
		Page:     v.sel.page + 1,
	}}
}

func (v *viewer) saveDialog(c *ui.Context) {
	f := &v.saving
	if !v.hasBook() {
		f.open = false
		return
	}
	t := c.Theme()
	ui.Modal(c.Key("save-word"), &f.open, func() {
		ui.Text(c, "Save Word").Bold().FontSize(16)
		ui.TextInput(c.Key("word"), &f.Word).Label("Word").Width(420)
		ui.TextArea(c.Key("sentence"), &f.Sentence).Label("Sentence").Width(420).Height(96)
		ui.TextInput(c.Key("translation"), &f.Translation).Label("Translation").Placeholder("Translation (optional)").Width(420)
		ui.TextArea(c.Key("note"), &f.Note).Label("Note").Placeholder("Note (optional)").Width(420).Height(56)
		ui.Textf(c, "%s, page %d", f.Book, f.Page).TextColor(t.TextMuted)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c.Key("cancel"), "Cancel").Clicked() {
				f.open = false
			}
			if ui.PrimaryButton(c.Key("save"), "Save").Disabled(strings.TrimSpace(f.Word) == "").Clicked() {
				v.saveWord(c)
			}
		})
	}).Gap(10).Padding(20)
}

func (v *viewer) saveWord(c *ui.Context) {
	f := &v.saving
	e := f.Entry
	e.Word, e.Translation, e.Note = strings.TrimSpace(e.Word), strings.TrimSpace(e.Translation), strings.TrimSpace(e.Note)
	e.Sentence = strings.Join(strings.Fields(e.Sentence), " ")
	if _, err := v.store.Add(e); err != nil {
		c.Toast("Could not save: " + err.Error())
		return
	}
	f.open = false
	c.Toast(fmt.Sprintf("Saved “%s”", e.Word))
	if v.saved.open {
		v.loadWords()
	}
}

// loadWords reads the saved words for the Words dialog, newest first.
func (v *viewer) loadWords() {
	p := &v.saved
	p.entries, p.err = v.store.All()
	slices.Reverse(p.entries)
}

func (v *viewer) wordsDialog(c *ui.Context) {
	p := &v.saved
	t := c.Theme()
	ui.Modal(c.Key("words-dialog"), &p.open, func() {
		ui.Row(c).Gap(8).Width(520).Children(func() {
			ui.Text(c, "Saved Words").Bold().FontSize(16)
			ui.Spacer(c)
			if ui.Button(c.Key("export"), "Export for Anki…").Disabled(len(p.entries) == 0).Clicked() {
				v.exportWords()
			}
		})
		switch {
		case p.err != nil:
			ui.Text(c, p.err.Error()).TextColor(t.Danger).Width(520)
		case len(p.entries) == 0:
			ui.Text(c, "No words yet. Double-click a word on a page, or select some, and press ⌘S.").
				TextColor(t.TextMuted).Width(520)
		}
		var deleted string
		ui.Scroll(c).Width(520).MaxHeight(480).Children(func() {
			ui.Column(c).Gap(14).Children(func() {
				for _, e := range p.entries {
					c := c.Key(e.ID)
					ui.Column(c).Gap(3).Children(func() {
						ui.Row(c).Gap(8).Children(func() {
							ui.Text(c, e.Word).Bold()
							if e.Translation != "" {
								ui.Text(c, e.Translation).TextColor(t.TextMuted)
							}
							ui.Spacer(c)
							if e.Path == v.path && e.Page > 0 {
								if ui.Button(c.Key("show"), "Show").Label("Show " + e.Word).Clicked() {
									p.open = false
									v.goTo(e.Page - 1)
								}
							}
							if ui.Button(c.Key("delete"), "Delete").Label("Delete " + e.Word).Clicked() {
								deleted = e.ID
							}
						})
						ui.Text(c, e.Sentence).Width(520)
						source := fmt.Sprintf("%s, page %d", e.Book, e.Page)
						if e.Note != "" {
							source = e.Note + " · " + source
						}
						ui.Text(c, source).TextColor(t.TextMuted).FontSize(12).Width(520)
					})
				}
			})
		})
		if deleted != "" {
			if err := v.store.Delete(deleted); err != nil {
				p.err = err
			}
			v.loadWords()
		}
		ui.Row(c).Justify(ui.End).Width(520).Children(func() {
			if ui.Button(c.Key("close"), "Close").Clicked() {
				p.open = false
			}
		})
	}).Gap(12).Padding(20)
}

// exportWords asks where to save the words for Anki, and writes them there.
func (v *viewer) exportWords() {
	entries := slices.Clone(v.saved.entries)
	slices.Reverse(entries) // oldest first, as they were saved
	go func() {
		path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      v.win,
			Title:       "Export for Anki",
			DefaultPath: "Saved words.txt",
		})
		if err != nil || path == "" {
			return
		}
		err = writeAnkiFile(path, entries)
		v.post(func() {
			if err != nil {
				v.saved.err = err
				return
			}
			v.notice = fmt.Sprintf("Exported %d words. In Anki, choose File › Import.", len(entries))
		})
	}()
}

func writeAnkiFile(path string, entries []wordlist.Entry) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := wordlist.WriteAnki(f, entries); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
