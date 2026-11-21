package main

// layout is how many pages the window shows side by side.
type layout int

const (
	single layout = iota
	// twoPages pairs pages 1–2, 3–4, …
	twoPages
	// coverAlone shows the cover by itself, then pairs 2–3, 4–5, … as an
	// open book does.
	coverAlone
)

var layoutNames = []string{"Single Page", "Two Pages", "Two Pages, Cover Alone"}

func layoutNamed(name string) layout {
	for i, n := range layoutNames {
		if n == name {
			return layout(i)
		}
	}
	return single
}

// spread returns the pages, counted from 0, shown together with page in a
// book of n pages, in order from left to right.
func (l layout) spread(page, n int) []int {
	if n <= 0 {
		return nil
	}
	page = max(0, min(page, n-1))
	var first int
	switch l {
	case twoPages:
		first = page - page%2
	case coverAlone:
		if page == 0 {
			return []int{0}
		}
		first = page - (page-1)%2
	default:
		return []int{page}
	}
	if first+1 < n {
		return []int{first, first + 1}
	}
	return []int{first}
}
