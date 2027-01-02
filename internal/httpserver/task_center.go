package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"icloud-api/internal/applog"
	"icloud-api/internal/store"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type taskCenterItem struct {
	ID            string     `json:"id"`
	Source        string     `json:"source"`
	NativeID      string     `json:"native_id"`
	Kind          string     `json:"kind"`
	Title         string     `json:"title"`
	Status        string     `json:"status"`
	AccountID     int64      `json:"account_id"`
	Target        string     `json:"target"`
	RequestID     string     `json:"request_id"`
	Progress      int        `json:"progress"`
	Indeterminate bool       `json:"indeterminate"`
	Completed     int        `json:"completed"`
	Total         int        `json:"total"`
	Failed        int        `json:"failed"`
	Stage         string     `json:"stage"`
	Attempts      int        `json:"attempts"`
	ErrorCode     string     `json:"error_code"`
	ErrorMessage  string     `json:"error_message"`
	CanRetry      bool       `json:"can_retry"`
	CanVerify     bool       `json:"can_verify"`
	DetailPath    string     `json:"detail_path"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	StartedAt     *time.Time `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
}

func taskState(raw string) string {
	switch raw {
	case "pending", "queued", "scheduled", "idle":
		return "queued"
	case "completed", "succeeded", "success", "authenticated", "ready", "delivered":
		return "succeeded"
	case "failed", "dead_letter", "interrupted", "review":
		return "failed"
	case "waiting", "paused", "backoff", "waiting_demand", "verification_required", "action_required", "cooldown":
		return "waiting"
	case "stopped", "cancelled", "disabled":
		return "cancelled"
	default:
		return raw
	}
}
func taskKindTitle(kind string) string {
	if t := map[string]string{"auto_create": "定时创建隐私邮箱", "auto_login_icloud_web": "iCloud 网页会话保活", "auto_login_apple_account": "Apple 管理会话保活", "webhook_delivery": "Webhook 投递"}[kind]; t != "" {
		return t
	}
	if t := map[string]string{"account_onboard": "添加 Apple 账号", "alias_create": "创建隐私邮箱", "alias_delete": "删除隐私邮箱", "account_sync": "同步账号", "account_doctor": "账号巡检", "pool_retirement": "邮箱池回收", "aps_heartbeat": "设备心跳", "device_registration": "可信设备注册", "native_session_renewal": "原生会话续期", "session_restore": "会话恢复", "business_snapshot": "业务状态同步", "aps_certificate_rotation": "设备证书续期"}[kind]; t != "" {
		return t
	}
	return kind
}
func (s *Server) operationTaskDTO(t store.OperationTask) taskCenterItem {
	item := taskCenterItem{ID: "operation~" + t.ID, Source: "operation", NativeID: t.ID, Kind: t.Kind, Title: t.Title, Status: t.Status, AccountID: t.AccountID, Target: t.Target, RequestID: t.RequestID, Progress: t.Progress, Stage: t.Stage, Attempts: t.Attempts, ErrorCode: t.ErrorCode, ErrorMessage: t.ErrorMessage, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, StartedAt: t.StartedAt, FinishedAt: t.FinishedAt}
	item.CanRetry = t.Kind == "account_onboard" && t.Status == "failed" && t.PayloadCiphertext != "" && t.Attempts < 5
	item.CanVerify = t.Kind == "account_onboard" && t.Status == "waiting"
	if t.AccountID > 0 {
		item.DetailPath = "/accounts/" + strconv.FormatInt(t.AccountID, 10)
	}
	return item
}
func (s *Server) taskCenterItems(c *gin.Context) ([]taskCenterItem, error) {
	ctx := c.Request.Context()
	grants, err := s.adminAPIGrantSnapshot(c)
	if err != nil {
		return nil, err
	}
	adminID := mustSession(c).AdminID
	allowed := func(accountID, owner int64) bool {
		if accountID > 0 {
			return grants.allows(accountID, adminPermissionView)
		}
		return owner == adminID || grants.allows(0, adminPermissionView)
	}
	out := []taskCenterItem{}
	ops, err := s.store.ListOperationTasks(ctx)
	if err != nil {
		return nil, err
	}
	for _, t := range ops {
		if !allowed(t.AccountID, t.AdminID) {
			continue
		}
		// A verification completed from the existing approvals page also closes
		// its task once persisted native/device state confirms successful setup.
		if t.Kind == "account_onboard" && t.Status == "waiting" && t.AccountID > 0 && s.familyService != nil {
			if local, e := s.familyService.GetLocalDeviceStatus(ctx, t.AccountID); e == nil && local.OnboardingCompleted && local.NativeSessionStatus == "authenticated" {
				t.Status, t.Progress, t.Stage = "succeeded", 100, "ready"
				t.ErrorCode, t.ErrorMessage = "", ""
				finished := s.now().UTC()
				t.FinishedAt = &finished
				if e = s.store.UpdateOperationTask(ctx, t); e == nil {
					_ = s.store.AppendTaskEvent(ctx, t.ID, "success", "ready", "已确认待办验证中完成的设备接入，会话已认证")
				}
			}
		}
		item := s.operationTaskDTO(t)
		item.CanRetry = item.CanRetry && grants.allows(0, adminPermissionManageAccount) && grants.allows(0, adminPermissionApproveSignin)
		item.CanVerify = item.CanVerify && t.AdminID == adminID && grants.allows(t.AccountID, adminPermissionApproveSignin) && grants.allows(t.AccountID, adminPermissionManageAccount)
		out = append(out, item)
	}
	batches, err := s.store.ListBatchJobs(ctx)
	if err != nil {
		return nil, err
	}
	for _, j := range batches {
		_, items, e := s.store.GetBatchJob(ctx, j.ID)
		if e != nil {
			return nil, e
		}
		ok, e := s.batchAuthorized(ctx, adminID, j, items, true)
		if e != nil {
			return nil, e
		}
		if !ok {
			continue
		}
		control, e := s.batchAuthorized(ctx, adminID, j, items, false)
		if e != nil {
			return nil, e
		}
		id := strconv.FormatInt(j.ID, 10)
		out = append(out, taskCenterItem{ID: "batch~" + id, NativeID: id, Source: "batch", Kind: j.Kind, Title: taskKindTitle(j.Kind), Status: taskState(j.Status), Progress: int(j.ProgressPct), Completed: j.CompletedItems, Total: j.TotalItems, Failed: j.FailedItems + j.DeadLetterItems, CanRetry: control && j.DeadLetterItems > 0, ErrorMessage: j.LastError, DetailPath: "/tasks?job=" + id, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt})
	}
	runtime, err := s.store.TaskCenterRuntimeJobs(ctx)
	if err != nil {
		return nil, err
	}
	for _, j := range runtime {
		if !allowed(j.AccountID, 0) {
			continue
		}
		status := taskState(j.Status)
		stage := "定时任务，等待下一次调度"
		progress := 0
		switch status {
		case "running":
			stage = "执行中"
		case "succeeded":
			stage, progress = "已完成", 100
		case "failed":
			stage = "执行失败"
		case "cancelled":
			stage = "已取消 / 停用"
		}
		if j.LastErrorCode != "" && status != "succeeded" && status != "cancelled" {
			stage = "调度错误 / 退避等待"
			if status == "queued" {
				status = "waiting"
			}
		}
		out = append(out, taskCenterItem{ID: "runtime~" + j.ID, NativeID: j.ID, Source: "runtime", Kind: j.JobType, Title: taskKindTitle(j.JobType), Status: status, AccountID: j.AccountID, Progress: progress, Stage: stage, Indeterminate: status == "running", Attempts: j.Attempts, ErrorCode: j.LastErrorCode, ErrorMessage: j.LastErrorMessage, CanRetry: (j.Status == "failed" || j.Status == "dead_letter") && grants.allows(j.AccountID, adminPermissionManageAccount), CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, DetailPath: "/accounts/" + strconv.FormatInt(j.AccountID, 10)})
	}
	special, err := s.store.TaskCenterSpecializedJobs(ctx)
	if err != nil {
		return nil, err
	}
	for _, j := range special {
		if !allowed(j.AccountID, j.AdminID) {
			continue
		}
		state := taskState(j.Status)
		p := 0
		if j.Total > 0 {
			p = 100 * j.Completed / j.Total
		}
		if state == "succeeded" {
			p = 100
		}
		item := taskCenterItem{ID: j.Source + "~" + j.ID, NativeID: j.ID, Source: j.Source, Kind: j.Kind, Title: taskKindTitle(j.Kind), Status: state, AccountID: j.AccountID, Total: j.Total, Completed: j.Completed, Progress: p, ErrorMessage: j.Error, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt, DetailPath: "/tasks", CanRetry: j.Source == "creation" && state == "failed" && j.Total > j.Completed && grants.allows(j.AccountID, adminPermissionWriteHMEFamily)}
		if j.AccountID > 0 {
			item.DetailPath = "/accounts/" + strconv.FormatInt(j.AccountID, 10)
		}
		if j.Source == "webhook" {
			item.CanRetry = state == "failed" && grants.allows(0, adminPermissionManageAccount)
			item.DetailPath = "/observability"
		}
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt.Equal(out[j].UpdatedAt) {
			return out[i].ID > out[j].ID
		}
		return out[i].UpdatedAt.After(out[j].UpdatedAt)
	})
	return out, nil
}
func (s *Server) adminListTaskCenter(c *gin.Context) {
	items, err := s.taskCenterItems(c)
	if err != nil {
		s.writeAdminAPIInternalError(c, err)
		return
	}
	counts := map[string]int{"all": len(items), "queued": 0, "running": 0, "waiting": 0, "failed": 0, "succeeded": 0, "cancelled": 0}
	for _, t := range items {
		counts[t.Status]++
	}
	status, source, q := c.Query("status"), c.Query("source"), strings.ToLower(c.Query("q"))
	filtered := []taskCenterItem{}
	for _, t := range items {
		if status != "" && t.Status != status || source != "" && t.Source != source {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(t.Title+" "+t.Target+" "+t.ID+" "+t.RequestID+" "+strconv.FormatInt(t.AccountID, 10)), q) {
			continue
		}
		filtered = append(filtered, t)
	}
	page, pagination, ok := batchPage(c, filtered, 30)
	if !ok {
		return
	}
	writeAdminAPIData(c, 200, gin.H{"items": page, "pagination": pagination, "counts": counts, "checked_at": s.now().UTC(), "history_limit_per_source": 2000, "execution": s.taskExecutionStatus()})
}
func (s *Server) visibleTask(c *gin.Context) (taskCenterItem, bool) {
	items, err := s.taskCenterItems(c)
	if err != nil {
		s.writeAdminAPIInternalError(c, err)
		return taskCenterItem{}, false
	}
	for _, t := range items {
		if t.ID == c.Param("taskID") {
			return t, true
		}
	}
	writeAdminAPIError(c, 404, "NOT_FOUND", "任务不存在")
	return taskCenterItem{}, false
}
func (s *Server) adminGetTaskCenter(c *gin.Context) {
	t, ok := s.visibleTask(c)
	if !ok {
		return
	}
	ctx := c.Request.Context()
	events := []store.TaskEvent{}
	details := any(nil)
	result := any(nil)
	if t.Source == "operation" {
		v, err := s.store.GetOperationTask(ctx, t.NativeID)
		if err != nil {
			s.writeAdminAPIStoreReadError(c, err)
			return
		}
		after, valid := adminAPIQueryInt(c, "after", 0, 0, 1_000_000_000)
		if !valid {
			return
		}
		events, err = s.store.ListTaskEvents(ctx, t.NativeID, int64(after))
		if err != nil {
			s.writeAdminAPIInternalError(c, err)
			return
		}
		if v.Kind == "account_onboard" && v.AdminID == mustSession(c).AdminID {
			var r map[string]any
			if json.Unmarshal([]byte(v.ResultJSON), &r) == nil {
				delete(r, "challenge_id")
				result = r
			}
		}
	} else if t.Source == "batch" {
		id, _ := strconv.ParseInt(t.NativeID, 10, 64)
		_, items, err := s.store.GetBatchJob(ctx, id)
		if err != nil {
			s.writeAdminAPIStoreReadError(c, err)
			return
		}
		details = items
		for _, i := range items {
			msg := i.ResultSummary
			if i.ErrorMessage != "" {
				msg = i.ErrorMessage
			}
			if msg == "" {
				msg = "目标状态：" + i.Status
			}
			events = append(events, store.TaskEvent{ID: i.ID, Level: i.Status, Stage: i.TargetLabel, Message: msg, CreatedAt: i.UpdatedAt})
		}
	} else {
		rows, err := s.store.TaskCenterSpecializedDetails(ctx, t.Source, t.NativeID)
		if err != nil {
			s.writeAdminAPIStoreReadError(c, err)
			return
		}
		for i, row := range rows {
			label, _ := row["target_label"].(string)
			if label == "" {
				label, _ = row["address"].(string)
			}
			message, _ := row["error_message"].(string)
			if message == "" {
				message, _ = row["message"].(string)
			}
			if message == "" {
				message = "目标执行状态已保存"
			}
			if _, ok := row["target_label"]; !ok {
				row["target_label"] = label
			}
			if _, ok := row["seq"]; !ok {
				row["seq"] = i + 1
			}
			if _, ok := row["status"]; !ok {
				if deleted, ok := row["deleted"].(bool); ok {
					if deleted {
						row["status"] = "succeeded"
					} else {
						row["status"] = "failed"
					}
				} else {
					row["status"] = "succeeded"
				}
			}
			events = append(events, store.TaskEvent{ID: int64(i + 1), Level: "info", Stage: label, Message: message, CreatedAt: t.UpdatedAt})
		}
		details = rows
		events = append(events, store.TaskEvent{Level: "info", Stage: t.Stage, Message: "任务由原有调度器执行；当前状态：" + t.Status, CreatedAt: t.UpdatedAt})
		if t.ErrorMessage != "" {
			events = append(events, store.TaskEvent{Level: "error", Stage: "error", Message: t.ErrorMessage, CreatedAt: t.UpdatedAt})
		}
	}
	runtimeLogs := []adminAPIApplicationLogDTO{}
	if s.applicationLogs != nil && (t.AccountID > 0 || t.RequestID != "") {
		filter := applog.Filter{Limit: 300}
		if t.AccountID > 0 {
			filter.AccountID = &t.AccountID
		} else {
			filter.Query = t.RequestID
		}
		for _, entry := range s.applicationLogs.List(filter).Items {
			if entry.Time.Before(t.CreatedAt) || t.FinishedAt != nil && entry.Time.After(t.FinishedAt.Add(time.Second)) {
				continue
			}
			if t.AccountID == 0 && entry.Fields["request_id"] != t.RequestID {
				continue
			}
			runtimeLogs = append(runtimeLogs, adminAPIApplicationLogFromEntry(entry))
		}
	}
	writeAdminAPIData(c, 200, gin.H{"task": t, "events": events, "items": details, "result": result, "runtime_logs": runtimeLogs})
}
func (s *Server) adminRetryTaskCenter(c *gin.Context) {
	t, ok := s.visibleTask(c)
	if !ok {
		return
	}
	if !t.CanRetry {
		writeAdminAPIError(c, 409, "TASK_NOT_RETRYABLE", "任务仍在运行、权限不足或需要回到原功能确认后重试")
		return
	}
	ctx := c.Request.Context()
	var err error
	switch t.Source {
	case "webhook":
		id, _ := strconv.ParseInt(t.NativeID, 10, 64)
		err = s.store.ReplayWebhookDelivery(ctx, id)
		if err == nil {
			s.WakeWebhookDispatcher()
		}
	case "operation":
		err = s.store.RetryOperationTask(ctx, t.NativeID)
		if err == nil {
			_ = s.store.AppendTaskEvent(ctx, t.NativeID, "info", "retry", "操作员已重跑失败任务，将先检查现有设备与会话，避免重复创建")
		}
	case "batch":
		id, _ := strconv.ParseInt(t.NativeID, 10, 64)
		_, err = s.store.ControlBatchJob(ctx, id, "retry-dead-letter")
		if err == nil {
			s.notifyBatchJobs()
		}
	case "runtime":
		state, e := s.store.GetAccountRiskState(ctx, t.AccountID)
		if e == nil && state.State == "frozen_locked" {
			writeAdminAPIError(c, 409, "ACCOUNT_LOCKED", "锁定账号不可重跑")
			return
		}
		err = s.store.RetryTaskCenterRuntimeJob(ctx, t.NativeID, t.AccountID)
	case "creation":
		n := min(100, max(0, t.Total-t.Completed))
		items := make([]store.BatchJobItem, n)
		for i := range items {
			items[i] = store.BatchJobItem{AccountID: t.AccountID, TargetID: t.AccountID, TargetLabel: "重跑失败的创建任务"}
		}
		session := mustSession(c)
		options := store.TaskResultJSON(batchJobRequest{Kind: "alias_create", ShardSize: 1, MaxAttempts: 1, CountPerAccount: 1})
		_, _, err = s.store.CreateBatchJob(ctx, store.BatchJob{Kind: "alias_create", CreatedByAdminID: session.AdminID, CreatedByUsername: session.Username, PayloadFingerprint: uuid.NewString(), OptionsJSON: options, ShardSize: 1, MaxAttempts: 1}, items)
		if err == nil {
			s.notifyBatchJobs()
		}
	default:
		writeAdminAPIError(c, 409, "TASK_NOT_RETRYABLE", "请在原功能页确认后重试")
		return
	}
	if err != nil {
		s.batchError(c, err)
		return
	}
	writeAdminAPIData(c, 202, gin.H{"status": "queued", "task_id": t.ID})
}
func (s *Server) adminVerifyOnboardTask(c *gin.Context) {
	t, ok := s.visibleTask(c)
	if !ok {
		return
	}
	if !t.CanVerify {
		writeAdminAPIError(c, 409, "TASK_NOT_WAITING", "任务未在等待验证码或不是当前操作员发起")
		return
	}
	var input struct {
		Code    string `json:"code"`
		Method  string `json:"method"`
		PhoneID int    `json:"phone_id"`
	}
	if !decodeAdminAPIJSON(c, &input) {
		return
	}
	if len(input.Code) != 6 || strings.IndexFunc(input.Code, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "请输入 6 位验证码")
		return
	}
	ctx := c.Request.Context()
	task, err := s.store.GetOperationTask(ctx, t.NativeID)
	if err != nil {
		s.writeAdminAPIStoreReadError(c, err)
		return
	}
	var r struct {
		ChallengeID string `json:"challenge_id"`
		Method      string `json:"method"`
		CodeMethod  string `json:"code_method"`
	}
	if json.Unmarshal([]byte(task.ResultJSON), &r) != nil || r.ChallengeID == "" {
		writeAdminAPIError(c, 409, "CHALLENGE_EXPIRED", "验证已过期，请在账号详情继续登录")
		return
	}
	if input.Method == "" {
		input.Method = r.Method
	}
	if input.Method == "" {
		input.Method = "trusted_device"
	}
	if r.CodeMethod == "trusted_device" && input.Method != "trusted_device" {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "此任务使用设备码验证，请提交设备码")
		return
	}
	release, err := s.executionPool().acquire(ctx)
	if err != nil {
		s.writeAdminAPIInternalError(c, err)
		return
	}
	defer release()
	if input.Method == "trusted_device" {
		input.PhoneID = 0
	}
	if err = s.store.BeginOperationTaskVerification(ctx, task.ID); err != nil {
		s.batchError(c, err)
		return
	}
	task.Status = "running"
	result, err := s.familyService.VerifyDeviceOnboard(ctx, task.AccountID, mustSession(c).AdminID, r.ChallengeID, input.Code, input.Method, input.PhoneID)
	input.Code = ""
	if err != nil {
		task.Status = "waiting"
		_ = s.store.UpdateOperationTask(context.WithoutCancel(ctx), task)
		s.writeDeviceFirstError(c, err)
		return
	}
	if result.ChallengeID != "" {
		task.Status = "waiting"
		task.ResultJSON = onboardTaskResult(result, r.CodeMethod)
		err = s.store.UpdateOperationTask(ctx, task)
	} else {
		err = s.completeOnboardTask(ctx, &task, result)
	}
	if err != nil {
		s.writeAdminAPIInternalError(c, err)
		return
	}
	writeAdminAPIData(c, 200, gin.H{"task": s.operationTaskDTO(task)})
}

