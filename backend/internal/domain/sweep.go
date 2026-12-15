package domain

import (
	"context"
	"errors"
	"time"
)

// SweepResult は、1 回のクリーンアップ実行の結果をまとめる。
type SweepResult struct {
	Scanned int
	Deleted int
	Failed  int
}

// Sweep は、期限を過ぎたファイルを削除する。対象は、期限切れ、回数上限到達
// (最後のダウンロードを発行した時点で期限を早める)、放置された pending のアップロード。
// 各ファイルについて、先に S3 オブジェクトを削除し、次にレコードを deleted にする。
// これにより孤立オブジェクトは残らず、失敗した分は次回の実行で再試行される
// (docs/architecture.md §3.3)。1 回の呼び出しで処理するのは最大 limit 件。
func (s *Service) Sweep(ctx context.Context, limit int) (SweepResult, error) {
	now := s.now().Unix()
	files, err := s.files.ListSweepable(ctx, now, limit)
	if err != nil {
		return SweepResult{}, err
	}
	res := SweepResult{Scanned: len(files)}
	for _, f := range files {
		if err := s.sweepOne(ctx, f, now); err != nil {
			res.Failed++
			s.log.Warn("sweep failed", "file_id", f.FileID, "error", err.Error())
			continue
		}
		res.Deleted++
	}
	return res, nil
}

func (s *Service) sweepOne(ctx context.Context, f *File, now int64) error {
	reason := ReasonExpired
	switch {
	case f.Status == StatusPending:
		reason = ReasonAbandoned
	case f.Exhausted():
		reason = ReasonExhausted
	}
	if err := s.objects.Delete(ctx, f.S3Key); err != nil {
		return err
	}
	ttl := now + int64(s.cfg.TombstoneTTL/time.Second)
	err := s.files.MarkDeleted(ctx, f.FileID, reason, now, ttl)
	if errors.Is(err, ErrConditionFailed) {
		return nil // 並行して削除済み(例: revoke)
	}
	if err != nil {
		return err
	}
	s.record(ctx, f, EventDeleted, map[string]string{"reason": reason})
	return nil
}
