package mail_test

import (
	"strings"
	"testing"

	"okuru/backend/internal/mail"
)

func TestDownloadMessage(t *testing.T) {
	max := int64(3)
	m := mail.DownloadMessage(mail.Download{
		Target: "a@example.com", Filename: "請求書.pdf", DownloadCount: 2, MaxDownloads: &max, At: "2026-12-15T10:00:00Z",
	})
	if m.To != "a@example.com" {
		t.Errorf("to = %q", m.To)
	}
	for _, want := range []string{"請求書.pdf", "2 / 3", "2026-12-15T10:00:00Z", "was downloaded"} {
		if !strings.Contains(m.Body, want) {
			t.Errorf("body lacks %q:\n%s", want, m.Body)
		}
	}
	if !strings.Contains(m.Subject, "請求書.pdf") {
		t.Errorf("subject = %q", m.Subject)
	}
}

func TestDownloadMessage_UnlimitedAndHostileName(t *testing.T) {
	m := mail.DownloadMessage(mail.Download{
		Target: "a@example.com", Filename: "x\r\nBcc: evil@example.com\n" + strings.Repeat("あ", 100), DownloadCount: 1,
	})
	if strings.ContainsAny(m.Subject, "\r\n") {
		t.Errorf("subject contains a line break: %q", m.Subject)
	}
	if strings.Contains(m.Body, "\nBcc:") {
		t.Errorf("name injected a line into the body:\n%s", m.Body)
	}
	if !strings.Contains(m.Body, "ダウンロード回数: 1\n") {
		t.Errorf("unlimited count not shown plainly:\n%s", m.Body)
	}
	if n := len([]rune(m.Subject)); n > 140 {
		t.Errorf("subject too long: %d runes", n)
	}
}
