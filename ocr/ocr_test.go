package ocr

import (
	"errors"
	"image"
	"os"
	"reflect"
	"strings"
	"testing"

	djvu "github.com/obulat/go-djvu"
)

func TestTessTag(t *testing.T) {
	for code, want := range map[string]string{
		"rus": "ru", "eng": "en", "tur": "tr", "hye": "hy", "chi_sim": "zh-Hans", "srp_latn": "sr-Latn",
		"aze_cyrl": "az-Cyrl", "jpn_vert": "", "osd": "", "script/Latin": "", "ita_old": "",
	} {
		if got := tessTag(code); got != want {
			t.Errorf("%s: %q, want %q", code, got, want)
		}
	}
	if b := base("ru-RU"); b != "ru" {
		t.Errorf("base ru-RU: %s", b)
	}
	if b := base("zh-Hans"); b != "zh-Hans" {
		t.Errorf("base zh-Hans: %s", b)
	}
	if l := NewLanguage("hy"); l.Name != "Armenian" || l.Native == "" {
		t.Errorf("hy: %+v", l)
	}
}

func TestGuess(t *testing.T) {
	if g := Guess("Увлекательная кибернетика, 1969"); !reflect.DeepEqual(g, []string{"ru", "en"}) && !reflect.DeepEqual(g, []string{"ru"}) {
		t.Errorf("guess %v", g)
	}
	if g := Guess("Akhalts`khayi ew Akhlk`alak`i"); g[0] != "en" {
		t.Errorf("guess %v", g)
	}
}

func TestParseTSV(t *testing.T) {
	tsv := "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext\n" +
		"5\t1\t1\t1\t1\t1\t10\t20\t30\t40\t95\tПамять\n" +
		"5\t1\t1\t1\t1\t2\t50\t20\t10\t40\t90\t\"кавычки\n" +
		"5\t1\t1\t1\t2\t1\t10\t70\t30\t40\t95\tдругая\n" +
		"4\t1\t1\t1\t2\t0\t10\t70\t30\t40\t-1\t\n"
	ws, err := parseTSV([]byte(tsv))
	if err != nil || len(ws) != 3 || ws[1].Text != `"кавычки` || ws[2].Line != 1 || ws[0].Box.Max.X != 40 {
		t.Fatalf("%+v, %v", ws, err)
	}
}

// Each engine reads a page of a real book: most of the words of its text
// layer turn up.
func TestEnginesReadAPage(t *testing.T) {
	path := os.Getenv("DJVU_TEST_FILE")
	if path == "" {
		t.Skip("set DJVU_TEST_FILE")
	}
	d, err := djvu.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	page := 6
	known, _ := d.Words(page)
	if len(known) < 50 {
		t.Skip("the page has too little text")
	}
	info, _ := d.PageInfo(page)
	img, err := d.Render(page, info.Width, info.Height)
	if err != nil {
		t.Fatal(err)
	}
	engines := Engines()
	if len(engines) == 0 {
		t.Skip("no engine")
	}
	for _, e := range engines {
		t.Run(e.Name(), func(t *testing.T) {
			langs, err := e.Languages()
			if err != nil {
				t.Fatal(err)
			}
			if !slicesContainTag(langs, "ru") {
				t.Skipf("%s has no Russian", e.Name())
			}
			words, err := e.Recognize(img, []string{"ru"})
			if errors.Is(err, ErrUnavailable) {
				t.Skip(err)
			}
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, w := range words {
				got[strings.ToLower(strings.Trim(w.Text, ".,;:!?«»()"))] = true
				if !w.Box.In(img.Bounds()) {
					t.Errorf("%q at %v, outside the page", w.Text, w.Box)
				}
			}
			found := 0
			for _, w := range known {
				if got[strings.ToLower(strings.Trim(w.Text, ".,;:!?«»()"))] {
					found++
				}
			}
			t.Logf("%s: %d words, %d of the text layer's %d", e.Name(), len(words), found, len(known))
			if found < len(known)/2 {
				t.Errorf("found %d of %d", found, len(known))
			}
		})
	}
}

func slicesContainTag(ls []Language, tag string) bool {
	for _, l := range ls {
		if l.Tag == tag {
			return true
		}
	}
	return false
}

func TestCache(t *testing.T) {
	c := NewCache(t.TempDir() + "/ocr")
	b, err := c.Load("/a.djvu", 10)
	if err != nil || len(b.Text) != 0 {
		t.Fatalf("%+v, %v", b, err)
	}
	b.Text[3] = &PageText{Engine: "Apple Vision", Languages: []string{"ru"}, Words: []Word{{Text: "память", Box: image.Rect(1, 2, 30, 14), Line: 2}}}
	if err := c.Save(b); err != nil {
		t.Fatal(err)
	}
	again, err := c.Load("/a.djvu", 10)
	if err != nil || !reflect.DeepEqual(again.Text, b.Text) {
		t.Fatalf("%+v, %v", again, err)
	}
	if other, _ := c.Load("/a.djvu", 11); len(other.Text) != 0 {
		t.Fatal("kept another book's text")
	}
}
