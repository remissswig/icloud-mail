package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

var ErrOperationTaskActive = errors.New("operation task already active")

// OperationTask persists operator work independently of the initiating HTTP request.
// The payload is encrypted by the service; it is never included in public DTOs.
type OperationTask struct {
	ID                string     `json:"id"`
	Kind              string     `json:"kind"`
	Title             string     `json:"title"`
	Status            string     `json:"status"`
	AdminID           int64      `json:"admin_id"`
	AccountID         int64      `json:"account_id"`
	Target            string     `json:"target"`
	RequestID         string     `json:"request_id"`
	PayloadCiphertext string     `json:"-"`
	ResultJSON        string     `json:"-"`
	Attempts          int        `json:"attempts"`
	Progress          int        `json:"progress"`
	Stage             string     `json:"stage"`
	ErrorCode         string     `json:"error_code"`
	ErrorMessage      string     `json:"error_message"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	StartedAt         *time.Time `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at"`
}

type TaskEvent struct {
	ID        int64     `json:"id"`
	Level     string    `json:"level"`
	Stage     string    `json:"stage"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) migrateTaskCenter(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS operation_tasks (
		id TEXT PRIMARY KEY,kind TEXT NOT NULL,title TEXT NOT NULL,status TEXT NOT NULL,
		admin_id BIGINT NOT NULL,account_id BIGINT NOT NULL DEFAULT 0,target TEXT NOT NULL DEFAULT '',request_id TEXT NOT NULL DEFAULT '',
		payload_ciphertext TEXT NOT NULL DEFAULT '',result_json TEXT NOT NULL DEFAULT '{}',attempts INTEGER NOT NULL DEFAULT 0,
		progress INTEGER NOT NULL DEFAULT 0,stage TEXT NOT NULL DEFAULT '',error_code TEXT NOT NULL DEFAULT '',error_message TEXT NOT NULL DEFAULT '',
		created_at BIGINT NOT NULL,updated_at BIGINT NOT NULL,started_at BIGINT NOT NULL DEFAULT 0,finished_at BIGINT NOT NULL DEFAULT 0,lease_until BIGINT NOT NULL DEFAULT 0)`,
		`CREATE INDEX IF NOT EXISTS operation_tasks_recent ON operation_tasks(updated_at DESC,id)`,
		`CREATE INDEX IF NOT EXISTS operation_tasks_claim ON operation_tasks(created_at) WHERE status='queued'`,
		`CREATE INDEX IF NOT EXISTS operation_tasks_admin ON operation_tasks(admin_id,created_at DESC)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS operation_tasks_one_active_login ON operation_tasks(lower(target)) WHERE kind='account_onboard' AND status IN ('queued','running','waiting')`,
		`CREATE TABLE IF NOT EXISTS operation_task_events (id BIGSERIAL PRIMARY KEY,task_id TEXT NOT NULL REFERENCES operation_tasks(id) ON DELETE CASCADE,
		level TEXT NOT NULL,stage TEXT NOT NULL,message TEXT NOT NULL,created_at BIGINT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS operation_task_events_task ON operation_task_events(task_id,id)`,
	} {
		if _, err := s.txExecContext(ctx, tx, q); err != nil {
			return err
		}
	}
	return nil
}

const operationTaskColumns = `id,kind,title,status,admin_id,account_id,target,request_id,payload_ciphertext,result_json,attempts,progress,stage,error_code,error_message,created_at,updated_at,started_at,finished_at`

