package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

func (s *Store) GetTaskCenterConcurrency(ctx context.Context) (int, error) {
	var raw string
	err := s.queryRowContext(ctx, `SELECT value_json FROM system_settings WHERE setting_key='task_center_execution'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var value struct {
		Concurrency int `json:"concurrency"`
	}
	if err = json.Unmarshal([]byte(raw), &value); err != nil {
		return 0, err
	}
	if value.Concurrency < 1 || value.Concurrency > 20 {
		return 0, ErrDeviceFirstInput
	}
	return value.Concurrency, nil
}

func (s *Store) SaveTaskCenterConcurrency(ctx context.Context, n int, adminID int64) error {
	if n < 1 || n > 20 || adminID <= 0 {
		return ErrDeviceFirstInput
	}
	raw, _ := json.Marshal(struct {
		Concurrency int `json:"concurrency"`
	}{n})
	_, err := s.execContext(ctx, `INSERT INTO system_settings(setting_key,value_json,updated_by,updated_at) VALUES('task_center_execution',?,?,?) ON CONFLICT(setting_key) DO UPDATE SET value_json=excluded.value_json,updated_by=excluded.updated_by,updated_at=excluded.updated_at`, string(raw), adminID, s.now().UTC())
	return err
}
