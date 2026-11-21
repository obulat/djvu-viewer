package main

import (
	"reflect"
	"testing"
)

func TestSpread(t *testing.T) {
	tests := []struct {
		layout  layout
		page, n int
		want    []int
	}{
		{single, 3, 10, []int{3}},
		{twoPages, 0, 10, []int{0, 1}},
		{twoPages, 1, 10, []int{0, 1}},
		{twoPages, 5, 10, []int{4, 5}},
		{twoPages, 8, 9, []int{8}}, // the last page of an odd book alone
		{coverAlone, 0, 10, []int{0}},
		{coverAlone, 1, 10, []int{1, 2}},
		{coverAlone, 2, 10, []int{1, 2}},
		{coverAlone, 9, 10, []int{9}}, // the back cover alone
		{coverAlone, 8, 9, []int{7, 8}},
		{twoPages, 20, 10, []int{8, 9}}, // past the end
		{coverAlone, 0, 0, nil},
	}
	for _, tt := range tests {
		if got := tt.layout.spread(tt.page, tt.n); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s.spread(%d, %d) = %v, want %v", layoutNames[tt.layout], tt.page, tt.n, got, tt.want)
		}
	}
}
