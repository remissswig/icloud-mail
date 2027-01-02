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
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestTaskCenterHTTPPostgresIsolation(t *testing.T) {
	dsn := os.Getenv("ICLOUD_TASK_CENTER_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated task-center database not supplied")
	}
	st, err := store.Open(dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err = st.EnsureAliasCreationJobs(context.Background()); err != nil {
		t.Fatal(err)
	}
	cipher, err := secure.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{store: st, cipher: cipher, now: time.Now, cfg: config.Config{TaskCenterEnabled: true}, familyService: &applefamily.Service{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	// Historical batch jobs load the operator from the database, so a denied
	// session must refer to a real restricted fixture rather than assumed ID 2.
	restrictedAdmin, err := st.CreateAdmin(context.Background(), "task-test-"+uuid.NewString(), "unused-integration-hash")
	if err != nil {
		t.Fatal(err)
	}
	defer st.DeleteAdmin(context.Background(), restrictedAdmin.ID)
	if err = st.SetAccountGrant(context.Background(), store.AccountGrant{AdminID: restrictedAdmin.ID, AccountID: 0, PermissionsJSON: "[]", GrantedBy: 1}); err != nil {
		t.Fatal(err)
	}
	request := func(method, path, body, id string, restricted bool, handler gin.HandlerFunc) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(method, path, strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		adminID := int64(1)
		permissions := map[int64]map[string]bool{0: {"view": true, "manage_account": true, "approve_signin": true, "write_hme_family": true}}
		if restricted {
			adminID = restrictedAdmin.ID
			permissions = map[int64]map[string]bool{}
		}
		c.Set(sessionKey, domain.Session{AdminID: adminID, Username: "integration"})
		c.Set(adminGrantSnapshotKey, &adminGrantSnapshot{adminID: adminID, configured: true, permissions: permissions})
		if id != "" {
			c.Params = gin.Params{{Key: "taskID", Value: id}}
		}
		handler(c)
		return w
	}
	// No worker is started: these tests never contact Apple or a code provider.
	const body = `{"record":"http-task@example.invalid----secret-password----https://codes.example.com/get?token=private-token","account_role":"member","enable_auto_login":true}`
	w := request("POST", "/task-center/onboard", body, "", false, s.adminCreateOnboardTask)
	if w.Code != http.StatusAccepted {
		t.Fatalf("create status=%d body=%s", w.Code, w.Body.String())
	}
	var response struct {
		Data struct {
			TaskID string `json:"task_id"`
		} `json:"data"`
	}
	if err = json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	id := response.Data.TaskID
	if id == "" {
		t.Fatal("missing task ID")
	}
	nativeID := strings.TrimPrefix(id, "operation~")
	row, err := st.GetOperationTask(context.Background(), nativeID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		row.Status = "cancelled"
		row.PayloadCiphertext = ""
		_ = st.UpdateOperationTask(context.Background(), row)
	}()
	if row.Title != "添加 iCloud 子号" || row.Status != "queued" || strings.Contains(row.PayloadCiphertext, "secret-password") {
		t.Fatal("wrong queued state or plaintext stored")
	}
	for _, v := range []string{"secret-password", "private-token", row.PayloadCiphertext} {
		if strings.Contains(w.Body.String(), v) {
			t.Fatal("create response leaked credentials")
		}
	}
	if denied := request("POST", "/task-center/onboard", body, "", true, s.adminCreateOnboardTask); denied.Code != http.StatusForbidden {
		t.Fatalf("restricted create=%d", denied.Code)
	}
	if duplicate := request("POST", "/task-center/onboard", body, "", false, s.adminCreateOnboardTask); duplicate.Code != http.StatusConflict {
		t.Fatal("duplicate submit not blocked")
	}
	if denied := request("GET", "/task-center/"+id, "", id, true, s.adminGetTaskCenter); denied.Code != http.StatusNotFound {
		t.Fatalf("other operator could see task: %d", denied.Code)
	}
	if listing := request("GET", "/task-center", "", "", false, s.adminListTaskCenter); listing.Code != 200 || !strings.Contains(listing.Body.String(), id) {
		t.Fatalf("listing missing task: %d %s", listing.Code, listing.Body.String())
	}
	detail := request("GET", "/task-center/"+id, "", id, false, s.adminGetTaskCenter)
	if detail.Code != 200 || !strings.Contains(detail.Body.String(), "events") {
		t.Fatalf("detail: %d %s", detail.Code, detail.Body.String())
	}
	for _, v := range []string{"secret-password", "private-token", row.PayloadCiphertext} {
		if strings.Contains(detail.Body.String(), v) {
			t.Fatal("detail leaked credentials")
		}
	}
	if retry := request("POST", "/task-center/"+id+"/retry", "{}", id, false, s.adminRetryTaskCenter); retry.Code != 409 {
		t.Fatal("queued task retried")
	}
	row.Status = "failed"
	if err = st.UpdateOperationTask(context.Background(), row); err != nil {
		t.Fatal(err)
	}
	if retry := request("POST", "/task-center/"+id+"/retry", "{}", id, false, s.adminRetryTaskCenter); retry.Code != 202 {
		t.Fatalf("failed task retry: %d %s", retry.Code, retry.Body.String())
	}
	row, err = st.GetOperationTask(context.Background(), nativeID)
	if err != nil || row.Status != "queued" {
		t.Fatal("retry did not queue")
	}
}
