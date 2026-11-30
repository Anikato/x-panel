package service

import (
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/app/repo"
	"xpanel/buserr"
	"xpanel/constant"
	"xpanel/global"
	archiveUtil "xpanel/utils/backup"

	"github.com/robfig/cron/v3"
)

type ICronjobService interface {
	Create(req dto.CronjobCreate) error
	Update(req dto.CronjobUpdate) error
	Delete(id uint) error
	Get(id uint) (*dto.CronjobInfo, error)
	SearchWithPage(req dto.CronjobSearch) (int64, []dto.CronjobInfo, error)
	UpdateStatus(id uint, status string) error
	HandleOnce(id uint) error
	SearchRecords(req dto.CronjobRecordSearch) (int64, []dto.CronjobRecordInfo, error)
	StartAllJobs()
}

func NewICronjobService() ICronjobService {
	return &CronjobService{
		cronjobRepo: repo.NewICronjobRepo(),
		operateCompose: func(req dto.ComposeOperate) error {
			return NewIComposeService().OperateCompose(req)
		},
	}
}

type CronjobService struct {
	cronjobRepo    repo.ICronjobRepo
	operateCompose func(dto.ComposeOperate) error
}

var cronLiveEntries sync.Map

func resetCronLiveEntries() {
	cronLiveEntries.Range(func(key, _ any) bool {
		cronLiveEntries.Delete(key)
		return true
	})
}

func (s *CronjobService) Create(req dto.CronjobCreate) error {
	job := &model.Cronjob{
		Name:    req.Name,
		Type:    req.Type,
		Spec:    req.Spec,
		Status:  constant.StatusEnable,
		Script:  req.Script,
		URL:     req.URL,
		Website: req.Website, WebsiteID: req.WebsiteID,
		DBType:                 req.DBType,
		DBName:                 req.DBName,
		DBInstanceID:           req.DBInstanceID,
		SourceDir:              req.SourceDir,
		TargetAccountID:        req.TargetAccountID,
		RetainCopies:           7,
		ExclusionRules:         req.ExclusionRules,
		CompressFormat:         req.CompressFormat,
		EncryptPassword:        req.EncryptPassword,
		DeleteLocalAfterUpload: true,
		PreCommand:             req.PreCommand,
		PostCommand:            req.PostCommand,
		ComposeName:            req.ComposeName,
		ComposeOperation:       req.ComposeOperation,
	}
	if req.RetainCopies != nil {
		job.RetainCopies = *req.RetainCopies
	}
	if req.DeleteLocalAfterUpload != nil {
		job.DeleteLocalAfterUpload = *req.DeleteLocalAfterUpload
	}
	if err := s.validateJobConfig(job); err != nil {
		return err
	}
	if err := s.cronjobRepo.Create(job); err != nil {
		return err
	}
	if err := s.addCronJob(job); err != nil {
		return err
	}
	return nil
}

