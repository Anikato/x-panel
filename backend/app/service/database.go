package service

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/app/repo"
	"xpanel/buserr"
	"xpanel/constant"
	"xpanel/global"
	archiveUtil "xpanel/utils/backup"
	dbUtil "xpanel/utils/database"
)

type IDatabaseService interface {
	CreateServer(req dto.DatabaseServerCreate) error
	RegisterServer(req dto.DatabaseServerCreate) (uint, error)
	UpdateServer(req dto.DatabaseServerUpdate) error
	DeleteServer(id uint) error
	SearchServer(req dto.DatabaseServerSearch) (int64, []dto.DatabaseServerInfo, error)
	GetServer(id uint) (*model.DatabaseServer, error)
	TestConnection(id uint) error

	CreateInstance(req dto.DatabaseInstanceCreate) error
	DeleteInstance(id uint) error
	SearchInstance(req dto.DatabaseInstanceSearch) (int64, []dto.DatabaseInstanceInfo, error)
	SyncInstances(serverID uint) error
	ChangeInstancePassword(req dto.DatabaseInstanceChangePassword) error
	BackupInstance(id uint) (string, error)
	BackupInstanceAsync(id uint) (*FileTaskStatus, error)
	RestoreInstance(req dto.DatabaseInstanceRestore) error
	RestoreInstanceAsync(req dto.DatabaseInstanceRestore) (*FileTaskStatus, error)
	ChangeInstancePrivileges(req dto.DatabaseInstanceChangePrivileges) error
}

func NewIDatabaseService() IDatabaseService {
	return &DatabaseService{repo: repo.NewIDatabaseRepo()}
}

type remoteDBAdmin interface {
	DeleteDatabase(name string) error
	DeleteUser(username, permission string) error
	Close()
}

type DatabaseService struct {
	repo       repo.IDatabaseRepo
	dropRemote func(server *model.DatabaseServer, instance *model.DatabaseInstance) error
}

func (s *DatabaseService) CreateServer(req dto.DatabaseServerCreate) error {
	_, err := s.RegisterServer(req)
	return err
}

func (s *DatabaseService) RegisterServer(req dto.DatabaseServerCreate) (uint, error) {
	server := &model.DatabaseServer{
		Name:     req.Name,
		Type:     req.Type,
		From:     req.From,
		Address:  req.Address,
		Port:     req.Port,
		Username: req.Username,
		Password: req.Password,
	}
	if server.Address == "" {
		server.Address = "127.0.0.1"
	}
	if err := s.repo.CreateServer(server); err != nil {
		return 0, err
	}
	return server.ID, nil
}

func (s *DatabaseService) UpdateServer(req dto.DatabaseServerUpdate) error {
	fields := map[string]interface{}{
		"name":     req.Name,
		"address":  req.Address,
		"port":     req.Port,
		"username": req.Username,
	}
	if req.Password != "" {
		fields["password"] = req.Password
	}
	return s.repo.UpdateServer(req.ID, fields)
}

func (s *DatabaseService) DeleteServer(id uint) error {
	_ = s.repo.DeleteInstanceByServerID(id)
	return s.repo.DeleteServer(id)
}

func (s *DatabaseService) SearchServer(req dto.DatabaseServerSearch) (int64, []dto.DatabaseServerInfo, error) {
	opts := []repo.DBOption{repo.WithServerType(req.Type)}
	if req.Info != "" {
		opts = append(opts, repo.WithLikeName(req.Info))
	}
	total, servers, err := s.repo.PageServer(req.Page, req.PageSize, opts...)
	if err != nil {
		return 0, nil, err
	}
	var items []dto.DatabaseServerInfo
	for _, sv := range servers {
		items = append(items, dto.DatabaseServerInfo{
			ID: sv.ID, CreatedAt: sv.CreatedAt, Name: sv.Name,
			Type: sv.Type, From: sv.From, Address: sv.Address,
			Port: sv.Port, Username: sv.Username,
		})
	}
	return total, items, nil
}

func (s *DatabaseService) GetServer(id uint) (*model.DatabaseServer, error) {
	return s.repo.GetServer(id)
}

func (s *DatabaseService) TestConnection(id uint) error {
	server, err := s.repo.GetServer(id)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	return testDBConnection(server)
}

