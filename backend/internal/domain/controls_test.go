package domain_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"okuru/backend/internal/domain"
)

// テスト用の固定入力であり、シークレットではない。
const goodPassword = "correct-password" // betterleaks:allow

func passwordFile(t *testing.T, e *env) string {
	t.Helper()
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "secret.pdf", Size: 10, Password: goodPassword})
	return id
}

// --- パスワード -------------------------------------------------------------

func TestPassword_CorrectAndIncorrect(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := passwordFile(t, e)

	if _, err := e.svc.IssueDownload(ctx, id, ""); kindOf(err) != domain.KindInvalidPassword {
		t.Errorf("missing password: kind = %q", kindOf(err))
	}
	if _, err := e.svc.IssueDownload(ctx, id, "wrong-password"); kindOf(err) != domain.KindInvalidPassword {
		t.Errorf("wrong password: kind = %q", kindOf(err))
	}
	f, _ := e.files.Get(ctx, id)
	if f.DownloadCount != 0 {
		t.Errorf("a wrong password consumed a download (count=%d)", f.DownloadCount)
	}

	out, err := e.svc.IssueDownload(ctx, id, goodPassword)
	if err != nil {
		t.Fatalf("correct password: %v", err)
	}
	if out.Filename != "secret.pdf" || out.Size != 10 {
		t.Errorf("out = %+v", out)
	}
}

func TestPassword_MissingPasswordIsNotCountedAsAFailure(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := passwordFile(t, e)
	for i := 0; i < 10; i++ {
		if _, err := e.svc.IssueDownload(ctx, id, ""); kindOf(err) != domain.KindInvalidPassword {
			t.Fatalf("attempt %d: kind = %q", i+1, kindOf(err))
		}
	}
	f, _ := e.files.Get(ctx, id)
	if f.FailedAttempts != 0 || f.LockedUntil != 0 {
		t.Errorf("empty password counted: attempts=%d locked_until=%d", f.FailedAttempts, f.LockedUntil)
	}
}

func TestPassword_PasswordIgnoredWhenNotRequired(t *testing.T) {
	e := newEnv(t)
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "open.txt", Size: 1})
	if _, err := e.svc.IssueDownload(context.Background(), id, "anything"); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

// --- ロックアウト --------------------------------------------------------------

func TestLock_FiveFailuresLockFor15Minutes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := passwordFile(t, e)

	for i := 1; i <= 4; i++ {
		if _, err := e.svc.IssueDownload(ctx, id, "wrong-password"); kindOf(err) != domain.KindInvalidPassword {
			t.Fatalf("attempt %d: kind = %q", i, kindOf(err))
		}
	}
	// 5 回目の失敗でロックされ、すぐにそれを報告する
	_, err := e.svc.IssueDownload(ctx, id, "wrong-password")
	var de *domain.Error
	if kindOf(err) != domain.KindLocked {
		t.Fatalf("5th failure: kind = %q, want locked", kindOf(err))
	}
	de = err.(*domain.Error)
	if de.RetryAfter != 900 {
		t.Errorf("RetryAfter = %d, want 900", de.RetryAfter)
	}

	// ロック中は正しいパスワードでも拒否され、何も消費しない
	e.now.Add(899)
	_, err = e.svc.IssueDownload(ctx, id, goodPassword)
	if kindOf(err) != domain.KindLocked {
		t.Errorf("correct password while locked: kind = %q, want locked", kindOf(err))
	}
	if de := err.(*domain.Error); de.RetryAfter != 1 {
		t.Errorf("RetryAfter = %d, want 1", de.RetryAfter)
	}
	if f, _ := e.files.Get(ctx, id); f.DownloadCount != 0 {
		t.Errorf("download_count = %d during lock", f.DownloadCount)
	}

	// ロックはちょうど 15 分後に解除される
	e.now.Add(1)
	if _, err := e.svc.IssueDownload(ctx, id, goodPassword); err != nil {
		t.Errorf("after the lock expired: %v", err)
	}
	f, _ := e.files.Get(ctx, id)
	if f.FailedAttempts != 0 || f.LockedUntil != 0 {
		t.Errorf("counters not reset after success: attempts=%d locked_until=%d", f.FailedAttempts, f.LockedUntil)
	}
}

func TestLock_SuccessResetsTheFailureCounter(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := passwordFile(t, e)

	for i := 0; i < 4; i++ {
		_, _ = e.svc.IssueDownload(ctx, id, "wrong-password")
	}
	if _, err := e.svc.IssueDownload(ctx, id, goodPassword); err != nil {
		t.Fatal(err)
	}
	// さらに 4 回失敗してもロックされない。カウンタは 0 から再開している
	for i := 1; i <= 4; i++ {
		if _, err := e.svc.IssueDownload(ctx, id, "wrong-password"); kindOf(err) != domain.KindInvalidPassword {
			t.Fatalf("failure %d after reset: kind = %q", i, kindOf(err))
		}
	}
}

