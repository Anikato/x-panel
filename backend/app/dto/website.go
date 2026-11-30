package dto

import "time"

// --- 创建 ---

type WebsiteCreate struct {
	PrimaryDomain string `json:"primaryDomain" binding:"required"`
	Alias         string `json:"alias"`
	Domains       string `json:"domains"`
	Type          string `json:"type" binding:"required,oneof=static reverse_proxy"`
	Remark        string `json:"remark"`
	ConfigMode    string `json:"configMode" binding:"omitempty,oneof=managed source"`

	// Listen ports (0 = use nginx default: 80 / 443)
	HttpPort  int `json:"httpPort" binding:"gte=0,lte=65535"`
	HttpsPort int `json:"httpsPort" binding:"gte=0,lte=65535"`

	SSLEnable     bool   `json:"sslEnable"`
	CertificateID uint   `json:"certificateID"`
	HttpConfig    string `json:"httpConfig" binding:"omitempty,oneof=httpOnly httpsOnly HTTPSRedirect HTTPAlso"`

	// Static
	SiteDir string `json:"siteDir"`

	// Reverse proxy
	ProxyPass string `json:"proxyPass"`

	// Source mode logs
	AccessLogPath string `json:"accessLogPath"`
	ErrorLogPath  string `json:"errorLogPath"`
}

type WebsiteCreateResult struct {
	ID              uint   `json:"id"`
	Status          string `json:"status"`
	ActivationError string `json:"activationError,omitempty"`
}

// --- 更新 ---

type WebsiteUpdate struct {
	ID            uint   `json:"id" binding:"required"`
	PrimaryDomain string `json:"primaryDomain"`
	Domains       string `json:"domains"`
	SiteDir       string `json:"siteDir"`
	IndexFile     string `json:"indexFile"`

	// Listen ports
	HttpPort  int `json:"httpPort" binding:"gte=0,lte=65535"`
	HttpsPort int `json:"httpsPort" binding:"gte=0,lte=65535"`

	// Reverse proxy
	ProxyPass string `json:"proxyPass"`
	WebSocket bool   `json:"webSocket"`

	// SSL
	SSLEnable     bool   `json:"sslEnable"`
	CertificateID uint   `json:"certificateID"`
	SkipCertAdapt bool   `json:"skipCertAdapt"`
	HttpConfig    string `json:"httpConfig"`
	HSTS          bool   `json:"hsts"`
	Http2Enable   bool   `json:"http2Enable"`
	SSLProtocols  string `json:"sslProtocols"`

	// Security
	BasicAuth     bool   `json:"basicAuth"`
	BasicUser     string `json:"basicUser"`
	BasicPassword string `json:"basicPassword"`

	// Anti-hotlink
	AntiLeech     bool   `json:"antiLeech"`
	LeechReferers string `json:"leechReferers"`

	// Traffic
	LimitRate string `json:"limitRate"`
	LimitConn int    `json:"limitConn"`

	// Rewrite / Redirect
	Rewrite   string `json:"rewrite"`
	Redirects string `json:"redirects"`

	// Logs
	LogRetentionDays *int32 `json:"logRetentionDays" binding:"omitempty,gte=0"`
	AccessLog        bool   `json:"accessLog"`
	ErrorLog         bool   `json:"errorLog"`
	AccessLogPath    string `json:"accessLogPath"`
	ErrorLogPath     string `json:"errorLogPath"`

	// Performance & Optimization
	GzipEnable        bool `json:"gzipEnable"`
	SecurityHeaders   bool `json:"securityHeaders"`
	StaticCacheEnable bool `json:"staticCacheEnable"`

	// Upstream / Custom
	Upstream      string `json:"upstream"`
	CustomNginx   string `json:"customNginx"`
	DefaultServer bool   `json:"defaultServer"`
	Remark        string `json:"remark"`

	// Config mode
	ConfigMode string `json:"configMode"`
}

// --- 搜索 ---

type WebsiteSearch struct {
	PageInfo
	Info   string `json:"info"`
	Type   string `json:"type"`
	Status string `json:"status"`
}

// --- 响应 ---

type WebsiteListener struct {
	Port int  `json:"port"`
	SSL  bool `json:"ssl"`
}

type WebsiteInfo struct {
	Listeners             []WebsiteListener          `json:"listeners"`
	ID                    uint                       `json:"id"`
	PrimaryDomain         string                     `json:"primaryDomain"`
	Domains               string                     `json:"domains"`
	Alias                 string                     `json:"alias"`
	Type                  string                     `json:"type"`
	Status                string                     `json:"status"`
	SSLEnable             bool                       `json:"sslEnable"`
	ConfigMode            string                     `json:"configMode"`
	Remark                string                     `json:"remark"`
	SiteDir               string                     `json:"siteDir"`
	NginxConfPath         string                     `json:"nginxConfPath"`
	ConfigFilePath        string                     `json:"configFilePath"`
	ConfigActive          bool                       `json:"configActive"`
	ConfigIssues          []string                   `json:"configIssues"`
	ConfiguredCertificate *CertificateHealthSnapshot `json:"configuredCertificate,omitempty"`
	CreatedAt             time.Time                  `json:"createdAt"`
}

