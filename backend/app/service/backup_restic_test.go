package service

import (
	"archive/tar"
	"bytes"
	"encoding/pem"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/constant"
	"xpanel/global"
)

// When the CLI and rest-server are installed, exercise a private, authenticated remote repository.
func TestResticRemoteRoundTrip(t *testing.T) {
	bin, err := exec.LookPath("restic")
	if err != nil {
		t.Skip("restic not installed")
	}
	serverBin, err := exec.LookPath("rest-server")
	if err != nil {
		serverBin, err = exec.LookPath("restic-rest-server")
	}
	if err != nil {
		t.Skip("rest-server not installed")
	}
	root := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	// Reserve a loopback port; rest-server does not expose a listener API.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	passHash, err := bcrypt.GenerateFromPassword([]byte("transport-secret"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".htpasswd"), []byte("panel:"+string(passHash)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	proc := exec.Command(serverBin, "--listen", addr, "--path", root)
	if err := proc.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = proc.Process.Kill(); _ = proc.Wait() })
	upstream, err := url.Parse("http://" + addr)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(upstream)
	var denyDelete atomic.Bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if denyDelete.Load() && req.Method == http.MethodDelete && strings.Contains(req.URL.Path, "/snapshots/") {
			http.Error(w, "append only", http.StatusForbidden)
			return
		}
		proxy.ServeHTTP(w, req)
	}))
	defer server.Close()
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSL_CERT_FILE", cert)
	for end := time.Now().Add(5 * time.Second); ; {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(end) {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	account := &model.BackupAccount{Type: "restic", BackupPath: server.URL + "/panel/", Bucket: "panel", AccessKey: "transport-secret", Credential: "repository-secret"}
	cmd := exec.Command(bin, "-r", "rest:"+account.BackupPath, "init")
	cmd.Env = append(os.Environ(), "RESTIC_PASSWORD="+account.Credential, "RESTIC_REST_USERNAME=panel", "RESTIC_REST_PASSWORD="+account.AccessKey)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("init: %v %s", err, output)
	}
	installDatabaseServiceDB(t)
	useTestCredentials(t)
	if err := global.DB.AutoMigrate(&model.BackupAccount{}, &model.BackupRecord{}); err != nil {
		t.Fatal(err)
	}
	s := NewIBackupService()
	if err := s.CreateAccount(dto.BackupAccountCreate{Name: "remote", Type: account.Type, BackupPath: account.BackupPath, Credential: account.Credential, Bucket: account.Bucket, AccessKey: account.AccessKey}); err != nil {
		t.Fatal(err)
	}
	accounts, err := s.ListAccounts()
	if err != nil || len(accounts) != 1 {
		t.Fatalf("list accounts: %v", err)
	}
	account.ID = accounts[0].ID
	if err := s.TestAccount(dto.BackupAccountTest{ID: account.ID, Type: "restic", BackupPath: account.BackupPath, Bucket: account.Bucket}); err != nil {
		t.Fatal(err)
	}
	source := t.TempDir()
	content := []byte("retained contents")
	if err := os.WriteFile(filepath.Join(source, "app.txt"), content, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, "ignored.tmp"), content, 0600); err != nil {
		t.Fatal(err)
	}
	job := model.Cronjob{BaseModel: model.BaseModel{ID: 23}, SourceDir: source, TargetAccountID: account.ID, DeleteLocalAfterUpload: true, ExclusionRules: "*.tmp"}
	log, status, _ := NewICronjobService().(*CronjobService).execDirectoryBackup(&job)
	if status != constant.StatusSuccess {
		t.Fatal(log)
	}
	var record model.BackupRecord
	if err := global.DB.Where("cronjob_id = ?", job.ID).First(&record).Error; err != nil {
		t.Fatal(err)
	}
	archive, release, err := s.PrepareRecordFile(record.ID, "directory")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	reader := tar.NewReader(f)
	found := false
	for {
		h, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch filepath.Base(h.Name) {
		case "ignored.tmp":
			t.Fatal("excluded file in snapshot")
		case "app.txt":
			data, err := io.ReadAll(reader)
			found = err == nil && bytes.Equal(data, content)
		}
	}
	if !found {
		t.Fatal("file missing from restored archive")
	}
	dump := filepath.Join(source, "db.sql")
	if err := os.WriteFile(dump, content, 0600); err != nil {
		t.Fatal(err)
	}
	fileOut, err := s.UploadExistingFile(account.ID, dump, "database/app/db.sql", BackupJobOptions{DeleteLocal: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dump); !os.IsNotExist(err) {
		t.Fatal("staged file retained")
	}
	if err := s.CreateRecordFromOutput("database", "app", account.ID, 0, fileOut, constant.StatusSuccess, fileOut.Log); err != nil {
		t.Fatal(err)
	}
	var fileRecord model.BackupRecord
	if err := global.DB.Where("type = ?", "database").First(&fileRecord).Error; err != nil {
		t.Fatal(err)
	}
	file, releaseFile, err := s.PrepareRecordFile(fileRecord.ID, "database")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseFile()
	data, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(data, content) {
		t.Fatal("file restore failed")
	}
	denyDelete.Store(true)
	if err := s.DeleteRecord(record.ID); err == nil {
		t.Fatal("denied snapshot deletion reported success")
	}
	if _, cleanup, err := s.PrepareRecordFile(record.ID, "directory"); err != nil {
		t.Fatal("record lost after denied deletion", err)
	} else {
		cleanup()
	}
	denyDelete.Store(false)
	if err := s.DeleteRecord(record.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := prepareResticFile(account, &record); err == nil {
		t.Fatal("forgotten directory still readable")
	}
	if err := s.DeleteRecord(fileRecord.ID); err != nil {
		t.Fatal(err)
	}
}
