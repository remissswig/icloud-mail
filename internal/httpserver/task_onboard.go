package httpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"icloud-api/internal/applefamily"
	"icloud-api/internal/applenative"
	"icloud-api/internal/autologincode"
	"icloud-api/internal/domain"
	"icloud-api/internal/netproxy"
	"icloud-api/internal/secure"
	"icloud-api/internal/store"
)

type taskOnboardInput struct {
	Record          string              `json:"record"`
	AppleLoginID    string              `json:"apple_login_id"`
	Password        string              `json:"password"`
	CodeURL         string              `json:"code_url"`
	CodeMethod      string              `json:"code_method,omitempty"`
	AccountRole     string              `json:"account_role"`
	Name            string              `json:"name"`
	DeviceName      string              `json:"device_name"`
	DevicePresetID  string              `json:"device_preset_id"`
	Region          string              `json:"region"`
	EnableAutoLogin bool                `json:"enable_auto_login"`
	Proxy           *adminAPIProxyInput `json:"proxy,omitempty"`
}

func parseOnboardRecord(record string) (login, password, codeURL string, err error) {
	parts := strings.SplitN(strings.TrimSpace(record), "----", 3)
	if len(parts) != 3 {
		return "", "", "", errors.New("请输入 账户----密码----HTTP或HTTPS接码地址")
	}
	login, password, codeURL = strings.TrimSpace(parts[0]), parts[1], strings.TrimSpace(parts[2])
	codeURL = strings.ReplaceAll(codeURL, `https\://`, "https://")
	codeURL = strings.ReplaceAll(codeURL, `http\://`, "http://")
	address, e := mail.ParseAddress(login)
	if e != nil || address.Address != login || len(login) > 320 || password == "" || len(password) > 1024 || len(codeURL) > 4096 || strings.ContainsAny(password, "\x00\r\n") || autologincode.ValidatePublicURL(codeURL) != nil {
		return "", "", "", errors.New("账号、密码或接码地址格式无效；接码地址须为公网 HTTP 或 HTTPS URL")
	}
	return login, password, codeURL, nil
}

func (s *Server) adminCreateOnboardTask(c *gin.Context) {
	if !s.cfg.TaskCenterEnabled {
		writeAdminAPIError(c, 503, "TASK_CENTER_DISABLED", "后台任务执行器已停用，请先启用任务中心")
		return
	}
	if !s.deviceFirstAvailable(c) || !s.adminAPIRequireAccountPermission(c, 0, adminPermissionManageAccount) || !s.adminAPIRequireAccountPermission(c, 0, adminPermissionApproveSignin) {
		return
	}
	input := taskOnboardInput{EnableAutoLogin: true, Region: "global", AccountRole: "primary"}
	if !decodeAdminAPIJSON(c, &input) {
		return
	}
	defer func() { input.Password, input.Record, input.CodeURL = "", "", "" }()
	if input.Record != "" {
		var err error
		input.AppleLoginID, input.Password, input.CodeURL, err = parseOnboardRecord(input.Record)
		input.Record = ""
		if err != nil {
			writeAdminAPIError(c, 400, "VALIDATION_FAILED", err.Error())
			return
		}
	}
	input.AppleLoginID = domain.NormalizeEmail(input.AppleLoginID)
	addr, err := mail.ParseAddress(input.AppleLoginID)
	if err != nil || addr.Address != input.AppleLoginID || input.Password == "" || len(input.Password) > 1024 || len(input.CodeURL) > 4096 || strings.ContainsAny(input.Password, "\x00\r\n") || len(input.Name) > 320 || len(input.DeviceName) > 320 {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "请填写有效的 Apple 账号和密码")
		return
	}
	if input.CodeURL != "" && autologincode.ValidatePublicURL(input.CodeURL) != nil {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "接码地址须为公网 HTTP 或 HTTPS URL")
		return
	}
	if input.AccountRole != "primary" && input.AccountRole != "member" {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "账号角色无效")
		return
	}
	if input.CodeMethod != "" && input.CodeMethod != applenative.MethodTrustedDevice {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", "设备码接入不支持短信验证方式")
		return
	}
	if !s.adminAPIRequireAutoLoginPermission(c, &domain.AccountAutoLoginConfig{Enabled: input.EnableAutoLogin, CodeSource: domain.AutoLoginCodeSourceTrustedDeviceLocal}) {
		return
	}
	// Validate proxy before queueing, but retain only its encrypted task envelope.
	if _, message, e := s.prepareAccountProxy(input.Proxy, domain.Account{}); e != nil {
		s.writeAdminAPIInternalError(c, e)
		return
	} else if message != "" {
		writeAdminAPIError(c, 400, "VALIDATION_FAILED", message)
		return
	}
	session := mustSession(c)
	id := uuid.NewString()
	raw, _ := json.Marshal(input)
	defer clear(raw)
	box, err := s.cipher.EncryptAccountAutoLogin(id+"@tasks.invalid", secure.AccountAutoLoginCredentials{Password: string(raw), CodeSource: domain.AutoLoginCodeSourceTrustedDeviceLocal})
	if err != nil {
		s.writeAdminAPIInternalError(c, err)
		return
	}
	title := "添加 iCloud 主号"
	if input.AccountRole == "member" {
		title = "添加 iCloud 子号"
	}
	task, err := s.store.CreateOperationTask(c.Request.Context(), store.OperationTask{ID: id, Kind: "account_onboard", Title: title, AdminID: session.AdminID, Target: input.AppleLoginID, PayloadCiphertext: box, RequestID: requestID(c)})
	if errors.Is(err, store.ErrOperationTaskActive) {
		writeAdminAPIError(c, 409, "TASK_ALREADY_EXISTS", "该账号已有待处理的登录任务，请先在任务中心查看，避免重复接入")
		return
	}
	if err != nil {
		s.writeAdminAPIInternalError(c, err)
		return
	}
	_ = s.store.AppendTaskEvent(c.Request.Context(), id, "info", "queued", "已加入后台队列，离开页面不会中断；密码与接码地址已加密")
	writeAdminAPIData(c, http.StatusAccepted, gin.H{"task": s.operationTaskDTO(task), "task_id": "operation~" + id})
}

