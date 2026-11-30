package migration

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"xpanel/app/model"
	"xpanel/global"
	"xpanel/utils/websitecontent"

	"github.com/google/uuid"
	hostUtil "github.com/shirou/gopsutil/v4/host"
	"gorm.io/gorm"
)

const fleetRetirementMigrationKey = "_mig_fleet_retirement_cleanup"

// Init 执行数据库自动迁移
func Init() {
	if err := global.DB.AutoMigrate(
		&model.Setting{},
		&model.LoginLog{},
		&model.PanelAccessLog{},
		&model.OperationLog{},
		&model.Host{},
		&model.Command{},
		&model.Group{},
		&model.AcmeAccount{},
		&model.DnsAccount{},
		&model.Certificate{},
		&model.Website{},
		&model.Cronjob{},
		&model.CronjobRecord{},
		&model.DatabaseServer{},
		&model.DatabaseInstance{},
		&model.BackupAccount{},
		&model.BackupRecord{},
		&model.Node{},
		&model.TrafficConfig{},
		&model.TrafficHourly{},
		&model.TrafficSnapshot{},
		&model.GostService{},
		&model.GostChain{},
		&model.FirewallForward{},
		&model.CertSource{},
		&model.CertSyncLog{},
		&model.CertServerAccessLog{},
		&model.HAProxyLB{},
		&model.HAProxyBackend{},
		&model.HAProxyServer{},
		&model.HAProxyACLRule{},
		&model.HAProxyConfigVersion{},
		&model.Notification{},
		&model.ComposeProject{},
		&model.ComposeTask{},
		&model.PanelSession{},
	); err != nil {
		panic("Failed to auto-migrate database: " + err.Error())
	}

	if err := runOnceDataMigrations(); err != nil {
		panic("Failed to run security-critical data migrations: " + err.Error())
	}
	if err := repairManagedWebsitePermissions(global.DB, websitecontent.DefaultPolicy()); err != nil {
		global.LOG.Warnf("Migration: repair managed website permissions failed: %v", err)
	}

	initDefaultSettings()
	ensureSSLDir()
	migrateMonitorDB()
	global.LOG.Info("Database migration completed")
}

func runOnceDataMigrations() error {
	migrated := func(key string) bool {
		var count int64
		global.DB.Model(&model.Setting{}).Where("`key` = ?", key).Count(&count)
		return count > 0
	}
	markDone := func(key string) {
		global.DB.Create(&model.Setting{Key: key, Value: "done"})
	}

	if err := migrateFleetRetirementSettings(); err != nil {
		return err
	}

	if !migrated("_mig_website_listeners") {
		if err := migrateWebsiteListeners(global.DB); err != nil {
			return err
		}
	}

	if !migrated("_mig_backup_database_instance") {
		err := global.DB.Transaction(func(tx *gorm.DB) error {
			var rows []model.BackupRecord
			err := tx.Where("type = ? AND COALESCE(db_instance_id, 0) = 0", "database").FindInBatches(&rows, 500, func(_ *gorm.DB, _ int) error {
				for _, row := range rows {
					if id := model.LegacyDBInstanceID(row.Name, row.FileName); id != 0 {
						if err := tx.Model(&row).UpdateColumn("db_instance_id", id).Error; err != nil {
							return err
						}
					}
				}
				return nil
			}).Error
			if err != nil {
				return err
			}
			return tx.Create(&model.Setting{Key: "_mig_backup_database_instance", Value: "done"}).Error
		})
		if err != nil {
			return err
		}
	}

	if !migrated("_mig_website_perf_defaults") {
		global.DB.Exec("UPDATE websites SET gzip_enable = 1, security_headers = 1 WHERE gzip_enable = 0 AND security_headers = 0")
		markDone("_mig_website_perf_defaults")
		global.LOG.Info("Migration: enabled gzip & security headers for existing websites")
	}

	if !migrated("_mig_ssl_dir_independent") {
		migrateSSLCertsToIndependentDir()
		markDone("_mig_ssl_dir_independent")
	}

	if !migrated("_mig_notification_delivery_defaults") {
		global.DB.Exec("UPDATE notifications SET show_badge = 1 WHERE show_badge = 0")
		global.DB.Exec("UPDATE notifications SET popup = 0 WHERE popup != 0")
		markDone("_mig_notification_delivery_defaults")
	}

	// 一次性把历史装机的 AutoUpgrade=enable 改为 disable，避免发布失败连带把
	// 全部面板搞挂；用户后续如需自动升级请显式在 设置 中重新开启。
	if !migrated("_mig_auto_upgrade_default_off") {
		global.DB.Exec("UPDATE settings SET value = 'disable' WHERE `key` = 'AutoUpgrade' AND value = 'enable'")
		markDone("_mig_auto_upgrade_default_off")
		global.LOG.Info("Migration: forced AutoUpgrade=disable for safety; re-enable manually if desired")
	}

	if err := migrateCertificateLineageAndPause(); err != nil {
		global.LOG.Errorf("Migration: certificate lineage and source pause failed: %v", err)
	}
	return nil
}

