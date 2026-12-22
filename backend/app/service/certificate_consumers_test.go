package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"xpanel/app/model"
	"xpanel/global"

	"github.com/glebarez/sqlite"
	"github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

func installFakeNginx(t *testing.T, running bool) string {
	t.Helper()
	root := t.TempDir()
	callsPath := filepath.Join(root, "calls.log")
	for _, dir := range []string{filepath.Join(root, "sbin"), filepath.Join(root, "conf"), filepath.Join(root, "logs")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("create fake nginx dir: %v", err)
		}
	}
	script := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"$*\" >> %q\n", callsPath)
	if err := os.WriteFile(filepath.Join(root, "sbin", "nginx"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake nginx: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "conf", "nginx.conf"), []byte("events {}\n"), 0o644); err != nil {
		t.Fatalf("write fake nginx config: %v", err)
	}
	if running {
		if err := os.WriteFile(filepath.Join(root, "logs", "nginx.pid"), []byte(fmt.Sprintf("%d", os.Getpid())), 0o644); err != nil {
			t.Fatalf("write fake nginx pid: %v", err)
		}
	}
	previousConf, previousLog := global.CONF, global.LOG
	global.CONF.Nginx = global.NginxConfig{InstallDir: root, Mode: "prefix"}
	global.CONF.Nginx.DetectNginx()
	global.LOG = logrus.New()
	t.Cleanup(func() {
		global.CONF = previousConf
		global.LOG = previousLog
	})
	return callsPath
}

func installCertificateConsumerDatabase(t *testing.T) {
	t.Helper()
	database, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if err := database.AutoMigrate(&model.Website{}, &model.HAProxyLB{}, &model.GostService{}, &model.Certificate{}, &model.Setting{}); err != nil {
		t.Fatalf("migrate consumers: %v", err)
	}
	previous := global.DB
	global.DB = database
	t.Cleanup(func() { global.DB = previous })
}

func TestReloadNginxGlobalTestsConfigBeforeReload(t *testing.T) {
	callsPath := installFakeNginx(t, true)
	if err := reloadNginxGlobal(); err != nil {
		t.Fatalf("reload nginx: %v", err)
	}
	content, err := os.ReadFile(callsPath)
	if err != nil {
		t.Fatalf("read fake nginx calls: %v", err)
	}
	lines := strings.FieldsFunc(string(content), func(r rune) bool { return r == '\n' })
	if len(lines) != 2 || !strings.Contains(lines[0], "-t") || !strings.Contains(lines[1], "-s reload") {
		t.Fatalf("nginx calls = %#v, want config test before reload", lines)
	}
}

func TestFindCertificateConsumerTargetsIgnoresRunningNginxWithoutUsers(t *testing.T) {
	installCertificateConsumerDatabase(t)
	installFakeNginx(t, true)
	targets, err := findCertificateConsumerTargets([]uint{7})
	if err != nil {
		t.Fatalf("find consumers: %v", err)
	}
	if targets.Nginx || targets.HAProxy || targets.GOST {
		t.Fatalf("targets = %#v, unused certificate must not reload services", targets)
	}
}

func TestFindCertificateConsumerTargetsSkipsStoppedNginx(t *testing.T) {
	installCertificateConsumerDatabase(t)
	installFakeNginx(t, false)
	targets, err := findCertificateConsumerTargets([]uint{7})
	if err != nil {
		t.Fatalf("find consumers: %v", err)
	}
	if targets.Nginx {
		t.Fatalf("targets = %#v, stopped nginx must not be selected", targets)
	}
}

func TestRefreshCertificateConsumersRunsRemainingTargetsAfterFailure(t *testing.T) {
	var calls []string
	err := refreshCertificateConsumers(certificateConsumerTargets{
		Nginx:   true,
		HAProxy: true,
		GOST:    true,
	}, certificateConsumerRefreshActions{
		ReloadNginx: func() error {
			calls = append(calls, "nginx")
			return nil
		},
		ReloadHAProxy: func() error {
			calls = append(calls, "haproxy")
			return errors.New("reload failed")
		},
		ReloadGOST: func() error {
			calls = append(calls, "gost")
			return nil
		},
	})
	if err == nil {
		t.Fatal("expected a consumer refresh error")
	}
	if want := []string{"nginx", "haproxy", "gost"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("expected all selected consumers to be attempted, got %v", calls)
	}
}

func TestRefreshCertificateConsumersVerifiesAfterReloadAndContinuesAfterVerifyFailure(t *testing.T) {
	var calls []string
	err := refreshCertificateConsumers(certificateConsumerTargets{Nginx: true, HAProxy: true, GOST: true}, certificateConsumerRefreshActions{
		ReloadNginx: func() error {
			calls = append(calls, "reload")
			return nil
		},
		VerifyNginx: func() error {
			calls = append(calls, "verify")
			return errors.New("fingerprint mismatch")
		},
		ReloadHAProxy: func() error {
			calls = append(calls, "haproxy")
			return nil
		},
		ReloadGOST: func() error {
			calls = append(calls, "gost")
			return nil
		},
	})
	if err == nil || !strings.Contains(err.Error(), "fingerprint mismatch") {
		t.Fatalf("refresh error = %v", err)
	}
	want := []string{"reload", "verify", "haproxy", "gost"}
	if !reflect.DeepEqual(calls, want) {
		t.Fatalf("calls = %#v, want %#v", calls, want)
	}
}