// Request observations contain route templates and response status only. Bodies,
// query strings, passwords, code URLs and OTPs are deliberately never recorded.
func (s *Server) adminTaskObservation() gin.HandlerFunc {
	return func(c *gin.Context) {
		if !s.cfg.TaskCenterEnabled {
			c.Next()
			return
		}
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
			c.Next()
			return
		}
		route := c.FullPath()
		i := strings.LastIndex(route, "/api/v1")
		if i < 0 {
			c.Next()
			return
		}
		route = route[i+len("/api/v1"):]
		if strings.HasPrefix(route, "/task-center") || strings.HasPrefix(route, "/auth/") || strings.HasPrefix(route, "/admin/") {
			c.Next()
			return
		}
		session := mustSession(c)
		accountID := int64(0)
		if strings.HasPrefix(route, "/accounts/:id") {
			accountID, _ = strconv.ParseInt(c.Param("id"), 10, 64)
		}
		t, err := s.store.CreateOperationTask(c.Request.Context(), store.OperationTask{ID: uuid.NewString(), Kind: "request", Title: taskRequestTitle(c.Request.Method, route), Status: "running", AdminID: session.AdminID, AccountID: accountID, RequestID: requestID(c)})
		if err != nil {
			c.Next()
			return
		}
		_ = s.store.AppendTaskEvent(c.Request.Context(), t.ID, "info", "request", c.Request.Method+" "+route+" 操作已开始")
		c.Next()
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 5*time.Second)
		defer cancel()
		t.Status, t.Progress, t.Stage = "succeeded", 100, "completed"
		message := fmt.Sprintf("请求完成，HTTP %d", c.Writer.Status())
		if c.Writer.Status() >= 400 {
			t.Status, t.ErrorCode, t.ErrorMessage = "failed", "HTTP_"+strconv.Itoa(c.Writer.Status()), "请求失败；可通过请求编号在日志与审计中定位"
			message = t.ErrorMessage
		}
		if c.Writer.Status() == 202 {
			t.Status, t.Progress, t.Stage = "submitted", 0, "submitted"
			message = "请求已受理；异步执行进度请查看同页对应的批量或专项任务"
		}
		_ = s.store.UpdateOperationTask(ctx, t)
		_ = s.store.AppendTaskEvent(ctx, t.ID, "info", t.Stage, message)
	}
}

