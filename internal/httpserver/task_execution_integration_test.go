package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"icloud-api/internal/config"
	"icloud-api/internal/domain"
	"icloud-api/internal/store"
)

func TestTaskCenterExecutionPostgresSharedConcurrency(t *testing.T) {
	dsn := os.Getenv("ICLOUD_TASK_CENTER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated task-center database not supplied")
	}
	st, err := store.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	gate := make(chan struct{})
	var closeGate sync.Once
	defer closeGate.Do(func() { close(gate) })
	started := make(chan struct{}, 6)
	var active, peak atomic.Int32
	s := &Server{store: st, now: time.Now, cfg: config.Config{TaskCenterEnabled: true, TaskCenterConcurrency: 5}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	s.sync = func(int64) error {
		n := active.Add(1)
		for old := peak.Load(); n > old; old = peak.Load() {
			if peak.CompareAndSwap(old, n) {
				break
			}
		}
		started <- struct{}{}
		select {
		case <-gate:
		case <-ctx.Done():
		}
		active.Add(-1)
		return ctx.Err()
	}
	items := []store.BatchJobItem{}
	prefix := uuid.NewString()
	for i := 0; i < 6; i++ {
		a, e := st.CreateAccount(ctx, domain.Account{Email: fmt.Sprintf("%s-%d@example.invalid", prefix, i), MailboxType: domain.MailboxTypeICloud, ReceiveMode: domain.ReceiveModeNone, AccountRole: "primary", Enabled: true})
		if e != nil {
			t.Fatal(e)
		}
		defer st.DeleteAccount(context.Background(), a.ID)
		items = append(items, store.BatchJobItem{AccountID: a.ID, TargetLabel: "isolated fixture"})
	}
	job, _, err := st.CreateBatchJob(ctx, store.BatchJob{Kind: "account_sync", CreatedByAdminID: 1, CreatedByUsername: "integration", PayloadFingerprint: prefix, OptionsJSON: `{}`, ShardSize: 10, MaxAttempts: 1}, items)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate two onboarding operations holding slots in the same live pool.
	a, _ := s.executionPool().acquire(ctx)
	b, _ := s.executionPool().acquire(ctx)
	defer a()
	defer b()
	done := make(chan error, 1)
	go func() { done <- s.ProcessBatchJobsOnce(ctx) }()
	for i := 0; i < 3; i++ {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("three batch tasks did not start alongside two logins")
		}
	}
	select {
	case <-started:
		t.Fatal("batch pool bypassed shared limit")
	case <-time.After(30 * time.Millisecond):
	}
	a()
	b()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("released login slots were not reused")
		}
	}
	if peak.Load() != 5 {
		t.Fatalf("actual batch execution peak=%d", peak.Load())
	}
	closeGate.Do(func() { close(gate) })
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("batch worker did not drain")
	}
	finished, _, err := st.GetBatchJob(ctx, job.ID)
	if err != nil || finished.CompletedItems != 6 {
		t.Fatalf("batch did not complete all six items: %+v %v", finished, err)
	}
}

func TestTaskCenterExecutionSettingsHTTPPostgres(t *testing.T) {
	dsn := os.Getenv("ICLOUD_TASK_CENTER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated task-center database not supplied")
	}
	st, err := store.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{store: st, now: time.Now, cfg: config.Config{TaskCenterConcurrency: 5}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	request := func(n int, allowed bool) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		body, _ := json.Marshal(map[string]int{"concurrency": n})
		c.Request = httptest.NewRequest("PUT", "/task-center/settings", strings.NewReader(string(body)))
		c.Request.Header.Set("Content-Type", "application/json")
		p := map[int64]map[string]bool{}
		if allowed {
			p[0] = map[string]bool{"manage_account": true, "approve_signin": true}
		}
		c.Set(sessionKey, domain.Session{AdminID: 1, Username: "integration"})
		c.Set(adminGrantSnapshotKey, &adminGrantSnapshot{adminID: 1, configured: true, permissions: p})
		s.adminSaveTaskCenterSettings(c)
		return w
	}
	for _, n := range []int{0, 21} {
		if w := request(n, true); w.Code != 400 {
			t.Fatalf("invalid concurrency %d accepted: %d", n, w.Code)
		}
	}
	if w := request(3, false); w.Code != 403 {
		t.Fatalf("restricted update accepted: %d", w.Code)
	}
	if w := request(3, true); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	limit, _ := s.executionPool().snapshot()
	if limit != 3 {
		t.Fatal("save did not immediately affect pool")
	}
	restarted := &Server{store: st, cfg: config.Config{TaskCenterConcurrency: 5}, logger: s.logger}
	restarted.loadTaskCenterConcurrency(context.Background())
	limit, _ = restarted.executionPool().snapshot()
	if limit != 3 {
		t.Fatal("saved concurrency lost after server restart")
	}
	if w := request(5, true); w.Code != 200 {
		t.Fatal("restore default failed")
	}
}
