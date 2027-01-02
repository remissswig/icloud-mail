package config

import "testing"

func TestTaskCenterConcurrencyConfig(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int
		bad  bool
	}{{"", 5, false}, {"1", 1, false}, {"5", 5, false}, {"20", 20, false}, {"0", 0, true}, {"21", 0, true}, {"5.5", 0, true}, {"bad", 0, true}} {
		t.Run("value_"+tc.raw, func(t *testing.T) {
			t.Setenv("ICLOUD_API_DATABASE_URL", "postgres://user:pass@127.0.0.1:5432/icloud_api?sslmode=disable")
			t.Setenv("ICLOUD_API_MASTER_KEY_FILE", t.TempDir()+"/master.key")
			t.Setenv("ICLOUD_API_ADMIN_PATH_FILE", t.TempDir()+"/admin.path")
			t.Setenv("ICLOUD_API_MAIL_CONTENT_DIR", t.TempDir()+"/mail")
			t.Setenv("ICLOUD_API_TASK_CENTER_CONCURRENCY", tc.raw)
			cfg, err := Load()
			if tc.bad {
				if err == nil {
					t.Fatal("invalid concurrency accepted")
				}
				return
			}
			if err != nil || cfg.TaskCenterConcurrency != tc.want {
				t.Fatalf("got %d err=%v want %d", cfg.TaskCenterConcurrency, err, tc.want)
			}
		})
	}
}
