package booklet

import (
	"reflect"
	"testing"
)

const b = Blank

func TestImpose(t *testing.T) {
	tests := []struct {
		name             string
		pages, signature int
		want             []Side
	}{
		{"one sheet", 4, 0, []Side{{3, 0}, {1, 2}}},
		{"eight pages", 8, 0, []Side{{7, 0}, {1, 6}, {5, 2}, {3, 4}}},
		{"blanks fill the end", 5, 0, []Side{{b, 0}, {1, b}, {b, 2}, {3, 4}}},
		{"one page", 1, 0, []Side{{b, 0}, {b, b}}},
		{"signatures of four", 8, 4, []Side{{3, 0}, {1, 2}, {7, 4}, {5, 6}}},
		{"short last signature", 10, 8, []Side{{7, 0}, {1, 6}, {5, 2}, {3, 4}, {b, 8}, {9, b}}},
		{"signature rounds up to four", 8, 6, []Side{{7, 0}, {1, 6}, {5, 2}, {3, 4}}},
		{"no pages", 0, 0, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Impose(tt.pages, tt.signature); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Impose(%d, %d) = %v, want %v", tt.pages, tt.signature, got, tt.want)
			}
		})
	}
}

// Every page appears exactly once, whatever the signature.
func TestImposeUsesEveryPageOnce(t *testing.T) {
	for pages := 1; pages <= 40; pages++ {
		for _, sig := range []int{0, 4, 8, 16} {
			seen := map[int]int{}
			for _, s := range Impose(pages, sig) {
				seen[s.Left]++
				seen[s.Right]++
			}
			for p := 0; p < pages; p++ {
				if seen[p] != 1 {
					t.Fatalf("pages %d signature %d: page %d appears %d times", pages, sig, p, seen[p])
				}
			}
		}
	}
}
