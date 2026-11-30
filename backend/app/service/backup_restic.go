package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"xpanel/app/model"
	archiveUtil "xpanel/utils/backup"
	"xpanel/utils/checksum"
)

func resticRepository(account *model.BackupAccount) (*archiveUtil.ResticRepository, error) {
	return archiveUtil.NewResticRepository(account.BackupPath, account.Credential, account.Bucket, account.AccessKey)
}

func directResticBackup(account *model.BackupAccount, opts BackupJobOptions) bool {
	// A requested local copy or independently password-protected portable archive still goes through tar.
	return account.Type == "restic" && opts.DeleteLocal && opts.EncryptPassword == ""
}

func backupRestic(account *model.BackupAccount, source, kind string, directory bool, opts BackupJobOptions, log *backupLog) (*BackupOutput, error) {
	r, err := resticRepository(account)
	if err != nil {
		return nil, err
	}
	if source == "" {
		return nil, fmt.Errorf("restic source is required")
	}
	info, err := os.Stat(source)
	if err != nil {
		return nil, err
	}
	if directory && !info.IsDir() {
		return nil, fmt.Errorf("backup source is not a directory")
	}
	out := &BackupOutput{}
	name := filepath.Base(source)
	excludes := ""
	if directory {
		excludes = opts.ExclusionRules
		if name == "/" || name == "." {
			name = "backup"
		}
		name += ".tar"
	} else {
		out.LocalPath = source
		out.SHA256, err = checksum.FileSHA256(source)
		if err != nil {
			return out, err
		}
	}

	snapshot, err := r.Backup(source, kind, excludes)
	if snapshot.ID != "" {
		out.SnapshotID = snapshot.ID
		out.SnapshotPath = snapshot.Path
		out.Path = filepath.Join(snapshot.ID, name)
		out.Size = snapshot.Size
		log.step("restic snapshot %s path=%s", snapshot.ID, snapshot.Path)
	}
	if err != nil {
		return out, err
	}
	if !directory && opts.DeleteLocal {
		if err := finalizeUploadedBackup(source, "restic", true); err != nil {
			return out, err
		}
		out.LocalPath = ""
	}
	return out, nil
}

func prepareResticFile(account *model.BackupAccount, record *model.BackupRecord) (string, func(), error) {
	r, err := resticRepository(account)
	if err != nil {
		return "", nil, err
	}
	tmp, err := os.CreateTemp("", "xpanel-snapshot-*-"+filepath.Base(record.FileName))
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.Remove(tmp.Name()) }
	dumpErr := r.Dump(record.SnapshotID, record.SnapshotPath, tmp)
	if err := errors.Join(dumpErr, tmp.Close()); err != nil {
		cleanup()
		return "", nil, err
	}
	verification := record
	if record.SHA256 == "" && record.Type != "database" {
		// Native directory size is the source byte count. The downloaded tar includes headers.
		verification = &model.BackupRecord{}
	}
	if err := verifyBackupRecordFile(tmp.Name(), verification); err != nil {
		cleanup()
		return "", nil, err
	}
	return tmp.Name(), cleanup, nil
}
