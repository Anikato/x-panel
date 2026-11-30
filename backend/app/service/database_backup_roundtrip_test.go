package service

import (
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/constant"
	"xpanel/global"
)

// Test against an isolated PostgreSQL cluster with only a private Unix socket.
func TestEncryptedPostgresBackupRoundTrip(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("initdb requires an unprivileged test user")
	}
	for _, tool := range []string{"initdb", "pg_ctl", "pg_dump", "pg_restore"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
	dir := t.TempDir()
	cluster := filepath.Join(dir, "pg")
	if out, err := exec.Command("initdb", "-A", "trust", "--no-locale", "-U", "postgres", "-D", cluster).CombinedOutput(); err != nil {
		t.Fatalf("initdb: %v %s", err, out)
	}
	// Use a short private socket path, independent of TCP and of machine-wide clusters.
	socket, err := os.MkdirTemp("", "xp-pg-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(socket)
	if out, err := exec.Command("pg_ctl", "-D", cluster, "-l", filepath.Join(dir, "pg.log"), "-o", fmt.Sprintf("-k %s -c listen_addresses='' -p 25432", socket), "-w", "start").CombinedOutput(); err != nil {
		t.Fatalf("pg_ctl: %v %s", err, out)
	}
	defer func() {
		if out, err := exec.Command("pg_ctl", "-D", cluster, "-m", "immediate", "-w", "stop").CombinedOutput(); err != nil {
			t.Errorf("stop cluster: %v %s", err, out)
		}
	}()
	db, err := sql.Open("postgres", "host="+socket+" port=25432 dbname=postgres user=postgres sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE backup_probe (n int); INSERT INTO backup_probe VALUES (42)"); err != nil {
		t.Fatal(err)
	}

	installDatabaseServiceDB(t)
	if err := global.DB.AutoMigrate(&model.BackupAccount{}, &model.BackupRecord{}); err != nil {
		t.Fatal(err)
	}
	prev := global.CONF.System.DataDir
	global.CONF.System.DataDir = dir
	t.Cleanup(func() { global.CONF.System.DataDir = prev })
	server := model.DatabaseServer{Name: "fixture", Type: "postgresql", Address: socket, Port: 25432, Username: "postgres"}
	if err := global.DB.Create(&server).Error; err != nil {
		t.Fatal(err)
	}
	instance := model.DatabaseInstance{Name: "postgres", ServerID: server.ID}
	if err := global.DB.Create(&instance).Error; err != nil {
		t.Fatal(err)
	}
	account := model.BackupAccount{Name: "separate storage", Type: "local", BackupPath: t.TempDir()}
	if err := global.DB.Create(&account).Error; err != nil {
		t.Fatal(err)
	}

	cron := NewICronjobService().(*CronjobService)
	for _, accountID := range []uint{0, account.ID} {
		job := model.Cronjob{BaseModel: model.BaseModel{ID: 17}, DBType: "postgresql", DBInstanceID: instance.ID, TargetAccountID: accountID, EncryptPassword: "backup passphrase"}
		msg, status, file := cron.execDatabaseBackup(&job)
		if status != constant.StatusSuccess || !strings.HasSuffix(file, ".dump.age") {
			t.Fatalf("backup %d: %s %s", accountID, file, msg)
		}
		var record model.BackupRecord
		if err := global.DB.Where("account_id = ? AND db_instance_id = ?", accountID, instance.ID).First(&record).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("DROP TABLE backup_probe"); err != nil {
			t.Fatal(err)
		}
		s := NewIDatabaseService()
		req := dto.DatabaseInstanceRestore{ID: instance.ID, BackupRecordID: record.ID, Password: "wrong password"}
		if err := s.RestoreInstance(req); err == nil {
			t.Fatal("accepted wrong password")
		}
		req.Password = job.EncryptPassword
		if err := s.RestoreInstance(req); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := db.QueryRow("SELECT n FROM backup_probe").Scan(&n); err != nil || n != 42 {
			t.Fatalf("restored row: %d %v", n, err)
		}
	}
}