func TestLock_ConcurrentFailuresStillLock(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := passwordFile(t, e)

	var wg sync.WaitGroup
	var locked atomic.Int64
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := e.svc.IssueDownload(ctx, id, "wrong-password"); kindOf(err) == domain.KindLocked {
				locked.Add(1)
			}
		}()
	}
	wg.Wait()

	if locked.Load() == 0 {
		t.Error("20 concurrent wrong passwords never triggered the lock")
	}
	if _, err := e.svc.IssueDownload(ctx, id, goodPassword); kindOf(err) != domain.KindLocked {
		t.Errorf("after the burst: kind = %q, want locked", kindOf(err))
	}
}

// --- 履歴 --------------------------------------------------------------

func TestEvents_RecordedWithoutRawIP(t *testing.T) {
	e := newEnv(t)
	ctx := domain.WithRequestMeta(context.Background(), domain.RequestMeta{IP: "203.0.113.7", UserAgent: "TestAgent/1.0"})

	out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 1})
	e.objects.Put("files/"+out.ID, 1)
	_, _ = e.svc.CompleteUpload(ctx, out.ID, out.ManageToken)
	_, _ = e.svc.IssueDownload(ctx, out.ID, "")

	got := e.events.All(out.ID)
	var types []domain.EventType
	for _, ev := range got {
		types = append(types, ev.Type)
	}
	want := []domain.EventType{domain.EventCreated, domain.EventCompleted, domain.EventDownloadIssued}
	if len(types) != len(want) {
		t.Fatalf("events = %v, want %v", types, want)
	}
	for i := range want {
		if types[i] != want[i] {
			t.Errorf("event %d = %q, want %q", i, types[i], want[i])
		}
	}
	for _, ev := range got {
		if len(ev.IPHash) != 16 {
			t.Errorf("%s: IPHash %q must be 16 hex chars", ev.Type, ev.IPHash)
		}
		if ev.IPHash == "203.0.113.7" || ev.UserAgent != "TestAgent/1.0" {
			t.Errorf("%s: ip_hash=%q user_agent=%q", ev.Type, ev.IPHash, ev.UserAgent)
		}
	}
	if got[0].IPHash != got[2].IPHash {
		t.Error("the same IP must hash to the same value")
	}
}

func TestEvents_PasswordFailureRecordedAndTTLSet(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id := passwordFile(t, e)
	_, _ = e.svc.IssueDownload(ctx, id, "wrong-password")

	var failed *domain.Event
	for _, ev := range e.events.All(id) {
		if ev.Type == domain.EventPasswordFailed {
			ev := ev
			failed = &ev
		}
	}
	if failed == nil {
		t.Fatal("password_failed event not recorded")
	}
	f, _ := e.files.Get(ctx, id)
	if want := f.ExpiresAt + 30*24*3600; failed.TTL != want {
		t.Errorf("event TTL = %d, want expires_at + 30 days = %d", failed.TTL, want)
	}
}

func TestEvents_LongUserAgentIsTruncated(t *testing.T) {
	e := newEnv(t)
	ua := make([]byte, 500)
	for i := range ua {
		ua[i] = 'u'
	}
	ctx := domain.WithRequestMeta(context.Background(), domain.RequestMeta{UserAgent: string(ua)})
	out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 1})
	if got := e.events.All(out.ID)[0].UserAgent; len(got) != 200 {
		t.Errorf("user agent length = %d, want 200", len(got))
	}
}

// --- 管理 ---------------------------------------------------------------

func TestManage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, token := e.activeFile(t, domain.UploadInput{Filename: "report.pdf", Size: 10, MaxDownloads: i64(3), Password: goodPassword})
	_, _ = e.svc.IssueDownload(ctx, id, goodPassword)

	out, err := e.svc.GetManage(ctx, id, token)
	if err != nil {
		t.Fatal(err)
	}
	if out.Status != domain.StatusActive || out.Filename != "report.pdf" || out.Size != 10 ||
		out.DownloadCount != 1 || out.MaxDownloads == nil || *out.MaxDownloads != 3 || !out.RequiresPassword {
		t.Errorf("out = %+v", out)
	}
	if len(out.Events) != 3 || out.Events[0].Type != domain.EventDownloadIssued {
		t.Errorf("events (newest first) = %+v", out.Events)
	}
}

func TestManage_Auth(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, token := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1})
	other, otherToken := e.activeFile(t, domain.UploadInput{Filename: "b", Size: 1})

	if _, err := e.svc.GetManage(ctx, id, ""); kindOf(err) != domain.KindUnauthorized {
		t.Errorf("no token: kind = %q", kindOf(err))
	}
	if _, err := e.svc.GetManage(ctx, id, otherToken); kindOf(err) != domain.KindUnauthorized {
		t.Errorf("another file's token: kind = %q", kindOf(err))
	}
	if _, err := e.svc.GetManage(ctx, "missing", token); kindOf(err) != domain.KindNotFound {
		t.Errorf("unknown file: kind = %q", kindOf(err))
	}
	if _, err := e.svc.GetManage(ctx, other, token); kindOf(err) != domain.KindUnauthorized {
		t.Errorf("token of file A on file B: kind = %q", kindOf(err))
	}
}

