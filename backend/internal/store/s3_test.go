package store

import "testing"

func TestContentDisposition(t *testing.T) {
	tests := []struct{ in, want string }{
		{"report.pdf", "attachment; filename*=UTF-8''report.pdf"},
		{"テスト.txt", "attachment; filename*=UTF-8''%E3%83%86%E3%82%B9%E3%83%88.txt"},
		{`a b"c;d.txt`, "attachment; filename*=UTF-8''a%20b%22c%3Bd.txt"},
		{"a/b\\c", "attachment; filename*=UTF-8''a%2Fb%5Cc"},
	}
	for _, tt := range tests {
		if got := contentDisposition(tt.in); got != tt.want {
			t.Errorf("contentDisposition(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
