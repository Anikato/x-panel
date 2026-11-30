package service

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/app/repo"
	"xpanel/buserr"
	"xpanel/constant"
	"xpanel/global"
	archiveUtil "xpanel/utils/backup"
	"xpanel/utils/checksum"
	cs "xpanel/utils/cloud_storage"

	"github.com/google/uuid"
)

type IBackupService interface {
	CreateAccount(req dto.BackupAccountCreate) error
	UpdateAccount(req dto.BackupAccountUpdate) error
	TestAccount(req dto.BackupAccountTest) error
	DeleteAccount(id uint) error
	ListAccounts() ([]dto.BackupAccountInfo, error)
	GetAccount(id uint) (*model.BackupAccount, error)

	Backup(req dto.BackupCreate) error
	SearchRecords(req dto.BackupRecordSearch) (int64, []dto.BackupRecordInfo, error)
	DeleteRecord(id uint) error
	PrepareRecordFile(id uint, expectedType string) (string, func(), error)
	CreateRecordForFile(backupType, name string, accountID uint, cronjobID uint, filePath string, size int64, status string, message string) error
	CreateRecordFromOutput(backupType, name string, accountID uint, cronjobID uint, output *BackupOutput, status, message string) error
	CleanSuccessfulRecords(cronjobID uint, retainCopies uint) error
	ListStorageObjects(req dto.BackupStorageReq) ([]dto.BackupStorageObject, error)
	ReadStorageObject(req dto.BackupStorageReq) (string, error)
	SaveStorageObject(req dto.BackupStorageReq) error
	DeleteStorageObject(req dto.BackupStorageReq) error
	UploadStorageObject(accountID uint, targetPath, srcFile string) error
	PrepareStorageObject(req dto.BackupStorageReq) (string, func(), error)

	PerformBackup(backupType, name, dbType, sourceDir string, accountID uint) (string, error)
	PerformBackupWithInfo(backupType, name, dbType, sourceDir string, accountID uint) (*BackupOutput, error)
	PerformBackupWithOptions(backupType, name, dbType, sourceDir string, accountID uint, opts BackupJobOptions) (*BackupOutput, error)
	PerformDatabaseInstanceBackupWithInfo(instanceID uint, accountID uint) (*BackupOutput, error)
	PerformDatabaseInstanceBackupWithOptions(instanceID uint, accountID uint, opts BackupJobOptions) (*BackupOutput, error)
	UploadExistingFile(accountID uint, localFile, targetPath string, opts BackupJobOptions) (*BackupOutput, error)
}

type BackupOutput struct {
	WebsiteID    uint
	DBInstanceID uint
	SnapshotID   string
	SnapshotPath string
	Path         string
	Size         int64
	SHA256       string
	LocalPath    string
	Log          string
}

type BackupJobOptions struct {
	WebsiteID       uint
	CompressFormat  string
	EncryptPassword string
	ExclusionRules  string
	DeleteLocal     bool
	SourcePath      string
}

type backupLog struct {
	lines []string
}

func (l *backupLog) step(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.lines = append(l.lines, time.Now().Format("15:04:05")+" "+msg)
	if global.LOG != nil {
		global.LOG.Infof("[backup] %s", msg)
	}
}

func (l *backupLog) String() string {
	return strings.Join(l.lines, "\n")
}

const (
	backupTempSpaceBuffer int64 = 256 * 1024 * 1024
	storageEditorMaxBytes int64 = 2 * 1024 * 1024
)

func NewIBackupService() IBackupService {
	return &BackupService{repo: repo.NewIBackupRepo(), dbRepo: repo.NewIDatabaseRepo()}
}

type BackupService struct {
	repo   repo.IBackupRepo
	dbRepo repo.IDatabaseRepo
}

func (s *BackupService) CreateAccount(req dto.BackupAccountCreate) error {
	account := &model.BackupAccount{
		Name: req.Name, Type: req.Type, Bucket: req.Bucket,
		AccessKey: req.AccessKey, Credential: req.Credential,
		BackupPath: req.BackupPath, Vars: req.Vars,
	}
	if account.Type == "restic" {
		if _, err := resticRepository(account); err != nil {
			return err
		}
	}
	return s.repo.CreateAccount(account)
}

func (s *BackupService) UpdateAccount(req dto.BackupAccountUpdate) error {
	account, err := s.repo.GetAccount(req.ID)
	if err != nil {
		return err
	}
	if account.Type == "restic" {
		if account.BackupPath != req.BackupPath {
			return fmt.Errorf("create another account to use a different restic repository")
		}
		_, err := archiveUtil.NewResticRepository(req.BackupPath, firstFilled(req.Credential, account.Credential), req.Bucket, firstFilled(req.AccessKey, account.AccessKey))
		if err != nil {
			return err
		}
	}
	fields := map[string]interface{}{
		"name": req.Name, "bucket": req.Bucket,
		"backup_path": req.BackupPath, "vars": req.Vars,
	}
	if req.AccessKey != "" {
		fields["access_key"] = req.AccessKey
	}
	if req.Credential != "" {
		fields["credential"] = req.Credential
	}
	return s.repo.UpdateAccount(req.ID, fields)
}

