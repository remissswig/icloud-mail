package httpserver

import (
	"encoding/json"
	"icloud-api/internal/applefamily"
	"icloud-api/internal/applenative"
	"strings"
	"testing"
)

func TestOnboardTXTParser(t *testing.T) {
	text := "\ufeffA@example.com---- p a s s ----http://codes.example.com/get?id=1----2\r\n\r\nb@example.com----pw----https://codes.example.com/get\r"
	rows, issues := parseOnboardImport(text)
	if len(issues) != 0 || len(rows) != 2 || rows[0].Line != 1 || rows[1].Line != 3 || rows[0].Login != "a@example.com" || rows[0].Password != " p a s s " || rows[0].CodeURL != "http://codes.example.com/get?id=1----2" {
		t.Fatal("valid TXT was not parsed correctly")
	}
	for _, tc := range []struct {
		name, text string
		line       int
	}{
		{"empty", " \r\n", 0},
		{"bad_format", "a@example.com----secret-password----https://codes.example.com\nbad", 2},
		{"duplicate_case", "a@example.com----pw----https://codes.example.com\nA@example.com----pw----http://codes.example.com", 2},
		{"private_url", "a@example.com----secret-password----http://127.0.0.1/get?private-token", 1},
		{"over_rows", strings.Repeat("a@example.com----pw----https://codes.example.com\n", 201), 201},
		{"over_bytes", strings.Repeat("x", maxOnboardImportBytes+1), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, issues := parseOnboardImport(tc.text)
			if len(issues) == 0 || issues[0].Line != tc.line {
				t.Fatalf("wrong validation line: %+v", issues)
			}
			raw, _ := json.Marshal(issues)
			if strings.Contains(string(raw), "secret-password") || strings.Contains(string(raw), "private-token") {
				t.Fatal("credentials leaked into line errors")
			}
		})
	}
}

func TestTXTDeviceCodesNeverSelectSMS(t *testing.T) {
	phone := 2
	v := &applefamily.NativeAuthResult{Method: applenative.MethodSMS, SelectedPhoneID: &phone}
	method, phoneID := onboardTaskCodeDelivery(v, applenative.MethodTrustedDevice)
	if method != applenative.MethodTrustedDevice || phoneID != 0 {
		t.Fatal("device-code import switched to SMS")
	}
	raw := onboardTaskResult(applefamily.DeviceOnboardResult{Verification: v}, applenative.MethodTrustedDevice)
	var result map[string]any
	if json.Unmarshal([]byte(raw), &result) != nil || result["method"] != "trusted_device" || result["code_method"] != "trusted_device" || result["selected_phone_id"] != float64(0) {
		t.Fatal("manual verification lost device-code policy")
	}
}