func scanOperationTask(row rowScanner) (t OperationTask, err error) {
	var created, updated, started, finished int64
	err = row.Scan(&t.ID, &t.Kind, &t.Title, &t.Status, &t.AdminID, &t.AccountID, &t.Target, &t.RequestID, &t.PayloadCiphertext, &t.ResultJSON, &t.Attempts, &t.Progress, &t.Stage, &t.ErrorCode, &t.ErrorMessage, &created, &updated, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	t.CreatedAt, t.UpdatedAt = time.Unix(0, created).UTC(), time.Unix(0, updated).UTC()
	t.StartedAt, t.FinishedAt = batchTime(started), batchTime(finished)
	return
}
func (s *Store) CreateOperationTask(ctx context.Context, t OperationTask) (OperationTask, error) {
	now := timestamp(s.now())
	if t.Status == "" {
		t.Status = "queued"
	}
	started := int64(0)
	if t.Status == "running" {
		started = now
	}
	_, err := s.execContext(ctx, `INSERT INTO operation_tasks(id,kind,title,status,admin_id,account_id,target,request_id,payload_ciphertext,created_at,updated_at,started_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, t.ID, t.Kind, t.Title, t.Status, t.AdminID, t.AccountID, t.Target, t.RequestID, t.PayloadCiphertext, now, now, started)
	if isUniqueConstraintError(err) {
		return t, ErrOperationTaskActive
	}
	if err != nil {
		return t, err
	}
	return s.GetOperationTask(ctx, t.ID)
}
func (s *Store) GetOperationTask(ctx context.Context, id string) (OperationTask, error) {
	return scanOperationTask(s.queryRowContext(ctx, `SELECT `+operationTaskColumns+` FROM operation_tasks WHERE id=?`, id))
}
func (s *Store) ListOperationTasks(ctx context.Context) ([]OperationTask, error) {
	rows, err := s.queryContext(ctx, `SELECT `+operationTaskColumns+` FROM operation_tasks ORDER BY updated_at DESC LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	return collectBatchRows(rows, scanOperationTask)
}
func (s *Store) ClaimOperationTask(ctx context.Context) (OperationTask, error) {
	now := timestamp(s.now())
	// An interrupted worker is visible as a failure, never silently replayed against Apple.
	_, err := s.execContext(ctx, `UPDATE operation_tasks SET status='failed',stage='interrupted',error_code='TASK_INTERRUPTED',error_message='执行服务中断，可检查账号状态后重跑',updated_at=?,finished_at=? WHERE kind='account_onboard' AND status='running' AND lease_until<?`, now, now, now)
	if err != nil {
		return OperationTask{}, err
	}
	_, err = s.execContext(ctx, `UPDATE operation_tasks SET status='failed',stage='interrupted',error_code='REQUEST_INTERRUPTED',error_message='请求未记录最终结果，请在关联功能页核对后继续',updated_at=?,finished_at=? WHERE kind='request' AND status='running' AND updated_at<?`, now, now, timestamp(s.now().Add(-12*time.Minute)))
	if err != nil {
		return OperationTask{}, err
	}
	_, err = s.execContext(ctx, `UPDATE operation_tasks SET status='failed',stage='verification_expired',error_code='VERIFICATION_EXPIRED',error_message='等待验证已过期，可在账号详情继续或重跑任务',updated_at=?,finished_at=? WHERE kind='account_onboard' AND status='waiting' AND updated_at<?`, now, now, timestamp(s.now().Add(-30*time.Minute)))
	if err != nil {
		return OperationTask{}, err
	}
	// Temporary login material expires even if the operator never revisits the task.
	_, err = s.execContext(ctx, `UPDATE operation_tasks SET payload_ciphertext='',status=CASE WHEN status='queued' THEN 'failed' ELSE status END,error_code=CASE WHEN status='queued' THEN 'TASK_CREDENTIALS_EXPIRED' ELSE error_code END,updated_at=? WHERE payload_ciphertext<>'' AND created_at<? AND status<>'running'`, now, timestamp(s.now().Add(-24*time.Hour)))
	if err != nil {
		return OperationTask{}, err
	}
	return scanOperationTask(s.queryRowContext(ctx, `UPDATE operation_tasks SET status='running',attempts=attempts+1,started_at=?,updated_at=?,lease_until=? WHERE id=(SELECT id FROM operation_tasks WHERE status='queued' AND kind='account_onboard' ORDER BY created_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING `+operationTaskColumns, now, now, timestamp(s.now().Add(12*time.Minute))))
}
func (s *Store) UpdateOperationTask(ctx context.Context, t OperationTask) error {
	finished := int64(0)
	if t.Status == "succeeded" || t.Status == "failed" || t.Status == "cancelled" {
		finished = timestamp(s.now())
	}
	if t.ResultJSON == "" {
		t.ResultJSON = "{}"
	}
	_, err := s.execContext(ctx, `UPDATE operation_tasks SET status=?,account_id=?,progress=?,stage=?,result_json=?,error_code=?,error_message=?,updated_at=?,finished_at=? WHERE id=?`, t.Status, t.AccountID, t.Progress, t.Stage, t.ResultJSON, t.ErrorCode, t.ErrorMessage, timestamp(s.now()), finished, t.ID)
	return err
}
func (s *Store) AppendTaskEvent(ctx context.Context, id, level, stage, message string) error {
	_, err := s.execContext(ctx, `INSERT INTO operation_task_events(task_id,level,stage,message,created_at) VALUES(?,?,?,?,?)`, id, level, stage, message, timestamp(s.now()))
	return err
}
func (s *Store) ListTaskEvents(ctx context.Context, id string, after int64) ([]TaskEvent, error) {
	rows, err := s.queryContext(ctx, `SELECT id,level,stage,message,created_at FROM operation_task_events WHERE task_id=? AND id>? ORDER BY id LIMIT 1000`, id, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TaskEvent{}
	for rows.Next() {
		var e TaskEvent
		var at int64
		if err = rows.Scan(&e.ID, &e.Level, &e.Stage, &e.Message, &at); err != nil {
			return nil, err
		}
		e.CreatedAt = time.Unix(0, at).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}
func (s *Store) RetryOperationTask(ctx context.Context, id string) error {
	r, err := s.execContext(ctx, `UPDATE operation_tasks SET status='queued',progress=0,stage='queued',error_code='',error_message='',finished_at=0,lease_until=0,updated_at=? WHERE id=? AND kind='account_onboard' AND status='failed' AND payload_ciphertext<>'' AND attempts<5`, timestamp(s.now()), id)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return ErrBatchJobState
	}
	return nil
}
func (s *Store) BeginOperationTaskVerification(ctx context.Context, id string) error {
	r, err := s.execContext(ctx, `UPDATE operation_tasks SET status='running',lease_until=?,updated_at=? WHERE id=? AND status='waiting' AND kind='account_onboard'`, timestamp(s.now().Add(5*time.Minute)), timestamp(s.now()), id)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return ErrBatchJobState
	}
	return nil
}

// RuntimeTasks exposes scheduler metadata only; payloads and native sessions stay private.
func (s *Store) TaskCenterRuntimeJobs(ctx context.Context) ([]AccountJob, error) {
	rows, err := s.queryContext(ctx, `SELECT `+accountJobColumns+` FROM account_jobs ORDER BY updated_at DESC LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AccountJob{}
	for rows.Next() {
		j, e := scanAccountJob(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, j)
	}
	return out, rows.Err()
}
func (s *Store) RetryTaskCenterRuntimeJob(ctx context.Context, id string, accountID int64) error {
	r, err := s.execContext(ctx, `UPDATE account_jobs SET status='pending',attempts=0,next_run_at=?,last_error_code='',last_error_message='',locked_by='',locked_until=NULL,updated_at=? WHERE id=? AND account_id=? AND status IN ('failed','dead_letter') AND (locked_until IS NULL OR locked_until<?) AND EXISTS(SELECT 1 FROM accounts WHERE id=? AND enabled=true)`, deviceFirstMillis(s.now()), deviceFirstMillis(s.now()), id, accountID, deviceFirstMillis(s.now()), accountID)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		return ErrBatchJobState
	}
	return nil
}

type SpecializedTask struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	AccountID int64     `json:"account_id"`
	AdminID   int64     `json:"admin_id"`
	Kind      string    `json:"kind"`
	Status    string    `json:"status"`
	Total     int       `json:"total"`
	Completed int       `json:"completed"`
	Error     string    `json:"error"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (s *Store) TaskCenterSpecializedJobs(ctx context.Context) ([]SpecializedTask, error) {
	rows, err := s.queryContext(ctx, `SELECT id,'creation',account_id,0,'alias_create',status,target,completed,last_error,created_at,updated_at FROM alias_creation_jobs
	UNION ALL SELECT id,'deletion',0,admin_id,'alias_delete',CASE WHEN status='completed' AND EXISTS(SELECT 1 FROM jsonb_array_elements(items_json::jsonb) i WHERE i->>'done'='true' AND i->>'deleted'='false') THEN 'failed' ELSE status END,jsonb_array_length(items_json::jsonb),
	(SELECT count(*) FROM jsonb_array_elements(items_json::jsonb) i WHERE i->>'done'='true'), '',created_at,updated_at FROM alias_deletion_jobs
	UNION ALL SELECT operation_id,'retirement',0,0,'pool_retirement',status,
	(SELECT count(*) FROM pool_alias_retirement_job_items i WHERE i.operation_id=j.operation_id),
	(SELECT count(*) FROM pool_alias_retirement_job_items i WHERE i.operation_id=j.operation_id AND i.state<>'retiring'),'',created_at,updated_at FROM pool_alias_retirement_jobs j
	UNION ALL SELECT account_id::text,'schedule',account_id,0,'auto_create',CASE WHEN enabled THEN CASE WHEN last_error<>'' THEN 'waiting' ELSE 'queued' END ELSE 'cancelled' END,0,0,last_error,created_at,updated_at FROM alias_creation_schedules
	UNION ALL SELECT st.account_id::text||'-'||st.channel,'autologin',st.account_id,0,'auto_login_'||st.channel,st.status,0,0,st.last_error_code,c.created_at,COALESCE(st.last_attempt_at,c.updated_at) FROM account_auto_login_states st JOIN account_auto_login_configs c ON c.account_id=st.account_id
	UNION ALL SELECT id::text,'webhook',0,0,'webhook_delivery',status,1,CASE WHEN status='delivered' THEN 1 ELSE 0 END,error_summary,created_at,CASE WHEN delivered_at>0 THEN delivered_at ELSE created_at END FROM webhook_deliveries
	ORDER BY updated_at DESC LIMIT 2000`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpecializedTask{}
	for rows.Next() {
		var t SpecializedTask
		var created, updated int64
		if err = rows.Scan(&t.ID, &t.Source, &t.AccountID, &t.AdminID, &t.Kind, &t.Status, &t.Total, &t.Completed, &t.Error, &created, &updated); err != nil {
			return nil, err
		}
		t.CreatedAt, t.UpdatedAt = time.Unix(0, created).UTC(), time.Unix(0, updated).UTC()
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) TaskCenterSpecializedDetails(ctx context.Context, source, id string) ([]map[string]any, error) {
	var q string
	switch source {
	case "creation":
		q = `SELECT entries_json FROM alias_creation_jobs WHERE id=?`
	case "deletion":
		q = `SELECT items_json FROM alias_deletion_jobs WHERE id=?`
	case "retirement":
		q = `SELECT COALESCE(jsonb_agg(jsonb_build_object('target_label',address,'status',state,'error_code',result_code,'error_message',result_message,'seq',ordinal) ORDER BY ordinal),'[]'::jsonb)::text FROM pool_alias_retirement_job_items WHERE operation_id=?`
	default:
		return []map[string]any{}, nil
	}
	var raw string
	if err := s.queryRowContext(ctx, q, id).Scan(&raw); err != nil {
		return nil, err
	}
	var details []map[string]any
	if err := json.Unmarshal([]byte(raw), &details); err != nil {
		return nil, err
	}
	return details, nil
}
func TaskResultJSON(value any) string { b, _ := json.Marshal(value); return string(b) }
