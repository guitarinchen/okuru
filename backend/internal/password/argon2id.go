// Package password は、argon2id でパスワードをハッシュ化する(NFR-1)。
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Hasher は domain.PasswordHasher を実装する。ゼロ値は使えないので New を使うこと。
type Hasher struct {
	memoryKiB uint32
	time      uint32
	threads   uint8
}

// New は、docs/data-model.md のパラメータ(m=64 MiB、t=3、p=2)で Hasher を返す。
func New() *Hasher { return &Hasher{memoryKiB: 64 * 1024, time: 3, threads: 2} }

// NewWithParams はテスト用。本番のコストではテストが遅くなるだけなので別に用意している。
func NewWithParams(memoryKiB, time uint32, threads uint8) *Hasher {
	return &Hasher{memoryKiB: memoryKiB, time: time, threads: threads}
}

const (
	saltLen = 16
	keyLen  = 32
)

var b64 = base64.RawStdEncoding

// Hash は PHC 形式のエンコードを返す: $argon2id$v=19$m=...,t=...,p=...$salt$hash.
func (h *Hasher) Hash(pw string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(pw), salt, h.time, h.memoryKiB, h.threads, keyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, h.memoryKiB, h.time, h.threads, b64.EncodeToString(salt), b64.EncodeToString(key)), nil
}

// Verify は、エンコード済みハッシュに埋め込まれたパラメータで pw を検証する。
// パスワードが違う場合は (false, nil) を返し、ハッシュの形式が不正な場合のみエラーとなる。
func (h *Hasher) Verify(encoded, pw string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, errors.New("password: unsupported hash format")
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, errors.New("password: unsupported argon2 version")
	}
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false, errors.New("password: malformed parameters")
	}
	salt, err := b64.DecodeString(parts[4])
	if err != nil {
		return false, errors.New("password: malformed salt")
	}
	want, err := b64.DecodeString(parts[5])
	if err != nil {
		return false, errors.New("password: malformed hash")
	}
	got := argon2.IDKey([]byte(pw), salt, time, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}