type WebsiteDetail struct {
	ID            uint   `json:"id"`
	PrimaryDomain string `json:"primaryDomain"`
	Domains       string `json:"domains"`
	Alias         string `json:"alias"`
	Type          string `json:"type"`
	Status        string `json:"status"`

	SiteDir   string `json:"siteDir"`
	IndexFile string `json:"indexFile"`

	// Listen ports
	HttpPort  int `json:"httpPort"`
	HttpsPort int `json:"httpsPort"`

	ProxyPass string `json:"proxyPass"`
	WebSocket bool   `json:"webSocket"`

	SSLEnable     bool   `json:"sslEnable"`
	CertificateID uint   `json:"certificateID"`
	SkipCertAdapt bool   `json:"skipCertAdapt"`
	HttpConfig    string `json:"httpConfig"`
	HSTS          bool   `json:"hsts"`
	Http2Enable   bool   `json:"http2Enable"`
	SSLProtocols  string `json:"sslProtocols"`

	BasicAuth        bool   `json:"basicAuth"`
	BasicUser        string `json:"basicUser"`
	BasicPassword    string `json:"-"`
	BasicPasswordSet bool   `json:"basicPasswordSet"`

	AntiLeech     bool   `json:"antiLeech"`
	LeechReferers string `json:"leechReferers"`

	LimitRate string `json:"limitRate"`
	LimitConn int    `json:"limitConn"`

	Rewrite   string `json:"rewrite"`
	Redirects string `json:"redirects"`

	AccessLog        bool   `json:"accessLog"`
	ErrorLog         bool   `json:"errorLog"`
	AccessLogPath    string `json:"accessLogPath"`
	ErrorLogPath     string `json:"errorLogPath"`
	LogRetentionDays int32  `json:"logRetentionDays"`

	GzipEnable        bool `json:"gzipEnable"`
	SecurityHeaders   bool `json:"securityHeaders"`
	StaticCacheEnable bool `json:"staticCacheEnable"`

	Upstream      string `json:"upstream"`
	CustomNginx   string `json:"customNginx"`
	DefaultServer bool   `json:"defaultServer"`
	Remark        string `json:"remark"`

	ConfigMode            string                     `json:"configMode"`
	NginxConfPath         string                     `json:"nginxConfPath"`
	ConfigActive          bool                       `json:"configActive"`
	ConfigIssues          []string                   `json:"configIssues"`
	ConfiguredCertificate *CertificateHealthSnapshot `json:"configuredCertificate,omitempty"`

	// 额外信息
	CertificateDomain string `json:"certificateDomain"`
	NginxConfig       string `json:"nginxConfig"`
}

// --- 日志查看 ---

type WebsiteLogReq struct {
	ID   uint   `json:"id" binding:"required"`
	Type string `json:"type" binding:"required,oneof=access error"`
	Tail int    `json:"tail"`
}

// --- 源码模式配置编辑 ---

type SiteConfContentReq struct {
	ID uint `json:"id" binding:"required"`
}

type SaveSiteConfReq struct {
	ID      uint   `json:"id" binding:"required"`
	Content string `json:"content" binding:"required"`
	Hash    string `json:"hash" binding:"required"`
}

type SiteConfContentResp struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Hash      string `json:"hash"`
	Generated bool   `json:"generated"`
}

type ExternalNginxSiteInspectReq struct {
	Path string `json:"path" binding:"required"`
}

type ExternalNginxSiteCreateReq struct {
	Path   string `json:"path" binding:"required"`
	Alias  string `json:"alias"`
	Remark string `json:"remark"`
}

type ExternalNginxSiteRefreshReq struct {
	ID uint `json:"id" binding:"required"`
}

type NginxSiteScanItem struct {
	Path          string   `json:"path"`
	PrimaryDomain string   `json:"primaryDomain"`
	Domains       []string `json:"domains"`
	Type          string   `json:"type"`
	Root          string   `json:"root"`
	ProxyPass     string   `json:"proxyPass"`
	HTTPPort      int      `json:"httpPort"`
	HTTPSPort     int      `json:"httpsPort"`
	SSL           bool     `json:"ssl"`
	Warnings      []string `json:"warnings"`
	Importable    bool     `json:"importable"`
	Reason        string   `json:"reason"`
}

type NginxSiteImportReq struct {
	Paths []string `json:"paths" binding:"required,min=1"`
}

type NginxSiteImportResult struct {
	Path          string `json:"path"`
	ID            uint   `json:"id"`
	PrimaryDomain string `json:"primaryDomain"`
	Root          string `json:"root"`
	Error         string `json:"error"`
}

