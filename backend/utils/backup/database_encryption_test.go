package backup

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestDatabaseEncryptionAuthenticatesBeforeRestore(t *testing.T) {
	dir := t.TempDir()
	plain := bytes.Repeat([]byte("database-row\n"), 9000)
	path := filepath.Join(dir, "app.sql")
	if err := os.WriteFile(path, plain, 0600); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dst, err := os.Create(path + ".age")
	if err != nil {
		t.Fatal(err)
	}
	if err := EncryptDatabase(dst, "sample passphrase", func(out io.Writer) error { _, err := io.Copy(out, src); return err }); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}
	ciphertext, err := os.ReadFile(dst.Name())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(ciphertext, []byte("database-row")) {
		t.Fatal("plaintext in encrypted dump")
	}
	restored, release, err := OpenDatabaseBackup(dst.Name(), "sample passphrase")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(restored)
	if err != nil || !bytes.Equal(data, plain) || filepath.Ext(restored) != ".sql" {
		t.Fatal("incorrect restored dump")
	}
	release()
	if _, err := os.Stat(restored); !os.IsNotExist(err) {
		t.Fatal("plaintext was not removed")
	}
	for _, pass := range []string{"", "wrong password"} {
		if _, _, err := OpenDatabaseBackup(dst.Name(), pass); err == nil {
			t.Fatal("accepted wrong password")
		}
	}
	ciphertext[len(ciphertext)-1] ^= 1
	if err := os.WriteFile(dst.Name(), ciphertext, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := OpenDatabaseBackup(dst.Name(), "sample passphrase"); err == nil {
		t.Fatal("accepted damaged ciphertext")
	}
	if result, cleanup, err := OpenDatabaseBackup(path, ""); err != nil || result != path {
		t.Fatal("legacy plaintext failed")
	} else {
		cleanup()
	}
}
