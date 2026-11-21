package wordlist

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Token is a word of running text, as a page's text layer gives it.
type Token struct {
	Text string
	// LineEnd is set for the last word of a line.
	LineEnd bool
	// Break is set where no sentence runs on after the word, whatever its
	// punctuation, as at the end of a heading.
	Break bool
}

// maxSentence bounds how far a sentence reaches either way from the word,
// in tokens: tables and lists can run on without a full stop.
const maxSentence = 80

// Sentence returns the sentence holding tokens from..to, joined as Join
// joins them.
func Sentence(tokens []Token, from, to int) string {
	start := from
	for start > 0 && from-start < maxSentence && !endsSentence(tokens, start-1) {
		start--
	}
	end := to
	for end < len(tokens)-1 && end-to < maxSentence && !endsSentence(tokens, end) {
		end++
	}
	return Join(tokens[start : end+1])
}

// endsSentence reports whether a sentence ends with token i: it ends with
// a full stop, a question or exclamation mark or an ellipsis, maybe in
// quotes or brackets, and the next token starts as sentences do. "т. е."
// or initials ending in a full stop, before a lowercase word, end none.
func endsSentence(tokens []Token, i int) bool {
	if tokens[i].Break {
		return true
	}
	s := strings.TrimRightFunc(tokens[i].Text, func(r rune) bool { return strings.ContainsRune(`"'»”’)]`, r) })
	r, _ := utf8.DecodeLastRuneInString(s)
	if !strings.ContainsRune(".!?…", r) {
		return false
	}
	if i+1 >= len(tokens) {
		return true
	}
	next, _ := utf8.DecodeRuneInString(tokens[i+1].Text)
	return unicode.IsUpper(next) || unicode.IsDigit(next) || strings.ContainsRune(`"«“'—–-(`, next)
}

// Join joins tokens into running text: a space between words, and none
// where a word broken across lines with a hyphen goes on in lower case on
// the next.
func Join(tokens []Token) string {
	var b strings.Builder
	for i, t := range tokens {
		text := t.Text
		if i+1 < len(tokens) && t.LineEnd {
			if stem, ok := strings.CutSuffix(text, "-"); ok && stem != "" {
				next, _ := utf8.DecodeRuneInString(tokens[i+1].Text)
				last, _ := utf8.DecodeLastRuneInString(stem)
				if unicode.IsLower(next) && unicode.IsLetter(last) {
					b.WriteString(stem)
					continue
				}
			}
		}
		b.WriteString(text)
		if i+1 < len(tokens) {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// CleanWord trims the punctuation around a word as printed: quotes,
// brackets, commas and stops, not the hyphens or apostrophes inside it.
func CleanWord(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}
