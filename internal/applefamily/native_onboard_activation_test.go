package applefamily

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"icloud-api/internal/domain"
	"icloud-api/internal/store"
)

type onboardActivationRepo struct {
	*nativeMailboxTestRepo
	latestReads int
}

func (r *onboardActivationRepo) GetLatestDeviceGeneration(ctx context.Context, id int64) (store.DeviceGeneration, error) {
	r.latestReads++
	return r.nativeMailboxTestRepo.GetLatestDeviceGeneration(ctx, id)
}

func TestOnboardLoginDefersCandidateActivationUntilAuthCheckpoint(t *testing.T) {
	for _, onboarding := range []bool{true, false} {
		name := "ordinary_login_retains_legacy_promotion"
		if onboarding {
			name = "onboard_checkpoints_before_activation"
		}
		t.Run(name, func(t *testing.T) {
			svc, base, _ := newTestDeviceService(t, nil)
			repo := &onboardActivationRepo{nativeMailboxTestRepo: newNativeMailboxTestRepo(base)}
			svc.repo = repo
			account := domain.Account{ID: 102, Email: "onboard102@icloud.com", AppleLoginID: "onboard102@icloud.com", MailboxType: domain.MailboxTypeICloud, ReceiveMode: domain.ReceiveModeNone, Enabled: true}
			base.accounts[account.ID] = account
			_, rawID, err := svc.loadOrCreateNamedDeviceSecrets(t.Context(), account, "MacBook")
			clear(rawID)
			if err != nil {
				t.Fatal(err)
			}
			device, err := repo.GetNativeDevice(t.Context(), account.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := repo.CreateDeviceGeneration(t.Context(), store.DeviceGeneration{AccountID: account.ID, Status: "candidate", GenerationNo: 1, ProfileRevision: 1, Provider: device.Provider, DeviceIDHash: device.DeviceIDHash}); err != nil {
				t.Fatal(err)
			}
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path != "/setup/iosbuddy/loginDelegates" {
					t.Fatalf("unexpected request: %s", r.URL.Path)
				}
				body := `<plist version="1.0"><dict><key>dsid</key><string>10201</string><key>delegates</key><dict><key>com.apple.mobileme</key><dict><key>status</key><integer>0</integer><key>service-data</key><dict><key>tokens</key><dict><key>mmeAuthToken</key><string>test-mme</string></dict></dict></dict></dict></dict></plist>`
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			ch := newFinishTestChallenge(t, svc, account, "global", transport)
			ch.onboarding = onboarding
			result, err := svc.finishNativeLogin(t.Context(), ch)
			if err != nil || result.Status != "authenticated" {
				t.Fatalf("login status=%q err=%v", result.Status, err)
			}
			if !onboarding {
				if repo.latestReads == 0 {
					t.Fatal("ordinary login no longer attempts legacy device promotion")
				}
				return
			}
			if repo.latestReads != 0 {
				t.Fatal("onboarding attempted legacy migration before recording auth completion")
			}
			if repo.generations[account.ID].Status != "candidate" {
				t.Fatal("candidate activated before auth checkpoint")
			}
			// The same source check used by verifyNativeCode must still succeed.
			if err := svc.withNativeAuthSource(t.Context(), ch, func() error {
				ch.authCompleted, ch.authCiphertext = &result, ch.source.SessionCiphertext
				return nil
			}); err != nil {
				t.Fatalf("completed login rejected its own source: %v", err)
			}
			if _, err := svc.finishDeviceOnboard(t.Context(), account.ID, 1, "MacBook", 1); err != nil {
				t.Fatal(err)
			}
			if repo.generations[account.ID].Status != "active" {
				t.Fatal("onboard finalization did not activate candidate")
			}
		})
	}
}
