package httpserver

import (
	"encoding/json"
	"fmt"
	"icloud-api/internal/applefamily"
	"icloud-api/internal/applenative"
	"icloud-api/internal/autologincode"
	"icloud-api/internal/secure"
	"icloud-api/internal/store"
	"strings"
	"testing"
	"time"
)

func TestOnboardTaskDeliveryKeepsPhoneOnlyForSMS(t *testing.T) {
	phone := 2
	for _, tc := range []struct {
		name   string
		value  *applefamily.NativeAuthResult
		method string
		phone  int
	}{
		{"default", nil, applenative.MethodTrustedDevice, 0},
		{"trusted_device_with_selected_phone_regression", &applefamily.NativeAuthResult{Method: applenative.MethodTrustedDevice, SelectedPhoneID: &phone}, applenative.MethodTrustedDevice, 0},
		{"sms_keeps_selected_phone", &applefamily.NativeAuthResult{Method: applenative.MethodSMS, SelectedPhoneID: &phone}, applenative.MethodSMS, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			method, phoneID := onboardTaskDelivery(tc.value)
			if method != tc.method || phoneID != tc.phone {
				t.Fatalf("got %s/%d want %s/%d", method, phoneID, tc.method, tc.phone)
			}
		})
	}
}

func TestOnboardTaskErrorsPreserveVerificationCause(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{applefamily.ErrVerificationMethod, "VALIDATION_FAILED"},
		{applefamily.ErrPhoneSelection, "APPLE_PHONE_SELECTION_REQUIRED"},
		{applefamily.ErrChallengeExpired, "APPLE_CHALLENGE_EXPIRED"},
		{autologincode.ErrInvalidURL, "CODE_PROVIDER_URL_INVALID"},
	} {
		if got := classifyOnboardTaskError(fmt.Errorf("wrapped: %w", tc.err)); got.Code != tc.code {
			t.Fatalf("got %s want %s", got.Code, tc.code)
		}
	}
}

func TestTaskOnboardRecordParser(t *testing.T) {
	login, password, url, err := parseOnboardRecord(`a@example.com---- p a s s ----https\://codes.example.com/get?id=1----2`)
	if err != nil || login != "a@example.com" || password != " p a s s " || url != "https://codes.example.com/get?id=1----2" {
		t.Fatalf("valid record rejected: %v", err)
	}
	for _, scheme := range []string{"http", "https"} {
		for _, separator := range []string{"://", `\://`} {
			_, _, got, err := parseOnboardRecord("a@example.com----password----" + scheme + separator + "codes.example.com/get")
			if err != nil || got != scheme+"://codes.example.com/get" {
				t.Fatalf("%s record rejected: %v", scheme, err)
			}
		}
	}
	for _, value := range []string{"a@example.com----secret", "a@example.com--------https://codes.example.com", "a@example.com----secret----javascript:123456", "a@example.com----secret----https://user:pass@codes.example.com", "a@example.com----secret\n----https://codes.example.com"} {
		_, _, _, err := parseOnboardRecord(value)
		if err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal("malformed record accepted or credentials exposed")
		}
	}
}
func TestTaskCodeFreshRequiresPostSendEvidence(t *testing.T) {
	sent := time.Date(2027, 1, 2, 5, 0, 0, 0, time.UTC)
	now := sent.Add(time.Minute)
	old := sent.Add(-time.Millisecond)
	fresh := sent.Add(time.Second)
	future := now.Add(time.Hour)
	baseline := autologincode.Result{Code: "123456", Fingerprint: "old"}
	for _, tc := range []struct {
		name  string
		value autologincode.Result
		known bool
		want  bool
	}{
		{"timestamp_before_send_even_one_ms", autologincode.Result{Code: "234567", Fingerprint: "new", ReceivedAt: &old}, true, false},
		{"timestamp_after_send", autologincode.Result{Code: "234567", Fingerprint: "new", ReceivedAt: &fresh}, true, true},
		{"same_old_code_with_new_response_time", autologincode.Result{Code: "123456", Fingerprint: "new", ReceivedAt: &fresh}, true, false},
		{"unknown_timestamp_old_response", baseline, true, false},
		{"unknown_timestamp_changed_after_snapshot", autologincode.Result{Code: "234567", Fingerprint: "new"}, true, true},
		{"unknown_timestamp_failed_baseline", autologincode.Result{Code: "234567", Fingerprint: "new"}, false, false},
		{"future_timestamp", autologincode.Result{Code: "234567", Fingerprint: "new", ReceivedAt: &future}, true, false},
		{"invalid_zero", autologincode.Result{Code: "000000", Fingerprint: "new", ReceivedAt: &fresh}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := taskCodeFresh(tc.value, baseline, tc.known, sent, now); got != tc.want {
				t.Fatalf("fresh=%v want %v", got, tc.want)
			}
		})
	}
}
func TestTaskSecretEnvelopeAndPublicDTO(t *testing.T) {
	cipher, err := secure.NewCipher(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	secret := secure.AccountAutoLoginCredentials{Password: `{"password":"secret-password","code_url":"https://codes.example.com/?secret=token"}`, CodeSource: "trusted_device_local"}
	box, err := cipher.EncryptAccountAutoLogin("task-a@tasks.invalid", secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = cipher.DecryptAccountAutoLogin("task-b@tasks.invalid", box); err == nil {
		t.Fatal("task envelope could be transplanted")
	}
	task := store.OperationTask{ID: "a", Kind: "account_onboard", Status: "failed", PayloadCiphertext: box, ResultJSON: `{"challenge_id":"private"}`}
	s := &Server{}
	raw, err := json.Marshal(s.operationTaskDTO(task))
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"secret-password", "code_url", "token", box, "challenge_id"} {
		if strings.Contains(string(raw), value) {
			t.Fatal("secret escaped into task response")
		}
	}
}