func (s *DatabaseService) CreateInstance(req dto.DatabaseInstanceCreate) error {
	server, err := s.repo.GetServer(req.ServerID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}

	switch server.Type {
	case "mysql":
		client, err := dbUtil.NewMysqlClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		username := req.Username
		if username == "" {
			username = req.Name
		}
		permission := req.Permission
		if permission == "" {
			permission = "%"
		}
		if req.Password == "" {
			return buserr.WithDetail(constant.ErrInternalServer, "password is required", fmt.Errorf("password is required"))
		}
		if err := client.CreateDatabaseWithUser(req.Name, req.Charset, username, req.Password, permission); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		req.Username = username
		req.Permission = permission
	case "postgresql":
		client, err := dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		username := req.Username
		if username == "" {
			username = req.Owner
		}
		if username == "" {
			username = req.Name
		}
		if req.Password == "" {
			return buserr.WithDetail(constant.ErrInternalServer, "password is required", fmt.Errorf("password is required"))
		}
		if err := client.CreateDatabaseWithUser(req.Name, username, req.Password, req.SuperUser); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		req.Owner = username
		req.Username = username
	}

	instance := &model.DatabaseInstance{
		ServerID:   req.ServerID,
		Name:       req.Name,
		Charset:    req.Charset,
		Owner:      req.Owner,
		Username:   req.Username,
		Password:   req.Password,
		Permission: req.Permission,
		SuperUser:  req.SuperUser,
	}
	return s.repo.CreateInstance(instance)
}

func (s *DatabaseService) DeleteInstance(id uint) error {
	instance, err := s.repo.GetInstance(id)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	server, err := s.repo.GetServer(instance.ServerID)
	if err != nil {
		return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
	}
	drop := s.dropRemote
	if drop == nil {
		drop = s.dropRemoteDatabase
	}
	if err := drop(server, instance); err != nil {
		return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
	}
	return s.repo.DeleteInstance(id)
}

func (s *DatabaseService) dropRemoteDatabase(server *model.DatabaseServer, instance *model.DatabaseInstance) error {
	client, err := openRemoteDBAdmin(server)
	if err != nil {
		return err
	}
	defer client.Close()
	others, err := s.repo.ListInstancesByServerID(server.ID)
	if err != nil {
		return err
	}
	return dropRemoteInstance(server, instance, others, client)
}

func openRemoteDBAdmin(server *model.DatabaseServer) (remoteDBAdmin, error) {
	switch server.Type {
	case "mysql":
		client, err := dbUtil.NewMysqlClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return nil, err
		}
		return mysqlAdmin{client}, nil
	case "postgresql":
		client, err := dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return nil, err
		}
		return postgresAdmin{client}, nil
	default:
		return nil, fmt.Errorf("unsupported database type: %s", server.Type)
	}
}

type mysqlAdmin struct{ client *dbUtil.MysqlClient }

func (a mysqlAdmin) DeleteDatabase(name string) error { return a.client.DeleteDatabase(name) }
func (a mysqlAdmin) DeleteUser(username, permission string) error {
	return a.client.DeleteUser(username, permission)
}
func (a mysqlAdmin) Close() { a.client.Close() }

type postgresAdmin struct{ client *dbUtil.PostgresClient }

func (a postgresAdmin) DeleteDatabase(name string) error { return a.client.DeleteDatabase(name) }
func (a postgresAdmin) DeleteUser(username, _ string) error {
	return a.client.DeleteUser(username)
}
func (a postgresAdmin) Close() { a.client.Close() }

func dropRemoteInstance(server *model.DatabaseServer, instance *model.DatabaseInstance, others []model.DatabaseInstance, client remoteDBAdmin) error {
	if err := client.DeleteDatabase(instance.Name); err != nil {
		return fmt.Errorf("drop database: %w", err)
	}
	username := instance.Username
	if username == "" {
		username = instance.Name
	}
	if username == "" || usernameShared(others, instance.ID, username) {
		return nil
	}
	if server.Type == "postgresql" && instance.Username == "" {
		return nil
	}
	if err := client.DeleteUser(username, instance.Permission); err != nil {
		return fmt.Errorf("database dropped, account cleanup failed: %w", err)
	}
	return nil
}

