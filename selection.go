package main

import (
	"image"
	"strings"
	"time"

	djvu "github.com/obulat/go-djvu"

	"github.com/egoist/mygo/ui"
)

// selection is a run of a page's words in reading order: from the word
// where the drag began, anchor, to the one under the pointer, focus.
type selection struct {
	page          int
	anchor, focus int
	active        bool
}

// span returns the selected words' first and last index.
func (s selection) span() (from, to int) {
	return min(s.anchor, s.focus), max(s.anchor, s.focus)
}

// press is a press of the pointer on a page, while it lasts.
type press struct {
	page  int
	at    ui.Point // where it began, in DIPs on the page
	since time.Time
	// touch is set for a finger's or a pen's press, which a long press
	// saves the word under; a mouse's or touchpad's selects by dragging
	// and double-clicking, as on the desktop.
	touch   bool
	dragged bool
	// held is set once the press has held still long enough to save the
	// word under it.
	held bool
}

// dragThreshold is how far the pointer moves, in DIPs, before a press
// selects: a click without moving clears the selection instead.
const dragThreshold = 3

// wordsOf returns a page's words, decoding its text the first time.
func (v *viewer) wordsOf(page int) []djvu.Word {
	if ws, ok := v.words[page]; ok {
		return ws
	}
	// A page whose text fails to decode is shown without; its pixels
	// matter more. Without a text layer, it has what was recognized.
	ws, _ := v.doc.Words(page)
	if len(ws) == 0 {
		ws = recognized(v.recognizer.text, page)
	}
	v.words[page] = ws
	return ws
}

