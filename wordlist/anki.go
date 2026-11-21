package wordlist

import (
	"bufio"
	"fmt"
	"html"
	"io"
	"strings"
)

// WriteAnki writes entries as a text file that Anki and AnkiDroid import
// (File › Import): one note per line, with the fields Word, Translation,
// Sentence, Note and Source. The sentence shows the word in bold.
func WriteAnki(w io.Writer, entries []Entry) error {
	bw := bufio.NewWriter(w)
	// Anki reads these headers instead of asking.
	fmt.Fprint(bw, "#separator:tab\n#html:true\n#columns:Word\tTranslation\tSentence\tNote\tSource\n")
	for _, e := range entries {
		source := e.Book
		if e.Page > 0 {
			source = fmt.Sprintf("%s, p. %d", e.Book, e.Page)
		}
		fields := []string{
			field(e.Word),
			field(e.Translation),
			boldWord(field(e.Sentence), field(e.Word)),
			field(e.Note),
			field(source),
		}
		fmt.Fprintln(bw, strings.Join(fields, "\t"))
	}
	return bw.Flush()
}

// field escapes s as HTML on one line: tabs would split fields and
// newlines notes.
func field(s string) string {
	s = html.EscapeString(s)
	s = strings.ReplaceAll(s, "\t", " ")
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "<br>"), "\n", "<br>")
}

// boldWord marks the first occurrence of word in sentence, ignoring case.
func boldWord(sentence, word string) string {
	if word == "" {
		return sentence
	}
	i := strings.Index(strings.ToLower(sentence), strings.ToLower(word))
	// Lowering can change byte lengths; mark only where it found the
	// word's own bytes.
	if i < 0 || i+len(word) > len(sentence) || !strings.EqualFold(sentence[i:i+len(word)], word) {
		return sentence
	}
	return sentence[:i] + "<b>" + sentence[i:i+len(word)] + "</b>" + sentence[i+len(word):]
}