func usernameShared(others []model.DatabaseInstance, instanceID uint, username string) bool {
	for _, inst := range others {
		if inst.ID == instanceID {
			continue
		}
		other := inst.Username
		if other == "" {
			other = inst.Name
		}
		if other == username {
			return true
		}
	}
	return false
}

func (s *DatabaseService) SearchInstance(req dto.DatabaseInstanceSearch) (int64, []dto.DatabaseInstanceInfo, error) {
	opts := []repo.DBOption{repo.WithServerID(req.ServerID)}
	if req.Info != "" {
		opts = append(opts, repo.WithLikeName(req.Info))
	}
	total, instances, err := s.repo.PageInstance(req.Page, req.PageSize, opts...)
	if err != nil {
		return 0, nil, err
	}
	var items []dto.DatabaseInstanceInfo
	for _, inst := range instances {
		items = append(items, dto.DatabaseInstanceInfo{
			ID: inst.ID, CreatedAt: inst.CreatedAt, ServerID: inst.ServerID,
			Name: inst.Name, Charset: inst.Charset, Owner: inst.Owner,
			Username: inst.Username, Permission: inst.Permission,
			SuperUser: inst.SuperUser,
		})
	}
	return total, items, nil
}

func (s *DatabaseService) SyncInstances(serverID uint) error {
	server, err := s.repo.GetServer(serverID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}

	var remoteDBs []dbUtil.DBInfo
	switch server.Type {
	case "mysql":
		client, err := dbUtil.NewMysqlClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		remoteDBs, err = client.ListDatabasesWithInfo()
		if err != nil {
			return err
		}
	case "postgresql":
		client, err := dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		remoteDBs, err = client.ListDatabasesWithInfo()
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported database type %q", server.Type)
	}

	existingInstances, err := s.repo.ListInstancesByServerID(serverID)
	if err != nil {
		return err
	}
	existingMap := make(map[string]model.DatabaseInstance, len(existingInstances))
	for _, inst := range existingInstances {
		if prev, dup := existingMap[inst.Name]; dup {
			if err := s.repo.DeleteInstance(prev.ID); err != nil {
				return err
			}
		}
		existingMap[inst.Name] = inst
	}

	remoteSet := make(map[string]struct{}, len(remoteDBs))
	for _, info := range remoteDBs {
		remoteSet[info.Name] = struct{}{}
		if existing, found := existingMap[info.Name]; found {
			fields := map[string]interface{}{
				"charset":    info.Charset,
				"owner":      info.Owner,
				"permission": info.Permission,
			}
			if existing.Username == "" {
				if info.Username != "" {
					fields["username"] = info.Username
				} else {
					fields["username"] = info.Owner
				}
			}
			if err := s.repo.UpdateInstance(existing.ID, fields); err != nil {
				return err
			}
		} else {
			username := info.Username
			if username == "" {
				username = info.Owner
			}
			if err := s.repo.CreateInstance(&model.DatabaseInstance{
				ServerID:   serverID,
				Name:       info.Name,
				Charset:    info.Charset,
				Owner:      info.Owner,
				Username:   username,
				Permission: info.Permission,
			}); err != nil {
				return err
			}
		}
	}

	for name, inst := range existingMap {
		if _, found := remoteSet[name]; !found {
			if err := s.repo.DeleteInstance(inst.ID); err != nil {
				return err
			}
		}
	}

	return nil
}

