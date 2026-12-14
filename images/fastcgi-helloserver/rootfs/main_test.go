package main

import (
	"net/http/httptest"
	"testing"
)

func TestHello(t *testing.T) {
	tests := []struct {
		query string
		want  string
	}{
		{"", "Hello world!"},
		{"name=", "Hello world!"},
		{"name=world", "Hello world!"},
		{"name=ingress", "Hello ingress!"},
		{"name=x&name=y", "Hello x!"},
		// A name is written as it is, never read as a format string.
		{"name=a%25db", "Hello a%db!"},
		{"name=%25s%25%25", "Hello %s%%!"},
	}
	for _, tt := range tests {
		r := httptest.NewRequest("GET", "/hello?"+tt.query, nil)
		w := httptest.NewRecorder()
		hello(w, r)
		if got := w.Body.String(); got != tt.want {
			t.Errorf("query %q: got %q, want %q", tt.query, got, tt.want)
		}
	}
}