func (s *CronjobService) Update(req dto.CronjobUpdate) error {
	job, err := s.cronjobRepo.Get(req.ID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	fields, updatedJob := buildCronjobUpdate(job, req)
	if err := s.validateJobConfig(&updatedJob); err != nil {
		return err
	}
	fields["website"], fields["website_id"] = updatedJob.Website, updatedJob.WebsiteID
	wasEnabled := job.Status == constant.StatusEnable
	s.removeCronJob(job)
	if err := s.cronjobRepo.Update(req.ID, fields); err != nil {
		if wasEnabled {
			s.restoreCronJob(job)
		}
		return err
	}
	if wasEnabled {
		updated, getErr := s.cronjobRepo.Get(req.ID)
		if getErr != nil {
			s.restoreCronJob(job)
			return getErr
		}
		if err := s.addCronJob(updated); err != nil {
			s.restoreCronJob(job)
			return err
		}
	}
	return nil
}

func buildCronjobUpdate(job *model.Cronjob, req dto.CronjobUpdate) (map[string]interface{}, model.Cronjob) {
	fields := map[string]interface{}{
		"name":    req.Name,
		"type":    req.Type,
		"spec":    req.Spec,
		"script":  req.Script,
		"url":     req.URL,
		"website": req.Website, "website_id": req.WebsiteID,
		"db_type":                   req.DBType,
		"db_name":                   req.DBName,
		"db_instance_id":            req.DBInstanceID,
		"source_dir":                req.SourceDir,
		"target_account_id":         req.TargetAccountID,
		"retain_copies":             req.RetainCopies,
		"exclusion_rules":           req.ExclusionRules,
		"compress_format":           req.CompressFormat,
		"delete_local_after_upload": req.DeleteLocalAfterUpload,
		"pre_command":               req.PreCommand,
		"post_command":              req.PostCommand,
		"compose_name":              req.ComposeName,
		"compose_operation":         req.ComposeOperation,
	}
	updatedJob := *job
	updatedJob.Name = req.Name
	updatedJob.Type = req.Type
	updatedJob.Spec = req.Spec
	updatedJob.Script = req.Script
	updatedJob.URL = req.URL
	updatedJob.Website, updatedJob.WebsiteID = req.Website, req.WebsiteID
	updatedJob.DBType = req.DBType
	updatedJob.DBName = req.DBName
	updatedJob.DBInstanceID = req.DBInstanceID
	updatedJob.SourceDir = req.SourceDir
	updatedJob.TargetAccountID = req.TargetAccountID
	updatedJob.RetainCopies = req.RetainCopies
	updatedJob.ExclusionRules = req.ExclusionRules
	updatedJob.CompressFormat = req.CompressFormat
	updatedJob.DeleteLocalAfterUpload = req.DeleteLocalAfterUpload
	updatedJob.PreCommand = req.PreCommand
	updatedJob.PostCommand = req.PostCommand
	updatedJob.ComposeName = req.ComposeName
	updatedJob.ComposeOperation = req.ComposeOperation
	if req.EncryptPassword != "" {
		fields["encrypt_password"] = req.EncryptPassword
		updatedJob.EncryptPassword = req.EncryptPassword
	}
	return fields, updatedJob
}

func (s *CronjobService) Delete(id uint) error {
	job, err := s.cronjobRepo.Get(id)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	s.removeCronJob(job)
	_ = s.cronjobRepo.DeleteRecordByCronjobID(id)
	return s.cronjobRepo.Delete(id)
}

func (s *CronjobService) Get(id uint) (*dto.CronjobInfo, error) {
	job, err := s.cronjobRepo.Get(id)
	if err != nil {
		return nil, buserr.New(constant.ErrRecordNotFound)
	}
	return toCronjobInfo(job), nil
}

func (s *CronjobService) SearchWithPage(req dto.CronjobSearch) (int64, []dto.CronjobInfo, error) {
	opts := []repo.DBOption{
		repo.WithCronjobType(req.Type),
		repo.WithCronjobStatus(req.Status),
	}
	if req.Info != "" {
		opts = append(opts, repo.WithLikeName(req.Info))
	}
	total, jobs, err := s.cronjobRepo.Page(req.Page, req.PageSize, opts...)
	if err != nil {
		return 0, nil, err
	}
	var items []dto.CronjobInfo
	for _, j := range jobs {
		items = append(items, *toCronjobInfo(&j))
	}
	return total, items, nil
}

func (s *CronjobService) UpdateStatus(id uint, status string) error {
	job, err := s.cronjobRepo.Get(id)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	wasEnabled := job.Status == constant.StatusEnable
	if status == constant.StatusEnable {
		s.removeCronJob(job)
		if err := s.addCronJob(job); err != nil {
			if wasEnabled {
				s.restoreCronJob(job)
			}
			return err
		}
	} else {
		s.removeCronJob(job)
	}
	if err := s.cronjobRepo.Update(id, map[string]interface{}{"status": status}); err != nil {
		if wasEnabled {
			s.removeCronJob(job)
			s.restoreCronJob(job)
		} else {
			s.removeCronJob(job)
		}
		return err
	}
	return nil
}

func (s *CronjobService) HandleOnce(id uint) error {
	job, err := s.cronjobRepo.Get(id)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	go s.executeJob(job)
	return nil
}

func (s *CronjobService) SearchRecords(req dto.CronjobRecordSearch) (int64, []dto.CronjobRecordInfo, error) {
	opts := []repo.DBOption{
		repo.WithCronjobID(req.CronjobID),
		repo.WithRecordStatus(req.Status),
	}
	total, records, err := s.cronjobRepo.PageRecord(req.Page, req.PageSize, opts...)
	if err != nil {
		return 0, nil, err
	}
	var items []dto.CronjobRecordInfo
	for _, r := range records {
		items = append(items, dto.CronjobRecordInfo{
			ID:        r.ID,
			CronjobID: r.CronjobID,
			StartTime: r.StartTime,
			Duration:  r.Duration,
			Status:    r.Status,
			Message:   r.Message,
			File:      r.File,
		})
	}
	return total, items, nil
}

func (s *CronjobService) StartAllJobs() {
	jobs, err := s.cronjobRepo.List(repo.WithCronjobStatus(constant.StatusEnable))
	if err != nil {
		global.LOG.Errorf("load cronjobs failed: %v", err)
		return
	}
	for i := range jobs {
		if err := s.addCronJob(&jobs[i]); err != nil {
			global.LOG.Errorf("add cronjob [%s] failed: %v", jobs[i].Name, err)
		}
	}
}

func (s *CronjobService) addCronJob(job *model.Cronjob) error {
	entryID, err := s.registerCronJob(job)
	if err != nil {
		return err
	}
	if err := s.persistCronEntry(job, entryID); err != nil {
		s.dropLiveCronEntry(job.ID, entryID)
		return err
	}
	return nil
}

func (s *CronjobService) restoreCronJob(job *model.Cronjob) {
	entryID, err := s.registerCronJob(job)
	if err != nil {
		return
	}
	if err := s.persistCronEntry(job, entryID); err != nil && global.LOG != nil {
		global.LOG.Warnf("cron job %s restored in scheduler but entry_id persist failed: %v", job.Name, err)
	}
}

func (s *CronjobService) registerCronJob(job *model.Cronjob) (cron.EntryID, error) {
	if global.CRON == nil {
		return 0, nil
	}
	entryID, err := global.CRON.AddFunc(job.Spec, func() {
		s.executeJob(job)
	})
	if err != nil {
		return 0, err
	}
	if job.ID != 0 {
		cronLiveEntries.Store(job.ID, entryID)
	}
	return entryID, nil
}

func (s *CronjobService) persistCronEntry(job *model.Cronjob, entryID cron.EntryID) error {
	if global.CRON == nil {
		return nil
	}
	if err := s.cronjobRepo.Update(job.ID, map[string]interface{}{"entry_id": int(entryID)}); err != nil {
		return err
	}
	job.EntryID = int(entryID)
	return nil
}

func (s *CronjobService) dropLiveCronEntry(jobID uint, entryID cron.EntryID) {
	if global.CRON != nil {
		global.CRON.Remove(entryID)
	}
	if jobID != 0 {
		if live, ok := cronLiveEntries.Load(jobID); ok && live.(cron.EntryID) == entryID {
			cronLiveEntries.Delete(jobID)
		}
	}
}

func (s *CronjobService) validateJobConfig(job *model.Cronjob) error {
	if strings.TrimSpace(job.Spec) == "" {
		return fmt.Errorf("cron spec is empty")
	}
	if _, err := cron.ParseStandard(job.Spec); err != nil {
		return fmt.Errorf("invalid cron spec: %v", err)
	}
	switch job.Type {
	case "shell":
		if strings.TrimSpace(job.Script) == "" {
			return fmt.Errorf("script is empty")
		}
	case "curl":
		if strings.TrimSpace(job.URL) == "" {
			return fmt.Errorf("url is empty")
		}
	case "database":
		if strings.TrimSpace(job.DBType) == "" {
			return fmt.Errorf("database type is empty")
		}
		if job.DBInstanceID == 0 && strings.TrimSpace(job.DBName) == "" {
			return fmt.Errorf("database instance is empty")
		}
	case "website":
		site, err := resolveBackupWebsite(job.WebsiteID, job.Website)
		if err != nil {
			return err
		}
		job.WebsiteID, job.Website = site.ID, site.PrimaryDomain
	case "directory":
		if strings.TrimSpace(job.SourceDir) == "" {
			return fmt.Errorf("source directory is empty")
		}
	case "compose":
		if strings.TrimSpace(job.ComposeName) == "" {
			return fmt.Errorf("compose project is empty")
		}
		if job.ComposeOperation != "pull" && job.ComposeOperation != "update" {
			return fmt.Errorf("compose operation must be pull or update")
		}
	default:
		return fmt.Errorf("unsupported job type: %s", job.Type)
	}
	return nil
}

func (s *CronjobService) removeCronJob(job *model.Cronjob) {
	if global.CRON == nil {
		return
	}
	if live, ok := cronLiveEntries.LoadAndDelete(job.ID); ok {
		global.CRON.Remove(live.(cron.EntryID))
		return
	}
	if job.EntryID > 0 {
		global.CRON.Remove(cron.EntryID(job.EntryID))
	}
}

func (s *CronjobService) executeJob(job *model.Cronjob) {
	start := time.Now()
	var msg string
	var status string
	var file string

	switch job.Type {
	case "shell":
		msg, status = s.execShell(job)
	case "curl":
		msg, status = s.execCurl(job)
	case "database":
		msg, status, file = s.execDatabaseBackup(job)
	case "website":
		msg, status, file = s.execWebsiteBackup(job)
	case "directory":
		msg, status, file = s.execDirectoryBackup(job)
	case "compose":
		msg, status = s.execCompose(job)
	default:
		msg = fmt.Sprintf("unsupported job type: %s", job.Type)
		status = constant.StatusFailed
	}

	if job.RetainCopies > 0 {
		if err := NewIBackupService().CleanSuccessfulRecords(job.ID, job.RetainCopies); err != nil {
			status = constant.StatusFailed
			msg += "\nbackup retention failed: " + err.Error()
		}
	}
	duration := time.Since(start).Seconds()
	record := &model.CronjobRecord{
		CronjobID: job.ID,
		StartTime: start,
		Duration:  duration,
		Status:    status,
		Message:   msg,
		File:      file,
	}
	if err := s.cronjobRepo.CreateRecord(record); err != nil {
		global.LOG.Errorf("save cronjob record failed: %v", err)
	}
	s.notifyJobResult(job, status, msg)
	if job.RetainCopies > 0 {
		_ = s.cronjobRepo.CleanRecords(job.ID, int(job.RetainCopies))
	}
}

func (s *CronjobService) notifyJobResult(job *model.Cronjob, status, message string) {
	notificationType := "success"
	title := fmt.Sprintf("计划任务「%s」执行成功", job.Name)
	if status != constant.StatusSuccess {
		notificationType = "error"
		title = fmt.Sprintf("计划任务「%s」执行失败", job.Name)
	}
	content := strings.TrimSpace(message)
	if len(content) > 500 {
		content = content[:500] + "\n...(truncated)"
	}
	CreateNotification(dto.NotificationCreate{
		Type:      notificationType,
		Event:     "cronjob." + strings.ToLower(status),
		Title:     title,
		Content:   content,
		Source:    "cronjob",
		TargetURL: "/cronjob",
	})
}

func (s *CronjobService) execShell(job *model.Cronjob) (string, string) {
	cmd := exec.Command("bash", "-c", job.Script)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return string(output) + "\n" + err.Error(), constant.StatusFailed
	}
	result := strings.TrimSpace(string(output))
	if len(result) > 10000 {
		result = result[:10000] + "\n...(truncated)"
	}
	return result, constant.StatusSuccess
}