// nearestWord returns the index of the word under (x, y), in page pixels,
// or else the nearest, by distance across lines counting more than along
// them.
func nearestWord(ws []djvu.Word, x, y int) int {
	best, bestD := -1, 0
	for i, w := range ws {
		dx := max(w.Box.Min.X-x, 0, x-w.Box.Max.X+1)
		dy := max(w.Box.Min.Y-y, 0, y-w.Box.Max.Y+1)
		if d := 4*dy + dx; best < 0 || d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

// wordAt returns the index of the word under (x, y), or -1.
func wordAt(ws []djvu.Word, x, y int) int {
	for i, w := range ws {
		if image.Pt(x, y).In(w.Box) {
			return i
		}
	}
	return -1
}

// selectedText is the words from..to, a space between words of a line and
// a newline between lines.
func selectedText(ws []djvu.Word, from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		if i > from {
			if ws[i].Line != ws[i-1].Line {
				b.WriteByte('\n')
			} else {
				b.WriteByte(' ')
			}
		}
		b.WriteString(ws[i].Text)
	}
	return b.String()
}

// highlights returns a box for each line of the words from..to, in page
// pixels.
func highlights(ws []djvu.Word, from, to int) []image.Rectangle {
	var boxes []image.Rectangle
	for i := from; i <= to; i++ {
		if i > from && ws[i].Line == ws[i-1].Line {
			boxes[len(boxes)-1] = boxes[len(boxes)-1].Union(ws[i].Box)
			continue
		}
		boxes = append(boxes, ws[i].Box)
	}
	return boxes
}

// selectedString returns the selection's text, "" without one.
func (v *viewer) selectedString() string {
	if !v.sel.active || v.doc == nil {
		return ""
	}
	ws := v.wordsOf(v.sel.page)
	from, to := v.sel.span()
	if to >= len(ws) {
		return ""
	}
	return selectedText(ws, from, to)
}

// selectAll selects every word of page.
func (v *viewer) selectAll(page int) {
	if ws := v.wordsOf(page); len(ws) > 0 {
		v.sel = selection{page: page, anchor: 0, focus: len(ws) - 1, active: true}
	}
}

// copySelection puts the selection's text on the clipboard.
func (v *viewer) copySelection(c *ui.Context) {
	if s := v.selectedString(); s != "" {
		c.WriteClipboard(s)
	}
}

// pagePointer handles the pointer on a page shown as box, at s DIPs per
// page pixel: dragging selects words, a double click selects one, a click
// follows a link or clears the selection. It returns the box of the link
// under the pointer, in DIPs, if any.
func (v *viewer) pagePointer(c *ui.Context, box ui.Element, page int, s float32) *ui.Rect {
	ws := v.wordsOf(page)
	links := v.linksOf(page)
	x, y, over := box.PointerPosition()
	px, py := int(x/s), int(y/s)
	var hover *ui.Rect
	if l, ok := linkAt(links, px, py); over && ok {
		box.Cursor(ui.CursorPointer)
		tip := l.Comment
		if tip == "" {
			tip = l.URL
		}
		box.Tooltip(tip)
		b := l.Box
		hover = &ui.Rect{X: float32(b.Min.X) * s, Y: float32(b.Min.Y) * s, W: float32(b.Dx()) * s, H: float32(b.Dy()) * s}
	} else if over && len(ws) > 0 {
		box.Cursor(ui.CursorText)
	}
	b, pressed := box.PressedButton()
	pressed = pressed && b == 0
	switch {
	case pressed && v.pressing == nil:
		pt, _, _ := box.PressedPointer()
		v.pressing = &press{page: page, at: ui.Point{X: x, Y: y}, since: c.Now(), touch: pt != ui.PointerMouse}
		if v.pressing.touch {
			// A frame then, to see whether the press held still.
			c.After(longPress)
		}
	case pressed && v.pressing.page == page:
		p := v.pressing
		if !p.dragged && !p.held && max(abs(x-p.at.X), abs(y-p.at.Y)) >= dragThreshold {
			p.dragged = true
		}
		if p.touch && !p.dragged && !p.held && c.Now().Sub(p.since) >= longPress {
			p.held = true
			if i := wordAt(ws, int(p.at.X/s), int(p.at.Y/s)); i >= 0 {
				v.sel = selection{page: page, anchor: i, focus: i, active: true}
				v.startSaving()
			}
		}
		if p.dragged && len(ws) > 0 {
			anchor := nearestWord(ws, int(p.at.X/s), int(p.at.Y/s))
			v.sel = selection{page: page, anchor: anchor, focus: nearestWord(ws, px, py), active: true}
		}
	case !pressed && v.pressing != nil && v.pressing.page == page:
		p := v.pressing
		v.pressing = nil
		if !p.dragged && !p.held {
			v.sel = selection{}
			if l, ok := linkAt(links, int(p.at.X/s), int(p.at.Y/s)); ok {
				v.follow(l.URL, page)
			}
		}
	}
	if box.DoubleClicked() {
		if i := wordAt(ws, px, py); i >= 0 {
			v.sel = selection{page: page, anchor: i, focus: i, active: true}
			// The double click comes with the second press: its release
			// must not clear the word as a click does.
			if v.pressing != nil {
				v.pressing.dragged = true
			}
		}
	}
	box.ContextMenu(func(m *ui.Menu) {
		if m.Item("Copy").Shortcut(ui.Cmd, ui.KeyC).Disabled(v.selectedString() == "").Chosen() {
			v.copySelection(c)
		}
		if m.Item("Save Word…").Shortcut(ui.Cmd, ui.KeyS).Disabled(v.selectedString() == "" || v.store == nil).Chosen() {
			v.startSaving()
		}
		m.Separator()
		if m.Item("Recognize Text…").Chosen() {
			v.startRecognizing()
		}
		if m.Item("Select All").Shortcut(ui.Cmd, ui.KeyA).Disabled(len(ws) == 0).Chosen() {
			v.selectAll(page)
		}
	})
	return hover
}

// highlightRects returns the boxes to tint for the selection on page, in
// DIPs, at s DIPs per page pixel.
func (v *viewer) highlightRects(page int, s float32) []ui.Rect {
	if !v.sel.active || v.sel.page != page {
		return nil
	}
	ws := v.wordsOf(page)
	from, to := v.sel.span()
	if to >= len(ws) {
		return nil
	}
	var rects []ui.Rect
	for _, b := range highlights(ws, from, to) {
		b = b.Inset(-2)
		rects = append(rects, ui.Rect{X: float32(b.Min.X) * s, Y: float32(b.Min.Y) * s,
			W: float32(b.Dx()) * s, H: float32(b.Dy()) * s})
	}
	return rects
}

func abs(x float32) float32 {
	if x < 0 {
		return -x
	}
	return x
}
