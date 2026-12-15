package domain

import "errors"

// Kind は、API が返す機械可読なエラーコードである(docs/api.md)。
type Kind string

const (
	KindInvalidRequest  Kind = "invalid_request"
	KindUnauthorized    Kind = "unauthorized"
	KindNotFound        Kind = "not_found"
	KindInvalidState    Kind = "invalid_state"
	KindExpired         Kind = "expired"
	KindExhausted       Kind = "exhausted"
	KindPayloadTooLarge Kind = "payload_too_large"
	KindInternal        Kind = "internal"
)

// Error は、handler が HTTP ステータスに対応付けるドメインレベルのエラーである。
type Error struct {
	Kind    Kind
	Message string
}

func (e *Error) Error() string { return string(e.Kind) + ": " + e.Message }

func newError(kind Kind, msg string) *Error { return &Error{Kind: kind, Message: msg} }

// Sentinel errors returned by store implementations.
var (
	// ErrNotFound means the item does not exist.
	ErrNotFound = errors.New("not found")
	// ErrConditionFailed は、条件付き書き込みが条件を満たさなかったことを表す。
	ErrConditionFailed = errors.New("condition failed")
)