func (s *BackupService) TestAccount(req dto.BackupAccountTest) error {
	credential := req.Credential
	if req.ID != 0 {
		account, err := s.repo.GetAccount(req.ID)
		if err != nil {
			return buserr.New(constant.ErrRecordNotFound)
		}
		if req.Type != account.Type {
			return fmt.Errorf("storage account type mismatch")
		}
		if account.Type == "restic" {
			if req.BackupPath != account.BackupPath {
				return fmt.Errorf("restic repository URL differs from the saved account")
			}
			if req.AccessKey == "" {
				req.AccessKey = account.AccessKey
			}
		}
		if credential == "" {
			credential = account.Credential
		}
	}
	if req.Type == "restic" {
		r, err := archiveUtil.NewResticRepository(req.BackupPath, credential, req.Bucket, req.AccessKey)
		if err != nil {
			return err
		}
		return r.Test()
	}
	client, err := cs.NewClient(req.Type, req.Bucket, req.AccessKey, credential, req.BackupPath, req.Vars)
	if err != nil {
		return fmt.Errorf("create storage client failed: %v", err)
	}

	tmpDir := filepath.Join(os.TempDir(), "xpanel-backup-test")
	if err := os.MkdirAll(tmpDir, 0755); err != nil {
		return err
	}
	filePath := filepath.Join(tmpDir, "xpanel")
	file, err := os.OpenFile(filePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	writer := bufio.NewWriter(file)
	_, _ = writer.WriteString("XPanel backup account test file.\n")
	_, _ = writer.WriteString("XPanel 备份账户测试文件。\n")
	if err := writer.Flush(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	defer os.Remove(filePath)

	target := path.Join("test", fmt.Sprintf("xpanel-%d", time.Now().UnixNano()))
	if err := client.Upload(filePath, target); err != nil {
		return fmt.Errorf("upload test file failed: %v", err)
	}
	if err := client.Delete(target); err != nil {
		global.LOG.Warnf("delete backup test file failed: %v", err)
	}
	return nil
}

func (s *BackupService) DeleteAccount(id uint) error {
	return s.repo.DeleteAccount(id)
}

func (s *BackupService) ListAccounts() ([]dto.BackupAccountInfo, error) {
	accounts, err := s.repo.ListAccounts()
	if err != nil {
		return nil, err
	}
	var items []dto.BackupAccountInfo
	for _, a := range accounts {
		items = append(items, dto.BackupAccountInfo{
			ID: a.ID, CreatedAt: a.CreatedAt, Name: a.Name,
			Type: a.Type, Bucket: a.Bucket, BackupPath: a.BackupPath, Vars: a.Vars,
		})
	}
	return items, nil
}

func (s *BackupService) GetAccount(id uint) (*model.BackupAccount, error) {
	return s.repo.GetAccount(id)
}

func (s *BackupService) storageClient(accountID uint) (cs.CloudStorageClient, error) {
	account, err := s.GetAccount(accountID)
	if err != nil {
		return nil, err
	}
	client, err := cs.NewClient(account.Type, account.Bucket, account.AccessKey, account.Credential, account.BackupPath, account.Vars)
	if err != nil {
		return nil, fmt.Errorf("create storage client failed: %v", err)
	}
	return client, nil
}

func (s *BackupService) ListStorageObjects(req dto.BackupStorageReq) ([]dto.BackupStorageObject, error) {
	account, err := s.GetAccount(req.AccountID)
	if err != nil {
		return nil, err
	}
	client, err := cs.NewClient(account.Type, account.Bucket, account.AccessKey, account.Credential, account.BackupPath, account.Vars)
	if err != nil {
		return nil, fmt.Errorf("create storage client failed: %v", err)
	}
	keys, err := client.ListObjects(cleanObjectPath(req.Prefix))
	if err != nil {
		return nil, err
	}
	items := make([]dto.BackupStorageObject, 0, len(keys))
	for _, key := range keys {
		key = stripStorageBasePath(key, account.BackupPath)
		items = append(items, dto.BackupStorageObject{Name: path.Base(key), Path: key})
	}
	return items, nil
}

func (s *BackupService) ReadStorageObject(req dto.BackupStorageReq) (string, error) {
	tmp, release, err := s.PrepareStorageObject(req)
	if err != nil {
		return "", err
	}
	defer release()
	info, err := os.Stat(tmp)
	if err != nil {
		return "", err
	}
	if info.Size() > storageEditorMaxBytes {
		return "", fmt.Errorf("object is too large for online editing: max %s", formatSize(storageEditorMaxBytes))
	}
	data, err := os.ReadFile(tmp)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func (s *BackupService) SaveStorageObject(req dto.BackupStorageReq) error {
	client, err := s.storageClient(req.AccountID)
	if err != nil {
		return err
	}
	target := cleanObjectPath(req.Path)
	if target == "" {
		return fmt.Errorf("object path is required")
	}
	if err := os.MkdirAll(backupTempDir(), 0750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(backupTempDir(), "xpanel-storage-save-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.WriteString(req.Content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return client.Upload(tmpPath, target)
}

func (s *BackupService) DeleteStorageObject(req dto.BackupStorageReq) error {
	client, err := s.storageClient(req.AccountID)
	if err != nil {
		return err
	}
	target := cleanObjectPath(req.Path)
	if target == "" {
		return fmt.Errorf("object path is required")
	}
	return client.Delete(target)
}

func (s *BackupService) UploadStorageObject(accountID uint, targetPath, srcFile string) error {
	client, err := s.storageClient(accountID)
	if err != nil {
		return err
	}
	target := cleanObjectPath(targetPath)
	if target == "" {
		return fmt.Errorf("object path is required")
	}
	return client.Upload(srcFile, target)
}

func (s *BackupService) PrepareStorageObject(req dto.BackupStorageReq) (string, func(), error) {
	client, err := s.storageClient(req.AccountID)
	if err != nil {
		return "", nil, err
	}
	source := cleanObjectPath(req.Path)
	if source == "" {
		return "", nil, fmt.Errorf("object path is required")
	}
	if err := os.MkdirAll(backupTempDir(), 0750); err != nil {
		return "", nil, err
	}
	tmp, err := os.CreateTemp(backupTempDir(), "xpanel-storage-*"+filepath.Ext(source))
	if err != nil {
		return "", nil, err
	}
	tmpPath := tmp.Name()
	tmp.Close()
	if err := client.Download(source, tmpPath); err != nil {
		os.Remove(tmpPath)
		return "", nil, err
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func cleanObjectPath(value string) string {
	value = strings.TrimSpace(value)
	value = strings.TrimPrefix(path.Clean("/"+value), "/")
	if value == "." {
		return ""
	}
	return value
}

func stripStorageBasePath(key, basePath string) string {
	key = cleanObjectPath(key)
	base := cleanObjectPath(basePath)
	if base == "" {
		return key
	}
	return strings.TrimPrefix(strings.TrimPrefix(key, base), "/")
}

func (s *BackupService) Backup(req dto.BackupCreate) error {
	if req.Type == "database" {
		id := req.DBInstanceID
		if id == 0 {
			var err error
			id, err = s.dbRepo.UniqueInstanceID(req.Name, req.DBType)
			if err != nil {
				return err
			}
		}
		instance, _, err := s.dbRepo.GetInstanceWithServer(id, req.DBType)
		if err != nil {
			return err
		}
		if req.Name != "" && req.Name != instance.Name {
			return fmt.Errorf("selected database instance does not match the requested name")
		}
		req.DBInstanceID, req.Name = id, instance.Name
	} else if req.DBInstanceID != 0 {
		return fmt.Errorf("database instance ID is only valid for database backups")
	}
	if req.Type == "website" {
		site, err := resolveBackupWebsite(req.WebsiteID, req.Name)
		if err != nil {
			return err
		}
		req.WebsiteID, req.Name, req.SourceDir = site.ID, site.Alias, site.SiteDir
	} else if req.WebsiteID != 0 {
		return fmt.Errorf("website ID is only valid for website backups")
	}
	go func() {
		opts := BackupJobOptions{WebsiteID: req.WebsiteID, DeleteLocal: true, SourcePath: req.SourceDir}
		var output *BackupOutput
		var err error
		if req.Type == "database" {
			output, err = s.PerformDatabaseInstanceBackupWithOptions(req.DBInstanceID, req.AccountID, opts)
		} else {
			output, err = s.PerformBackupWithOptions(req.Type, req.Name, req.DBType, req.SourceDir, req.AccountID, opts)
		}
		record := &model.BackupRecord{
			Type: req.Type, Name: req.Name, AccountID: req.AccountID, WebsiteID: req.WebsiteID, DBInstanceID: req.DBInstanceID,
		}
		if output != nil {
			record.SnapshotID, record.SnapshotPath = output.SnapshotID, output.SnapshotPath
		}
		if err != nil {
			record.Status = constant.StatusFailed
			record.Message = backupFailureMessage(output, err)
		} else {
			record.Status = constant.StatusSuccess
			record.FileName = filepath.Base(output.Path)
			record.FileDir = filepath.Dir(output.Path)
			record.Message = output.Log
			record.Size = output.Size
			record.SHA256 = output.SHA256
			record.SourcePath = firstFilled(req.SourceDir, output.LocalPath)
		}
		if err := s.repo.CreateRecord(record); err != nil {
			global.LOG.Errorf("save backup record failed: %v", err)
		}
	}()
	return nil
}

func (s *BackupService) PerformBackup(backupType, name, dbType, sourceDir string, accountID uint) (string, error) {
	output, err := s.PerformBackupWithInfo(backupType, name, dbType, sourceDir, accountID)
	if err != nil {
		return "", err
	}
	return output.Path, nil
}

func (s *BackupService) PerformBackupWithInfo(backupType, name, dbType, sourceDir string, accountID uint) (*BackupOutput, error) {
	return s.PerformBackupWithOptions(backupType, name, dbType, sourceDir, accountID, BackupJobOptions{DeleteLocal: true, SourcePath: sourceDir})
}

func (s *BackupService) PerformBackupWithOptions(backupType, name, dbType, sourceDir string, accountID uint, opts BackupJobOptions) (*BackupOutput, error) {
	if backupType == "database" {
		id, err := s.dbRepo.UniqueInstanceID(name, dbType)
		if err != nil {
			return &BackupOutput{Log: err.Error()}, err
		}
		return s.PerformDatabaseInstanceBackupWithOptions(id, accountID, opts)
	}
	if backupType == "website" {
		site, err := resolveBackupWebsite(opts.WebsiteID, name)
		if err != nil {
			return &BackupOutput{WebsiteID: opts.WebsiteID}, err
		}
		opts.WebsiteID, sourceDir = site.ID, site.SiteDir
		name = fmt.Sprint(site.ID)
	}
	log := &backupLog{}
	output, err := s.performBackupWithOptions(backupType, name, sourceDir, accountID, opts, log)
	if output == nil {
		output = &BackupOutput{}
	}
	output.WebsiteID = opts.WebsiteID
	output.Log = log.String()
	if err != nil {
		log.step("backup failed: %v", err)
		output.Log = log.String()
	}
	return output, err
}

func (s *BackupService) performBackupWithOptions(backupType, name, sourceDir string, accountID uint, opts BackupJobOptions, log *backupLog) (*BackupOutput, error) {
	var account *model.BackupAccount
	var err error
	if accountID != 0 || backupType != "website" {
		account, err = s.repo.GetAccount(accountID)
		if err != nil {
			return nil, buserr.New(constant.ErrRecordNotFound)
		}
		log.step("start %s backup name=%s account=%s(%s) path=%s", backupType, name, account.Name, account.Type, account.BackupPath)
	}

	if account != nil && directResticBackup(account, opts) {
		if backupType != "website" && backupType != "directory" {
			return nil, fmt.Errorf("unsupported backup type: %s", backupType)
		}
		return backupRestic(account, sourceDir, backupType, true, opts, log)
	}

	timestamp := time.Now().Format("20060102150405")
	outDir := durableBackupDir(backupType)
	if err := os.MkdirAll(outDir, 0750); err != nil {
		return nil, err
	}

	var localFile string
	var targetPath string
	switch backupType {
	case "website":
		log.step("pack website directory, excludes=%q format=%s", compactSpace(opts.ExclusionRules), defaultCompress(opts.CompressFormat))
		localFile, targetPath, err = s.backupWebsite(sourceDir, name, outDir, timestamp, opts)
	case "directory":
		log.step("pack directory %s, excludes=%q format=%s", sourceDir, compactSpace(opts.ExclusionRules), defaultCompress(opts.CompressFormat))
		localFile, targetPath, err = s.backupDirectory(sourceDir, name, outDir, timestamp, opts)
	default:
		return nil, fmt.Errorf("unsupported backup type: %s", backupType)
	}
	if err != nil {
		return nil, err
	}
	if account == nil {
		hash, err := checksum.FileSHA256(localFile)
		if err != nil {
			return nil, err
		}
		log.step("backup saved: %s", localFile)
		return &BackupOutput{Path: localFile, LocalPath: localFile, Size: fileSize(localFile), SHA256: hash}, nil
	}
	return s.uploadToAccount(account, localFile, targetPath, opts, log)
}

func (s *BackupService) PerformDatabaseInstanceBackupWithInfo(instanceID uint, accountID uint) (*BackupOutput, error) {
	return s.PerformDatabaseInstanceBackupWithOptions(instanceID, accountID, BackupJobOptions{DeleteLocal: true})
}

func (s *BackupService) PerformDatabaseInstanceBackupWithOptions(instanceID uint, accountID uint, opts BackupJobOptions) (*BackupOutput, error) {
	log := &backupLog{}
	output, err := s.performDatabaseInstanceBackup(instanceID, accountID, opts, log)
	if output == nil {
		output = &BackupOutput{}
	}
	output.DBInstanceID = instanceID
	output.Log = log.String()
	if err != nil {
		log.step("backup failed: %v", err)
		output.Log = log.String()
	}
	return output, err
}

func (s *BackupService) performDatabaseInstanceBackup(instanceID uint, accountID uint, opts BackupJobOptions, log *backupLog) (*BackupOutput, error) {
	outDir := durableBackupDir("database")
	if err := os.MkdirAll(outDir, 0750); err != nil {
		return nil, err
	}
	instance, server, err := s.dbRepo.GetInstanceWithServer(instanceID, "")
	if err != nil {
		return nil, err
	}
	log.step("export database instance %d", instanceID)
	localFile, err := writeDatabaseBackup(outDir, instance, server, time.Now().Format("20060102150405"), opts.EncryptPassword)
	if err != nil {
		return nil, err
	}
	if accountID == 0 {
		hash, err := checksum.FileSHA256(localFile)
		if err != nil {
			return nil, err
		}
		log.step("backup saved: %s", localFile)
		return &BackupOutput{Path: localFile, LocalPath: localFile, SHA256: hash, Size: fileSize(localFile)}, nil
	}
	folder := instance.Name
	if !filepath.IsLocal(folder) || filepath.Base(folder) != folder || folder == "." {
		folder = fmt.Sprint(instanceID)
	}
	target := filepath.Join("database", folder, filepath.Base(localFile))
	return s.uploadExisting(accountID, localFile, target, opts, log)
}

func (s *BackupService) UploadExistingFile(accountID uint, localFile, targetPath string, opts BackupJobOptions) (*BackupOutput, error) {
	log := &backupLog{}
	out, err := s.uploadExisting(accountID, localFile, targetPath, opts, log)
	if out == nil {
		out = &BackupOutput{LocalPath: localFile}
	}
	out.Log = log.String()
	return out, err
}

func (s *BackupService) uploadExisting(accountID uint, localFile, targetPath string, opts BackupJobOptions, log *backupLog) (*BackupOutput, error) {
	account, err := s.repo.GetAccount(accountID)
	if err != nil {
		return &BackupOutput{LocalPath: localFile, Log: log.String()}, buserr.New(constant.ErrRecordNotFound)
	}
	return s.uploadToAccount(account, localFile, targetPath, opts, log)
}

func (s *BackupService) uploadToAccount(account *model.BackupAccount, localFile, targetPath string, opts BackupJobOptions, log *backupLog) (*BackupOutput, error) {
	if account.Type == "restic" {
		kind, _, _ := strings.Cut(filepath.ToSlash(targetPath), "/")
		return backupRestic(account, localFile, kind, false, opts, log)
	}
	log.step("upload existing file account=%s(%s) dest=%s", account.Name, account.Type, targetPath)
	client, err := cs.NewClient(account.Type, account.Bucket, account.AccessKey, account.Credential, account.BackupPath, account.Vars)
	if err != nil {
		log.step("create storage client failed: %v", err)
		return &BackupOutput{LocalPath: localFile, Log: log.String()}, fmt.Errorf("create storage client failed: %v", err)
	}
	return s.uploadLocalBackup(client, account.Type, localFile, targetPath, opts, log)
}

func (s *BackupService) uploadLocalBackup(client cs.CloudStorageClient, accountType, localFile, targetPath string, opts BackupJobOptions, log *backupLog) (*BackupOutput, error) {
	size := fileSize(localFile)
	log.step("local archive ready path=%s size=%s", localFile, formatSize(size))
	hash, err := checksum.FileSHA256(localFile)
	if err != nil {
		return &BackupOutput{LocalPath: localFile, Size: size}, fmt.Errorf("hash local backup failed: %v", err)
	}
	log.step("local sha256=%s", hash)

	log.step("upload to %s", targetPath)
	if err := uploadBackupObject(client, localFile, targetPath, log); err != nil {
		return &BackupOutput{LocalPath: localFile, Size: size, SHA256: hash}, fmt.Errorf("upload failed: %v", err)
	}
	log.step("upload finished")

	if err := finalizeUploadedBackup(localFile, accountType, opts.DeleteLocal); err != nil {
		return &BackupOutput{Path: targetPath, LocalPath: localFile, Size: size, SHA256: hash}, err
	}
	if opts.DeleteLocal && accountType != "local" {
		log.step("deleted local backup %s", localFile)
		localFile = ""
	} else {
		log.step("kept local backup %s", localFile)
	}
	return &BackupOutput{Path: targetPath, LocalPath: localFile, Size: size, SHA256: hash}, nil
}

func uploadBackupObject(client cs.CloudStorageClient, src, target string, log *backupLog) error {
	if uploader, ok := client.(interface {
		UploadLogged(src, target string, logf func(string, ...any)) error
	}); ok {
		return uploader.UploadLogged(src, target, log.step)
	}
	return client.Upload(src, target)
}

func finalizeUploadedBackup(localFile, accountType string, deleteLocal bool) error {
	if !deleteLocal || accountType == "local" || localFile == "" {
		return nil
	}
	if err := os.Remove(localFile); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete local backup failed: %v", err)
	}
	return nil
}

func durableBackupDir(backupType string) string {
	if global.CONF.System.DataDir != "" {
		return filepath.Join(global.CONF.System.DataDir, "backup", backupType)
	}
	return filepath.Join(backupTempDir(), backupType)
}

func defaultCompress(format string) string {
	if format == "" {
		return "gzip"
	}
	return format
}

func compactSpace(value string) string {
	return strings.Join(strings.Fields(value), " ")
}

func firstFilled(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func backupFailureMessage(output *BackupOutput, err error) string {
	if output != nil && output.Log != "" {
		return output.Log + "\n" + err.Error()
	}
	return err.Error()
}

func resolveBackupWebsite(id uint, domain string) (model.Website, error) {
	websites := repo.NewIWebsiteRepo()
	var site model.Website
	if id != 0 {
		var err error
		site, err = websites.Get(repo.WithByID(id))
		if err != nil {
			return site, fmt.Errorf("找不到备份站点 #%d: %w", id, err)
		}
	} else {
		matches, err := websites.GetList(repo.WithByPrimaryDomain(domain))
		if err != nil {
			return site, err
		}
		if len(matches) != 1 {
			return site, fmt.Errorf("无法按域名 %q 唯一确定备份站点，请选择站点 ID", domain)
		}
		site = matches[0]
	}
	if site.Type == "static" && site.ConfigMode != "source" {
		site.SiteDir = websiteStaticRoot(site)
	}
	if !filepath.IsAbs(site.SiteDir) {
		return site, fmt.Errorf("站点 %s 未配置备份目录", site.Alias)
	}
	return site, nil
}

func (s *BackupService) backupWebsite(siteDir, name, tmpDir, timestamp string, opts BackupJobOptions) (string, string, error) {
	fileName := fmt.Sprintf("website_%s_%s_%s.tar.gz", name, timestamp, uuid.NewString())
	if err := ensureBackupTempSpace(siteDir, tmpDir); err != nil {
		return "", "", err
	}
	outFile, err := archiveUtil.CreateArchive(archiveUtil.ArchiveOptions{
		SourceDir:       siteDir,
		OutFile:         filepath.Join(tmpDir, fileName),
		CompressFormat:  opts.CompressFormat,
		EncryptPassword: opts.EncryptPassword,
		ExclusionRules:  opts.ExclusionRules,
	})
	if err != nil {
		return "", "", err
	}
	return outFile, filepath.Join("website", name, filepath.Base(outFile)), nil
}

func backupTempDir() string {
	if global.CONF.System.DataDir != "" {
		return filepath.Join(global.CONF.System.DataDir, "tmp", "xpanel-backup")
	}
	return filepath.Join(os.TempDir(), "xpanel-backup")
}

func ensureBackupTempSpace(sourceDir, tmpDir string) error {
	sourceSize, err := estimateDirectorySize(sourceDir)
	if err != nil {
		return fmt.Errorf("estimate source size failed: %v", err)
	}
	available, err := availableBytes(tmpDir)
	if err != nil {
		return fmt.Errorf("check backup temp space failed: %v", err)
	}
	required := sourceSize + backupTempSpaceBuffer
	if available < required {
		return fmt.Errorf("backup temp space not enough: need at least %s, available %s, temp dir %s",
			formatSize(required), formatSize(available), tmpDir)
	}
	return nil
}

func estimateDirectorySize(dir string) (int64, error) {
	var total int64
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, err := d.Info()
			if err != nil {
				return err
			}
			total += info.Size()
		}
		return nil
	})
	return total, err
}

func availableBytes(dir string) (int64, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return 0, err
	}
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, err
	}
	return int64(stat.Bavail) * int64(stat.Bsize), nil
}

func formatSize(bytes int64) string {
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := int64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

func CleanBackupTempDir(maxAge time.Duration) {
	tmpDir := backupTempDir()
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, entry := range entries {
		if entry.IsDir() || !isBackupTempArchive(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(tmpDir, entry.Name())); err != nil && global.LOG != nil {
			global.LOG.Warnf("clean backup temp file failed: %v", err)
		}
	}
}

func isBackupTempArchive(name string) bool {
	return strings.HasSuffix(name, ".tar.gz") ||
		strings.HasSuffix(name, ".tar.zst") ||
		strings.HasSuffix(name, ".tar.xz") ||
		strings.HasSuffix(name, ".tar.gz.enc") ||
		strings.HasSuffix(name, ".tar.zst.enc") ||
		strings.HasSuffix(name, ".tar.xz.enc")
}

func (s *BackupService) backupDirectory(sourceDir, name, tmpDir, timestamp string, opts BackupJobOptions) (string, string, error) {
	if name == "" {
		name = filepath.Base(sourceDir)
	}
	fileName := fmt.Sprintf("dir_%s_%s.tar.gz", name, timestamp)
	if err := ensureBackupTempSpace(sourceDir, tmpDir); err != nil {
		return "", "", err
	}
	outFile, err := archiveUtil.CreateArchive(archiveUtil.ArchiveOptions{
		SourceDir:       sourceDir,
		OutFile:         filepath.Join(tmpDir, fileName),
		CompressFormat:  opts.CompressFormat,
		EncryptPassword: opts.EncryptPassword,
		ExclusionRules:  opts.ExclusionRules,
	})
	if err != nil {
		return "", "", err
	}
	return outFile, filepath.Join("directory", name, filepath.Base(outFile)), nil
}

func (s *BackupService) SearchRecords(req dto.BackupRecordSearch) (int64, []dto.BackupRecordInfo, error) {
	opts := []repo.DBOption{
		repo.WithBackupType(req.Type), repo.WithDatabaseBackupInstance(req.DBInstanceID, req.Name),
		repo.WithAccountID(req.AccountID),
		repo.WithBackupName(req.Name),
		repo.WithBackupStatus(req.Status),
	}
	if req.WebsiteID > 0 {
		opts = append(opts, repo.WithWebsiteBackupID(req.WebsiteID))
	}
	total, records, err := s.repo.PageRecord(req.Page, req.PageSize, opts...)
	if err != nil {
		return 0, nil, err
	}
	var items []dto.BackupRecordInfo
	for _, r := range records {
		items = append(items, dto.BackupRecordInfo{
			ID: r.ID, CreatedAt: r.CreatedAt, Type: r.Type,
			WebsiteID: r.WebsiteID, DBInstanceID: r.DBInstanceID, SnapshotID: r.SnapshotID, SnapshotPath: r.SnapshotPath, Name: r.Name, AccountID: r.AccountID, CronjobID: r.CronjobID, FileName: r.FileName,
			FileDir: r.FileDir, Size: r.Size, SHA256: r.SHA256, SourcePath: r.SourcePath,
			Status: r.Status, Message: r.Message,
		})
	}
	return total, items, nil
}

func (s *BackupService) DeleteRecord(id uint) error {
	record, err := s.repo.GetRecord(id)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	if record.Status == constant.StatusSuccess || record.SnapshotID != "" {
		if err := s.deleteRecordFile(record); err != nil {
			return fmt.Errorf("delete backup file failed: %v", err)
		}
	}
	return s.repo.DeleteRecord(id)
}

func (s *BackupService) CreateRecordForFile(backupType, name string, accountID uint, cronjobID uint, filePath string, size int64, status string, message string) error {
	output := &BackupOutput{Path: filePath, Size: size, Log: message}
	if accountID == 0 && status == constant.StatusSuccess && filePath != "" {
		hash, err := checksum.FileSHA256(filePath)
		if err != nil {
			return fmt.Errorf("hash local backup: %w", err)
		}
		output.SHA256 = hash
	}
	return s.CreateRecordFromOutput(backupType, name, accountID, cronjobID, output, status, message)
}

func (s *BackupService) CreateRecordFromOutput(backupType, name string, accountID uint, cronjobID uint, output *BackupOutput, status, message string) error {
	if output == nil {
		output = &BackupOutput{}
	}
	record := &model.BackupRecord{
		WebsiteID: output.WebsiteID, DBInstanceID: output.DBInstanceID, SnapshotID: output.SnapshotID, SnapshotPath: output.SnapshotPath,
		CronjobID:  cronjobID,
		Type:       backupType,
		Name:       name,
		AccountID:  accountID,
		Status:     status,
		Message:    firstFilled(message, output.Log),
		SHA256:     output.SHA256,
		SourcePath: output.LocalPath,
	}
	filePath := output.Path
	if filePath != "" {
		record.FileName = filepath.Base(filePath)
		record.FileDir = filepath.Dir(filePath)
		record.Size = output.Size
		if record.Size == 0 {
			record.Size = s.recordFileSize(accountID, record.FileDir, record.FileName)
		}
	}
	return s.repo.CreateRecord(record)
}

func (s *BackupService) CleanSuccessfulRecords(cronjobID uint, retainCopies uint) error {
	if cronjobID == 0 || retainCopies == 0 {
		return nil
	}
	records, err := s.repo.ListRecords(
		repo.WithBackupCronjobID(cronjobID),
		repo.WithBackupStatus(constant.StatusSuccess),
	)
	if err != nil {
		return err
	}
	var cleanupErrors []error
	retained := make(map[string]uint)
	for _, record := range records {
		key := fmt.Sprintf("%s/%s/%d", record.Type, record.Name, record.AccountID)
		if record.Type == "database" {
			// Historical records with no trustworthy instance ID require manual cleanup.
			if record.DBInstanceID == 0 {
				continue
			}
			key = fmt.Sprintf("database/%d/%d", record.DBInstanceID, record.AccountID)
		}
		if record.Type == "website" {
			if record.WebsiteID == 0 {
				continue
			}
			key = fmt.Sprintf("website/%d/%d", record.WebsiteID, record.AccountID)
		}
		retained[key]++
		if retained[key] <= retainCopies {
			continue
		}
		if err := s.deleteRecordFile(&record); err != nil {
			cleanupErrors = append(cleanupErrors, fmt.Errorf("remove backup %d: %w", record.ID, err))
			continue
		}
		if err := s.repo.DeleteRecord(record.ID); err != nil {
			cleanupErrors = append(cleanupErrors, err)
		}
	}
	return errors.Join(cleanupErrors...)
}

func (s *BackupService) PrepareRecordFile(id uint, expectedType string) (string, func(), error) {
	record, err := s.repo.GetRecord(id)
	if err != nil {
		return "", nil, buserr.New(constant.ErrRecordNotFound)
	}
	if record.Status != constant.StatusSuccess {
		return "", nil, fmt.Errorf("backup record is not successful")
	}
	if expectedType != "" && record.Type != expectedType {
		return "", nil, fmt.Errorf("backup type %q cannot be used for %s restore", record.Type, expectedType)
	}
	relPath := recordPath(record)
	if relPath == "" {
		return "", nil, fmt.Errorf("backup record file is empty")
	}
	if record.AccountID == 0 {
		if err := verifyBackupRecordFile(relPath, record); err != nil {
			return "", nil, err
		}
		return relPath, func() {}, nil
	}
	account, err := s.repo.GetAccount(record.AccountID)
	if err != nil {
		return "", nil, buserr.New(constant.ErrRecordNotFound)
	}
	if record.SnapshotID != "" {
		return prepareResticFile(account, record)
	}
	client, err := cs.NewClient(account.Type, account.Bucket, account.AccessKey, account.Credential, account.BackupPath, account.Vars)
	if err != nil {
		return "", nil, err
	}
	tmp, err := os.CreateTemp("", "xpanel-backup-record-*-"+filepath.Base(record.FileName))
	if err != nil {
		return "", nil, err
	}
	tmpPath := tmp.Name()
	_ = tmp.Close()
	if err := client.Download(relPath, tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, err
	}
	if err := verifyBackupRecordFile(tmpPath, record); err != nil {
		_ = os.Remove(tmpPath)
		return "", nil, err
	}
	return tmpPath, func() { _ = os.Remove(tmpPath) }, nil
}

func verifyBackupRecordFile(path string, record *model.BackupRecord) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("read backup file: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("backup must be a non-empty regular file")
	}
	if record.Size > 0 && info.Size() != record.Size {
		return fmt.Errorf("backup size does not match the record")
	}
	if record.SHA256 != "" {
		hash, err := checksum.FileSHA256(path)
		if err != nil {
			return fmt.Errorf("verify backup SHA-256: %w", err)
		}
		if !strings.EqualFold(hash, record.SHA256) {
			return fmt.Errorf("backup SHA-256 does not match the record")
		}
	}
	return nil
}

func (s *BackupService) deleteRecordFile(record *model.BackupRecord) error {
	if record.SnapshotID != "" {
		account, err := s.repo.GetAccount(record.AccountID)
		if err != nil {
			return err
		}
		r, err := resticRepository(account)
		if err != nil {
			return err
		}
		return r.Forget(record.SnapshotID)
	}
	filePath := recordPath(record)
	if filePath == "" {
		return nil
	}
	if record.AccountID == 0 {
		err := os.Remove(filePath)
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	account, err := s.repo.GetAccount(record.AccountID)
	if err != nil {
		return err
	}
	client, err := cs.NewClient(account.Type, account.Bucket, account.AccessKey, account.Credential, account.BackupPath, account.Vars)
	if err != nil {
		return err
	}
	err = client.Delete(filePath)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func (s *BackupService) recordFileSize(accountID uint, fileDir, fileName string) int64 {
	if accountID != 0 {
		return 0
	}
	return fileSize(filepath.Join(fileDir, fileName))
}

func fileSize(filePath string) int64 {
	info, err := os.Stat(filePath)
	if err != nil {
		return 0
	}
	return info.Size()
}

func recordPath(record *model.BackupRecord) string {
	if record == nil || record.FileName == "" {
		return ""
	}
	if record.FileDir == "" || record.FileDir == "." {
		return record.FileName
	}
	if filepath.IsAbs(record.FileDir) {
		return filepath.Join(record.FileDir, record.FileName)
	}
	return strings.TrimPrefix(filepath.ToSlash(filepath.Join(record.FileDir, record.FileName)), "/")
}
