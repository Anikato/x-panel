package service

import (
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"

	"xpanel/app/model"
	"xpanel/global"
)

const defaultWebsiteLogRetentionDays = 14

var (
	websiteLogRotationMu sync.Mutex
	logPathGlobEscaper   = strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[", "]", "\\]")
)

func RotateWebsiteLogs() {
	if !websiteLogRotationMu.TryLock() {
		return
	}
	defer websiteLogRotationMu.Unlock()

	if err := rotateWebsiteLogs(); err != nil {
		global.LOG.Warnf("Website log rotation: %v", err)
	}
}

func rotateWebsiteLogs() error {
	var sites []model.Website
	if err := global.DB.Select("alias", "legacy_log_name", "log_retention_days").
		Where("config_mode = ? AND COALESCE(nginx_conf_path, '') = '' AND log_retention_days > 0", "managed").
		Order("primary_domain").Find(&sites).Error; err != nil {
		return err
	}
	if len(sites) == 0 {
		return nil
	}

	logDir, err := filepath.Abs(managedWebsiteLogDir())
	if err != nil {
		return err
	}
	config, invalidDomains := websiteLogrotateConfig(logDir, sites, nginxLogReopenScript(global.CONF.Nginx))
	for _, domain := range invalidDomains {
		global.LOG.Warnf("Website log rotation: cannot construct a logrotate path for %q", domain)
	}
	if config == "" {
		return nil
	}

	dataDir := global.CONF.System.DataDir
	rules, err := os.CreateTemp(dataDir, "website-logrotate-*.conf")
	if err != nil {
		return err
	}
	defer os.Remove(rules.Name())
	_, writeErr := rules.WriteString(config)
	closeErr := rules.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}

	statePath := filepath.Join(dataDir, "website-logrotate.status")
	output, err := exec.Command("logrotate", "-s", statePath, rules.Name()).CombinedOutput()
	if err != nil {
		return fmt.Errorf("logrotate: %w %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func websiteLogrotateConfig(logDir string, sites []model.Website, reopenScript string) (string, []string) {
	pathsByDays := make(map[int32][]string)
	var invalidDomains []string
	for _, site := range sites {
		// Old files and their rotated archives belong only to the migrated row.
		// New logs live in a separate directory, even if an alias equals an old domain.
		for _, legacy := range []bool{false, true} {
			domain := site.Alias
			dir := filepath.Join(logDir, "by-alias")
			if legacy {
				domain, dir = site.LegacyLogName, logDir
				if domain == "" {
					continue
				}
			}
			if domain == "" || filepath.Base(domain) != domain ||
				strings.ContainsAny(logDir+domain, "\\\"") || strings.ContainsFunc(logDir+domain, unicode.IsControl) {
				invalidDomains = append(invalidDomains, domain)
				continue
			}
			days := site.LogRetentionDays
			pathsByDays[days] = append(pathsByDays[days],
				filepath.Join(dir, domain+".access.log"),
				filepath.Join(dir, domain+".error.log"),
			)
		}
	}

	var config strings.Builder
	for _, days := range slices.Sorted(maps.Keys(pathsByDays)) {
		for _, path := range pathsByDays[days] {
			fmt.Fprintf(&config, "\"%s\" ", logPathGlobEscaper.Replace(path))
		}
		fmt.Fprintf(&config, "{\n    daily\n    dateext\n    rotate -1\n    maxage %d\n", days)
		// Rotate empty active files too, so quiet sites still age out their archives.
		config.WriteString("    missingok\n    ifempty\n    create\n    compress\n    delaycompress\n    sharedscripts\n")
		if reopenScript != "" {
			fmt.Fprintf(&config, "    postrotate\n        %s\n    endscript\n", reopenScript)
		}
		config.WriteString("}\n")
	}
	return config.String(), invalidDomains
}

func nginxLogReopenScript(nc global.NginxConfig) string {
	command := shellQuote(nc.GetBinary())
	if !nc.IsSystemMode() {
		command += " -p " + shellQuote(nc.InstallDir)
	}
	return "if [ -s " + shellQuote(nc.GetPidPath()) + " ]; then " + command + " -s reopen; fi"
}
