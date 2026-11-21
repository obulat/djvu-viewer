// Package booklet lays a book's pages out for printing as a booklet: two pages
// on each side of a landscape sheet, in the order that makes the sheets,
// printed double-sided and folded in half, read in sequence.
package booklet

// Blank is a page position left empty, to fill a signature to a multiple of
// four pages.
const Blank = -1

// Side is one side of a sheet: the pages, counted from 0, on its left and
// right halves, or Blank.
type Side struct{ Left, Right int }

// Impose returns the sides of the sheets for a book of pages pages, in
// printing order: the front of the first sheet, its back, the front of the
// second, and so on.
//
// signature is the number of pages folded together, a multiple of 4; the
// sheets of each signature nest inside each other, and the signatures stack
// one after another. 0 folds the whole book as one signature. Blank pages
// fill the last signature.
func Impose(pages, signature int) []Side {
	if pages <= 0 {
		return nil
	}
	if signature <= 0 {
		signature = roundUp4(pages)
	}
	signature = roundUp4(signature)

	var sides []Side
	for start := 0; start < pages; start += signature {
		size := min(signature, roundUp4(pages-start))
		page := func(i int) int {
			if p := start + i; p < pages {
				return p
			}
			return Blank
		}
		for s := 0; s < size/4; s++ {
			sides = append(sides,
				Side{Left: page(size - 1 - 2*s), Right: page(2 * s)},
				Side{Left: page(2*s + 1), Right: page(size - 2 - 2*s)},
			)
		}
	}
	return sides
}

func roundUp4(n int) int { return (n + 3) / 4 * 4 }
