package domain

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"io"
	"strings"
)

var b64 = base64.RawURLEncoding

// NewID は、128 ビットの乱数 ID を base64url の 22 文字で返す。
func NewID(r io.Reader) (string, error) {
	return randomString(r, 16)
}

// NewManageToken は、"{id}.{secret}" 形式のトークン(secret は 256 ビット)と、
// secret の SHA-256(16 進数)を返す。保存するのは後者だけである。
func NewManageToken(id string, r io.Reader) (token, secretHash string, err error) {
	secret, err := randomString(r, 32)
	if err != nil {
		return "", "", err
	}
	return id + "." + secret, hashSecret(secret), nil
}

// VerifyManageToken は、token を f に対して定数時間で検証する。
func VerifyManageToken(f *File, token string) bool {
	id, secret, ok := strings.Cut(token, ".")
	if !ok || secret == "" {
		return false
	}
	// secret の内容に依存する早期 return をせずに、両方の部分を比較する。
	idOK := subtle.ConstantTimeCompare([]byte(id), []byte(f.FileID))
	hashOK := subtle.ConstantTimeCompare([]byte(hashSecret(secret)), []byte(f.ManageSecretHash))
	return idOK&hashOK == 1
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func randomString(r io.Reader, n int) (string, error) {
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", err
	}
	return b64.EncodeToString(buf), nil
}