func (s *Server) taskStage(ctx context.Context, t *store.OperationTask, progress int, stage, message string) error {
	t.Progress, t.Stage = progress, stage
	if err := s.store.UpdateOperationTask(ctx, *t); err != nil {
		return err
	}
	return s.store.AppendTaskEvent(ctx, t.ID, "info", stage, message)
}

func onboardTaskResult(r applefamily.DeviceOnboardResult, required ...string) string {
	value := gin.H{"status": r.Status, "account_id": r.Account.ID, "challenge_id": r.ChallengeID, "steps": r.Steps, "mailbox_bootstrap_warning": r.MailboxBootstrapWarning}
	if r.Verification != nil {
		value["method"] = r.Verification.Method
		value["trusted_phones"] = r.Verification.TrustedPhones
		value["selected_phone_id"] = r.Verification.SelectedPhoneID
	}
	if len(required) > 0 && required[0] == applenative.MethodTrustedDevice {
		value["code_method"], value["method"], value["selected_phone_id"] = applenative.MethodTrustedDevice, applenative.MethodTrustedDevice, 0
	}
	return store.TaskResultJSON(value)
}

// A selected phone is a UI convenience even for trusted-device challenges.
// Apple requires phoneID=0 unless the delivery method is SMS.
func onboardTaskDelivery(v *applefamily.NativeAuthResult) (string, int) {
	method, phoneID := applenative.MethodTrustedDevice, 0
	if v != nil {
		if v.Method != "" {
			method = v.Method
		}
		if method == applenative.MethodSMS && v.SelectedPhoneID != nil {
			phoneID = *v.SelectedPhoneID
		}
	}
	return method, phoneID
}

func onboardTaskCodeDelivery(v *applefamily.NativeAuthResult, required string) (string, int) {
	if required == applenative.MethodTrustedDevice {
		return applenative.MethodTrustedDevice, 0
	}
	return onboardTaskDelivery(v)
}

func classifyOnboardTaskError(err error) adminAPIAppleError {
	if errors.Is(err, autologincode.ErrInvalidURL) {
		return adminAPIAppleError{Status: http.StatusBadRequest, Code: "CODE_PROVIDER_URL_INVALID", Message: "接码地址无效或解析到了非公网地址，请检查接码地址"}
	}
	if rule, _, ok := matchAppleSentinelRule(err, appleOperationSentinelRules); ok {
		return adminAPIAppleError{Status: rule.status, Code: rule.code, Message: rule.message}
	}
	return classifyAdminAPIAppleError(err)
}

