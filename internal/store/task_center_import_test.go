package store

import (
	"context"
	"github.com/google/uuid"
	"os"
	"sync"
	"testing"
)

func TestTaskCenterImportPostgresAtomicQueue(t *testing.T) {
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
	prefix := uuid.NewString()
	defer s.execContext(ctx, `DELETE FROM operation_tasks WHERE target LIKE ?`, prefix+"%")
	makeTasks := func() []OperationTask {
		return []OperationTask{
			{ID: uuid.NewString(), Kind: "account_onboard", Title: "TXT import", AdminID: 1, Target: prefix + "a@example.invalid", PayloadCiphertext: "encrypted-fixture"},
			{ID: uuid.NewString(), Kind: "account_onboard", Title: "TXT import", AdminID: 1, Target: prefix + "b@example.invalid", PayloadCiphertext: "encrypted-fixture"},
		}
	}
	var wg sync.WaitGroup
	results := make(chan []bool, 2)
	failures := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, e := s.CreateOperationTaskBatch(ctx, makeTasks())
			if e != nil {
				failures <- e
			} else {
				results <- created
			}
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	for e := range failures {
		t.Fatal(e)
	}
	createdCount := 0
	for result := range results {
		for _, created := range result {
			if created {
				createdCount++
			}
		}
	}
	if createdCount != 2 {
		t.Fatalf("concurrent import created %d instead of 2", createdCount)
	}
	var count int
	if err = s.queryRowContext(ctx, `SELECT COUNT(*) FROM operation_tasks WHERE target LIKE ?`, prefix+"%").Scan(&count); err != nil || count != 2 {
		t.Fatal("wrong persisted batch size", err)
	}
	if err = s.queryRowContext(ctx, `SELECT COUNT(*) FROM operation_task_events e JOIN operation_tasks t ON t.id=e.task_id WHERE t.target LIKE ?`, prefix+"%").Scan(&count); err != nil || count != 2 {
		t.Fatal("initial events did not commit once", err)
	}
	// This constraint exists only in the explicitly isolated test database.
	constraint := "txt_import_atomic_fixture"
	_, err = s.execContext(ctx, `ALTER TABLE operation_tasks ADD CONSTRAINT `+constraint+` CHECK (title <> 'force_txt_import_failure')`)
	if err != nil {
		t.Fatal(err)
	}
	defer s.execContext(ctx, `ALTER TABLE operation_tasks DROP CONSTRAINT `+constraint)
	bad := makeTasks()
	bad[0].Target = prefix + "c@example.invalid"
	bad[1].Target = prefix + "d@example.invalid"
	bad[1].Title = "force_txt_import_failure"
	if _, err = s.CreateOperationTaskBatch(ctx, bad); err == nil {
		t.Fatal("unexpected storage failure accepted")
	}
	if err = s.queryRowContext(ctx, `SELECT COUNT(*) FROM operation_tasks WHERE target IN (?,?)`, bad[0].Target, bad[1].Target).Scan(&count); err != nil || count != 0 {
		t.Fatal("failed import persisted a partial batch", err)
	}
}
