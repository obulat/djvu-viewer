package wordlist

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "words.json")
	f := OpenFile(path)
	if all, err := f.All(); err != nil || len(all) != 0 {
		t.Fatalf("a new store has %v, %v", all, err)
	}
	a, err := f.Add(Entry{Word: "память", Sentence: "О большой памяти.", Book: "Luria", Page: 5})
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == "" || a.Saved.IsZero() {
		t.Fatalf("added %+v without an ID or time", a)
	}
	b, err := f.Add(Entry{Word: "kitap"})
	if err != nil {
		t.Fatal(err)
	}

	// Another store on the same file sees them, in order.
	all, err := OpenFile(path).All()
	if err != nil || len(all) != 2 || all[0].Word != "память" || all[1].ID != b.ID {
		t.Fatalf("reopened: %+v, %v", all, err)
	}
	a.Note = "Luria's word"
	if err := f.Update(a); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.Delete(b.ID); err != ErrNotFound {
		t.Fatalf("deleting twice: %v", err)
	}
	all, _ = f.All()
	if len(all) != 1 || all[0].Note != "Luria's word" {
		t.Fatalf("after update and delete: %+v", all)
	}
	// No temporary files left behind.
	files, _ := os.ReadDir(filepath.Dir(path))
	if len(files) != 1 {
		t.Fatalf("files %v", files)
	}

	os.WriteFile(path, []byte(`{"version": 2, "entries": []}`), 0o644)
	if _, err := f.All(); err == nil {
		t.Fatal("read a newer version")
	}
}

func tokens(lines ...string) []Token {
	var ts []Token
	for _, l := range lines {
		ws := strings.Fields(l)
		for i, w := range ws {
			ts = append(ts, Token{Text: w, LineEnd: i == len(ws)-1})
		}
	}
	return ts
}

func TestSentence(t *testing.T) {
	ts := tokens(
		"Эта маленькая книжка имеет длинную историю. В тече-",
		"ние почти тридцати лет автор, т. е. я, мог система-",
		"тически наблюдать человека. Он «запоминал всё!» Потом",
		"пришёл",
	)
	find := func(w string) int {
		for i, t := range ts {
			if t.Text == w {
				return i
			}
		}
		t.Fatalf("no %q", w)
		return 0
	}
	for _, c := range []struct{ word, want string }{
		{"книжка", "Эта маленькая книжка имеет длинную историю."},
		{"лет", "В течение почти тридцати лет автор, т. е. я, мог систематически наблюдать человека."},
		{"Он", "Он «запоминал всё!»"},
		{"пришёл", "Потом пришёл"},
	} {
		i := find(c.word)
		if got := Sentence(ts, i, i); got != c.want {
			t.Errorf("%s: %q, want %q", c.word, got, c.want)
		}
	}
	// A break ends a sentence without a full stop.
	hd := tokens("Лурия", "Замысел", "Эта книжка о памяти.")
	hd[0].Break, hd[1].Break = true, true
	if got := Sentence(hd, 4, 4); got != "Эта книжка о памяти." {
		t.Errorf("after a heading: %q", got)
	}
	// A hyphen before a capital or a digit stays, as does a dash.
	if got := Join(tokens("Нью-", "Йорк, 1941-", "1945 —", "да")); got != "Нью- Йорк, 1941- 1945 — да" {
		t.Errorf("Join: %q", got)
	}
}

func TestCleanWord(t *testing.T) {
	for in, want := range map[string]string{
		"«памяти,»": "памяти", "(what's": "what's", "северо-западный.": "северо-западный", "—": "",
	} {
		if got := CleanWord(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestWriteAnki(t *testing.T) {
	var b bytes.Buffer
	err := WriteAnki(&b, []Entry{
		{Word: "Памяти", Translation: "memory", Sentence: "О большой памяти\tи <прочем>.", Note: "two\nlines", Book: "Luria", Page: 5},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "#separator:tab\n#html:true\n#columns:Word\tTranslation\tSentence\tNote\tSource\n" +
		"Памяти\tmemory\tО большой <b>памяти</b> и &lt;прочем&gt;.\ttwo<br>lines\tLuria, p. 5\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}
