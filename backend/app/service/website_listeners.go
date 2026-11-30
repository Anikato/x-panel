package service

import (
	"fmt"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"xpanel/app/dto"
	"xpanel/app/model"
	"xpanel/app/repo"
	"xpanel/buserr"
	"xpanel/constant"
)

// A mutation can change a listener in both SQLite and Nginx. Serialize the
// check and apply across service instances, including imports and activation.
var websiteMutationMu sync.Mutex

type nginxListener struct {
	address string
	port    int
	ssl     bool
}

type websiteBinding struct {
	listener nginxListener
	name     string
}

func managedWebsitePorts(site model.Website) (httpPort, httpsPort int) {
	hasSSL := site.SSLEnable && site.CertificateID != 0
	if !hasSSL || site.HttpConfig == "httpOnly" || site.HttpConfig == "HTTPAlso" || site.HttpConfig == "HTTPSRedirect" {
		httpPort = site.HttpPort
		if httpPort <= 0 {
			httpPort = 80
		}
	}
	if hasSSL && site.HttpConfig != "httpOnly" {
		httpsPort = site.HttpsPort
		if httpsPort <= 0 {
			httpsPort = 443
		}
	}
	return
}

func listenerBindings(names []string, listeners []nginxListener) []websiteBinding {
	var bindings []websiteBinding
	for _, name := range names {
		name = strings.ToLower(strings.TrimSuffix(name, "."))
		if ip := net.ParseIP(strings.Trim(name, "[]")); ip != nil && strings.Contains(name, ":") {
			name = "[" + ip.String() + "]"
		}
		for _, listener := range listeners {
			bindings = append(bindings, websiteBinding{listener, name})
		}
	}
	return bindings
}

func managedWebsiteBindings(site model.Website) []websiteBinding {
	httpPort, httpsPort := managedWebsitePorts(site)
	var listeners []nginxListener
	for _, address := range []string{"0.0.0.0", "::"} {
		if httpPort > 0 {
			listeners = append(listeners, nginxListener{address, httpPort, false})
		}
		if httpsPort > 0 {
			listeners = append(listeners, nginxListener{address, httpsPort, true})
		}
	}
	return listenerBindings(splitSiteDomains(site.PrimaryDomain, site.Domains), listeners)
}

func parseListenDirective(values []string) nginxListener {
	value := values[0]
	address, port := "0.0.0.0", 80
	if n, err := strconv.Atoi(value); err == nil {
		port = n
	} else if strings.HasPrefix(value, "unix:") {
		address, port = value, 0
	} else if host, p, err := net.SplitHostPort(value); err == nil {
		address = host
		port, _ = strconv.Atoi(p)
	} else {
		address = strings.Trim(value, "[]")
	}
	if address == "*" || address == "" {
		address = "0.0.0.0"
	}
	if ip := net.ParseIP(address); ip != nil {
		address = ip.String()
	}
	return nginxListener{address, port, slices.Contains(values[1:], "ssl")}
}

func (s *WebsiteService) siteBindings(site model.Website) []websiteBinding {
	if site.ConfigMode == "source" {
		path, err := s.resolveSiteConfPath(site)
		if err == nil {
			if content, err := os.ReadFile(path); err == nil {
				if metadata, err := parseNginxSiteMetadata(string(content)); err == nil {
					return metadata.bindings
				}
			}
		}
		// Registering a source-mode site doesn't generate a server block.
		return nil
	}
	return managedWebsiteBindings(site)
}

func websiteListeners(bindings []websiteBinding) []dto.WebsiteListener {
	listeners := []dto.WebsiteListener{}
	for _, binding := range bindings {
		listener := dto.WebsiteListener{Port: binding.listener.port, SSL: binding.listener.ssl}
		if listener.Port > 0 && !slices.Contains(listeners, listener) {
			listeners = append(listeners, listener)
		}
	}
	return listeners
}

func (s *WebsiteService) checkWebsiteBindings(bindings []websiteBinding, exceptID uint) error {
	if len(bindings) == 0 {
		return nil
	}
	type addressName struct {
		address string
		port    int
		name    string
	}
	key := func(b websiteBinding) addressName { return addressName{b.listener.address, b.listener.port, b.name} }
	wanted := make(map[addressName]bool, len(bindings))
	for _, b := range bindings {
		if ssl, exists := wanted[key(b)]; exists && ssl != b.listener.ssl {
			return fmt.Errorf("同一站点的 HTTP 和 HTTPS 不能同时监听 %s:%d", b.name, b.listener.port)
		}
		wanted[key(b)] = b.listener.ssl
	}
	sites, err := s.websiteRepo.GetList(repo.WithByStatus("running"))
	if err != nil {
		return err
	}
	for _, site := range sites {
		if site.ID == exceptID {
			continue
		}
		for _, b := range s.siteBindings(site) {
			if _, exists := wanted[key(b)]; exists {
				return buserr.WithDetail(constant.ErrWebsiteDomainExist, fmt.Sprintf("%s · %s:%d", site.Alias, b.name, b.listener.port), nil)
			}
		}
	}
	return nil
}

// Nginx exits successfully when it ignores a duplicate server_name. Catch
// warnings for this site's endpoints, including conflicts in unmanaged files.
func nginxBindingWarning(output string, bindings []websiteBinding) error {
	for _, line := range strings.Split(output, "\n") {
		_, warning, found := strings.Cut(line, `conflicting server name "`)
		if !found {
			continue
		}
		name, address, found := strings.Cut(warning, `" on `)
		if !found {
			continue
		}
		address, _, _ = strings.Cut(address, ",")
		for _, b := range bindings {
			if strings.EqualFold(b.name, name) && address == net.JoinHostPort(b.listener.address, strconv.Itoa(b.listener.port)) {
				return fmt.Errorf("监听端口和 server_name 冲突：%s (%s)", name, address)
			}
		}
	}
	return nil
}

func (s *WebsiteService) availableAlias(requested, domain string, port int) (string, error) {
	alias := strings.TrimSpace(requested)
	if alias == "" {
		alias = domainToAlias(domain)
	}
	if alias == "" || alias == "." || alias == ".." || strings.IndexFunc(alias, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-", r))
	}) >= 0 {
		return "", fmt.Errorf("网站别名只能包含文字、数字、点、横线和下划线")
	}
	base := alias
	for i := 0; ; i++ {
		count, err := s.websiteRepo.Count(repo.WithByAlias(alias))
		if err != nil {
			return "", err
		}
		if count == 0 {
			return alias, nil
		}
		if strings.TrimSpace(requested) != "" {
			return "", fmt.Errorf("网站别名已存在：%s", alias)
		}
		alias = fmt.Sprintf("%s_%d", base, port)
		if i > 0 {
			alias += fmt.Sprintf("_%d", i+1)
		}
	}
}
