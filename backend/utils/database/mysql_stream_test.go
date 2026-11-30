package database

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestMysqlDumpStreamSeparatesErrorsFromSQL(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	script := "#!/bin/sh\nprintf '%s\\n' 'SELECT 42;'\nprintf '%s\\n' 'dump diagnostic' >&2\nexit \"$DUMP_STATUS\"\n"
	if err := os.WriteFile(filepath.Join(bin, "mysqldump"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	c := MysqlClient{Address: "localhost", Port: 3306, Username: "fixture"}
	for _, status := range []string{"0", "1"} {
		t.Setenv("DUMP_STATUS", status)
		var buf bytes.Buffer
		err := c.BackupTo("fixture", &buf)
		if (err != nil) != (status != "0") || buf.String() != "SELECT 42;\n" {
			t.Fatalf("exit %s: %q %v", status, buf.String(), err)
		}
	}
}
