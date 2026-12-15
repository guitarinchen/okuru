package password

import (
	"strings"
	"testing"
)

func TestHashAndVerify(t *testing.T) {
	h := NewWithParams(8, 1, 1) // テスト用の軽いパラメータ
	enc, err := h.Hash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=8,t=1,p=1$") {
		t.Errorf("unexpected encoding %q", enc)
	}

	ok, err := h.Verify(enc, "correct horse battery staple")
	if err != nil || !ok {
		t.Errorf("correct password: ok=%v err=%v", ok, err)
	}
	for _, wrong := range []string{"", "wrong", "correct horse battery stapl", "Correct horse battery staple"} {
		if ok, err := h.Verify(enc, wrong); err != nil || ok {
			t.Errorf("password %q: ok=%v err=%v, want false/nil", wrong, ok, err)
		}
	}
}

func TestHashIsSalted(t *testing.T) {
	h := NewWithParams(8, 1, 1)
	a, _ := h.Hash("same password")
	b, _ := h.Hash("same password")
	if a == b {
		t.Error("two hashes of the same password must differ (random salt)")
	}
}

// 検証にはハッシュに埋め込まれたパラメータを使うので、後でコストを上げても古いハッシュは有効なまま。
func TestVerifyUsesStoredParameters(t *testing.T) {
	enc, _ := NewWithParams(8, 1, 1).Hash("pw-of-old-cost")
	ok, err := NewWithParams(64, 3, 2).Verify(enc, "pw-of-old-cost")
	if err != nil || !ok {
		t.Errorf("ok=%v err=%v", ok, err)
	}
}

func TestVerifyMalformed(t *testing.T) {
	h := New()
	for _, enc := range []string{
		"", "plain", "$argon2i$v=19$m=8,t=1,p=1$c2FsdA$aGFzaA", "$argon2id$v=18$m=8,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$bogus$c2FsdA$aGFzaA", "$argon2id$v=19$m=8,t=1,p=1$!!!$aGFzaA", "$argon2id$v=19$m=8,t=1,p=1$c2FsdA$!!!",
	} {
		if ok, err := h.Verify(enc, "x"); err == nil || ok {
			t.Errorf("Verify(%q) = %v, %v; want an error", enc, ok, err)
		}
	}
}