func TestCertificateSyncPostActionsRefreshBeforeCustomCommand(t *testing.T) {
	var calls []string
	refreshErr := errors.New("refresh failed")
	err := runCertificateSyncPostActions([]uint{7}, "custom command",
		func(ids []uint) error {
			if !reflect.DeepEqual(ids, []uint{7}) {
				t.Fatalf("unexpected certificate IDs: %v", ids)
			}
			calls = append(calls, "refresh")
			return refreshErr
		},
		func(command string) error {
			if command != "custom command" {
				t.Fatalf("unexpected command: %s", command)
			}
			calls = append(calls, "command")
			return nil
		},
	)
	if !errors.Is(err, refreshErr) {
		t.Fatalf("expected refresh error, got %v", err)
	}
	if want := []string{"refresh", "command"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("expected refresh before command, got %v", calls)
	}
}

func TestCertificateSyncStatusKeepsRefreshFailureRetryable(t *testing.T) {
	status := certificateSyncStatus(1, 0, 0, errors.New("consumer refresh failed"))
	if status != "warning" {
		t.Fatalf("expected refresh failure to remain retryable as warning, got %q", status)
	}
}

func TestVerifyNginxCertificateRetriesTransientFingerprintMismatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	probes := 0
	err := verifyNginxCertificateWithRetry(ctx, time.Millisecond, func(context.Context) error {
		probes++
		if probes < 3 {
			return errWebsiteCertificateFingerprintMismatch
		}
		return nil
	})
	if err != nil || probes != 3 {
		t.Fatalf("verification error=%v, probes=%d; want success after three attempts", err, probes)
	}
}

func TestVerifyNginxCertificateRetainsPermanentFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	err := verifyNginxCertificateWithRetry(ctx, time.Hour, func(context.Context) error {
		cancel()
		return errWebsiteCertificateFingerprintMismatch
	})
	if !errors.Is(err, errWebsiteCertificateFingerprintMismatch) {
		t.Fatalf("verification error=%v; want the actual mismatch", err)
	}

	probes := 0
	badConfig := errors.New("invalid certificate")
	err = verifyNginxCertificateWithRetry(context.Background(), time.Millisecond, func(context.Context) error {
		probes++
		return badConfig
	})
	if !errors.Is(err, badConfig) || probes != 1 {
		t.Fatalf("verification error=%v, probes=%d; want a single configuration failure", err, probes)
	}
}

func TestReloadMigratesOnlyManagedLegacyCertificatePaths(t *testing.T) {
	installCertificateConsumerDatabase(t)
	root := filepath.Dir(installFakeNginx(t, true))
	global.CONF.System.DataDir = t.TempDir()
	sslDir := global.CONF.GetDefaultSSLDir()
	cert := model.Certificate{PrimaryDomain: "*.example.com", Domains: "example.com", Status: "applied", Provider: "dns"}
	if err := global.DB.Create(&cert).Error; err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	dir := certDirPath(sslDir, cert)
	writeCertificateFixture(t, dir, []string{"*.example.com"}, now.Add(-time.Hour), now.Add(90*24*time.Hour))
	legacy := filepath.Join(sslDir, "certs", "example.com")
	content := func(dir string) string {
		return fmt.Sprintf("server {\n    # keep %s/fullchain.pem\n    ssl_certificate %s/fullchain.pem;\n    ssl_certificate_key %s/privkey.pem;\n    ssl_trusted_certificate %s/fullchain.pem;\n}\n", legacy, dir, dir, dir)
	}
	for _, alias := range []string{"managed", "current", "external", "custom", "excluded", "source", "stopped"} {
		site := model.Website{Alias: alias, PrimaryDomain: alias + ".example.com", Type: "static", ConfigMode: "managed", Status: "running", SSLEnable: true, CertificateID: cert.ID}
		switch alias {
		case "external":
			site.NginxConfPath = GetSiteConfPath(alias)
		case "custom":
			site.CustomNginx = "ssl_certificate_key " + legacy + "/privkey.pem;"
		case "excluded":
			site.SkipCertAdapt = true
		case "source":
			site.ConfigMode = "source"
		case "stopped":
			site.Status = "stopped"
		}
		if err := global.DB.Create(&site).Error; err != nil {
			t.Fatal(err)
		}
		writeNginxFixture(t, GetSiteConfPath(alias), content(legacy))
	}
	// Old system-mode installations can have NULL paths for managed sites.
	if err := global.DB.Model(&model.Website{}).Where("alias = ?", "managed").Update("nginx_conf_path", nil).Error; err != nil {
		t.Fatal(err)
	}
	check := func(alias, want string) {
		t.Helper()
		data, err := os.ReadFile(GetSiteConfPath(alias))
		if err != nil || string(data) != content(want) {
			t.Fatalf("%s config=%s error=%v", alias, data, err)
		}
	}
	ids := []uint{cert.ID}
	// A legacy-only certificate must keep working until its first ID-based issuance.
	if err := os.Rename(dir, legacy); err != nil {
		t.Fatal(err)
	}
	if err := reloadNginxForCertificates(ids); err != nil {
		t.Fatal(err)
	}
	check("managed", legacy)
	check("current", legacy)
	if err := os.Rename(legacy, dir); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(root, "sbin", "nginx")
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := reloadNginxForCertificates(ids); err == nil {
		t.Fatal("expected failed config test")
	}
	check("managed", legacy)
	check("current", legacy)
	if err := os.WriteFile(binary, []byte("#!/bin/sh\nexit 0\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := reloadNginxForCertificates(ids); err != nil {
		t.Fatal(err)
	}
	check("managed", dir)
	check("current", dir)
	for _, alias := range []string{"external", "custom", "excluded", "source", "stopped"} {
		check(alias, legacy)
	}
}
