import http from '@/api/http'
import type { Website, ExternalNginxSitePreview, NginxSiteImportResult, NginxSiteScanItem, SiteConfContent, WebsiteCertificateHealth } from '@/api/interface'

// --- 网站管理 ---
export const searchWebsite = (params: { page: number; pageSize: number; info?: string; type?: string; status?: string }) => {
  return http.post('/websites/search', params)
}

export function websitePorts(site: Website) {
  return (site.listeners || []).map(listener => (listener.ssl ? 'HTTPS ' : 'HTTP ') + listener.port).join(' / ')
}

export function websiteLabel(site: Website) {
  return [site.alias, site.primaryDomain, websitePorts(site)].filter(Boolean).join(' · ')
}

export const createWebsite = (params: { primaryDomain: string; alias?: string; domains?: string; type: string; remark?: string; siteDir?: string; proxyPass?: string; configMode?: string; accessLogPath?: string; errorLogPath?: string; httpPort?: number; httpsPort?: number; sslEnable?: boolean; certificateID?: number; httpConfig?: string }) => {
  return http.post<{ id: number; status: string; activationError?: string }>('/websites', params)
}

export const inspectExternalNginxSite = (path: string) => {
  return http.post<ExternalNginxSitePreview>('/websites/external/inspect', { path })
}

export const createExternalNginxSite = (params: { path: string; alias?: string; remark?: string }) => {
  return http.post('/websites/external', params)
}

export const scanExternalNginxSites = () => {
  return http.post<NginxSiteScanItem[]>('/websites/external/scan')
}

export const importExternalNginxSites = (paths: string[]) => {
  return http.post<NginxSiteImportResult[]>('/websites/external/import', { paths })
}

export const refreshExternalNginxSite = (id: number) => {
  return http.post('/websites/external/refresh', { id })
}

export const checkWebsiteCertificateHealth = (id: number) => {
  return http.post<WebsiteCertificateHealth>('/websites/certificate-health', { id })
}

export const checkWebsiteCertificateHealthBatch = (params: { ids?: number[]; all?: boolean }) => {
  return http.post<WebsiteCertificateHealth[]>('/websites/certificate-health/batch', params)
}

export const updateWebsite = (params: Record<string, unknown>) => {
  return http.post('/websites/update', params)
}

export const deleteWebsite = (id: number) => {
  return http.post('/websites/del', { id })
}

export const getWebsiteDetail = (id: number) => {
  return http.post('/websites/detail', { id })
}

export const enableWebsite = (id: number) => {
  return http.post('/websites/enable', { id })
}

export const disableWebsite = (id: number) => {
  return http.post('/websites/disable', { id })
}

export const getWebsiteNginxConfig = (id: number) => {
  return http.post('/websites/nginx-config', { id })
}

export const getWebsiteLog = (params: { id: number; type: string; tail?: number }) => {
  return http.post('/websites/log', params)
}

// --- 源码模式配置编辑 ---
export const getSiteConfContent = (id: number) => {
  return http.post<SiteConfContent>('/websites/conf-content', { id })
}

export const saveSiteConfContent = (id: number, content: string, hash: string) => {
  return http.post('/websites/conf-content/save', { id, content, hash })
}

export const switchConfigMode = (id: number, mode: string) => {
  return http.post('/websites/config-mode', { id, mode })
}

// --- 日志分析 ---
export type NginxLogFileIssue = {
  path: string
  reason: string
}

export type NginxLogAnalysisMeta = {
  requestedFrom: string
  requestedTo: string
  observedFrom?: string
  observedTo?: string
  generatedAt: string
  scannedBytes: number
  scannedLines: number
  matchedLines: number
  invalidLines: number
  partial: boolean
  reasons?: string[]
  filesTotal: number
  filesSucceeded: number
  filesFailed: number
  failedFiles?: NginxLogFileIssue[]
  skippedFiles?: NginxLogFileIssue[]
  sourceScope: string
  cacheHit: boolean
  recalculated?: boolean
  sharedLog?: boolean
}

export const analyzeNginxLog = (siteId: number, days: number, refresh = false, signal?: AbortSignal) => {
  return http.post('/websites/log-analysis', { siteId, days, refresh }, signal ? { signal } : undefined)
}

export const checkWebsiteHealth = (id: number) => {
  return http.post('/websites/health', { id })
}

export const inspectWebsite = (id: number) => {
  return http.post('/websites/inspect', { id })
}

export const detectWebsiteLogPaths = (id: number) => {
  return http.post('/websites/log-paths/detect', { id })
}

export const getWebsiteLogAlerts = (id: number, timeRange = '24h') => {
  return http.post('/websites/log-alerts', { id, timeRange })
}

// --- Nginx 日志分析（全局） ---
export const detectNginxSites = () => {
  return http.get('/nginx/log/sites')
}

export const analyzeNginxSiteLog = (params: { site: string; timeRange: string; refresh?: boolean }, signal?: AbortSignal) => {
  return http.post('/nginx/log/analyze', params, signal ? { signal } : undefined)
}

export const tailNginxLog = (params: { site: string; type: string; lines: number }) => {
  return http.post('/nginx/log/tail', params)
}

export const drilldownNginxLog = (params: { site: string; siteId?: number; days?: number; timeRange: string; filterType: string; filterValue: string }, signal?: AbortSignal) => {
  return http.post('/nginx/log/drilldown', params, signal ? { signal } : undefined)
}

// --- Nginx 配置文件管理 ---
export const getNginxMainConf = () => {
  return http.get('/nginx/conf')
}

export const saveNginxMainConf = (content: string) => {
  return http.post('/nginx/conf', { content })
}

export const listNginxConfFiles = () => {
  return http.get('/nginx/conf-files')
}

export const getNginxConfFile = (name: string) => {
  return http.post('/nginx/conf-file', { name })
}

export const saveNginxConfFile = (filePath: string, content: string) => {
  return http.post('/nginx/conf-file/save', { filePath, content })
}

export const listNginxConfBackups = (filePath: string) => {
  return http.post('/nginx/conf-backups', { filePath })
}

export const restoreNginxConfBackup = (filePath: string, backupName: string) => {
  return http.post('/nginx/conf-backups/restore', { filePath, backupName })
}
