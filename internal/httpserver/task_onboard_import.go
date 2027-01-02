package httpserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"icloud-api/internal/applenative"
	"icloud-api/internal/domain"
	"icloud-api/internal/secure"
	"icloud-api/internal/store"
)

const maxOnboardImportRows = 200
const maxOnboardImportBytes = 128 << 10

type onboardImportRow struct {
	Line                     int
	Login, Password, CodeURL string
}
type onboardImportIssue struct {
	Line    int    `json:"line"`
	Message string `json:"message"`
}

func parseOnboardImport(text string) ([]onboardImportRow, []onboardImportIssue) {
	if len(text) > maxOnboardImportBytes {
		return nil, []onboardImportIssue{{Message: "TXT 文件不能超过 128 KB"}}
	}
	text = strings.TrimPrefix(text, "\ufeff")
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	rows := []onboardImportRow{}
	issues := []onboardImportIssue{}
	seen := map[string]int{}
	count := 0
	for index, raw := range strings.Split(text, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		count++
		if count > maxOnboardImportRows {
			return nil, []onboardImportIssue{{Line: index + 1, Message: "每次最多导入 200 个账号，请拆分文件"}}
		}
		login, password, codeURL, err := parseOnboardRecord(raw)
		if err != nil {
			issues = append(issues, onboardImportIssue{Line: index + 1, Message: "格式无效；请使用 账户----密码----公网 HTTP 或 HTTPS 设备码地址"})
			continue
		}
		login = domain.NormalizeEmail(login)
		if line, exists := seen[login]; exists {
			issues = append(issues, onboardImportIssue{Line: index + 1, Message: fmt.Sprintf("账号与第 %d 行重复", line)})
			continue
		}
		seen[login] = index + 1
		rows = append(rows, onboardImportRow{Line: index + 1, Login: login, Password: password, CodeURL: codeURL})
	}
	if count == 0 {
		issues = append(issues, onboardImportIssue{Message: "TXT 文件中没有账号记录"})
	}
	return rows, issues
}

func (s *Server) adminImportOnboardTasks(c *gin.Context) {
	if !s.cfg.TaskCenterEnabled {
		writeAdminAPIError(c, 503, "TASK_CENTER_DISABLED", "后台任务执行器已停用，请先启用任务中心")
		return
	}
	if !s.deviceFirstAvailable(c) || !s.adminAPIRequireAccountPermission(c, 0, adminPermissionManageAccount) || !s.adminAPIRequireAccountPermission(c, 0, adminPermissionApproveSignin) {
		return
	}
	input := struct {
		Text            string `json:"text"`
		AccountRole     string `json:"account_role"`
		Region          string `json:"region"`
		EnableAutoLogin bool   `json:"enable_auto_login"`
		DryRun          bool   `json:"dry_run"`
	}{AccountRole: "member", Region: "global", EnableAutoLogin: true}
	if !decodeAdminAPIJSON(c, &input) {
		return
	}
	defer func() { input.Text = "" }()
	if input.AccountRole != "primary" && input.AccountRole != "member" || input.Region != "global" && input.Region != "cn" {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "请选择有效的账号角色和区域")
		return
	}
	if !s.adminAPIRequireAutoLoginPermission(c, &domain.AccountAutoLoginConfig{Enabled: input.EnableAutoLogin, CodeSource: domain.AutoLoginCodeSourceTrustedDeviceLocal}) {
		return
	}
	rows, issues := parseOnboardImport(input.Text)
	defer func() {
		for i := range rows {
			rows[i].Password = ""
			rows[i].CodeURL = ""
		}
	}()
	if len(issues) > 0 {
		message := issues[0].Message
		if issues[0].Line > 0 {
			message = fmt.Sprintf("第 %d 行：%s", issues[0].Line, message)
		}
		writeAdminAPIErrorDetails(c, 400, "IMPORT_VALIDATION_FAILED", message, gin.H{"errors": issues, "queued": 0})
		return
	}
	results := make([]gin.H, len(rows))
	for i, row := range rows {
		results[i] = gin.H{"line": row.Line, "email": row.Login, "status": "ready"}
	}
	if input.DryRun {
		writeAdminAPIData(c, 200, gin.H{"dry_run": true, "requested": len(rows), "ready": len(rows), "queued": 0, "items": results, "code_method": "trusted_device"})
		return
	}
	tasks := make([]store.OperationTask, len(rows))
	for i, row := range rows {
		id := uuid.NewString()
		payload := taskOnboardInput{AppleLoginID: row.Login, Password: row.Password, CodeURL: row.CodeURL, CodeMethod: applenative.MethodTrustedDevice, AccountRole: input.AccountRole, Region: input.Region, EnableAutoLogin: input.EnableAutoLogin}
		raw, err := json.Marshal(payload)
		if err != nil {
			s.writeAdminAPIInternalError(c, err)
			return
		}
		box, err := s.cipher.EncryptAccountAutoLogin(id+"@tasks.invalid", secure.AccountAutoLoginCredentials{Password: string(raw), CodeSource: domain.AutoLoginCodeSourceTrustedDeviceLocal})
		clear(raw)
		if err != nil {
			s.writeAdminAPIInternalError(c, err)
			return
		}
		title := "TXT 导入 iCloud 子号（设备码）"
		if input.AccountRole == "primary" {
			title = "TXT 导入 iCloud 主号（设备码）"
		}
		tasks[i] = store.OperationTask{ID: id, Kind: "account_onboard", Title: title, AdminID: mustSession(c).AdminID, Target: row.Login, PayloadCiphertext: box, RequestID: requestID(c)}
	}
	created, err := s.store.CreateOperationTaskBatch(c.Request.Context(), tasks)
	if err != nil {
		s.writeAdminAPIInternalError(c, err)
		return
	}
	queued := 0
	for i, ok := range created {
		if ok {
			queued++
			results[i]["status"] = "queued"
			results[i]["task_id"] = "operation~" + tasks[i].ID
		} else {
			results[i]["status"] = "already_queued"
		}
	}
	writeAdminAPIData(c, http.StatusAccepted, gin.H{"requested": len(rows), "queued": queued, "skipped": len(rows) - queued, "items": results, "request_id": requestID(c), "code_method": "trusted_device"})
}
