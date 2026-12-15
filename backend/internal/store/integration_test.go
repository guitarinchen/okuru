//go:build integration

// Floci(または任意の AWS エンドポイント)に対する統合テスト。infra/terraform/envs/local の
// `terraform apply` が作るスタックに加えて、次の環境変数が必要。
//
//	APP_FILES_TABLE, APP_EVENTS_TABLE, APP_FILES_BUCKET, AWS_ENDPOINT_URL
//
// 実行方法: go test -tags integration ./internal/store/...
package store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"okuru/backend/internal/domain"
	"okuru/backend/internal/store"
)

func env(t *testing.T, name string) string {
	t.Helper()
	v := os.Getenv(name)
	if v == "" {
		t.Skipf("%s is not set; skipping the integration test", name)
	}
	return v
}

type stack struct {
	files   *store.Files
	objects *store.Objects
	events  *store.Events
}

func newStack(t *testing.T) stack {
	t.Helper()
	cfg, err := config.LoadDefaultConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ddb := dynamodb.NewFromConfig(cfg)
	s3c := s3.NewFromConfig(cfg, func(o *s3.Options) { o.UsePathStyle = true })
	return stack{
		files:   store.NewFiles(ddb, env(t, "APP_FILES_TABLE")),
		objects: store.NewObjects(s3c, env(t, "APP_FILES_BUCKET")),
		events:  store.NewEvents(ddb, env(t, "APP_EVENTS_TABLE")),
	}
}

func newFile(id string, now int64, expiresAt int64) *domain.File {
	max := int64(5)
	return &domain.File{
		FileID: id, Status: domain.StatusActive, S3Key: "files/" + id, Filename: "it.bin",
		Size: 3, ExpiresAt: expiresAt, MaxDownloads: &max, ManageSecretHash: "x", CreatedAt: now,
	}
}

func TestConsumeDownload_ExactlyNSucceed(t *testing.T) {
	st := newStack(t)
	ctx := context.Background()
	id := newID()
	now := time.Now().Unix()
	if err := st.files.Create(ctx, newFile(id, now, now+600)); err != nil {
		t.Fatal(err)
	}

	var ok, rejected atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := st.files.ConsumeDownload(ctx, id, time.Now().Unix()); err == nil {
				ok.Add(1)
			} else if err == domain.ErrConditionFailed {
				rejected.Add(1)
			} else {
				t.Errorf("unexpected error: %v", err)
			}
		}()
	}
	wg.Wait()
	if ok.Load() != 5 || rejected.Load() != 15 {
		t.Errorf("succeeded=%d rejected=%d, want 5 and 15", ok.Load(), rejected.Load())
	}
}

func TestPresignedPutAndGet_RoundTrip(t *testing.T) {
	st := newStack(t)
	ctx := context.Background()
	key := "files/it-" + newID()
	body := []byte("hello okuru")

	putURL, err := st.objects.PresignPut(ctx, key, int64(len(body)), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPut, putURL, bytes.NewReader(body))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status = %d", resp.StatusCode)
	}
	t.Cleanup(func() { _ = st.objects.Delete(ctx, key) })

	if n, found, err := st.objects.Size(ctx, key); err != nil || !found || n != int64(len(body)) {
		t.Errorf("Size = %d, %v, %v", n, found, err)
	}
	if sum, found, err := st.objects.SHA256(ctx, key); err != nil || !found || len(sum) != 64 {
		t.Errorf("SHA256 = %q, %v, %v", sum, found, err)
	}

	getURL, err := st.objects.PresignGet(ctx, key, "日本語 name.txt", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = http.Get(getURL)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if !bytes.Equal(got, body) {
		t.Errorf("downloaded %q", got)
	}
	if cd := resp.Header.Get("Content-Disposition"); cd == "" {
		t.Error("Content-Disposition was not applied")
	}

	if err := st.objects.Delete(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := st.objects.Size(ctx, key); found {
		t.Error("object still exists after Delete")
	}
	if err := st.objects.Delete(ctx, key); err != nil {
		t.Errorf("Delete must be idempotent: %v", err)
	}
	if _, found, err := st.objects.SHA256(ctx, key); err != nil || found {
		t.Errorf("SHA256 of a missing object = %v, %v", found, err)
	}
}

func TestSweep_DeletesDueFilesAndKeepsTheRest(t *testing.T) {
	st := newStack(t)
	ctx := context.Background()
	now := time.Now().Unix()

	due, live := newID(), newID()
	for id, exp := range map[string]int64{due: now - 10, live: now + 3600} {
		if err := st.files.Create(ctx, newFile(id, now, exp)); err != nil {
			t.Fatal(err)
		}
		putURL, _ := st.objects.PresignPut(ctx, "files/"+id, 3, time.Minute)
		req, _ := http.NewRequestWithContext(ctx, http.MethodPut, putURL, bytes.NewReader([]byte("abc")))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
	}
	t.Cleanup(func() { _ = st.objects.Delete(ctx, "files/"+live) })

	svc := domain.NewService(domain.DefaultConfig(), domain.Deps{
		Files: st.files, Objects: st.objects, Events: st.events,
	})
	// インデックスは結果整合なので、期限切れのファイルが現れるまで短時間ポーリングする。
	var deleted bool
	for i := 0; i < 20 && !deleted; i++ {
		if _, err := svc.Sweep(ctx, 100); err != nil {
			t.Fatal(err)
		}
		f, _ := st.files.Get(ctx, due)
		deleted = f.Status == domain.StatusDeleted
		if !deleted {
			time.Sleep(500 * time.Millisecond)
		}
	}
	if !deleted {
		t.Fatal("the expired file was not swept")
	}
	if _, found, _ := st.objects.Size(ctx, "files/"+due); found {
		t.Error("swept file's object still exists")
	}
	if f, _ := st.files.Get(ctx, due); f.DeletedReason != domain.ReasonExpired {
		t.Errorf("reason = %q", f.DeletedReason)
	}
	if f, _ := st.files.Get(ctx, live); f.Status != domain.StatusActive {
		t.Errorf("live file was swept: %+v", f)
	}
	if _, found, _ := st.objects.Size(ctx, "files/"+live); !found {
		t.Error("live file's object was deleted")
	}
}

func newID() string {
	id, err := domain.NewID(rand.Reader)
	if err != nil {
		panic(err)
	}
	return id
}
