package store

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Run only against the explicit isolated migration-rehearsal database.
func TestTaskCenterPostgresLifecycle(t *testing.T) {
	dsn := os.Getenv("ICLOUD_TASK_CENTER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated task-center database not supplied")
	}
	s, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	id := uuid.NewString()
	target := id + "@example.invalid"
	defer s.execContext(ctx, `DELETE FROM operation_tasks WHERE target=?`, target)
	created, err := s.CreateOperationTask(ctx, OperationTask{ID: id, Kind: "account_onboard", Title: "integration", AdminID: 1, Target: target, PayloadCiphertext: "encrypted-test-envelope"})
	if err != nil || created.Status != "queued" {
		t.Fatalf("create: %v", err)
	}
	if _, err = s.CreateOperationTask(ctx, OperationTask{ID: uuid.NewString(), Kind: "account_onboard", Title: "duplicate", AdminID: 1, Target: target}); !errors.Is(err, ErrOperationTaskActive) {
		t.Fatalf("duplicate login was not blocked: %v", err)
	}
	var claimed atomic.Int32
	var workers sync.WaitGroup
	for i := 0; i < 6; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			value, e := s.ClaimOperationTask(ctx)
			if e == nil && value.ID == id {
				claimed.Add(1)
			}
		}()
	}
	workers.Wait()
	if claimed.Load() != 1 {
		t.Fatalf("claimed %d times", claimed.Load())
	}
	current, err := s.GetOperationTask(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if current.Attempts != 1 || current.StartedAt == nil {
		t.Fatal("claim did not record execution")
	}
	if err = s.RetryOperationTask(ctx, id); !errors.Is(err, ErrBatchJobState) {
		t.Fatal("running task allowed retry")
	}
	current.Status = "waiting"
	current.Progress = 55
	current.Stage = "manual_verification"
	if err = s.UpdateOperationTask(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err = s.AppendTaskEvent(ctx, id, "info", "verification", "waiting for new verification code"); err != nil {
		t.Fatal(err)
	}
	second, err := Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := second.GetOperationTask(ctx, id)
	if err != nil || persisted.Status != "waiting" {
		t.Fatal("task did not survive service reopen")
	}
	second.Close()
	if err = s.BeginOperationTaskVerification(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err = s.BeginOperationTaskVerification(ctx, id); !errors.Is(err, ErrBatchJobState) {
		t.Fatal("two concurrent verification submissions were accepted")
	}
	current.Status = "failed"
	current.ErrorCode = "TEST_FAILURE"
	if err = s.UpdateOperationTask(ctx, current); err != nil {
		t.Fatal(err)
	}
	if err = s.RetryOperationTask(ctx, id); err != nil {
		t.Fatal(err)
	}
	retried, err := s.ClaimOperationTask(ctx)
	if err != nil || retried.ID != id || retried.Attempts != 2 {
		t.Fatalf("retry: id=%s attempts=%d err=%v", retried.ID, retried.Attempts, err)
	}
	retried.Status = "succeeded"
	retried.Progress = 100
	if err = s.UpdateOperationTask(ctx, retried); err != nil {
		t.Fatal(err)
	}
	if err = s.RetryOperationTask(ctx, id); !errors.Is(err, ErrBatchJobState) {
		t.Fatal("successful task allowed retry")
	}
	events, err := s.ListTaskEvents(ctx, id, 0)
	if err != nil || len(events) != 1 {
		t.Fatal("persisted event history lost")
	}
	if err = s.EnsureAliasCreationJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.TaskCenterSpecializedJobs(ctx); err != nil {
		t.Fatalf("specialized task aggregation: %v", err)
	}
	if _, err = s.TaskCenterRuntimeJobs(ctx); err != nil {
		t.Fatal(err)
	}
	if persisted.CreatedAt.Before(time.Now().Add(-time.Hour)) {
		t.Fatal("timestamp precision incorrect")
	}
}
