package domain_test

import (
	"context"
	"testing"

	"okuru/backend/internal/domain"
)

func TestSweep_DeletesExpiredExhaustedAndAbandoned(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	expired, _ := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1, ExpiresIn: i64(3600)})
	last, _ := e.activeFile(t, domain.UploadInput{Filename: "b", Size: 1, MaxDownloads: i64(1)})
	live, _ := e.activeFile(t, domain.UploadInput{Filename: "c", Size: 1, ExpiresIn: i64(7200)})
	pending, err := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "d", Size: 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.IssueDownload(ctx, last, ""); err != nil {
		t.Fatal(err)
	}

	// 回数上限に達したファイルの 2 分の猶予を過ぎ、pending の猶予期間も過ぎている。
	e.now.Add(5400) // 1.5 時間: 期限切れ(1 時間)と放置(猶予 1 時間)は対象、有効(2 時間)は対象外
	res, err := e.svc.Sweep(ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if res.Deleted != 3 || res.Failed != 0 {
		t.Fatalf("result = %+v", res)
	}

	want := map[string]string{expired: domain.ReasonExpired, last: domain.ReasonExhausted, pending.ID: domain.ReasonAbandoned}
	for id, reason := range want {
		f, _ := e.files.Get(ctx, id)
		if f.Status != domain.StatusDeleted || f.DeletedReason != reason {
			t.Errorf("%s: status=%s reason=%q, want deleted/%s", id, f.Status, f.DeletedReason, reason)
		}
		if e.objects.Has("files/" + id) {
			t.Errorf("%s: object still stored", id)
		}
	}
	f, _ := e.files.Get(ctx, live)
	if f.Status != domain.StatusActive || !e.objects.Has("files/"+live) {
		t.Errorf("live file was swept: %+v", f)
	}

	// 2 回目の実行では対象がない。
	res, _ = e.svc.Sweep(ctx, 100)
	if res.Scanned != 0 {
		t.Errorf("second run = %+v", res)
	}
}

func TestSweep_RespectsLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 3; i++ {
		e.activeFile(t, domain.UploadInput{Filename: "x", Size: 1, ExpiresIn: i64(600)})
	}
	e.now.Add(3600)
	res, _ := e.svc.Sweep(context.Background(), 2)
	if res.Deleted != 2 {
		t.Errorf("deleted = %d, want 2", res.Deleted)
	}
}

func TestFinalize_RecordsSHA256Once(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "h", Size: 5})
	key := "files/" + out.ID
	e.objects.PutData(key, []byte("hello"))

	if err := e.svc.Finalize(ctx, key); err != nil {
		t.Fatal(err)
	}
	f, _ := e.files.Get(ctx, out.ID)
	const want = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	if f.SHA256 != want {
		t.Errorf("sha256 = %q", f.SHA256)
	}
	// 未知のキー、他のプレフィックス、削除済みファイルは、エラーにせず無視する。
	for _, k := range []string{"files/nope", "other/x", "files/", "files/a/b"} {
		if err := e.svc.Finalize(ctx, k); err != nil {
			t.Errorf("Finalize(%q): %v", k, err)
		}
	}
}
