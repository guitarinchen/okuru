package domain

import (
	"context"
	"errors"
	"strings"
)

// Finalize は、アップロードされたオブジェクトの SHA-256 を記録する。S3 の
// ObjectCreated イベント(SQS 経由)で駆動されるため、冪等であり、その間に削除された
// オブジェクトを許容しなければならない。`files/{id}` 形式でないキーは無視する。
func (s *Service) Finalize(ctx context.Context, key string) error {
	id, ok := strings.CutPrefix(key, "files/")
	if !ok || id == "" || strings.Contains(id, "/") {
		return nil
	}
	f, err := s.files.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if f.Status == StatusDeleted || f.SHA256 != "" {
		return nil
	}
	sum, found, err := s.objects.SHA256(ctx, f.S3Key)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	if err := s.files.SetSHA256(ctx, id, sum); err != nil && !errors.Is(err, ErrConditionFailed) {
		return err
	}
	return nil
}
