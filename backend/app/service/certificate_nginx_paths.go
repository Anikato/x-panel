package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"xpanel/app/model"
	"xpanel/global"
)

// Older managed sites used the certificate's domain as the directory name.
// Move only generated pairs, leaving custom directives and other sites alone.
func reloadNginxForCertificates(certIDs []uint) (err error) {
	websiteMutationMu.Lock()
	defer websiteMutationMu.Unlock()

	var sites []model.Website
	if err := global.DB.Where("certificate_id IN ? AND ssl_enable = ? AND status = ? AND config_mode = ? AND COALESCE(nginx_conf_path, '') = '' AND skip_cert_adapt = ?",
		certIDs, true, "running", "managed", false).Find(&sites).Error; err != nil {
		return err
	}
	if len(sites) == 0 {
		return reloadNginxGlobal()
	}

	var certs []model.Certificate
	if err := global.DB.Select("id", "primary_domain", "domains", "type", "source_type").Where("id IN ?", certIDs).Find(&certs).Error; err != nil {
		return err
	}
	byID := make(map[uint]model.Certificate, len(certs))
	for _, cert := range certs {
		// Upload and sync deliberately preserve their existing file locations.
		if certificateRenewalManagement(cert) == renewalManagementLocal {
			byID[cert.ID] = cert
		}
	}
	sslDir := NewICertificateService().GetSSLDir()
	svc := &WebsiteService{}
	var undo []func() error
	defer func() {
		if err != nil {
			for i := len(undo) - 1; i >= 0; i-- {
				err = errors.Join(err, undo[i]())
			}
		}
	}()
	for _, site := range sites {
		cert, ok := byID[site.CertificateID]
		if !ok || site.Alias == "" || filepath.Base(site.Alias) != site.Alias ||
			customHasDirective(site.CustomNginx, "ssl_certificate") || customHasDirective(site.CustomNginx, "ssl_certificate_key") {
			continue
		}
		path := svc.getSiteConfWritePath(site.Alias)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		original, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		content := string(original)
		updated := migrateLegacyCertificatePaths(content, sslDir, cert)
		if updated == content {
			continue
		}
		chain, key := certFilePaths(sslDir, cert)
		if _, err := os.Stat(chain); os.IsNotExist(err) {
			// A pre-migration certificate may still live only at its domain path.
			continue
		}
		snapshot := inspectCertificateFiles(chain, key, websiteDomains(site), time.Now())
		if snapshot.Status != "valid" && snapshot.Status != "expiring" {
			return fmt.Errorf("网站 %s 无法切换证书路径: %s", site.PrimaryDomain, snapshot.Status)
		}
		mode := info.Mode().Perm()
		if err := writeFileAtomic(path, []byte(updated), mode); err != nil {
			return err
		}
		undo = append(undo, func() error { return writeFileAtomic(path, original, mode) })
	}
	// reloadNginxGlobal tests the complete configuration before signaling Nginx.
	return reloadNginxGlobal()
}

func migrateLegacyCertificatePaths(content, sslDir string, cert model.Certificate) string {
	chain, key := certFilePaths(sslDir, cert)
	// Wildcard renewal can move the former primary domain into the SAN list.
	for _, domain := range collectCertificateDomains(cert) {
		if domain == "" || filepath.Base(domain) != domain || domain == ".." || domain == "." {
			continue
		}
		dir := filepath.Join(sslDir, "certs", safeDomainDir(domain))
		oldChain, oldKey := filepath.Join(dir, "fullchain.pem"), filepath.Join(dir, "privkey.pem")
		pair := "\n    ssl_certificate " + oldChain + ";\n    ssl_certificate_key " + oldKey + ";\n"
		if !strings.Contains(content, pair) {
			continue
		}
		content = strings.ReplaceAll(content, pair, "\n    ssl_certificate "+chain+";\n    ssl_certificate_key "+key+";\n")
		content = strings.ReplaceAll(content, "\n    ssl_trusted_certificate "+oldChain+";\n", "\n    ssl_trusted_certificate "+chain+";\n")
	}
	return content
}