func (s *Server) runOnboardTask(ctx context.Context, t *store.OperationTask) error {
	admin, err := s.store.GetAdminByID(ctx, t.AdminID)
	if err != nil || admin.Disabled {
		return errors.New("task operator unavailable")
	}
	grants, err := loadAdminGrantSnapshot(ctx, s.store, t.AdminID)
	if err != nil {
		return err
	}
	if !grants.allows(0, adminPermissionManageAccount) || !grants.allows(0, adminPermissionApproveSignin) {
		return errors.New("task operator permission changed")
	}
	secret, err := s.cipher.DecryptAccountAutoLogin(t.ID+"@tasks.invalid", t.PayloadCiphertext)
	if err != nil {
		return err
	}
	var input taskOnboardInput
	if err = json.Unmarshal([]byte(secret.Password), &input); err != nil {
		return err
	}
	secret = secure.AccountAutoLoginCredentials{}
	defer func() { input.Password, input.CodeURL = "", "" }()
	// Retry never replaces an established device or re-enters a password unnecessarily.
	{
		acc, e := s.store.GetAccountByEmail(ctx, input.AppleLoginID)
		if e == nil && acc.LoginID() == input.AppleLoginID {
			local, e := s.familyService.GetLocalDeviceStatus(ctx, acc.ID)
			if e == nil && local.OnboardingCompleted && local.NativeSessionStatus == "authenticated" {
				if domain.NormalizeAccountRole(acc.AccountRole) != input.AccountRole {
					return errors.New("existing account role differs")
				}
				t.AccountID = acc.ID
				t.Status, t.Progress, t.Stage = "succeeded", 100, "ready"
				t.ErrorCode, t.ErrorMessage = "", ""
				if err = s.store.UpdateOperationTask(ctx, *t); err != nil {
					return err
				}
				return s.store.AppendTaskEvent(ctx, t.ID, "success", "ready", "账号已有已认证的可信设备；已复用现有会话，未重复登录或创建设备")
			}
		}
	}
	if err = s.taskStage(ctx, t, 10, "provision", "正在分配独立设备、配置代理并连接 Apple；此阶段耗时取决于出口网络"); err != nil {
		return err
	}
	proxy, message, err := s.prepareAccountProxy(input.Proxy, domain.Account{})
	if err != nil {
		return err
	}
	if message != "" {
		return errors.New("task proxy invalid")
	}
	password := []byte(input.Password)
	defer clear(password)
	r, err := s.familyService.StartDeviceOnboard(ctx, t.AdminID, applefamily.DeviceOnboardInput{AccountRole: input.AccountRole, AppleLoginID: input.AppleLoginID, Password: password, Name: input.Name, DeviceName: input.DeviceName, DevicePresetID: input.DevicePresetID, Region: input.Region, EnableAutoLogin: input.EnableAutoLogin, Proxy: proxy})
	if r.Account.ID > 0 {
		t.AccountID = r.Account.ID
	}
	t.ResultJSON = onboardTaskResult(r, input.CodeMethod)
	if err != nil {
		return err
	}
	for _, step := range r.Steps {
		_ = s.store.AppendTaskEvent(ctx, t.ID, "info", step.ID, "接入步骤状态："+step.Status)
	}
	if r.ChallengeID == "" {
		return s.completeOnboardTask(ctx, t, r)
	}
	if err = s.taskStage(ctx, t, 55, "verification", "设备连接已建立，Apple 要求双重验证"); err != nil {
		return err
	}
	if input.CodeURL == "" {
		t.Status = "waiting"
		t.Stage = "manual_verification"
		_ = s.store.AppendTaskEvent(ctx, t.ID, "warning", t.Stage, "等待输入验证码；可在任务详情或待办验证中继续")
		return s.store.UpdateOperationTask(ctx, *t)
	}
	if err = s.taskStage(ctx, t, 58, "code_cooldown", "等待验证码发送冷却结束，然后记录旧码并发送本次验证码"); err != nil {
		return err
	}
	client := autologincode.NewClient()
	defer client.Close()
	method, phoneID := onboardTaskCodeDelivery(r.Verification, input.CodeMethod)
	if r.Verification != nil {
		if r.Verification.RequestAfter != nil {
			wait := r.Verification.RequestAfter.Sub(s.now())
			if wait > 90*time.Second {
				goto manual
			}
			if wait > 0 {
				timer := time.NewTimer(wait)
				select {
				case <-ctx.Done():
					timer.Stop()
					return ctx.Err()
				case <-timer.C:
				}
			}
		}
	}
	{
		fetchCtx := autologincode.WithProxy(ctx, netproxy.DefaultEgress())
		baseline, baselineErr := client.FetchPublic(fetchCtx, input.CodeURL)
		if errors.Is(baselineErr, autologincode.ErrInvalidURL) {
			return baselineErr
		}
		baselineKnown := baselineErr == nil || errors.Is(baselineErr, autologincode.ErrNoCode)
		// This explicit send is the time boundary: never reuse an earlier code and
		// never apply the older auto-login provider's 30-second look-behind tolerance.
		sentAt := s.now()
		sent, sendErr := s.familyService.RequestChallengeCode(ctx, r.ChallengeID, t.AdminID, method, phoneID)
		if sendErr != nil {
			return sendErr
		}
		if next, ok := sent.(applefamily.NativeAuthResult); ok {
			method, phoneID = onboardTaskCodeDelivery(&next, input.CodeMethod)
			r.Verification = &next
			t.ResultJSON = onboardTaskResult(r, input.CodeMethod)
		}
		if err = s.taskStage(ctx, t, 60, "poll_code", "本次验证码已发送；仅接受发送时间之后的新码，忽略发送前的六位数字"); err != nil {
			return err
		}
		deadline := time.NewTimer(150 * time.Second)
		defer deadline.Stop()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		seen := map[string]bool{}
		attempts := 0
		for {
			code, fetchErr := client.FetchPublic(fetchCtx, input.CodeURL)
			if fetchErr == nil && !seen[code.Fingerprint] && taskCodeFresh(code, baseline, baselineKnown, sentAt, s.now()) {
				seen[code.Fingerprint] = true
				attempts++
				if err = s.taskStage(ctx, t, 75, "verify", "已获取验证码，正在提交 Apple 验证并保存设备会话"); err != nil {
					return err
				}
				next, e := s.familyService.VerifyDeviceOnboard(ctx, r.Account.ID, t.AdminID, r.ChallengeID, code.Code, method, phoneID)
				code.Code = ""
				if e == nil {
					t.ResultJSON = onboardTaskResult(next, input.CodeMethod)
					if next.ChallengeID == "" {
						return s.completeOnboardTask(ctx, t, next)
					}
					r = next
					method, phoneID = onboardTaskCodeDelivery(next.Verification, input.CodeMethod)
				}
				if e != nil && !errors.Is(e, applenative.ErrVerificationCode) {
					return e
				}
				if attempts >= 3 {
					break
				}
			}
			if errors.Is(fetchErr, autologincode.ErrInvalidURL) {
				return fetchErr
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-deadline.C:
				goto manual
			case <-ticker.C:
			}
		}
	}
manual:
	t.Status, t.Stage = "waiting", "manual_verification"
	_ = s.store.AppendTaskEvent(ctx, t.ID, "warning", t.Stage, "未获取到可用的新验证码；任务已暂停等待，可手动输入验证码继续，不会重新创建设备")
	return s.store.UpdateOperationTask(ctx, *t)
}

