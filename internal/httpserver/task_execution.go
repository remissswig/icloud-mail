package httpserver

import (
	"context"
	"fmt"
	"sync"

	"github.com/gin-gonic/gin"
)

// One pool bounds account onboarding and batch item execution together. Lowering
// the limit drains existing work naturally; it never interrupts verification.
type taskExecutionPool struct {
	mu            sync.Mutex
	limit, active int
	changed       chan struct{}
}

func newTaskExecutionPool(n int) *taskExecutionPool {
	if n < 1 || n > 20 {
		n = 5
	}
	return &taskExecutionPool{limit: n, changed: make(chan struct{})}
}
func (p *taskExecutionPool) notifyLocked() { close(p.changed); p.changed = make(chan struct{}) }
func (p *taskExecutionPool) setLimit(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.limit = n
	p.notifyLocked()
}
func (p *taskExecutionPool) snapshot() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.limit, p.active
}
func (p *taskExecutionPool) acquire(ctx context.Context) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.active < p.limit {
			p.active++
			p.mu.Unlock()
			var once sync.Once
			return func() { once.Do(func() { p.mu.Lock(); p.active--; p.notifyLocked(); p.mu.Unlock() }) }, nil
		}
		changed := p.changed
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}
func (s *Server) executionPool() *taskExecutionPool {
	s.taskPoolOnce.Do(func() { s.taskPool = newTaskExecutionPool(s.cfg.TaskCenterConcurrency) })
	return s.taskPool
}
func (s *Server) loadTaskCenterConcurrency(ctx context.Context) {
	s.taskSettingsMu.Lock()
	defer s.taskSettingsMu.Unlock()
	n, err := s.store.GetTaskCenterConcurrency(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.logger.Error("任务并发设置读取失败，使用当前并发限制")
		}
		return
	}
	if n > 0 {
		s.executionPool().setLimit(n)
	}
}
func (s *Server) taskExecutionStatus() gin.H {
	limit, active := s.executionPool().snapshot()
	return gin.H{"concurrency": limit, "active": active, "enabled": s.cfg.TaskCenterEnabled, "min": 1, "max": 20, "scope": "account_onboard_and_batch_items"}
}
func (s *Server) adminSaveTaskCenterSettings(c *gin.Context) {
	if !s.adminAPIRequireAccountPermission(c, 0, adminPermissionManageAccount) || !s.adminAPIRequireAccountPermission(c, 0, adminPermissionApproveSignin) {
		return
	}
	var input struct {
		Concurrency int `json:"concurrency"`
	}
	if !decodeAdminAPIJSON(c, &input) {
		return
	}
	if input.Concurrency < 1 || input.Concurrency > 20 {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "任务并发数应为 1 到 20 的整数")
		return
	}
	s.taskSettingsMu.Lock()
	defer s.taskSettingsMu.Unlock()
	if err := s.store.SaveTaskCenterConcurrency(c.Request.Context(), input.Concurrency, mustSession(c).AdminID); err != nil {
		s.writeAdminAPIInternalError(c, err)
		return
	}
	s.executionPool().setLimit(input.Concurrency)
	admin := mustSession(c)
	s.audit(c, &admin.AdminID, admin.Username, "task_center.concurrency", "system_setting", "task_center_execution", "success", fmt.Sprintf("concurrency=%d", input.Concurrency))
	writeAdminAPIData(c, 200, s.taskExecutionStatus())
}