func (s *DatabaseService) ChangeInstancePassword(req dto.DatabaseInstanceChangePassword) error {
	instance, err := s.repo.GetInstance(req.ID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	server, err := s.repo.GetServer(instance.ServerID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	switch server.Type {
	case "mysql":
		client, err := dbUtil.NewMysqlClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		userName := instance.Username
		if userName == "" {
			userName = instance.Name
		}
		if err := client.ChangePassword(userName, req.Password, instance.Permission); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		if err := persistInstancePassword(s.repo.UpdateInstance, instance.ID, req.Password); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
	case "postgresql":
		client, err := dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		userName := instance.Owner
		if instance.Username != "" {
			userName = instance.Username
		}
		if userName == "" {
			userName = instance.Name
		}
		if err := client.ChangePassword(userName, req.Password); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		if err := persistInstancePassword(s.repo.UpdateInstance, instance.ID, req.Password); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
	}
	return nil
}

func persistInstancePassword(
	update func(uint, map[string]interface{}) error,
	id uint,
	password string,
) error {
	if err := update(id, map[string]interface{}{"password": password}); err != nil {
		return fmt.Errorf("persist database instance password: %w", err)
	}
	return nil
}

func (s *DatabaseService) ChangeInstancePrivileges(req dto.DatabaseInstanceChangePrivileges) error {
	instance, err := s.repo.GetInstance(req.ID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	server, err := s.repo.GetServer(instance.ServerID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	if server.Type != "postgresql" {
		return buserr.WithDetail(constant.ErrInternalServer, "privileges are only supported for PostgreSQL", fmt.Errorf("privileges are only supported for PostgreSQL"))
	}
	client, err := dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
	if err != nil {
		return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
	}
	defer client.Close()
	userName := instance.Username
	if userName == "" {
		userName = instance.Owner
	}
	if userName == "" {
		return buserr.WithDetail(constant.ErrInternalServer, "database user is empty", fmt.Errorf("database user is empty"))
	}
	if err := client.ChangePrivileges(userName, req.SuperUser); err != nil {
		return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
	}
	return s.repo.UpdateInstance(instance.ID, map[string]interface{}{"super_user": req.SuperUser})
}

func (s *DatabaseService) BackupInstance(id uint) (string, error) {
	instance, err := s.repo.GetInstance(id)
	if err != nil {
		return "", buserr.New(constant.ErrRecordNotFound)
	}
	server, err := s.repo.GetServer(instance.ServerID)
	if err != nil {
		return "", buserr.New(constant.ErrRecordNotFound)
	}

	backupDir := global.CONF.System.DataDir + "/backup/database"
	if err := os.MkdirAll(backupDir, 0750); err != nil {
		return "", buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
	}
	return writeDatabaseBackup(backupDir, instance, server, time.Now().Format("20060102150405"), "")
}

func writeDatabaseBackup(dir string, instance *model.DatabaseInstance, server *model.DatabaseServer, timestamp, password string) (string, error) {
	// Keep native file output for legacy dumps. Password-protected exports stream directly
	// into age, so an interrupted export cannot leave a plaintext dump behind.
	if password == "" {
		path, err := reserveDatabaseBackup(dir, instance, server.Type, timestamp)
		if err != nil {
			return "", err
		}
		if err := dumpDatabase(server, instance.Name, path, nil); err != nil {
			_ = os.Remove(path)
			return "", err
		}
		return path, nil
	}
	dst, err := os.CreateTemp(dir, databaseBackupPattern(instance, server.Type, timestamp)+".age")
	if err != nil {
		return "", err
	}
	encErr := archiveUtil.EncryptDatabase(dst, password, func(out io.Writer) error { return dumpDatabase(server, instance.Name, "", out) })
	if err := errors.Join(encErr, dst.Close()); err != nil {
		_ = os.Remove(dst.Name())
		return "", err
	}
	return dst.Name(), nil
}

func databaseBackupPattern(instance *model.DatabaseInstance, dbType, timestamp string) string {
	ext := ".sql"
	if dbType == "postgresql" {
		ext = ".dump"
	}
	return fmt.Sprintf("db_%d_%s_%s_*%s", instance.ID, filepath.Base(instance.Name), timestamp, ext)
}

func reserveDatabaseBackup(dir string, instance *model.DatabaseInstance, dbType, timestamp string) (string, error) {
	file, err := os.CreateTemp(dir, databaseBackupPattern(instance, dbType, timestamp))
	if err != nil {
		return "", err
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}
	return file.Name(), nil
}

func dumpDatabase(server *model.DatabaseServer, name, path string, out io.Writer) error {
	var client interface {
		Backup(string, string) error
		BackupTo(string, io.Writer) error
		Close()
	}
	var err error
	switch server.Type {
	case "mysql":
		client, err = dbUtil.NewMysqlClient(server.Address, server.Port, server.Username, server.Password)
	case "postgresql":
		client, err = dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
	default:
		return fmt.Errorf("unsupported database type: %s", server.Type)
	}
	if err != nil {
		return err
	}
	defer client.Close()
	if out != nil {
		return client.BackupTo(name, out)
	}
	return client.Backup(name, path)
}

func (s *DatabaseService) BackupInstanceAsync(id uint) (*FileTaskStatus, error) {
	instance, err := s.repo.GetInstance(id)
	if err != nil {
		return nil, buserr.New(constant.ErrRecordNotFound)
	}
	taskName := fmt.Sprintf("备份数据库 %s", instance.Name)
	var outFile string
	task := StartFileTaskWithNotification("database_backup", taskName, FileTaskNotification{
		Source:       "database",
		TargetURL:    "/database",
		SuccessTitle: fmt.Sprintf("数据库「%s」备份完成", instance.Name),
		SuccessContentFunc: func() string {
			if outFile == "" {
				return "数据库备份任务已完成"
			}
			return fmt.Sprintf("备份文件已保存到：%s", outFile)
		},
		FailedTitle: fmt.Sprintf("数据库「%s」备份失败", instance.Name),
	}, func() error {
		backupSvc := NewIBackupService()
		output, err := backupSvc.PerformDatabaseInstanceBackupWithOptions(id, 0, BackupJobOptions{})
		if err != nil {
			_ = backupSvc.CreateRecordFromOutput("database", instance.Name, 0, 0, output, constant.StatusFailed, err.Error())
			return err
		}
		outFile = output.Path
		return backupSvc.CreateRecordFromOutput("database", instance.Name, 0, 0, output, constant.StatusSuccess, output.Log)
	})
	return task, nil
}

func (s *DatabaseService) RestoreInstance(req dto.DatabaseInstanceRestore) error {
	if req.File != "" && req.BackupRecordID != 0 {
		return buserr.WithDetail(constant.ErrInvalidParams, "choose one backup source", nil)
	}
	inFile := req.File
	cleanup := func() {}
	if req.BackupRecordID > 0 {
		prepared, release, err := NewIBackupService().PrepareRecordFile(req.BackupRecordID, "database")
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		inFile = prepared
		cleanup = release
	}
	defer cleanup()
	if inFile == "" {
		return buserr.WithDetail(constant.ErrInternalServer, "backup file is required", fmt.Errorf("backup file is required"))
	}

	if req.BackupRecordID == 0 {
		if err := verifyBackupRecordFile(inFile, &model.BackupRecord{}); err != nil {
			return buserr.WithDetail(constant.ErrInvalidParams, err.Error(), err)
		}
	}

	inFile, releasePlain, err := archiveUtil.OpenDatabaseBackup(inFile, req.Password)
	if err != nil {
		return buserr.WithDetail(constant.ErrInvalidParams, err.Error(), err)
	}
	defer releasePlain()

	instance, err := s.repo.GetInstance(req.ID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}
	server, err := s.repo.GetServer(instance.ServerID)
	if err != nil {
		return buserr.New(constant.ErrRecordNotFound)
	}

	switch server.Type {
	case "mysql":
		client, err := dbUtil.NewMysqlClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		if err := client.Restore(instance.Name, inFile); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
	case "postgresql":
		client, err := dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
		defer client.Close()
		if err := client.Restore(instance.Name, inFile); err != nil {
			return buserr.WithDetail(constant.ErrInternalServer, err.Error(), err)
		}
	}
	return nil
}

func (s *DatabaseService) RestoreInstanceAsync(req dto.DatabaseInstanceRestore) (*FileTaskStatus, error) {
	instance, err := s.repo.GetInstance(req.ID)
	if err != nil {
		return nil, buserr.New(constant.ErrRecordNotFound)
	}
	taskName := fmt.Sprintf("恢复数据库 %s", instance.Name)
	task := StartFileTaskWithNotification("database_restore", taskName, FileTaskNotification{
		Source:         "database",
		TargetURL:      "/database",
		SuccessTitle:   fmt.Sprintf("数据库「%s」恢复完成", instance.Name),
		SuccessContent: "数据库恢复任务已完成",
		FailedTitle:    fmt.Sprintf("数据库「%s」恢复失败", instance.Name),
	}, func() error {
		return s.RestoreInstance(req)
	})
	return task, nil
}

func testDBConnection(server *model.DatabaseServer) error {
	switch server.Type {
	case "mysql":
		client, err := dbUtil.NewMysqlClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return err
		}
		client.Close()
	case "postgresql":
		client, err := dbUtil.NewPostgresClient(server.Address, server.Port, server.Username, server.Password)
		if err != nil {
			return err
		}
		client.Close()
	}
	return nil
}
