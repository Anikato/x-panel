package service

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/app/repo"
	"xpanel/global"
)

func TestWebsiteChecksPerServerListenersAndSecondaryNames(t *testing.T) {
	path, svc := setupExternalWebsiteFixture(t, `server { listen 127.0.0.1:8080; server_name one.example shared.example; }
	server { listen 8443 ssl; server_name two.example; }`)
	site, err := svc.CreateExternalNginxSite(dto.ExternalNginxSiteCreateReq{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		config   string
		conflict bool
	}{
		{"listen 127.0.0.1:8080; server_name SHARED.example.;", true},
		{"listen 127.0.0.2:8080; server_name shared.example;", false},
		{"listen 8443; server_name one.example;", false},
		{"listen 8443; server_name two.example;", true},
		{"listen 9443 ssl; server_name two.example;", false},
	} {
		meta, err := parseNginxSiteMetadata("server { " + tc.config + " }")
		if err != nil {
			t.Fatal(err)
		}
		if err = svc.checkWebsiteBindings(meta.bindings, 0); (err != nil) != tc.conflict {
			t.Errorf("%s: %v", tc.config, err)
		}
	}
	if err := svc.checkWebsiteBindings(svc.siteBindings(*site), site.ID); err != nil {
		t.Fatal(err)
	}
}

func TestSharedIPCertificateWebsitePortsBackupsAndLogs(t *testing.T) {
	setupManagedWebsiteNginx(t)
	svc := NewIWebsiteService()
	const host = "127.0.0.1"
	writeNginxFixture(t, global.CONF.Nginx.GetMainConf(), "events {}\nhttp {\n}\n")
	cert := model.Certificate{PrimaryDomain: host, Type: "upload"}
	if err := global.DB.Create(&cert).Error; err != nil {
		t.Fatal(err)
	}
	_, _, leaf := writeCertificateFixture(t, certDirPath(global.CONF.GetDefaultSSLDir(), cert), []string{host}, time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	roots := x509.NewCertPool()
	roots.AddCert(leaf)

	var ports []int
	var reservations []net.Listener
	for range 3 {
		ln, err := net.Listen("tcp4", host+":0")
		if err != nil {
			t.Fatal(err)
		}
		ports = append(ports, ln.Addr().(*net.TCPAddr).Port)
		reservations = append(reservations, ln)
		t.Cleanup(func() { ln.Close() })
	}
	aliases := []string{"monitor", "相册"}
	var generated strings.Builder
	backup := NewIBackupService()
	for i, alias := range aliases {
		req := dto.WebsiteCreate{PrimaryDomain: host, Alias: alias, Type: "static", SiteDir: t.TempDir(), SSLEnable: true, CertificateID: cert.ID, HttpsPort: ports[i], HttpPort: ports[2], HttpConfig: "httpsOnly"}
		if i == 0 {
			req.HttpConfig = "HTTPSRedirect"
		}
		writeNginxFixture(t, filepath.Join(req.SiteDir, "index.html"), alias)
		result, err := svc.Create(req)
		if err != nil || result.Status != "running" {
			t.Fatalf("create %s: %+v %v", alias, result, err)
		}
		if _, err := svc.Create(req); err == nil {
			t.Fatal("accepted occupied endpoint")
		}
		conf, err := svc.GetNginxConfig(result.ID)
		if err != nil {
			t.Fatal(err)
		}
		generated.WriteString(conf)
		out, err := backup.PerformBackupWithOptions("website", host, "", "", 0, BackupJobOptions{WebsiteID: result.ID})
		if err != nil || out.WebsiteID != result.ID {
			t.Fatalf("archive %s: %+v %v", alias, out, err)
		}
		data, err := exec.Command("tar", "-xzOf", out.Path, filepath.Base(req.SiteDir)+"/index.html").CombinedOutput()
		if err != nil || string(data) != alias {
			t.Fatalf("archive content %q: %v", data, err)
		}
	}
	if err := backup.Backup(dto.BackupCreate{Type: "website", Name: host}); err == nil {
		t.Fatal("queued ambiguous domain backup")
	}
	if count, err := repo.NewIWebsiteRepo().Count(); err != nil || count != 2 {
		t.Fatalf("sites=%d: %v", count, err)
	}

	nginx, err := exec.LookPath("nginx")
	if err != nil {
		t.Skip("live TLS requests require nginx")
	}
	prefix := t.TempDir()
	// Keep the generated server blocks intact except for limiting sockets to loopback.
	config := strings.ReplaceAll(generated.String(), "listen [::]:", "listen [::1]:")
	for _, port := range ports {
		config = strings.ReplaceAll(config, fmt.Sprintf("listen %d", port), fmt.Sprintf("listen 127.0.0.1:%d", port))
	}
	main := "daemon off; master_process off; pid " + prefix + "/nginx.pid; error_log stderr; events {} http { log_format xpanel '$request'; client_body_temp_path " + prefix + "/client; proxy_temp_path " + prefix + "/proxy; fastcgi_temp_path " + prefix + "/fastcgi; uwsgi_temp_path " + prefix + "/uwsgi; scgi_temp_path " + prefix + "/scgi;\n" + config + "}"
	path := writeNginxFixture(t, filepath.Join(prefix, "nginx.conf"), main)
	for _, ln := range reservations {
		ln.Close()
	}
	cmd := exec.Command(nginx, "-p", prefix, "-c", path)
	logFile, err := os.Create(filepath.Join(prefix, "startup.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer logFile.Close()
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	defer client.CloseIdleConnections()
	for i, alias := range aliases {
		url := fmt.Sprintf("https://%s:%d/index.html?site=%d", host, ports[i], i)
		var response *http.Response
		for range 50 {
			response, err = client.Get(url)
			if err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if err != nil {
			msg, _ := os.ReadFile(logFile.Name())
			t.Fatalf("%s: %v; nginx: %s", url, err, msg)
		}
		data, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil || string(data) != alias || !response.TLS.PeerCertificates[0].Equal(leaf) {
			t.Fatalf("%s served %q: %v", url, data, err)
		}

	}
	redirect, err := client.Get(fmt.Sprintf("http://%s:%d/path?q=1", host, ports[2]))
	if err != nil {
		t.Fatal(err)
	}
	redirect.Body.Close()
	want := fmt.Sprintf("https://%s:%d/path?q=1", host, ports[0])
	if redirect.StatusCode != 301 || redirect.Header.Get("Location") != want {
		t.Fatalf("redirect: %d %q", redirect.StatusCode, redirect.Header.Get("Location"))
	}
	client.CloseIdleConnections()
	if err := cmd.Process.Signal(syscall.SIGQUIT); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	for i, alias := range aliases {
		log, err := os.ReadFile(filepath.Join(managedWebsiteLogDir(), "by-alias", alias+".access.log"))
		if err != nil || !strings.Contains(string(log), fmt.Sprintf("?site=%d", i)) || strings.Contains(string(log), fmt.Sprintf("?site=%d", 1-i)) {
			t.Fatalf("log for %s: %q, %v", alias, log, err)
		}
	}
}

func TestBindingCertificateCannotTakeAnotherSitesHTTPSListener(t *testing.T) {
	setupManagedWebsiteNginx(t)
	websites := repo.NewIWebsiteRepo()
	const ip = "192.0.2.10"
	owner := model.Website{PrimaryDomain: ip, Alias: "photos", Status: "running", HttpConfig: "httpsOnly", HttpsPort: 9443, SSLEnable: true, CertificateID: 5}
	other := model.Website{PrimaryDomain: ip, Alias: "metrics", Status: "running", HttpConfig: "httpOnly", HttpPort: 8080, HttpsPort: 9443}
	for _, site := range []*model.Website{&owner, &other} {
		if err := websites.Create(site); err != nil {
			t.Fatal(err)
		}
	}
	cert := model.Certificate{BaseModel: model.BaseModel{ID: 5}, WebsiteID: other.ID}
	if err := (&CertificateService{}).bindCertificateToWebsite(cert); err == nil {
		t.Fatal("accepted conflicting HTTPS listener")
	}
	saved, err := websites.Get(repo.WithByID(other.ID))
	if err != nil || saved.SSLEnable || saved.CertificateID != 0 || saved.HttpConfig != "httpOnly" {
		t.Fatalf("failed certificate binding changed site: %#v, %v", saved, err)
	}
}

func TestLegacyWebsiteLogSurvivesFailedReload(t *testing.T) {
	setupManagedWebsiteNginx(t)
	site := model.Website{PrimaryDomain: "192.0.2.10", Alias: "metrics", LegacyLogName: "192.0.2.10", ConfigMode: "managed"}
	oldPath := filepath.Join(managedWebsiteLogDir(), site.LegacyLogName+".access.log")
	newPath := filepath.Join(managedWebsiteLogDir(), "by-alias", site.Alias+".access.log")
	writeNginxFixture(t, oldPath, "first")
	writeNginxFixture(t, newPath, "")
	path := GetSiteConfPath(site.Alias)
	for _, target := range []string{oldPath, newPath} {
		writeNginxFixture(t, path, "server { access_log "+target+"; }")
		if actual := websiteLogPath(site, "access"); actual != target {
			t.Fatalf("read %q instead of %q", actual, target)
		}
	}
}