func taskCodeFresh(code, baseline autologincode.Result, baselineKnown bool, sentAt, now time.Time) bool {
	if len(code.Code) != 6 || strings.IndexFunc(code.Code, func(r rune) bool { return r < '0' || r > '9' }) >= 0 || code.Code == "000000" {
		return false
	}
	if baseline.Code != "" && code.Code == baseline.Code {
		return false
	}
	if code.ReceivedAt != nil {
		return !code.ReceivedAt.Before(sentAt) && !code.ReceivedAt.After(now.Add(30*time.Second))
	}
	// Without provider timestamps a successful pre-send snapshot is mandatory.
	return baselineKnown && code.Fingerprint != "" && code.Fingerprint != baseline.Fingerprint
}

func (s *Server) completeOnboardTask(ctx context.Context, t *store.OperationTask, r applefamily.DeviceOnboardResult) error {
	t.AccountID, t.ResultJSON = r.Account.ID, onboardTaskResult(r)
	t.Status, t.Progress, t.Stage = "succeeded", 100, "ready"
	t.ErrorCode, t.ErrorMessage = "", ""
	if err := s.store.UpdateOperationTask(ctx, *t); err != nil {
		return err
	}
	return s.store.AppendTaskEvent(ctx, t.ID, "success", "ready", "Apple 原生认证与设备接入已完成；自动保活按所选设置启用")
}

func (s *Server) runTaskCenterWorker(ctx context.Context) {
	if !s.cfg.TaskCenterEnabled {
		return
	}
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	var workers sync.WaitGroup
	defer workers.Wait()
	for {
		if ctx.Err() != nil {
			return
		}
		release, err := s.executionPool().acquire(ctx)
		if err != nil {
			return
		}
		t, err := s.store.ClaimOperationTask(ctx)
		if err == nil {
			workers.Add(1)
			go func(t store.OperationTask, release func()) {
				defer workers.Done()
				defer release()
				defer func() {
					if recover() != nil {
						s.failOperationTask(context.WithoutCancel(ctx), t, "TASK_INTERNAL_ERROR", "任务执行异常，请查看请求编号后重跑")
					}
				}()
				op, cancel := context.WithTimeout(netproxy.WithoutManualEgress(ctx), 10*time.Minute)
				defer cancel()
				if e := s.runOnboardTask(op, &t); e != nil {
					api := classifyOnboardTaskError(e)
					s.failOperationTask(context.WithoutCancel(ctx), t, api.Code, api.Message)
				}
			}(t, release)
			continue
		}
		release()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *Server) failOperationTask(ctx context.Context, t store.OperationTask, code, message string) {
	end, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	t.Status, t.Stage, t.ErrorCode, t.ErrorMessage = "failed", "failed", code, message
	_ = s.store.UpdateOperationTask(end, t)
	_ = s.store.AppendTaskEvent(end, t.ID, "error", "failed", message+"（"+code+"）")
}
