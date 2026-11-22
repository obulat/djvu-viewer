// Package ocr recognizes the text of page images with whatever engines the
// system has, in the languages the reader picks. It holds no UI; engines
// for other systems, as Android's ML Kit, implement Engine too.
//
// Languages are BCP 47 tags, as "ru", "tr", "hy" or "zh-Hans", whatever
// codes an engine uses itself, so a book's languages carry over from one
// engine to another.
package ocr

import (
	"errors"
	"image"
	"slices"
	"strings"
	"sync"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// Word is a word recognized in an image, its box in the image's pixels,
// rows from the top.
type Word struct {
	Text string
	Box  image.Rectangle
	// Line numbers the lines in reading order, from 0: words with the same
	// Line are on one line.
	Line int
}

// Language is a language an engine recognizes.
type Language struct {
	// Tag is its BCP 47 tag, as "ru" or "zh-Hans".
	Tag string
	// Name is its name in English, and Native its name in itself.
	Name, Native string
}

// Engine recognizes text.
type Engine interface {
	// Name is the engine's name, as shown to the reader.
	Name() string
	// Languages lists the languages it recognizes, by name.
	Languages() ([]Language, error)
	// Recognize finds the words of img in the given languages, the most
	// likely first; with none, the engine picks, or guesses them where it
	// can.
	Recognize(img image.Image, tags []string) ([]Word, error)
}

// ErrNoEngine is returned where the system has no engine.
var ErrNoEngine = errors.New("ocr: no text recognition on this system")

// ErrUnavailable is returned by an engine that cannot run now, as Vision
// in a sandbox that keeps it from its system services.
var ErrUnavailable = errors.New("ocr: the engine cannot run here")

// engines are the engines the system may have, best first; each file of
// an engine adds itself.
var engines []func() Engine

var (
	found     []Engine
	foundOnce sync.Once
)

// Engines returns the engines the system has, best first: the same ones
// each time, which keep what they learned, as their languages.
func Engines() []Engine {
	foundOnce.Do(func() {
		for _, f := range engines {
			if e := f(); e != nil {
				found = append(found, e)
			}
		}
	})
	return slices.Clone(found)
}

// Named returns the engine called name, or the best there is for "".
func Named(name string) (Engine, error) {
	all := Engines()
	for _, e := range all {
		if name == "" || e.Name() == name {
			return e, nil
		}
	}
	if len(all) == 0 {
		return nil, ErrNoEngine
	}
	return all[0], nil
}

// NewLanguage names the language of tag.
func NewLanguage(tag string) Language {
	t, err := language.Parse(tag)
	if err != nil {
		return Language{Tag: tag, Name: tag, Native: tag}
	}
	l := Language{Tag: t.String(), Name: display.English.Tags().Name(t), Native: display.Self.Name(t)}
	if l.Name == "" {
		l.Name = l.Tag
	}
	if l.Native == "" {
		l.Native = l.Name
	}
	return l
}

// sortLanguages orders languages by their English names.
func sortLanguages(ls []Language) []Language {
	slices.SortFunc(ls, func(a, b Language) int { return strings.Compare(a.Name, b.Name) })
	return slices.CompactFunc(ls, func(a, b Language) bool { return a.Tag == b.Tag })
}

// Guess returns likely languages for text, as a book's title: those of
// its scripts, in order of how much text they write.
func Guess(text string) []string {
	var cyr, lat, arm, geo, grk, han, kana, hang, arab, hebr int
	for _, r := range text {
		switch {
		case r >= 0x0400 && r <= 0x04ff:
			cyr++
		case r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= 0xc0 && r <= 0x24f:
			lat++
		case r >= 0x0530 && r <= 0x058f:
			arm++
		case r >= 0x10a0 && r <= 0x10ff:
			geo++
		case r >= 0x0370 && r <= 0x03ff:
			grk++
		case r >= 0x4e00 && r <= 0x9fff:
			han++
		case r >= 0x3040 && r <= 0x30ff:
			kana++
		case r >= 0xac00 && r <= 0xd7af:
			hang++
		case r >= 0x0600 && r <= 0x06ff:
			arab++
		case r >= 0x0590 && r <= 0x05ff:
			hebr++
		}
	}
	type guess struct {
		tag string
		n   int
	}
	gs := []guess{{"ru", cyr}, {"en", lat}, {"hy", arm}, {"ka", geo}, {"el", grk}, {"zh-Hans", han}, {"ja", kana}, {"ko", hang}, {"ar", arab}, {"he", hebr}}
	slices.SortStableFunc(gs, func(a, b guess) int { return b.n - a.n })
	var out []string
	for _, g := range gs {
		if g.n > 0 {
			out = append(out, g.tag)
		}
	}
	return out
}

// base returns a tag's language with its script where the script tells
// languages apart, as "zh-Hans" or "sr-Latn": what engines' codes are
// matched on.
func base(tag string) string {
	t, err := language.Parse(tag)
	if err != nil {
		return tag
	}
	b, _ := t.Base()
	s, conf := t.Script()
	if conf == language.Exact {
		if r, err := language.Compose(b, s); err == nil {
			return r.String()
		}
	}
	if b.String() == "zh" {
		r, _ := language.Compose(b, s)
		return r.String()
	}
	return b.String()
}
