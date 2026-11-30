package service

import (
	"os"
	"path/filepath"
	"testing"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/constant"
	"xpanel/global"
)

func TestRetentionSeparatesDatabaseInstancesAndPreservesUnidentifiedHistory(t *testing.T) {
	installDatabaseServiceDB(t)
	if err := global.DB.AutoMigrate(&model.BackupRecord{}); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	add := func(id uint, name string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("dump"), 0600); err != nil {
			t.Fatal(err)
		}
		record := model.BackupRecord{DBInstanceID: id, Type: "database", Name: "app", CronjobID: 1, FileName: name, FileDir: dir, Status: constant.StatusSuccess}
		if err := global.DB.Create(&record).Error; err != nil {
			t.Fatal(err)
		}
		return path
	}
	legacy := add(0, "old.sql")
	old1 := add(1, "one-old.sql")
	old2 := add(2, "two-old.sql")
	new1 := add(1, "one-new.sql")
	new2 := add(2, "two-new.sql")
	s := NewIBackupService()
	if err := s.CleanSuccessfulRecords(1, 1); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{legacy, new1, new2} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{old1, old2} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("unexpected retained file %s", path)
		}
	}
	// Make deletion fail deterministically, including when tests run as root.
	if err := os.Remove(new1); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(new1, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(new1, "child"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	add(1, "newest.sql")
	if err := s.CleanSuccessfulRecords(1, 1); err == nil {
		t.Fatal("retention hid a failed deletion")
	}
	var count int64
	if err := global.DB.Model(&model.BackupRecord{}).Where("file_name = ?", filepath.Base(new1)).Count(&count).Error; err != nil || count != 1 {
		t.Fatalf("missing retryable record: %v", err)
	}
}

func TestBackupSchedulePersistsExplicitZeroAndFalse(t *testing.T) {
	s := setupCronjobTest(t)
	zero, keepLocal := uint(0), false
	req := dto.CronjobCreate{Name: "external retention", Type: "directory", Spec: "1 1 1 1 *", SourceDir: "/data", RetainCopies: &zero, DeleteLocalAfterUpload: &keepLocal}
	if err := s.Create(req); err != nil {
		t.Fatal(err)
	}
	var job model.Cronjob
	if err := global.DB.First(&job).Error; err != nil || job.RetainCopies != 0 || job.DeleteLocalAfterUpload {
		t.Fatalf("explicit choices lost: %+v %v", job, err)
	}
	req.Name = "defaults"
	req.RetainCopies = nil
	req.DeleteLocalAfterUpload = nil
	if err := s.Create(req); err != nil {
		t.Fatal(err)
	}
	var defaults model.Cronjob
	if err := global.DB.Last(&defaults).Error; err != nil || defaults.RetainCopies != 7 || !defaults.DeleteLocalAfterUpload {
		t.Fatalf("unexpected defaults: %+v %v", defaults, err)
	}
}

func TestLegacyDatabaseBackupIdentity(t *testing.T) {
	for file, want := range map[string]uint{
		"db_7_app_v2_20261129120000_31415.dump": 7,
		"db_app_v2_20261129120000.sql":          0,
		"db_7_other_20261129120000_31415.sql":   0,
		"db_7_app_v2_abc.sql":                   0,
	} {
		if got := model.LegacyDBInstanceID("app_v2", file); got != want {
			t.Errorf("%s: got %d want %d", file, got, want)
		}
	}
}
