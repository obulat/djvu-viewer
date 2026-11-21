package ocr

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"os/exec"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/language"
)

func init() {
	engines = append(engines, func() Engine {
		path, err := exec.LookPath("tesseract")
		if err != nil {
			for _, p := range []string{"/opt/homebrew/bin/tesseract", "/usr/local/bin/tesseract", "/usr/bin/tesseract"} {
				if _, err := exec.LookPath(p); err == nil {
					path = p
					break
				}
			}
		}
		if path == "" {
			return nil
		}
		return &Tesseract{path: path}
	})
}

// Tesseract runs the tesseract program, where it is installed, with the
// languages it has data for.
type Tesseract struct {
	path  string
	once  sync.Once
	codes map[string]string // tesseract's code by tag
	langs []Language
	err   error
}

func (t *Tesseract) Name() string { return "Tesseract" }

// tessTag maps a tesseract code, as "rus", "chi_sim" or "srp_latn", to a
// tag; "" for data that is no language of its own, as "osd" or
// "script/Latin", vertical writing, or older forms.
func tessTag(code string) string {
	if strings.Contains(code, "/") || strings.HasSuffix(code, "_vert") || strings.HasSuffix(code, "_old") {
		return ""
	}
	switch code {
	case "osd", "equ", "frk":
		return ""
	case "chi_sim":
		return "zh-Hans"
	case "chi_tra":
		return "zh-Hant"
	}
	name, script, _ := strings.Cut(code, "_")
	b, err := language.ParseBase(name)
	if err != nil {
		return ""
	}
	if script == "" {
		return b.String()
	}
	s, err := language.ParseScript(script)
	if err != nil {
		return ""
	}
	t, err := language.Compose(b, s)
	if err != nil {
		return ""
	}
	return t.String()
}

func (t *Tesseract) load() {
	out, err := exec.Command(t.path, "--list-langs").CombinedOutput()
	if err != nil {
		t.err = fmt.Errorf("ocr: tesseract --list-langs: %v: %s", err, out)
		return
	}
	t.codes = map[string]string{}
	for _, line := range strings.Split(string(out), "\n")[1:] {
		code := strings.TrimSpace(line)
		if tag := tessTag(code); tag != "" {
			t.codes[tag] = code
			t.langs = append(t.langs, NewLanguage(tag))
		}
	}
	t.langs = sortLanguages(t.langs)
}

func (t *Tesseract) Languages() ([]Language, error) {
	t.once.Do(t.load)
	return t.langs, t.err
}

func (t *Tesseract) Recognize(img image.Image, tags []string) ([]Word, error) {
	t.once.Do(t.load)
	if t.err != nil {
		return nil, t.err
	}
	var codes []string
	for _, tag := range tags {
		code, ok := t.codes[base(tag)]
		if !ok {
			code, ok = t.codes[tag]
		}
		if ok {
			codes = append(codes, code)
		}
	}
	if len(codes) == 0 {
		codes = []string{"eng"}
	}
	var in bytes.Buffer
	if err := png.Encode(&in, img); err != nil {
		return nil, err
	}
	cmd := exec.Command(t.path, "stdin", "stdout", "-l", strings.Join(codes, "+"), "tsv")
	cmd.Stdin = &in
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("ocr: tesseract: %v: %s", err, stderr.String())
	}
	return parseTSV(out)
}

// parseTSV reads tesseract's tsv output: a row to a word, its block,
// paragraph and line telling its line. Fields are split on tabs alone:
// the words are not quoted, and may start with a quotation mark.
func parseTSV(data []byte) ([]Word, error) {
	var words []Word
	lines := map[[3]string]int{}
	for i, row := range strings.Split(string(data), "\n") {
		rec := strings.Split(strings.TrimRight(row, "\r"), "\t")
		// level page block par line word left top width height conf text
		if i == 0 || len(rec) < 12 || rec[0] != "5" {
			continue
		}
		text := strings.TrimSpace(strings.Join(rec[11:], "\t"))
		if text == "" {
			continue
		}
		var n [4]int
		for k := range n {
			v, err := strconv.Atoi(rec[6+k])
			if err != nil {
				return nil, fmt.Errorf("ocr: tesseract's output, row %d: %w", i+1, err)
			}
			n[k] = v
		}
		key := [3]string{rec[2], rec[3], rec[4]}
		line, ok := lines[key]
		if !ok {
			line = len(lines)
			lines[key] = line
		}
		words = append(words, Word{Text: text, Box: image.Rect(n[0], n[1], n[0]+n[2], n[1]+n[3]), Line: line})
	}
	return words, nil
}
