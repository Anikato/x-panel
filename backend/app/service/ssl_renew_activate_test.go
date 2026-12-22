package service

import (
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"xpanel/app/model"
	"xpanel/global"
)

func discardLogger() *log.Logger {
	return log.New(io.Discard, "", 0)
}

func installCertificateDatabase(t *testing.T) {
	t.Helper()
	installCertificateConsumerDatabase(t)
	if err := global.DB.AutoMigrate(&model.Certificate{}); err != nil {
		t.Fatal(err)
	}
}

func createAppliedCertificate(t *testing.T) model.Certificate {
	t.Helper()
	cert := model.Certificate{
		PrimaryDomain: "renew.example.com",
		Provider:      "http",
		Type:          "autoApply",
		Status:        "applied",
	}
	if err := global.DB.Create(&cert).Error; err != nil {
		t.Fatal(err)
	}
	return cert
}

func TestActivateCertificateConsumersReportsNginxReloadFailure(t *testing.T) {
	installCertificateDatabase(t)
	root := filepath.Dir(installFakeNginx(t, true))
	if err := os.WriteFile(filepath.Join(root, "sbin", "nginx"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	cert := createAppliedCertificate(t)
	if err := global.DB.Create(&model.Website{
		PrimaryDomain: "renew.example.com", Alias: "renew_example_com", Type: "static",
		Status: "running", CertificateID: cert.ID, SSLEnable: true,
	}).Error; err != nil {
		t.Fatal(err)
	}
	svc := NewICertificateService().(*CertificateService)
	err := svc.activateCertificateConsumers(cert.ID, discardLogger())
	if err == nil {
		t.Fatal("expected activation error")
	}

	var stored model.Certificate
	if dbErr := global.DB.First(&stored, cert.ID).Error; dbErr != nil {
		t.Fatal(dbErr)
	}
	if stored.Status != "applied" {
		t.Fatalf("status = %q, want applied", stored.Status)
	}
	if !strings.HasPrefix(stored.Message, certificateActivationFailedPrefix) {
		t.Fatalf("message = %q", stored.Message)
	}
}

func TestActivateCertificateConsumersClearsMessageOnSuccess(t *testing.T) {
	installCertificateDatabase(t)
	installFakeNginx(t, true)
	cert := createAppliedCertificate(t)
	if err := global.DB.Model(&cert).Update("message", certificateActivationFailedPrefix+"old").Error; err != nil {
		t.Fatal(err)
	}

	svc := NewICertificateService().(*CertificateService)
	if err := svc.activateCertificateConsumers(cert.ID, discardLogger()); err != nil {
		t.Fatal(err)
	}

	var stored model.Certificate
	if err := global.DB.First(&stored, cert.ID).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Message != "" {
		t.Fatalf("message = %q, want empty", stored.Message)
	}
}

func TestActivateCertificateConsumersSkipsUnusedHAProxyAndGOST(t *testing.T) {
	installCertificateDatabase(t)
	installFakeNginx(t, true)
	cert := createAppliedCertificate(t)
	if err := global.DB.Create(&model.HAProxyLB{
		Name:          "other",
		BindPort:      443,
		CertificateID: cert.ID + 99,
		EnableSSL:     true,
		Enabled:       true,
	}).Error; err != nil {
		t.Fatal(err)
	}

	targets, err := findCertificateConsumerTargets([]uint{cert.ID})
	if err != nil {
		t.Fatal(err)
	}
	if targets.HAProxy || targets.GOST {
		t.Fatalf("unused consumers selected: %#v", targets)
	}

	svc := NewICertificateService().(*CertificateService)
	if err := svc.activateCertificateConsumers(cert.ID, discardLogger()); err != nil {
		t.Fatal(err)
	}
}

func TestShouldRetryCertificateActivation(t *testing.T) {
	if shouldRetryCertificateActivation(model.Certificate{Status: "applied", Message: ""}, time.Now()) {
		t.Fatal("successful applied cert must not skip CA")
	}
	if !shouldRetryCertificateActivation(model.Certificate{
		Status:  "applied",
		Message: certificateActivationFailedPrefix + "Nginx reload: failed",
	}, time.Now()) {
		t.Fatal("activation failure must be retryable without CA")
	}
	if shouldRetryCertificateActivation(model.Certificate{
		Status:  "error",
		Message: certificateActivationFailedPrefix + "x",
	}, time.Now()) {
		t.Fatal("error status is not an activation retry")
	}
}

func TestAutoRenewRechecksActivationOutsideIssuanceWindow(t *testing.T) {
	installCertificateDatabase(t)
	installFakeNginx(t, true)
	cert := createAppliedCertificate(t)
	signedAt := time.Now().Add(-time.Hour)
	expiry := signedAt.Add(90 * 24 * time.Hour)
	if err := global.DB.Model(&cert).Updates(map[string]interface{}{
		"auto_renew": true, "expire_date": expiry,
		"last_auto_renewed_at": signedAt,
		"message":              certificateActivationFailedPrefix + "previous fingerprint mismatch",
	}).Error; err != nil {
		t.Fatal(err)
	}
	AutoRenewCerts()
	var result model.Certificate
	if err := global.DB.First(&result, cert.ID).Error; err != nil {
		t.Fatal(err)
	}
	if result.Status != "applied" || result.Message != "" || !result.ExpireDate.Equal(expiry) ||
		result.LastAutoRenewedAt == nil || !result.LastAutoRenewedAt.Equal(signedAt) {
		t.Fatal("expected the activation warning to clear without a new issuance or renewal date change")
	}
}

func TestActivationFailureDoesNotBlockDueRenewal(t *testing.T) {
	for _, trigger := range []certificateRenewalTrigger{certificateRenewalManual, certificateRenewalAuto} {
		t.Run(string(trigger), func(t *testing.T) {
			installCertificateDatabase(t)
			useTestCredentials(t)
			installFakeNginx(t, true)
			global.CONF.System.DataDir = t.TempDir()
			// An empty account table proves we reached issuance without contacting a CA.
			if err := global.DB.AutoMigrate(&model.AcmeAccount{}, &model.Notification{}); err != nil {
				t.Fatal(err)
			}
			cert := createAppliedCertificate(t)
			expiry := time.Now().Add(-time.Hour)
			if trigger == certificateRenewalAuto {
				expiry = time.Now().Add(certificateRenewBefore)
			}
			if err := global.DB.Model(&cert).Updates(map[string]any{
				"auto_renew": trigger == certificateRenewalAuto, "expire_date": expiry,
				"pem": "pem", "private_key": "key", "message": certificateActivationFailedPrefix + "expired",
			}).Error; err != nil {
				t.Fatal(err)
			}
			if trigger == certificateRenewalAuto {
				AutoRenewCerts()
			} else {
				_ = NewICertificateService().Renew(cert.ID)
			}
			var stored model.Certificate
			if err := global.DB.First(&stored, cert.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != "error" || stored.Message != "ACME 账户不存在" {
				t.Fatalf("renewal did not reach ACME lookup: status=%s message=%q", stored.Status, stored.Message)
			}
		})
	}
}

func TestActivationFailureRenewalPlanBoundary(t *testing.T) {
	now := time.Now()
	cert := model.Certificate{Status: "applied", AutoRenew: true, Pem: "pem", PrivateKey: "key", Message: certificateActivationFailedPrefix + "expired"}
	for _, tc := range []struct {
		remaining time.Duration
		want      string
	}{
		{certificateRenewBefore + time.Nanosecond, renewalPlanActivationFailed},
		{certificateRenewBefore, renewalPlanRenewDue},
		{0, renewalPlanExpired},
	} {
		cert.ExpireDate = now.Add(tc.remaining)
		if got := buildCertificateRenewalPlanItem(cert, nil, now, time.UTC).Status; got != tc.want {
			t.Errorf("remaining %s: got %s, want %s", tc.remaining, got, tc.want)
		}
	}
}