func (s *CronjobService) execCurl(job *model.Cronjob) (string, string) {
	client := http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(job.URL)
	if err != nil {
		return err.Error(), constant.StatusFailed
	}
	defer resp.Body.Close()
	if resp.StatusCode >= http.StatusBadRequest {
		return fmt.Sprintf("HTTP %d", resp.StatusCode), constant.StatusFailed
	}
	return fmt.Sprintf("HTTP %d", resp.StatusCode), constant.StatusSuccess
}

func (s *CronjobService) execDatabaseBackup(job *model.Cronjob) (string, string, string) {
	if job.DBType == "" {
		return "database type is empty", constant.StatusFailed, ""
	}
	backupService := NewIBackupService()
	dbRepo := repo.NewIDatabaseRepo()
	if job.DBInstanceID > 0 {
		instance, _, err := dbRepo.GetInstanceWithServer(job.DBInstanceID, job.DBType)
		if err != nil {
			return fmt.Sprintf("database instance [%d] not found", job.DBInstanceID), constant.StatusFailed, ""
		}
		return s.backupOneDatabase(job, backupService, instance.ID, instance.Name)
	}
	if job.DBName == "" {
		return "database name is empty", constant.StatusFailed, ""
	}
	if !isAllDatabases(job.DBName) {
		id, err := dbRepo.UniqueInstanceID(job.DBName, job.DBType)
		if err != nil {
			return err.Error(), constant.StatusFailed, ""
		}
		return s.backupOneDatabase(job, backupService, id, job.DBName)
	}
	servers, err := dbRepo.ListServers(repo.WithServerType(job.DBType))
	if err != nil {
		return err.Error(), constant.StatusFailed, ""
	}
	if len(servers) == 0 {
		return fmt.Sprintf("no %s server found", job.DBType), constant.StatusFailed, ""
	}
	successCount := 0
	failedCount := 0
	var lastFile string
	var messages []string
	for _, server := range servers {
		instances, err := dbRepo.ListInstancesByServerID(server.ID)
		if err != nil {
			failedCount++
			messages = append(messages, fmt.Sprintf("server %d: %v", server.ID, err))
			continue
		}
		for _, inst := range instances {
			msg, status, file := s.backupOneDatabase(job, backupService, inst.ID, inst.Name)
			messages = append(messages, fmt.Sprintf("%s: %s", inst.Name, msg))
			if status == constant.StatusSuccess {
				successCount++
				lastFile = file
			} else {
				failedCount++
			}
		}
	}
	if successCount == 0 {
		if len(messages) == 0 {
			return "no database instances found", constant.StatusFailed, ""
		}
		return strings.Join(messages, "\n"), constant.StatusFailed, ""
	}
	summary := fmt.Sprintf("backup %d database(s), failed %d database(s)\n%s", successCount, failedCount, strings.Join(messages, "\n"))
	if failedCount > 0 {
		return summary, constant.StatusFailed, lastFile
	}
	return summary, constant.StatusSuccess, lastFile
}

