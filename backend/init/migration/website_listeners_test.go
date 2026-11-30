package migration

import (
	"path/filepath"
	"testing"

	"xpanel/app/model"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
)

func TestWebsiteListenerUpgradePreservesSiteAndBackupIdentity(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "panel.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.Website{}, &model.Cronjob{}, &model.BackupRecord{}, &model.Setting{}); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE UNIQUE INDEX idx_websites_primary_domain ON websites(primary_domain)").Error; err != nil {
		t.Fatal(err)
	}
	site := model.Website{PrimaryDomain: "192.0.2.10", Alias: "photos", HttpsPort: 8443, CertificateID: 8}
	job := model.Cronjob{Type: "website", Website: site.PrimaryDomain}
	archive := model.BackupRecord{Type: "website", Name: site.PrimaryDomain, FileDir: "/backup/old", FileName: "old.tar.gz"}
	for _, row := range []any{&site, &job, &archive} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := migrateWebsiteListeners(db); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{&site, &job, &archive} {
		if err := db.First(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	if job.WebsiteID != site.ID || archive.WebsiteID != site.ID || archive.FileName != "old.tar.gz" || site.LegacyLogName != site.PrimaryDomain || site.CertificateID != 8 || site.HttpsPort != 8443 {
		t.Fatal("upgrade changed original site or lost backup identity")
	}
	if err := db.Create(&model.Website{PrimaryDomain: site.PrimaryDomain, Alias: "metrics", HttpsPort: 9443, CertificateID: 8}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.Website{PrimaryDomain: "other.example", Alias: site.Alias}).Error; err == nil {
		t.Fatal("lost unique site alias")
	}
}
