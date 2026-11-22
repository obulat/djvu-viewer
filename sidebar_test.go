package main

import "testing"

func TestWebAddress(t *testing.T) {
	for _, tc := range []struct {
		link, want string
		ok         bool
	}{
		{"http://example.com/a?b=1", "http://example.com/a?b=1", true},
		{"HTTPS://example.com", "https://example.com", true},
		{"mailto:someone@example.com", "mailto:someone@example.com", true},
		{"www.example.com/books", "http://www.example.com/books", true},
		{"file:///Applications/Utilities/Terminal.app", "", false},
		{"smb://server/share", "", false},
		{"x-apple.systempreferences:com.apple.preference", "", false},
		{"javascript:alert(1)", "", false},
		{"http://", "", false},
		{"page12.djvu", "", false},
	} {
		got, ok := webAddress(tc.link)
		if ok != tc.ok || ok && got != tc.want {
			t.Errorf("webAddress(%q) = %q, %v; want %q, %v", tc.link, got, ok, tc.want, tc.ok)
		}
	}
}