func (s *CronjobService) backupOneDatabase(job *model.Cronjob, backupService IBackupService, instanceID uint, dbName string) (string, string, string) {
	output, err := backupService.PerformDatabaseInstanceBackupWithOptions(instanceID, job.TargetAccountID, s.backupJobOptions(job))
	return recordAccountBackup(backupService, "database", dbName, job, output, err)
}

func (s *CronjobService) execWebsiteBackup(job *model.Cronjob) (string, string, string) {
	backupService := NewIBackupService()
	if job.WebsiteID == 0 {
		return recordAccountBackup(backupService, "website", job.Website, job, nil, fmt.Errorf("请为备份任务选择站点 ID"))
	}
	site, err := resolveBackupWebsite(job.WebsiteID, job.Website)
	if err != nil {
		return recordAccountBackup(backupService, "website", job.Website, job, &BackupOutput{WebsiteID: job.WebsiteID}, err)
	}
	opts := s.backupJobOptions(job)
	opts.WebsiteID = site.ID
	output, err := backupService.PerformBackupWithOptions("website", site.Alias, "", "", job.TargetAccountID, opts)
	return recordAccountBackup(backupService, "website", site.Alias, job, output, err)
}

func (s *CronjobService) execDirectoryBackup(job *model.Cronjob) (string, string, string) {
	if job.SourceDir == "" {
		return "source directory is empty", constant.StatusFailed, ""
	}
	backupService := NewIBackupService()
	name := filepath.Base(job.SourceDir)

	if job.TargetAccountID != 0 {
		account, err := backupService.GetAccount(job.TargetAccountID)
		if err != nil {
			return recordAccountBackup(backupService, "directory", name, job, &BackupOutput{}, err)
		}
		opts := s.backupJobOptions(job)
		if directResticBackup(account, opts) {
			var out *BackupOutput
			log := &backupLog{}
			hooks := runDirectoryBackupHooks(job.PreCommand, job.PostCommand, func() error {
				var err error
				out, err = backupRestic(account, job.SourceDir, "directory", true, opts, log)
				return err
			})
			if out == nil {
				out = &BackupOutput{}
			}
			out.Log = strings.TrimSpace(hooks.Log + "\n" + log.String())
			return recordAccountBackup(backupService, "directory", name, job, out, hooks.Err)
		}
	}

	var packMsg, packFile string
	hooks := runDirectoryBackupHooks(job.PreCommand, job.PostCommand, func() error {
		msg, status := s.localBackupTar(job, job.SourceDir)
		packMsg = msg
		packFile = extractBackupFile(msg)
		if status != constant.StatusSuccess {
			return fmt.Errorf("%s", msg)
		}
		return nil
	})

	log := hooks.Log
	if packMsg != "" {
		log = strings.TrimSpace(log + "\n" + packMsg)
	}
	if !hooks.OK {
		_ = backupService.CreateRecordForFile("directory", name, job.TargetAccountID, job.ID, packFile, 0, constant.StatusFailed, log+"\n"+hooks.Err.Error())
		return log + "\n" + hooks.Err.Error(), constant.StatusFailed, packFile
	}

	if job.TargetAccountID == 0 {
		_ = backupService.CreateRecordForFile("directory", name, 0, job.ID, packFile, 0, constant.StatusSuccess, log)
		return log, constant.StatusSuccess, packFile
	}

	targetPath := filepath.ToSlash(filepath.Join("directory", name, filepath.Base(packFile)))
	output, err := backupService.UploadExistingFile(job.TargetAccountID, packFile, targetPath, s.backupJobOptions(job))
	if output != nil && output.Log != "" {
		log = strings.TrimSpace(log + "\n" + output.Log)
	}
	if err != nil {
		_ = backupService.CreateRecordFromOutput("directory", name, job.TargetAccountID, job.ID, output, constant.StatusFailed, backupFailureMessage(&BackupOutput{Log: log}, err))
		return backupFailureMessage(&BackupOutput{Log: log}, err), constant.StatusFailed, packFile
	}
	output.Log = log
	return recordAccountBackup(backupService, "directory", name, job, output, nil)
}

