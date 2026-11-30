package model

type Website struct {
	BaseModel
	PrimaryDomain string `gorm:"not null" json:"primaryDomain"`
	Domains       string `gorm:"type:text" json:"domains"`
	Alias         string `gorm:"not null;uniqueIndex" json:"alias"`
	Type          string `gorm:"not null;default:static" json:"type"`    // static | reverse_proxy
	Status        string `gorm:"not null;default:stopped" json:"status"` // running | stopped

	// Listen ports (0 = default: 80 / 443)
	HttpPort  int `gorm:"default:0" json:"httpPort"`
	HttpsPort int `gorm:"default:0" json:"httpsPort"`
	// Static site
	SiteDir   string `json:"siteDir"`
	IndexFile string `gorm:"default:'index.html index.htm'" json:"indexFile"`

	// Reverse proxy
	ProxyPass string `json:"proxyPass"`
	WebSocket bool   `gorm:"default:false" json:"webSocket"`

	// SSL
	SSLEnable     bool `gorm:"default:false" json:"sslEnable"`
	CertificateID uint `json:"certificateID"`
	// SkipCertAdapt 开启后，证书失效或域名不符时不自动更换。
	SkipCertAdapt bool   `gorm:"default:false" json:"skipCertAdapt"`
	HttpConfig    string `gorm:"default:'HTTPSRedirect'" json:"httpConfig"` // httpOnly | httpsOnly | HTTPSRedirect | HTTPAlso
	HSTS          bool   `gorm:"default:false" json:"hsts"`
	Http2Enable   bool   `gorm:"default:true" json:"http2Enable"`
	SSLProtocols  string `gorm:"default:'TLSv1.2 TLSv1.3'" json:"sslProtocols"`

	// Security
	BasicAuth     bool   `gorm:"default:false" json:"basicAuth"`
	BasicUser     string `json:"basicUser"`
	BasicPassword string `json:"-"`

	// Anti-hotlink
	AntiLeech     bool   `gorm:"default:false" json:"antiLeech"`
	LeechReferers string `json:"leechReferers"`

	// Traffic
	LimitRate string `json:"limitRate"`
	LimitConn int    `json:"limitConn"`

	// Rewrite
	Rewrite string `gorm:"type:text" json:"rewrite"`

	// Redirects JSON: [{"source":"/old","target":"/new","type":301}]
	Redirects string `gorm:"type:text" json:"redirects"`

	// Logs
	AccessLog        bool   `gorm:"default:true" json:"accessLog"`
	ErrorLog         bool   `gorm:"default:true" json:"errorLog"`
	AccessLogPath    string `json:"accessLogPath"`
	ErrorLogPath     string `json:"errorLogPath"`
	LegacyLogName    string `json:"-"`
	LogRetentionDays int32  `gorm:"not null;default:0" json:"logRetentionDays"`

	// Upstream block (for reverse proxy load balancing)
	Upstream string `gorm:"type:text" json:"upstream"`

	// Performance & Optimization
	GzipEnable        bool `gorm:"default:true" json:"gzipEnable"`
	SecurityHeaders   bool `gorm:"default:true" json:"securityHeaders"`
	StaticCacheEnable bool `gorm:"default:false" json:"staticCacheEnable"`

	// Custom nginx directives (server-level, inserted after managed directives)
	CustomNginx string `gorm:"type:text" json:"customNginx"`

	DefaultServer bool   `gorm:"default:false" json:"defaultServer"`
	Remark        string `json:"remark"`

	// Config management mode: "managed" (DB-driven) or "source" (direct file edit)
	ConfigMode    string `gorm:"default:'managed'" json:"configMode"`
	NginxConfPath string `gorm:"index" json:"nginxConfPath"`
}
