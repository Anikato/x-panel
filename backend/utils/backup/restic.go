package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// ResticRepository connects to an existing HTTPS rest-server repository.
// Keeping the transport password separate from the repository password also supports append-only servers.
type ResticRepository struct {
	location     string
	password     string
	user         string
	httpPassword string
}

func NewResticRepository(endpoint, password, user, httpPassword string) (*ResticRepository, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, fmt.Errorf("enter an HTTPS rest-server repository URL without credentials or query parameters")
	}
	if password == "" {
		return nil, fmt.Errorf("restic repository password is required")
	}
	if (user == "") != (httpPassword == "") {
		return nil, fmt.Errorf("provide both the rest-server username and password")
	}
	return &ResticRepository{location: "rest:" + endpoint, password: password, user: user, httpPassword: httpPassword}, nil
}

func (r *ResticRepository) run(ctx context.Context, output io.Writer, args ...string) error {
	cmd := exec.CommandContext(ctx, "restic", append([]string{"--repo", r.location, "--retry-lock", "2m"}, args...)...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "RESTIC_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "RESTIC_PASSWORD="+r.password, "RESTIC_REST_USERNAME="+r.user, "RESTIC_REST_PASSWORD="+r.httpPassword)
	cmd.Stdout = output
	// Keep the diagnostic bounded even if many source files cannot be read.
	var diagnostic bytes.Buffer
	cmd.Stderr = &limitedDiagnostic{buf: &diagnostic}
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		msg := diagnostic.String()
		for _, secret := range []string{r.password, r.httpPassword} {
			if secret != "" {
				msg = strings.ReplaceAll(msg, secret, "***")
			}
		}
		return fmt.Errorf("restic %s: %w %s", args[0], err, strings.TrimSpace(msg))
	}
	return nil
}

type limitedDiagnostic struct{ buf *bytes.Buffer }

func (d *limitedDiagnostic) Write(p []byte) (int, error) {
	length := len(p)
	remaining := 4096 - d.buf.Len()
	if remaining > 0 {
		_, _ = d.buf.Write(p[:min(remaining, length)])
	}
	return length, nil
}

func (r *ResticRepository) Test() error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// Opening the snapshot list verifies the repository password without making a test backup.
	return r.run(ctx, io.Discard, "snapshots", "--latest", "1", "--json")
}

var snapshotIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type ResticSnapshot struct {
	ID   string `json:"snapshot_id"`
	Size int64  `json:"total_bytes_processed"`
	Path string `json:"-"`
}

func (r *ResticRepository) Backup(source, tag, excludes string) (ResticSnapshot, error) {
	var summary ResticSnapshot
	absolute, err := filepath.Abs(source)
	if err != nil {
		return summary, err
	}
	absolute, err = filepath.EvalSymlinks(absolute)
	if err != nil {
		return summary, err
	}
	args := []string{"backup", "--json", "--quiet", "--tag", "xpanel", "--tag", tag}
	for _, line := range strings.Split(excludes, "\n") {
		if rule := strings.TrimSpace(line); rule != "" {
			args = append(args, "--exclude", rule)
		}
	}
	args = append(args, "--", absolute)
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	defer cancel()
	var out bytes.Buffer
	runErr := r.run(ctx, &out, args...)
	// --quiet --json emits a summary, including for some incomplete snapshots (exit 3).
	for dec := json.NewDecoder(&out); ; {
		var event struct {
			MessageType string `json:"message_type"`
			ResticSnapshot
		}
		err := dec.Decode(&event)
		if err == io.EOF {
			break
		}
		if err != nil {
			if runErr == nil {
				runErr = err
			}
			break
		}
		if event.MessageType == "summary" && snapshotIDPattern.MatchString(event.ID) {
			summary = event.ResticSnapshot
			summary.Path = absolute
		}
	}
	if runErr != nil {
		return summary, runErr
	}
	if summary.ID == "" {
		return summary, fmt.Errorf("restic returned no valid snapshot ID")
	}
	return summary, nil
}

func (r *ResticRepository) Dump(id, path string, dst io.Writer) error {
	if !snapshotIDPattern.MatchString(id) || !filepath.IsAbs(path) {
		return fmt.Errorf("invalid restic snapshot reference")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
	defer cancel()
	return r.run(ctx, dst, "dump", "--archive", "tar", "--", id, path)
}

func (r *ResticRepository) Forget(id string) error {
	if !snapshotIDPattern.MatchString(id) {
		return fmt.Errorf("invalid restic snapshot ID")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := r.run(ctx, io.Discard, "forget", "--", id); err != nil {
		return err
	}
	// Some restic versions exit successfully even if the backend refused DELETE.
	// Query the remote object list, which also makes a retry after catalog-write failure safe.
	var listing bytes.Buffer
	if err := r.run(ctx, &listing, "list", "snapshots"); err != nil {
		return err
	}
	for _, entry := range strings.Fields(listing.String()) {
		if entry == id {
			return fmt.Errorf("restic snapshot %s still exists; check repository delete permissions", id)
		}
	}
	return nil
}
