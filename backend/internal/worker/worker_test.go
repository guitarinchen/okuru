package worker_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/aws/aws-lambda-go/events"

	"okuru/backend/internal/domain"
	okmail "okuru/backend/internal/mail"
	"okuru/backend/internal/worker"
)

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

type fakeSweeper struct {
	results []domain.SweepResult
	err     error
	calls   int
}

func (f *fakeSweeper) Sweep(context.Context, int) (domain.SweepResult, error) {
	defer func() { f.calls++ }()
	if f.err != nil {
		return domain.SweepResult{}, f.err
	}
	if f.calls >= len(f.results) {
		return domain.SweepResult{}, nil
	}
	return f.results[f.calls], nil
}

func TestCleanup_RunsUntilDrained(t *testing.T) {
	s := &fakeSweeper{results: []domain.SweepResult{{Scanned: 100, Deleted: 100}, {Scanned: 7, Deleted: 7}}}
	if err := worker.Cleanup(s, quiet)(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.calls != 2 {
		t.Errorf("calls = %d, want 2", s.calls)
	}
}

func TestCleanup_FailuresMakeTheRunFail(t *testing.T) {
	s := &fakeSweeper{results: []domain.SweepResult{{Scanned: 3, Deleted: 2, Failed: 1}}}
	if err := worker.Cleanup(s, quiet)(context.Background()); err == nil {
		t.Error("expected an error so that the failure is visible in metrics")
	}
}

func TestCleanup_StopsWhenNothingCanBeDeleted(t *testing.T) {
	s := &fakeSweeper{results: []domain.SweepResult{{Scanned: 100, Failed: 100}, {Scanned: 100, Failed: 100}}}
	_ = worker.Cleanup(s, quiet)(context.Background())
	if s.calls != 1 {
		t.Errorf("calls = %d, want 1 (no endless retry within one run)", s.calls)
	}
}

func TestCleanup_PropagatesStoreError(t *testing.T) {
	s := &fakeSweeper{err: errors.New("boom")}
	if err := worker.Cleanup(s, quiet)(context.Background()); err == nil {
		t.Error("expected error")
	}
}

type fakeFinalizer struct {
	keys []string
	err  error
}

func (f *fakeFinalizer) Finalize(_ context.Context, key string) error {
	f.keys = append(f.keys, key)
	return f.err
}

func TestObjectKeys(t *testing.T) {
	tests := []struct {
		name, body string
		want       []string
	}{
		{"object created", `{"Records":[{"s3":{"object":{"key":"files/abc"}}},{"s3":{"object":{"key":"files/d+e%2Ff"}}}]}`,
			[]string{"files/abc", "files/d e/f"}},
		{"test event", `{"Service":"Amazon S3","Event":"s3:TestEvent","Bucket":"b"}`, nil},
	}
	for _, tt := range tests {
		got, err := worker.ObjectKeys(tt.body)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
	if _, err := worker.ObjectKeys("not json"); err == nil {
		t.Error("expected a parse error")
	}
}

func TestFinalize(t *testing.T) {
	ev := events.SQSEvent{Records: []events.SQSMessage{
		{Body: `{"Event":"s3:TestEvent"}`},
		{Body: `garbage`},
		{Body: `{"Records":[{"s3":{"object":{"key":"files/one"}}}]}`},
	}}
	f := &fakeFinalizer{}
	if err := worker.Finalize(f, quiet)(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(f.keys, []string{"files/one"}) {
		t.Errorf("keys = %v", f.keys)
	}

	f = &fakeFinalizer{err: errors.New("boom")}
	if err := worker.Finalize(f, quiet)(context.Background(), ev); err == nil {
		t.Error("a failed finalize must fail the batch so SQS redelivers it")
	}
}

type fakeSender struct {
	sent []okmail.Message
	err  error
}

func (f *fakeSender) Send(_ context.Context, m okmail.Message) error {
	f.sent = append(f.sent, m)
	return f.err
}

func snsEvent(bodies ...string) events.SNSEvent {
	var ev events.SNSEvent
	for _, b := range bodies {
		ev.Records = append(ev.Records, events.SNSEventRecord{SNS: events.SNSEntity{Message: b}})
	}
	return ev
}

func TestMailer(t *testing.T) {
	good := `{"type":"download","fileId":"f1","filename":"a.pdf","target":"me@example.com","downloadCount":1,"at":"2026-12-15T10:00:00Z"}`
	s := &fakeSender{}
	ev := snsEvent(
		`garbage`,
		`{"type":"other","target":"me@example.com"}`,
		`{"type":"download","fileId":"f2","filename":"b","target":"Evil <evil@example.com>"}`,
		good,
	)
	if err := worker.Mailer(s, quiet)(context.Background(), ev); err != nil {
		t.Fatal(err)
	}
	if len(s.sent) != 1 || s.sent[0].To != "me@example.com" {
		t.Fatalf("sent = %+v, want exactly one mail to me@example.com", s.sent)
	}

	s = &fakeSender{err: errors.New("throttled")}
	if err := worker.Mailer(s, quiet)(context.Background(), snsEvent(good)); err == nil {
		t.Error("a send failure must be returned so that Lambda retries")
	}
}
