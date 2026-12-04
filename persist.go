package main

import (
	"fmt"
	"maps"
	"sync"
	"time"

	"github.com/obulat/djvu-viewer/ocr"
)

// pageDelay is how long the reader stays on a page before it is written
// down: scrolling through a book crosses many pages a second.
const pageDelay = 500 * time.Millisecond

// saver writes what the viewer keeps to disk off the main thread: the
// pages the books are at, once the reader stops on them, and what was
// recognized of them.
type saver struct {
	mu    sync.Mutex
	pages map[string]int
	// tabs are the paths of the tabs and the one shown, to write down;
	// shownTabs what was last given, to tell a change. No tabs are
	// written down until restored is set, by restoreTabs: those of the
	// last run would be lost.
	tabs      *savedTabs
	shownTabs string
	restored  bool
	timer     *time.Timer
	// texts counts the snapshots of recognized text; saved is the last of
	// each book's written, so that an older one never overwrites it.
	// writing is held through each write of one.
	texts   int
	saved   map[string]int
	writing sync.Mutex
}

// rememberPage writes down that the book at path is at page, soon.
func (v *viewer) rememberPage(path string, page int) {
	if v.library == nil || path == "" {
		return
	}
	s := &v.saver
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.pages == nil {
		s.pages = map[string]int{}
	}
	s.pages[path] = page
	s.later(v)
}

// later writes down what is remembered once pageDelay passes without
// more. s.mu is held.
func (s *saver) later(v *viewer) {
	if s.timer == nil {
		s.timer = time.AfterFunc(pageDelay, v.savePages)
	} else {
		s.timer.Reset(pageDelay)
	}
}

type savedTabs struct {
	paths  []string
	active int
}

// rememberTabs writes down the books open in tabs, if they changed, soon.
func (v *viewer) rememberTabs() {
	if v.library == nil || !v.saver.restored {
		return
	}
	var paths []string
	active := 0
	for _, t := range v.tabs {
		if t.path == "" {
			continue
		}
		if t == v.tab {
			active = len(paths)
		}
		paths = append(paths, t.path)
	}
	key := fmt.Sprint(paths, active)
	s := &v.saver
	s.mu.Lock()
	defer s.mu.Unlock()
	if key == s.shownTabs {
		return
	}
	s.shownTabs = key
	s.tabs = &savedTabs{paths, active}
	s.later(v)
}

// savePages writes down the pages and tabs remembered, from any goroutine.
func (v *viewer) savePages() {
	s := &v.saver
	s.mu.Lock()
	pages, tabs := s.pages, s.tabs
	s.pages, s.tabs = nil, nil
	s.mu.Unlock()
	for path, page := range pages {
		v.library.SetPage(path, page)
	}
	if tabs != nil {
		v.library.SetTabs(tabs.paths, tabs.active)
	}
}

// saveText writes what was recognized of a book, as it is now, on a
// goroutine; done gets the error on the main thread.
func (v *viewer) saveText(text *ocr.BookText, done func(error)) {
	if v.ocrCache == nil {
		return
	}
	snap := *text
	snap.Text = maps.Clone(text.Text)
	s := &v.saver
	s.mu.Lock()
	s.texts++
	n := s.texts
	s.mu.Unlock()
	go func() {
		s.writing.Lock()
		defer s.writing.Unlock()
		if s.saved == nil {
			s.saved = map[string]int{}
		}
		if s.saved[snap.Path] > n {
			return
		}
		s.saved[snap.Path] = n
		if err := v.ocrCache.Save(&snap); err != nil {
			v.post(func() { done(err) })
		}
	}()
}