func (s *CronjobService) backupJobOptions(job *model.Cronjob) BackupJobOptions {
	return BackupJobOptions{
		CompressFormat:  job.CompressFormat,
		EncryptPassword: job.EncryptPassword,
		ExclusionRules:  job.ExclusionRules,
		DeleteLocal:     job.DeleteLocalAfterUpload,
		SourcePath:      job.SourceDir,
	}
}

func recordAccountBackup(backupService IBackupService, backupType, name string, job *model.Cronjob, output *BackupOutput, err error) (string, string, string) {
	if err != nil {
		_ = backupService.CreateRecordFromOutput(backupType, name, job.TargetAccountID, job.ID, output, constant.StatusFailed, backupFailureMessage(output, err))
		return backupFailureMessage(output, err), constant.StatusFailed, ""
	}
	if err := backupService.CreateRecordFromOutput(backupType, name, job.TargetAccountID, job.ID, output, constant.StatusSuccess, output.Log); err != nil {
		return fmt.Sprintf("save backup record: %v", err), constant.StatusFailed, output.Path
	}
	return output.Log, constant.StatusSuccess, output.Path
}

func (s *CronjobService) localBackupTar(job *model.Cronjob, sourceDir string) (string, string) {
	backupDir := durableBackupDir("directory")
	timestamp := time.Now().Format("20060102150405")

	tarDir := sourceDir
	fileName := fmt.Sprintf("directory_%s_%s.tar.gz", filepath.Base(tarDir), timestamp)

	outFile, err := archiveUtil.CreateArchive(archiveUtil.ArchiveOptions{
		SourceDir:       tarDir,
		OutFile:         filepath.Join(backupDir, fileName),
		CompressFormat:  job.CompressFormat,
		EncryptPassword: job.EncryptPassword,
		ExclusionRules:  job.ExclusionRules,
	})
	if err != nil {
		return fmt.Sprintf("backup failed: %v", err), constant.StatusFailed
	}
	return fmt.Sprintf("backup saved: %s\nsource=%s format=%s excludes=%q",
		outFile, tarDir, defaultCompress(job.CompressFormat), compactSpace(job.ExclusionRules)), constant.StatusSuccess
}

