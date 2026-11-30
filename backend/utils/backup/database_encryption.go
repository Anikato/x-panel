package backup

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
)

// EncryptDatabase streams the native export to an authenticated age file.
func EncryptDatabase(dst io.Writer, password string, dump func(io.Writer) error) error {
	recipient, err := age.NewScryptRecipient(password)
	if err != nil {
		return err
	}
	writer, err := age.Encrypt(dst, recipient)
	if err != nil {
		return err
	}
	if err := dump(writer); err != nil {
		return err
	}
	return writer.Close()
}

// OpenDatabaseBackup verifies the entire encrypted stream before any SQL reaches the server.
func OpenDatabaseBackup(path, password string) (string, func(), error) {
	base, encrypted := strings.CutSuffix(strings.ToLower(path), ".age")
	if !encrypted {
		return path, func() {}, nil
	}
	if password == "" {
		return "", nil, fmt.Errorf("database backup password is required")
	}
	ext := filepath.Ext(base)
	if ext != ".dump" && ext != ".sql" {
		return "", nil, fmt.Errorf("expected .sql.age or .dump.age")
	}
	src, err := os.Open(path)
	if err != nil {
		return "", nil, err
	}
	defer src.Close()
	id, err := age.NewScryptIdentity(password)
	if err != nil {
		return "", nil, err
	}
	id.SetMaxWorkFactor(18)
	reader, err := age.Decrypt(src, id)
	if err != nil {
		return "", nil, fmt.Errorf("unable to decrypt database backup: check the password and file")
	}
	tmp, err := os.CreateTemp("", "xpanel-restore-*"+ext)
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.Remove(tmp.Name()) }
	_, copyErr := io.Copy(tmp, reader)
	closeErr := tmp.Close()
	if copyErr != nil || closeErr != nil {
		cleanup()
		return "", nil, fmt.Errorf("could not write verified database dump: %w", errors.Join(copyErr, closeErr))
	}
	return tmp.Name(), cleanup, nil
}