// migrateFleetRetirementSettings removes every Fleet* setting row before defaults
// are inserted. Uses a raw prefix delete so unknown future Fleet keys are also
// purged; values are never decrypted, converted, or reused.
// Marker key _mig_fleet_retirement_cleanup does not match Fleet%.
func migrateFleetRetirementSettings() error {
	return global.DB.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.Setting{}).Where("`key` = ?", fleetRetirementMigrationKey).Count(&count).Error; err != nil {
			return err
		}
		// Always ensure Fleet% is empty: first run retires data; later runs
		// converge if old components or restored backups re-insert Fleet rows.
		if err := tx.Where("`key` LIKE ?", "Fleet%").Delete(&model.Setting{}).Error; err != nil {
			return err
		}
		if count > 0 {
			return nil
		}
		return tx.Create(&model.Setting{Key: fleetRetirementMigrationKey, Value: "done"}).Error
	})
}

// Pin name-based jobs while domains are still unique. Existing archives and
// running Nginx configurations keep their original paths during the upgrade.
func migrateWebsiteListeners(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		for _, query := range []string{
			`UPDATE cronjobs SET website_id = (SELECT MIN(id) FROM websites WHERE primary_domain = cronjobs.website)
			 WHERE type = 'website' AND COALESCE(website_id,0) = 0 AND
			 (SELECT COUNT(*) FROM websites WHERE primary_domain = cronjobs.website) = 1`,
			`UPDATE backup_records SET website_id = (SELECT MIN(id) FROM websites WHERE primary_domain = backup_records.name)
			 WHERE type = 'website' AND COALESCE(website_id,0) = 0 AND
			 (SELECT COUNT(*) FROM websites WHERE primary_domain = backup_records.name) = 1 AND
			 EXISTS (SELECT 1 FROM websites WHERE primary_domain = backup_records.name AND created_at <= backup_records.created_at)`,
			`UPDATE websites SET legacy_log_name = primary_domain`,
			`DROP INDEX IF EXISTS idx_websites_primary_domain`,
		} {
			if err := tx.Exec(query).Error; err != nil {
				return err
			}
		}
		return tx.Create(&model.Setting{Key: "_mig_website_listeners", Value: "done"}).Error
	})
}

func migrateCertificateLineageAndPause() error {
	return global.DB.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&model.Setting{}).Where("`key` = ?", model.CertificateLineageMigrationKey).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return nil
		}

		var certs []model.Certificate
		if err := tx.Where("lineage_uid = '' OR lineage_uid IS NULL").Find(&certs).Error; err != nil {
			return err
		}
		for _, cert := range certs {
			if cert.Type == "synced" || cert.SourceType == "synced" {
				continue
			}
			if err := tx.Model(&model.Certificate{}).Where("id = ?", cert.ID).
				Update("lineage_uid", uuid.NewString()).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&model.CertSource{}).Where("1 = 1").
			Updates(map[string]interface{}{"enabled": false, "resume_required": true}).Error; err != nil {
			return err
		}
		return tx.Create(&model.Setting{Key: model.CertificateLineageMigrationKey, Value: "done"}).Error
	})
}

// migrateSSLCertsToIndependentDir 将旧 Nginx 目录下的证书迁移到独立 SSL 目录
func migrateSSLCertsToIndependentDir() {
	newDir := global.CONF.GetDefaultSSLDir()
	newCertsDir := filepath.Join(newDir, "certs")
	os.MkdirAll(newCertsDir, 0755)

	oldDirs := []string{
		"/etc/nginx/ssl/certs",
	}
	installDir := global.CONF.Nginx.InstallDir
	if installDir != "" {
		oldDirs = append(oldDirs, filepath.Join(installDir, "conf", "ssl", "certs"))
	}

	for _, oldCertsDir := range oldDirs {
		if oldCertsDir == newCertsDir {
			continue
		}
		entries, err := os.ReadDir(oldCertsDir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			srcDir := filepath.Join(oldCertsDir, entry.Name())
			dstDir := filepath.Join(newCertsDir, entry.Name())
			if _, err := os.Stat(dstDir); err == nil {
				continue
			}
			if err := copyDir(srcDir, dstDir); err != nil {
				global.LOG.Warnf("Migrate cert %s failed: %v", entry.Name(), err)
				continue
			}
			global.LOG.Infof("Migrated cert directory: %s -> %s", srcDir, dstDir)
		}
	}
}

