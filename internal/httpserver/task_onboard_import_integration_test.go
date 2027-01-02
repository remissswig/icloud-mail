package httpserver

import (
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"icloud-api/internal/applefamily"
	"icloud-api/internal/config"
	"icloud-api/internal/domain"
	"icloud-api/internal/secure"
	"icloud-api/internal/store"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTaskCenterImportHTTPPostgres(t *testing.T) {
	dsn := os.Getenv("ICLOUD_TASK_CENTER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated task-center database not supplied")
	}
	st, err := store.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cipher, err := secure.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, cipher: cipher, now: time.Now, cfg: config.Config{TaskCenterEnabled: true}, familyService: &applefamily.Service{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	request := func(body string, allowed bool) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("POST", "/task-center/onboard/import", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		permissions := map[int64]map[string]bool{}
		if allowed {
			permissions[0] = map[string]bool{"view": true, "manage_account": true, "approve_signin": true}
		}
		c.Set(sessionKey, domain.Session{AdminID: 1, Username: "integration"})
		c.Set(adminGrantSnapshotKey, &adminGrantSnapshot{adminID: 1, configured: true, permissions: permissions})
		s.adminImportOnboardTasks(c)
		return w
	}
	prefix := uuid.NewString()
	text := prefix + "a@example.invalid----secret-password----http://codes.example.com/get?private-token\r\n\r\n" + prefix + "b@example.invalid----pw----https://codes.example.com/get"
	body := func(text, role string, dry bool) string {
		raw, _ := json.Marshal(map[string]any{"text": text, "account_role": role, "region": "global", "enable_auto_login": true, "dry_run": dry})
		return string(raw)
	}
	if w := request(body(text, "member", true), true); w.Code != 200 || !strings.Contains(w.Body.String(), `"queued":0`) {
		t.Fatalf("dry run failed: %d %s", w.Code, w.Body.String())
	}
	if w := request(body(text, "member", false), false); w.Code != 403 {
		t.Fatalf("restricted import accepted: %d", w.Code)
	}
	if w := request(body(text+"\nmalformed----secret-password----private-token", "member", false), true); w.Code != 400 || strings.Contains(w.Body.String(), "secret-password") || strings.Contains(w.Body.String(), "private-token") {
		t.Fatal("bad file not rejected safely")
	}
	if w := request(body(text, "invalid-role", false), true); w.Code != 400 {
		t.Fatal("invalid role accepted")
	}
	var ids []string
	defer func() {
		for _, id := range ids {
			row, e := st.GetOperationTask(context.Background(), id)
			if e == nil {
				row.Status = "cancelled"
				_ = st.UpdateOperationTask(context.Background(), row)
			}
		}
	}()
	for _, role := range []string{"member", "primary"} {
		content := text
		if role == "primary" {
			content = strings.ReplaceAll(content, prefix, prefix+"primary")
		}
		w := request(body(content, role, false), true)
		if w.Code != 202 {
			t.Fatalf("import status %d: %s", w.Code, w.Body.String())
		}
		var response struct {
			Data struct {
				Queued  int `json:"queued"`
				Skipped int `json:"skipped"`
				Items   []struct {
					TaskID string `json:"task_id"`
					Line   int    `json:"line"`
				} `json:"items"`
			} `json:"data"`
		}
		if json.Unmarshal(w.Body.Bytes(), &response) != nil || response.Data.Queued != 2 || response.Data.Items[1].Line != 3 {
			t.Fatal("incorrect import response")
		}
		for _, item := range response.Data.Items {
			id := strings.TrimPrefix(item.TaskID, "operation~")
			ids = append(ids, id)
			row, e := st.GetOperationTask(context.Background(), id)
			if e != nil {
				t.Fatal(e)
			}
			secret, e := cipher.DecryptAccountAutoLogin(id+"@tasks.invalid", row.PayloadCiphertext)
			if e != nil {
				t.Fatal(e)
			}
			var input taskOnboardInput
			if json.Unmarshal([]byte(secret.Password), &input) != nil || input.AccountRole != role || input.CodeMethod != "trusted_device" || input.Password == "" {
				t.Fatal("encrypted task lost credentials, role or device policy")
			}
			for _, value := range []string{"secret-password", "private-token", row.PayloadCiphertext} {
				if strings.Contains(w.Body.String(), value) {
					t.Fatal("import response exposed credentials")
				}
			}
			logs, e := st.ListTaskEvents(context.Background(), id, 0)
			if e != nil || len(logs) != 1 {
				t.Fatal("initial event missing")
			}
		}
		duplicate := request(body(content, role, false), true)
		if duplicate.Code != 202 || !strings.Contains(duplicate.Body.String(), `"queued":0`) || !strings.Contains(duplicate.Body.String(), `"skipped":2`) {
			t.Fatal("repeat submission was not skipped")
		}
	}
	// No worker is started; the test cannot contact Apple or the code provider.
}