func taskRequestTitle(method, route string) string {
	for _, v := range []struct{ suffix, title string }{
		{"/device-onboard", "设备接入"}, {"/device-onboard/verify", "验证设备接入"}, {"/apple-native-auth", "原生设备登录"}, {"/apple-native-auth/verify", "原生登录验证"},
		{"/aliases/sync", "同步隐私邮箱目录"}, {"/aliases/creation-job", "创建隐私邮箱"}, {"/aliases/auto-create", "设置自动创建"}, {"/self-heal/probe", "账号自愈检查"},
		{"/family/refresh", "刷新家庭共享"}, {"/family/join-organizer", "加入主号家庭"}, {"/family/members/add", "添加家庭成员"}, {"/family/members/remove", "移除家庭成员"},
		{"/icloud-plus/subscribe", "订阅 iCloud+ 套餐"}, {"/icloud-plus/gift-card/redeem", "兑换礼品卡"}, {"/icloud-plus/store-session", "连接 Apple 商店"},
		{"/icloud-mail/activate", "激活 iCloud"}, {"/icloud-mail/create", "创建 iCloud 原生邮箱"}, {"/hme-forwarding", "切换邮箱转发"}, {"/apple-device/code", "生成设备动态码"},
	} {
		if strings.HasSuffix(route, v.suffix) {
			return v.title
		}
	}
	return method + " " + route
}
