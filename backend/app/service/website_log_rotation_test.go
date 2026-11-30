package service

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/app/repo"
	"xpanel/global"
)

func TestWebsiteLogRetentionDefaultsAndUpdates(t *testing.T) {
	setupManagedWebsiteNginx(t)
	global.CONF.Nginx.Mode = "prefix"
	global.CONF.Nginx.InstallDir = t.TempDir()
	global.CONF.Nginx.DetectNginx()

	websites := NewIWebsiteService()
	created, err := websites.Create(dto.WebsiteCreate{PrimaryDomain: "new.example", Type: "static", SiteDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	existing := model.Website{PrimaryDomain: "old.example", Alias: "old"}
	if err := repo.NewIWebsiteRepo().Create(&existing); err != nil {
		t.Fatal(err)
	}

	checkDays := func(id uint, want int32) {
		t.Helper()
		detail, err := websites.GetDetail(id)
		if err != nil {
			t.Fatal(err)
		}
		if detail.LogRetentionDays != want {
			t.Fatalf("site %d has %d retention days, want %d", id, detail.LogRetentionDays, want)
		}
	}
	checkDays(created.ID, 14)
	checkDays(existing.ID, 0)
	existingDays := int32(30)
	if err := websites.Update(dto.WebsiteUpdate{ID: existing.ID, LogRetentionDays: &existingDays}); err != nil {
		t.Fatal(err)
	}
	checkDays(existing.ID, 30)

	req := dto.WebsiteUpdate{ID: created.ID}
	days := int32(7)
	req.LogRetentionDays = &days
	if err := websites.Update(req); err != nil {
		t.Fatal(err)
	}
	checkDays(created.ID, 7)
	req.LogRetentionDays = nil
	if err := websites.Update(req); err != nil {
		t.Fatal(err)
	}
	checkDays(created.ID, 7)
	days = 0
	req.LogRetentionDays = &days
	if err := websites.Update(req); err != nil {
		t.Fatal(err)
	}
	checkDays(created.ID, 0)
}

func TestRotateWebsiteLogsUsesEachManagedSitePolicy(t *testing.T) {
	if _, err := exec.LookPath("logrotate"); err != nil {
		t.Skip("logrotate is required for this integration test")
	}
	setupManagedWebsiteNginx(t)
	websites := repo.NewIWebsiteRepo()
	for _, site := range []model.Website{
		{PrimaryDomain: "*.default.example", Alias: "default", LegacyLogName: "*.default.example", LogRetentionDays: 14},
		{PrimaryDomain: "short.example", Alias: "short", LegacyLogName: "short.example", LogRetentionDays: 7},
		{PrimaryDomain: "unmanaged.default.example", Alias: "unmanaged"},
		{PrimaryDomain: "source.example", Alias: "source", ConfigMode: "source", LogRetentionDays: 14},
	} {
		if err := websites.Create(&site); err != nil {
			t.Fatal(err)
		}
	}

	logDir := managedWebsiteLogDir()
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	defaultLog := filepath.Join(logDir, "*.default.example.access.log")
	shortLog := filepath.Join(logDir, "short.example.error.log")
	unmanagedLog := filepath.Join(logDir, "unmanaged.default.example.access.log")
	sourceLog := filepath.Join(logDir, "source.example.access.log")
	const message = "test log\n"
	for _, path := range []string{defaultLog, shortLog, unmanagedLog, sourceLog} {
		if err := os.WriteFile(path, []byte(message), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	nginx := global.CONF.Nginx
	reopenLog := filepath.Join(t.TempDir(), "reopens")
	reopenScript := "#!/bin/sh\n" +
		"test \"$1\" = -p && test \"$2\" = " + shellQuote(nginx.InstallDir) +
		" && test \"$3\" = -s && test \"$4\" = reopen || exit 1\n" +
		"echo reopen >> " + shellQuote(reopenLog) + "\n"
	if err := os.WriteFile(nginx.GetBinary(), []byte(reopenScript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nginx.GetPidPath(), []byte("1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	aged := time.Now().Add(-10 * 24 * time.Hour)
	archiveSuffix := "-" + aged.Format("20060102") + ".gz"
	for _, path := range []string{defaultLog + archiveSuffix, shortLog + archiveSuffix} {
		if err := os.WriteFile(path, []byte("archive"), 0o640); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, aged, aged); err != nil {
			t.Fatal(err)
		}
	}

	dataDir := global.CONF.System.DataDir
	lastRotation := time.Now().AddDate(0, 0, -1).Format("2006-1-2-15:4:5")
	state := "logrotate state -- version 2\n" +
		"\"" + defaultLog + "\" " + lastRotation + "\n" +
		"\"" + shortLog + "\" " + lastRotation + "\n"
	if err := os.WriteFile(filepath.Join(dataDir, "website-logrotate.status"), []byte(state), 0o640); err != nil {
		t.Fatal(err)
	}

	for range 2 {
		if err := rotateWebsiteLogs(); err != nil {
			t.Fatal(err)
		}
	}
	checkLog := func(path, want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v, want %q", path, got, err, want)
		}
	}
	checkLog(defaultLog, "")
	checkLog(shortLog, "")
	checkLog(unmanagedLog, message)
	checkLog(sourceLog, message)
	if _, err := os.Stat(defaultLog + archiveSuffix); err != nil {
		t.Fatalf("14-day policy lost a 10-day-old archive: %v", err)
	}
	if _, err := os.Stat(shortLog + archiveSuffix); !os.IsNotExist(err) {
		t.Fatalf("7-day policy kept a 10-day-old archive: %v", err)
	}
	today := "-" + time.Now().Format("20060102")
	checkLog(defaultLog+today, message)
	checkLog(shortLog+today, message)
	checkLog(reopenLog, "reopen\nreopen\n")
	checkPaths := expandLogPaths([]string{defaultLog})
	if !slices.Contains(checkPaths, defaultLog+today) {
		t.Fatalf("log analysis did not discover today's archive: %v", checkPaths)
	}
}