// --- revoke ---------------------------------------------------------------

func TestRevoke(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, token := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1})

	if err := e.svc.Revoke(ctx, id, "bad.token"); kindOf(err) != domain.KindUnauthorized {
		t.Errorf("bad token: kind = %q", kindOf(err))
	}
	if !e.objects.Has("files/" + id) {
		t.Fatal("object deleted by an unauthorized request")
	}

	if err := e.svc.Revoke(ctx, id, token); err != nil {
		t.Fatal(err)
	}
	if e.objects.Has("files/" + id) {
		t.Error("object still in storage after revoke")
	}
	f, _ := e.files.Get(ctx, id)
	if f.Status != domain.StatusDeleted || f.DeletedReason != domain.ReasonRevoked || f.DeletedAt == 0 {
		t.Errorf("file = %+v", f)
	}

	// その後はダウンロードできない
	if _, err := e.svc.IssueDownload(ctx, id, ""); kindOf(err) != domain.KindNotFound {
		t.Errorf("download after revoke: kind = %q", kindOf(err))
	}
	if _, err := e.svc.GetFile(ctx, id); kindOf(err) != domain.KindNotFound {
		t.Errorf("GetFile after revoke: kind = %q", kindOf(err))
	}
	// 管理ビューは引き続き動作し、tombstone と revoke イベントを表示する
	m, err := e.svc.GetManage(ctx, id, token)
	if err != nil || m.Status != domain.StatusDeleted || m.Events[0].Type != domain.EventRevoked {
		t.Errorf("manage after revoke: %+v, %v", m, err)
	}
}

func TestRevoke_IsIdempotent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, token := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1})
	for i := 0; i < 3; i++ {
		if err := e.svc.Revoke(ctx, id, token); err != nil {
			t.Fatalf("revoke #%d: %v", i+1, err)
		}
	}
	revoked := 0
	for _, ev := range e.events.All(id) {
		if ev.Type == domain.EventRevoked {
			revoked++
		}
	}
	if revoked != 1 {
		t.Errorf("revoked events = %d, want 1", revoked)
	}
}

func TestRevoke_PendingUploadAndUnknownFile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	out, _ := e.svc.CreateUpload(ctx, domain.UploadInput{Filename: "a", Size: 1})
	e.objects.Put("files/"+out.ID, 1)
	if err := e.svc.Revoke(ctx, out.ID, out.ManageToken); err != nil {
		t.Errorf("revoke pending: %v", err)
	}
	if e.objects.Has("files/" + out.ID) {
		t.Error("uploaded bytes of a pending file were not removed")
	}
	if err := e.svc.Revoke(ctx, "missing", "x.y"); kindOf(err) != domain.KindNotFound {
		t.Errorf("unknown file: kind = %q", kindOf(err))
	}
}

// --- 通知 --------------------------------------------------------

func TestNotify(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "a.txt", Size: 1, MaxDownloads: i64(5), NotifyTarget: "me@example.com"})

	if _, err := e.svc.IssueDownload(ctx, id, ""); err != nil {
		t.Fatal(err)
	}
	sent := e.notifier.Sent()
	if len(sent) != 1 {
		t.Fatalf("notifications = %d, want 1", len(sent))
	}
	n := sent[0]
	if n.Target != "me@example.com" || n.FileID != id || n.Filename != "a.txt" || n.DownloadCount != 1 || *n.MaxDownloads != 5 {
		t.Errorf("notification = %+v", n)
	}
}

func TestNotify_NotSentWithoutTargetOrOnFailure(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()

	plain, _ := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1})
	_, _ = e.svc.IssueDownload(ctx, plain, "")

	protected, _ := e.activeFile(t, domain.UploadInput{Filename: "b", Size: 1, Password: goodPassword, NotifyTarget: "me@example.com"})
	_, _ = e.svc.IssueDownload(ctx, protected, "wrong-password")

	if got := len(e.notifier.Sent()); got != 0 {
		t.Errorf("notifications = %d, want 0 (no target / failed password)", got)
	}
}

func TestNotify_FailureDoesNotBreakTheDownload(t *testing.T) {
	e := newEnv(t)
	e.notifier.Err = context.DeadlineExceeded
	id, _ := e.activeFile(t, domain.UploadInput{Filename: "a", Size: 1, NotifyTarget: "me@example.com"})
	if _, err := e.svc.IssueDownload(context.Background(), id, ""); err != nil {
		t.Errorf("a failing notifier must not fail the download: %v", err)
	}
}
