package domain

import "errors"

// Kind は、API が返す機械可読なエラーコードである(docs/api.md)。
type Kind string

const (
	KindInvalidRequest  Kind = "invalid_request"
	KindUnauthorized    Kind = "unauthorized"
	KindInvalidPassword Kind = "invalid_password"
	KindNotFound        Kind = "not_found"
	KindInvalidState    Kind = "invalid_state"
	KindExpired         Kind = "expired"
	KindExhausted       Kind = "exhausted"
	KindPayloadTooLarge Kind = "payload_too_large"
	KindLocked          Kind = "locked"
	KindInternal        Kind = "internal"
)

// Error は、handler が HTTP ステータスに対応付けるドメインレベルのエラーである。
type Error struct {
	Kind    Kind
	Message string
	// RetryAfter は KindLocked のときに設定する。ロック解除までの秒数。
	RetryAfter int64
}

func (e *Error) Error() string { return string(e.Kind) + ": " + e.Message }

func newError(kind Kind, msg string) *Error { return &Error{Kind: kind, Message: msg} }

func newLockedError(retryAfter int64) *Error {
	return &Error{Kind: KindLocked, Message: "too many failed password attempts, try again later", RetryAfter: retryAfter}
}

// store の実装が返すセンチネルエラー。
var (
	// ErrNotFound は、項目が存在しないことを表す。
	ErrNotFound = errors.New("not found")
	// ErrConditionFailed は、条件付き書き込みが条件を満たさなかったことを表す。
	ErrConditionFailed = errors.New("condition failed")
)