func copyDir(src, dst string) error {
	if err := os.MkdirAll(dst, 0755); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		if entry.IsDir() {
			if err := copyDir(srcPath, dstPath); err != nil {
				return err
			}
		} else {
			if err := copyFile(srcPath, dstPath); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFile(src, dst string) error {
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// ensureSSLDir 确保 SSL 证书独立目录存在
func ensureSSLDir() {
	sslDir := global.CONF.GetDefaultSSLDir()
	dirs := []string{
		sslDir,
		sslDir + "/certs",
		sslDir + "/logs",
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0755); err != nil {
			global.LOG.Warnf("Failed to create SSL dir %s: %v", d, err)
		}
	}
	migrateWildcardCertDirs(filepath.Join(sslDir, "certs"))
}

// migrateWildcardCertDirs renames dirs like "*.example.com" to "_wildcard.example.com"
func migrateWildcardCertDirs(certsDir string) {
	entries, err := os.ReadDir(certsDir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !strings.Contains(name, "*") {
			continue
		}
		newName := strings.ReplaceAll(name, "*", "_wildcard")
		oldPath := filepath.Join(certsDir, name)
		newPath := filepath.Join(certsDir, newName)
		if _, err := os.Stat(newPath); err == nil {
			os.RemoveAll(oldPath)
			global.LOG.Infof("Wildcard cert dir already migrated, removed old: %s", oldPath)
			continue
		}
		if err := os.Rename(oldPath, newPath); err != nil {
			global.LOG.Warnf("Failed to migrate wildcard cert dir %s → %s: %v", oldPath, newPath, err)
		} else {
			global.LOG.Infof("Migrated wildcard cert dir: %s → %s", oldPath, newPath)
		}
	}
}

func migrateMonitorDB() {
	if global.MonitorDB == nil {
		return
	}
	if err := global.MonitorDB.AutoMigrate(
		&model.MonitorBase{},
		&model.MonitorIO{},
		&model.MonitorNetwork{},
		&model.MonitorSensor{},
	); err != nil {
		global.LOG.Errorf("Failed to auto-migrate monitor database: %v", err)
	}
}

func getDefaultPanelName() string {
	info, err := hostUtil.Info()
	if err == nil && info.Hostname != "" {
		return info.Hostname
	}
	return "X-Panel"
}

func initDefaultSettings() {
	defaults := []model.Setting{
		{Key: "UserName", Value: "admin"},
		{Key: "Password", Value: ""},
		{Key: "Language", Value: "zh"},
		{Key: "SessionTimeout", Value: "86400"},
		{Key: "PanelName", Value: getDefaultPanelName()},
		{Key: "Theme", Value: "auto"},
		{Key: "SecurityEntrance", Value: ""},
		{Key: "MFAStatus", Value: "Disable"},
		{Key: "MFASecret", Value: ""},
		{Key: "SSLDir", Value: ""},
		{Key: "UpgradeURL", Value: "https://xpanel.qm.mk"},
		{Key: "GitHubToken", Value: ""},
		{Key: "AgentToken", Value: ""},
		// 默认关闭面板侧自动升级，避免发布失败导致大规模实例不可用；
		// 需要时由用户在本机设置中开启。
		{Key: "AutoUpgrade", Value: "disable"},
		{Key: "AppearanceConfig", Value: "{}"},
		{Key: "CertServerEnabled", Value: "disable"},
		{Key: "CertServerToken", Value: ""},
		{Key: "MonitorStatus", Value: "enable"},
		{Key: "MonitorInterval", Value: "300"},
		{Key: "MonitorStoreDays", Value: "7"},
		{Key: "DefaultNetwork", Value: "all"},
		{Key: "DefaultIO", Value: "all"},
		{Key: "ProxyEnable", Value: "disable"},
		{Key: "ProxyType", Value: "mix"},
		{Key: "ProxyAddress", Value: ""},
		{Key: "ProxyNoProxy", Value: "localhost,127.0.0.1,::1"},
		// Bundled Nezha Agent defaults (disabled until explicitly configured).
		{Key: "NezhaEnabled", Value: "false"},
		{Key: "NezhaServer", Value: ""},
		{Key: "NezhaClientSecret", Value: ""},
		{Key: "NotificationPreferences", Value: `{"defaults":{"center":true,"badge":true,"popup":false},"events":{"file.upload.completed":{"center":true,"badge":false,"popup":false},"file.task.success":{"center":true,"badge":false,"popup":false},"file.task.cancelled":{"center":true,"badge":false,"popup":false},"file.task.failed":{"center":true,"badge":true,"popup":true},"database.task.success":{"center":true,"badge":false,"popup":false},"database.task.cancelled":{"center":true,"badge":false,"popup":false},"database.task.failed":{"center":true,"badge":true,"popup":true},"cronjob.success":{"center":true,"badge":false,"popup":false},"cronjob.failed":{"center":true,"badge":true,"popup":true},"ssl.renew.failed":{"center":true,"badge":true,"popup":true},"security.login.failed":{"center":true,"badge":true,"popup":true}}}`},
	}

	for _, s := range defaults {
		var count int64
		global.DB.Model(&model.Setting{}).Where("`key` = ?", s.Key).Count(&count)
		if count == 0 {
			global.DB.Create(&s)
		}
	}
}
