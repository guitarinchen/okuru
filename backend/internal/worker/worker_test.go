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