func isAllDatabases(name string) bool {
	name = strings.TrimSpace(strings.ToLower(name))
	return name == "all" || name == "*" || name == "__all__" || name == "全部"
}

func extractBackupFile(message string) string {
	const prefix = "backup saved: "
	first, _, _ := strings.Cut(message, "\n")
	if strings.HasPrefix(first, prefix) {
		return strings.TrimSpace(strings.TrimPrefix(first, prefix))
	}
	return ""
}

func toCronjobInfo(j *model.Cronjob) *dto.CronjobInfo {
	return &dto.CronjobInfo{
		ID:        j.ID,
		CreatedAt: j.CreatedAt,
		Name:      j.Name,
		Type:      j.Type,
		Spec:      j.Spec,
		Status:    j.Status,
		EntryID:   j.EntryID,
		Script:    j.Script,
		URL:       j.URL,
		Website:   j.Website, WebsiteID: j.WebsiteID,
		DBType:                 j.DBType,
		DBName:                 j.DBName,
		DBInstanceID:           j.DBInstanceID,
		SourceDir:              j.SourceDir,
		TargetAccountID:        j.TargetAccountID,
		RetainCopies:           j.RetainCopies,
		ExclusionRules:         j.ExclusionRules,
		CompressFormat:         j.CompressFormat,
		EncryptPasswordSet:     j.EncryptPassword != "",
		DeleteLocalAfterUpload: j.DeleteLocalAfterUpload,
		PreCommand:             j.PreCommand,
		PostCommand:            j.PostCommand,
		ComposeName:            j.ComposeName,
		ComposeOperation:       j.ComposeOperation,
	}
}

func (s *CronjobService) execCompose(job *model.Cronjob) (string, string) {
	op := s.operateCompose
	if op == nil {
		op = func(req dto.ComposeOperate) error {
			return NewIComposeService().OperateCompose(req)
		}
	}
	err := op(dto.ComposeOperate{Name: job.ComposeName, Operation: job.ComposeOperation})
	if err != nil {
		return err.Error(), constant.StatusFailed
	}
	return "success", constant.StatusSuccess
}
