// Command calibre-meta writes the metadata of a Calibre library's books
// into their DjVu files, as djvused's set-meta keys: BibTeX's where there
// is one. It reads the books as JSON exported from metadata.db, keeps the
// keys a book has that Calibre lacks, and with -n only says what it would do.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"html"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	djvu "github.com/obulat/go-djvu"
)

type book struct {
	UUID        string  `json:"uuid"`
	Title       string  `json:"title"`
	File        string  `json:"file"`
	Authors     string  `json:"authors"`
	Year        string  `json:"year"`
	Publisher   string  `json:"publisher"`
	IDs         string  `json:"ids"`
	Langs       string  `json:"langs"`
	Series      string  `json:"series"`
	SeriesIndex float64 `json:"series_index"`
	Tags        string  `json:"tags"`
	Comments    string  `json:"comments"`
	Illustrator string  `json:"illustrator"`
}

var (
	breaks = regexp.MustCompile(`(?i)<br\s*/?>|</p>|</div>|</li>|</h\d>`)
	tags   = regexp.MustCompile(`<[^>]*>`)
	blank  = regexp.MustCompile(`[ \t\r\f\v]+`)
	lines  = regexp.MustCompile(`\n\s*\n+`)
)

// plain turns Calibre's HTML description into text.
func plain(s string) string {
	s = tags.ReplaceAllString(breaks.ReplaceAllString(s, "\n"), "")
	s = html.UnescapeString(s)
	s = blank.ReplaceAllString(s, " ")
	s = lines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(strings.ReplaceAll(s, " \n", "\n"))
}

func (b book) meta() map[string]string {
	m := map[string]string{
		"title":        b.Title,
		"author":       b.Authors,
		"year":         b.Year,
		"publisher":    b.Publisher,
		"language":     b.Langs,
		"keywords":     b.Tags,
		"abstract":     plain(b.Comments),
		"illustrator":  b.Illustrator,
		"calibre-uuid": b.UUID,
	}
	if b.Series != "" {
		m["series"] = b.Series
		m["number"] = strconv.FormatFloat(b.SeriesIndex, 'f', -1, 64)
	}
	if b.IDs != "" {
		var ids map[string]string
		if err := json.Unmarshal([]byte(b.IDs), &ids); err == nil {
			for k, v := range ids {
				m[k] = v
			}
		}
	}
	maps.DeleteFunc(m, func(_, v string) bool { return strings.TrimSpace(v) == "" })
	return m
}

func main() {
	dry := flag.Bool("n", false, "say what would change, change nothing")
	flag.Parse()
	if flag.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: calibre-meta [-n] books.json library")
		os.Exit(2)
	}
	data, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var books []book
	if err := json.Unmarshal(data, &books); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	var changed, same, failed int
	for _, b := range books {
		path := filepath.Join(flag.Arg(1), b.File)
		err := func() error {
			doc, err := djvu.Open(path)
			if err != nil {
				return err
			}
			defer doc.Close()
			old, err := doc.Metadata()
			if err != nil {
				return err
			}
			m := maps.Clone(old)
			if m == nil {
				m = map[string]string{}
			}
			maps.Copy(m, b.meta())
			if maps.Equal(m, old) {
				same++
				return nil
			}
			var diff []string
			for _, k := range slices.Sorted(maps.Keys(m)) {
				if o, ok := old[k]; !ok {
					diff = append(diff, "+"+k)
				} else if o != m[k] {
					diff = append(diff, "~"+k)
				}
			}
			fmt.Printf("%s\t%s\tkept: %d\n", b.File, strings.Join(diff, " "), len(old))
			changed++
			if *dry {
				return nil
			}
			return doc.WriteFile(path, djvu.Changes{Metadata: &m})
		}()
		if err != nil {
			failed++
			fmt.Printf("FAILED\t%s\t%v\n", b.File, err)
		}
	}
	fmt.Fprintf(os.Stderr, "%d changed, %d already so, %d failed\n", changed, same, failed)
}