type ExternalNginxSitePreview struct {
	Path          string   `json:"path"`
	PrimaryDomain string   `json:"primaryDomain"`
	Domains       []string `json:"domains"`
	Type          string   `json:"type"`
	Root          string   `json:"root"`
	ProxyPass     string   `json:"proxyPass"`
	HTTPPort      int      `json:"httpPort"`
	HTTPSPort     int      `json:"httpsPort"`
	SSL           bool     `json:"ssl"`
	AccessLogPath string   `json:"accessLogPath"`
	ErrorLogPath  string   `json:"errorLogPath"`
	CertPath      string   `json:"certPath"`
	KeyPath       string   `json:"keyPath"`
	Warnings      []string `json:"warnings"`
}

type SwitchConfigModeReq struct {
	ID   uint   `json:"id" binding:"required"`
	Mode string `json:"mode" binding:"required,oneof=managed source"`
}

// --- Nginx 配置文件 ---

type NginxConfFileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type NginxConfUpdate struct {
	FilePath string `json:"filePath" binding:"required"`
	Content  string `json:"content" binding:"required"`
}

type NginxConfBackupInfo struct {
	Name      string    `json:"name"`
	FilePath  string    `json:"filePath"`
	Size      int64     `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
}

type NginxConfBackupReq struct {
	FilePath string `json:"filePath" binding:"required"`
}

type NginxConfRestoreReq struct {
	FilePath   string `json:"filePath" binding:"required"`
	BackupName string `json:"backupName" binding:"required"`
}

type WebsiteHealthCheck struct {
	URL        string `json:"url"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"statusCode"`
	LatencyMS  int64  `json:"latencyMs"`
	Error      string `json:"error"`
}

type WebsiteHealthResp struct {
	Checks        []WebsiteHealthCheck `json:"checks"`
	CertNotAfter  string               `json:"certNotAfter"`
	CertDaysLeft  int                  `json:"certDaysLeft"`
	CertError     string               `json:"certError"`
	LastCheckedAt time.Time            `json:"lastCheckedAt"`
}

type CertificateHealthSnapshot struct {
	Status            string    `json:"status"`
	CertPath          string    `json:"certPath"`
	KeyPath           string    `json:"keyPath"`
	NotBefore         time.Time `json:"notBefore"`
	NotAfter          time.Time `json:"notAfter"`
	DaysLeft          int       `json:"daysLeft"`
	DomainMatch       bool      `json:"domainMatch"`
	MismatchedDomains []string  `json:"mismatchedDomains"`
	KeyMatch          bool      `json:"keyMatch"`
	FingerprintSHA256 string    `json:"fingerprintSha256"`
	Error             string    `json:"error"`
}

type CertificateEndpointHealth struct {
	Status            string    `json:"status"`
	Domain            string    `json:"domain"`
	Address           string    `json:"address"`
	NotAfter          time.Time `json:"notAfter"`
	DaysLeft          int       `json:"daysLeft"`
	DomainMatch       bool      `json:"domainMatch"`
	ChainTrusted      bool      `json:"chainTrusted"`
	FingerprintSHA256 string    `json:"fingerprintSha256"`
	Error             string    `json:"error"`
}

type WebsiteCertificateHealthReq struct {
	ID uint `json:"id" binding:"required"`
}

type WebsiteCertificateHealthBatchReq struct {
	IDs []uint `json:"ids"`
	All bool   `json:"all"`
}

type WebsiteCertificateHealthResp struct {
	WebsiteID          uint                        `json:"websiteId"`
	CheckedAt          time.Time                   `json:"checkedAt"`
	HTTPSPort          int                         `json:"httpsPort"`
	Configured         CertificateHealthSnapshot   `json:"configured"`
	Local              CertificateEndpointHealth   `json:"local"`
	Public             []CertificateEndpointHealth `json:"public"`
	ConfigMatchesLocal *bool                       `json:"configMatchesLocal"`
	NginxConfigOK      bool                        `json:"nginxConfigOk"`
	NginxConfigError   string                      `json:"nginxConfigError"`
}

type WebsiteInspectResp struct {
	SiteDirExists bool     `json:"siteDirExists"`
	Readable      bool     `json:"readable"`
	IndexFiles    []string `json:"indexFiles"`
	Issues        []string `json:"issues"`
}

type WebsiteLogPathDetectResp struct {
	Access []string `json:"access"`
	Error  []string `json:"error"`
}

type WebsiteLogAlertReq struct {
	ID        uint   `json:"id" binding:"required"`
	TimeRange string `json:"timeRange"`
}

type WebsiteLogAlert struct {
	Level   string `json:"level"`
	Type    string `json:"type"`
	Message string `json:"message"`
	Count   int64  `json:"count"`
}
