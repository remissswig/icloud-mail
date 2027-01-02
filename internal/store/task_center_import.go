package store

import (
	"context"
	"sort"
	"strings"
)

// CreateOperationTaskBatch commits all new encrypted inputs and their initial
// events together. An existing active task is skipped; any other error rolls
// back the entire import, so a dropped browser cannot leave an unknown subset.
func (s *Store) CreateOperationTaskBatch(ctx context.Context, tasks []OperationTask) ([]bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	created := make([]bool, len(tasks))
	order := make([]int, len(tasks))
	for i := range order {
		order[i] = i
	}
	// Concurrent imports acquire unique target locks in the same order.
	sort.Slice(order, func(i, j int) bool {
		return strings.ToLower(tasks[order[i]].Target) < strings.ToLower(tasks[order[j]].Target)
	})
	now := timestamp(s.now())
	for _, i := range order {
		t := tasks[i]
		result, e := s.txExecContext(ctx, tx, `INSERT INTO operation_tasks(id,kind,title,status,admin_id,account_id,target,request_id,payload_ciphertext,created_at,updated_at) VALUES(?,?,?,'queued',?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`, t.ID, t.Kind, t.Title, t.AdminID, t.AccountID, t.Target, t.RequestID, t.PayloadCiphertext, now, now)
		if e != nil {
			return nil, e
		}
		n, e := result.RowsAffected()
		if e != nil {
			return nil, e
		}
		created[i] = n == 1
		if created[i] {
			if _, e = s.txExecContext(ctx, tx, `INSERT INTO operation_task_events(task_id,level,stage,message,created_at) VALUES(?,'info','queued',?,?)`, t.ID, "TXT 导入已加入后台队列；仅使用设备码验证，密码与接码地址已加密", now); e != nil {
				return nil, e
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return created, nil
}
