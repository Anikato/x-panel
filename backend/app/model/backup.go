package model

import (
	"path/filepath"
	"regexp"
	"strconv"
)

// LegacyDBInstanceID recognizes only filenames emitted by reserveDatabaseBackup.
func LegacyDBInstanceID(name, file string) uint {
	m := databaseBackupName.FindStringSubmatch(file)
	if len(m) == 0 || m[2] != filepath.Base(name) {
		return 0
	}
	id, err := strconv.ParseUint(m[1], 10, strconv.IntSize)
	if err != nil {
		return 0
	}
	return uint(id)
}

var databaseBackupName = regexp.MustCompile(`^db_([1-9][0-9]*)_(.+)_[0-9]{14}_[0-9]+\.(sql|dump)(\.age)?$`)

type BackupAccount struct {
	BaseModel
	Name       string `gorm:"not null" json:"name"`
	Type       string `gorm:"not null" json:"type"` // local / s3 / sftp / webdav / restic
	Bucket     string `json:"bucket"`
	AccessKey  string `json:"-"`
	Credential string `json:"-"`
	BackupPath string `json:"backupPath"`
	Vars       string `json:"vars"` // JSON: region, endpoint, etc.
}

type BackupRecord struct {
	BaseModel
	WebsiteID    uint   `gorm:"index;default:0" json:"websiteID"`
	DBInstanceID uint   `gorm:"index;default:0" json:"dbInstanceID"`
	SnapshotID   string `json:"snapshotID,omitempty"`
	SnapshotPath string `json:"-"`
	CronjobID    uint   `gorm:"index" json:"cronjobID"`
	Type         string `json:"type"` // website / database / directory
	Name         string `json:"name"`
	AccountID    uint   `json:"accountID"`
	FileName     string `json:"fileName"`
	FileDir      string `json:"fileDir"`
	Size         int64  `json:"size"`
	SHA256       string `json:"sha256"`
	SourcePath   string `json:"sourcePath"`
	Status       string `json:"status"` // success / failed
	Message      string `json:"message"`
}
