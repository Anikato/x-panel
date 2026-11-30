<template>
  <div class="website-config-page" v-loading="loading">
    <div class="page-header">
      <div class="header-left">
        <nav class="config-breadcrumb">
          <el-button link type="primary" @click="router.push('/website/websites')">{{ $t('website.title') }}</el-button>
          <span class="crumb-sep">/</span>
          <span>{{ detail.alias || detail.primaryDomain || '...' }}</span>
        </nav>
        <el-button size="small" :icon="ArrowLeft" @click="router.push('/website/websites')" />
        <h3>{{ detail.alias || detail.primaryDomain || '...' }}</h3>
        <span v-if="detail.alias && detail.alias !== detail.primaryDomain">{{ detail.primaryDomain }}</span>
        <el-tag :type="detail.status === 'running' ? 'success' : 'danger'" size="small" effect="dark" round>
          {{ detail.status === 'running' ? $t('website.running') : $t('website.stopped') }}
        </el-tag>
        <el-tag :type="detail.type === 'static' ? 'info' : 'warning'" size="small">
          {{ detail.type === 'static' ? $t('website.typeStatic') : $t('website.typeProxy') }}
        </el-tag>
        <el-tag v-if="configMode === 'source'" type="primary" size="small" effect="plain">{{ $t('website.sourceMode') }}</el-tag>
        <el-tag v-if="detail.nginxConfPath" :type="detail.configActive ? 'success' : 'danger'" size="small" effect="plain">
          {{ detail.configActive ? $t('website.configActive') : $t('website.configInactive') }}
        </el-tag>
      </div>
      <div class="header-right">
        <el-radio-group v-if="!isExternalSite" v-model="configMode" size="small" class="mode-switcher" @change="handleModeSwitch">
          <el-radio-button value="managed">{{ $t('website.managedMode') }}</el-radio-button>
          <el-radio-button value="source">{{ $t('website.sourceMode') }}</el-radio-button>
        </el-radio-group>
        <el-button v-if="detail.siteDir" @click="openSourceDir">{{ $t('website.openInFiles') }}</el-button>
        <el-button v-if="detail.siteDir" @click="openSiteTerminal">{{ $t('website.openInTerminal') }}</el-button>
        <el-button @click="goToCerts">{{ $t('website.goToCerts') }}</el-button>
        <el-button v-if="detail.status === 'stopped' && configMode !== 'source'" type="success" size="small" @click="handleEnable">{{ $t('website.enable') }}</el-button>
        <el-button v-else-if="configMode !== 'source'" type="warning" size="small" @click="handleDisable">{{ $t('website.disable') }}</el-button>
      </div>
    </div>

    <!-- 源码模式提示 -->
    <el-alert
      v-if="configMode === 'source'"
      :title="isExternalSite ? $t('website.externalSourceModeHint') : $t('website.sourceModeHint')"
      type="info"
      show-icon
      :closable="false"
      class="mode-alert"
    />

    <el-card v-if="detail.sslEnable || detail.configuredCertificate" shadow="never" class="certificate-health-panel">
      <template #header>
        <div class="certificate-health-header">
          <div>
            <strong>{{ $t('website.certificateHealth') }}</strong>
            <span v-if="certificateHealth" class="checked-at">{{ formatCheckedAt(certificateHealth.checkedAt) }} · HTTPS :{{ certificateHealth.httpsPort }}</span>
          </div>
          <el-button size="small" type="primary" :loading="certificateChecking" @click="handleCertificateHealth">{{ $t('website.checkNow') }}</el-button>
        </div>
      </template>
      <div v-if="certificateHealth" class="certificate-health-grid">
        <div class="health-evidence">
          <span class="evidence-label">{{ $t('website.configuredCertificate') }}</span>
          <el-tag :type="certificateTagType(certificateHealth.configured.status)" size="small">{{ certificateStatusLabel(certificateHealth.configured.status) }}</el-tag>
          <strong>{{ certificateHealth.configured.daysLeft }} 天</strong>
          <code>{{ certificateHealth.configured.certPath || '—' }}</code>
          <span v-if="certificateHealth.configured.error" class="evidence-error">{{ certificateHealth.configured.error }}</span>
        </div>
        <div class="health-evidence">
          <span class="evidence-label">本机 Nginx</span>
          <el-tag :type="certificateTagType(certificateHealth.local.status)" size="small">{{ certificateStatusLabel(certificateHealth.local.status) }}</el-tag>
          <strong>{{ certificateHealth.local.daysLeft }} 天</strong>
          <code>{{ certificateHealth.local.address }}</code>
          <span v-if="certificateHealth.configMatchesLocal === false" class="evidence-error">配置证书与本机实际证书指纹不一致</span>
          <span v-else-if="certificateHealth.configMatchesLocal === true" class="evidence-ok">配置与本机指纹一致</span>
        </div>
        <div class="health-evidence public-evidence">
          <span class="evidence-label">公网端点</span>
          <div v-for="endpoint in certificateHealth.public" :key="endpoint.address" class="public-endpoint">
            <code>{{ endpoint.domain }}</code>
            <el-tag :type="certificateTagType(endpoint.status)" size="small" effect="plain">{{ certificateStatusLabel(endpoint.status) }}</el-tag>
            <span>{{ endpoint.daysLeft }} 天</span>
          </div>
          <span class="evidence-note">公网指纹可能因 CDN / 反向代理与源站不同，仅作信息展示。</span>
        </div>
      </div>
      <div v-else-if="detail.configuredCertificate" class="configured-summary">
        <el-tag :type="certificateTagType(detail.configuredCertificate.status)" size="small">{{ certificateStatusLabel(detail.configuredCertificate.status) }}</el-tag>
        <span>配置文件证书剩余 {{ detail.configuredCertificate.daysLeft }} 天；点击“立即检测”核对本机和公网。</span>
      </div>
    </el-card>

    <nav v-if="configMode === 'managed'" class="object-nav" aria-label="对象分区">
      <button
        v-for="group in objectGroups"
        :key="group.id"
        type="button"
        class="object-nav-item"
        :class="{ active: activeGroup === group.id }"
        @click="selectObjectGroup(group.id)"
      >
        {{ $t(group.titleKey) }}
      </button>
    </nav>
    <div v-if="configMode === 'managed' && activeGroupMeta.sections.length > 1" class="object-sections">
      <button
        v-for="section in activeGroupMeta.sections"
        :key="section.id"
        type="button"
        class="object-section-link"
        :class="{ active: activeTab === section.id }"
        @click="activeTab = section.id"
      >
        {{ $t(section.titleKey) }}
      </button>
    </div>
    <el-tabs v-if="configMode === 'managed'" v-model="activeTab" class="config-tabs is-object-plain">
      <!-- 基本设置 -->
      <el-tab-pane :label="$t('website.basicSetting')" name="basic">
        <el-form :model="detail" label-width="120px" class="config-form">
          <el-form-item :label="$t('website.domain')">
            <el-input v-model="detail.primaryDomain" />
          </el-form-item>
          <el-form-item :label="$t('website.otherDomains')">
            <DomainListInput v-model="detail.domains" />
          </el-form-item>
          <template v-if="detail.type === 'static'">
            <el-form-item :label="$t('website.siteDir')">
              <div style="display:flex; gap:8px; width:100%;">
                <el-input v-model="detail.siteDir" style="flex:1" />
                <el-button :icon="FolderOpened" @click="openConfigDirBrowser" title="浏览目录" />
              </div>
              <div class="form-tip">修改后保存将自动重载 Nginx 配置</div>
            </el-form-item>
            <el-form-item :label="$t('website.indexFile')">
              <el-input v-model="detail.indexFile" />
              <div class="form-tip">{{ $t('website.indexFileHint') }}</div>
            </el-form-item>
          </template>
          <el-form-item :label="$t('website.defaultServer')">
            <el-switch v-model="detail.defaultServer" />
            <div class="form-tip">{{ $t('website.defaultServerHint') }}</div>
          </el-form-item>

          <el-divider content-position="left" style="margin: 8px 0 16px">监听端口</el-divider>
          <el-form-item label="HTTP 端口">
            <el-input-number
              v-model="detail.httpPort"
              :min="0"
              :max="65535"
              style="width: 160px"
              controls-position="right"
              placeholder="0"
            />
            <div class="form-tip">留空或 0 使用默认端口 80</div>
          </el-form-item>
          <el-form-item label="HTTPS 端口">
            <el-input-number
              v-model="detail.httpsPort"
              :min="0"
              :max="65535"
              style="width: 160px"
              controls-position="right"
              placeholder="0"
            />
            <div class="form-tip">留空或 0 使用默认端口 443，仅在启用 SSL 时生效</div>
          </el-form-item>

          <el-form-item :label="$t('commons.description')">
            <el-input v-model="detail.remark" type="textarea" :rows="2" />
          </el-form-item>
          <el-form-item>
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- 反向代理 -->
      <el-tab-pane :label="$t('website.proxySetting')" name="proxy">
        <el-form :model="detail" label-width="120px" class="config-form">
          <el-form-item :label="$t('website.proxyPass')">
            <el-input v-model="detail.proxyPass" placeholder="http://127.0.0.1:8080" />
            <div class="form-tip">{{ $t('website.proxyPassHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('website.webSocket')">
            <el-switch v-model="detail.webSocket" />
          </el-form-item>
          <el-form-item :label="$t('website.upstream')">
            <el-input v-model="detail.upstream" type="textarea" :rows="6" class="code-textarea" :placeholder="$t('website.upstreamPlaceholder')" />
            <div class="form-tip">{{ $t('website.upstreamHint') }}</div>
          </el-form-item>
          <el-alert v-if="detail.type === 'static'" type="info" :closable="false" show-icon style="margin: 0 0 16px">
            <template #title>
              <span style="font-size:12px">{{ $t('website.proxyOnStaticHint') }}</span>
            </template>
          </el-alert>
          <el-form-item>
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- HTTPS -->
      <el-tab-pane :label="$t('website.httpsSetting')" name="https">
        <el-form :model="detail" label-width="120px" class="config-form">
          <el-form-item :label="$t('website.sslEnable')">
            <el-switch v-model="detail.sslEnable" />
          </el-form-item>
          <el-form-item label="不自动更换证书">
            <el-switch v-model="detail.skipCertAdapt" />
            <div class="form-tip">开启后，证书过期或域名不符时不会自动换成别的证书。自签证书、内网证书适合打开。</div>
          </el-form-item>
          <template v-if="detail.sslEnable">
            <el-form-item :label="$t('website.selectCert')">
              <div class="cert-select-row">
                <el-select v-model="detail.certificateID" style="flex:1">
                  <el-option v-for="c in certList" :key="c.id" :label="`${c.primaryDomain} (${c.status === 'applied' ? '已签发' : c.status})`" :value="c.id" />
                </el-select>
                <el-button @click="goToCerts">{{ $t('website.goToCerts') }}</el-button>
              </div>
            </el-form-item>
            <el-form-item :label="$t('website.httpConfig')">
              <el-select v-model="detail.httpConfig" style="width: 100%">
                <el-option :label="$t('website.httpConfigHTTPSRedirect')" value="HTTPSRedirect" />
                <el-option :label="$t('website.httpConfigHTTPAlso')" value="HTTPAlso" />
                <el-option :label="$t('website.httpConfigHTTPSOnly')" value="httpsOnly" />
                <el-option :label="$t('website.httpConfigHTTPOnly')" value="httpOnly" />
              </el-select>
            </el-form-item>
            <el-form-item label="HTTP/2">
              <el-switch v-model="detail.http2Enable" />
              <div class="form-tip">{{ $t('website.http2Hint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('website.hsts')">
              <el-switch v-model="detail.hsts" />
              <div class="form-tip">{{ $t('website.hstsHint') }}</div>
            </el-form-item>
            <el-form-item :label="$t('website.sslProtocols')">
              <el-input v-model="detail.sslProtocols" placeholder="TLSv1.2 TLSv1.3" />
            </el-form-item>
          </template>
          <el-form-item>
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- 伪静态 -->
      <el-tab-pane :label="$t('website.rewriteSetting')" name="rewrite">
        <el-form :model="detail" label-width="0" class="config-form">
          <div class="rewrite-presets">
            <span class="preset-label">{{ $t('website.rewritePreset') }}:</span>
            <el-button size="small" plain v-for="p in rewritePresets" :key="p.name" @click="detail.rewrite = p.content">{{ p.name }}</el-button>
          </div>
          <el-input v-model="detail.rewrite" type="textarea" :rows="12" :placeholder="$t('website.rewriteHint')" class="code-textarea" />
          <div style="margin-top: 12px">
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </div>
        </el-form>
      </el-tab-pane>

      <!-- 重定向 -->
      <el-tab-pane :label="$t('website.redirectSetting')" name="redirect">
        <div class="redirect-section">
          <el-button size="small" type="primary" @click="addRedirect" style="margin-bottom: 12px">
            <el-icon><Plus /></el-icon>
            {{ $t('website.addRedirect') }}
          </el-button>
          <el-table :data="redirects" style="width: 100%">
            <el-table-column :label="$t('website.redirectSource')" min-width="180">
              <template #default="{ row }">
                <el-input v-model="row.source" size="small" placeholder="/old-path" />
              </template>
            </el-table-column>
            <el-table-column :label="$t('website.redirectTarget')" min-width="250">
              <template #default="{ row }">
                <el-input v-model="row.target" size="small" placeholder="https://new.com/path" />
              </template>
            </el-table-column>
            <el-table-column :label="$t('website.redirectType')" width="120">
              <template #default="{ row }">
                <el-select v-model="row.type" size="small">
                  <el-option label="301 永久" :value="301" />
                  <el-option label="302 临时" :value="302" />
                </el-select>
              </template>
            </el-table-column>
            <el-table-column width="60">
              <template #default="{ $index }">
                <el-button link type="danger" size="small" @click="redirects.splice($index, 1)">
                  <el-icon><Delete /></el-icon>
                </el-button>
              </template>
            </el-table-column>
          </el-table>
          <div style="margin-top: 12px">
            <el-button type="primary" @click="handleSaveRedirects" :loading="saving">{{ $t('commons.save') }}</el-button>
          </div>
        </div>
      </el-tab-pane>

      <!-- 流量限制 -->
      <el-tab-pane :label="$t('website.trafficSetting')" name="traffic">
        <el-form :model="detail" label-width="130px" class="config-form">
          <el-form-item :label="$t('website.limitRate')">
            <el-input v-model="detail.limitRate" placeholder="1m" style="width: 200px" />
            <div class="form-tip">{{ $t('website.limitRateHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('website.limitConn')">
            <el-input-number v-model="detail.limitConn" :min="0" :max="100000" />
            <div class="form-tip">{{ $t('website.limitConnHint') }}</div>
          </el-form-item>
          <el-form-item>
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- 安全 -->
      <el-tab-pane :label="$t('website.securitySetting')" name="security">
        <el-form :model="detail" label-width="130px" class="config-form">
          <el-divider content-position="left">{{ $t('website.basicAuth') }}</el-divider>
          <el-form-item :label="$t('website.basicAuth')">
            <el-switch v-model="detail.basicAuth" />
          </el-form-item>
          <template v-if="detail.basicAuth">
            <el-form-item :label="$t('website.basicUser')">
              <el-input v-model="detail.basicUser" style="width: 300px" />
            </el-form-item>
            <el-form-item :label="$t('website.basicPassword')">
              <el-input
                v-model="detail.basicPassword"
                type="password"
                show-password
                style="width: 300px"
                :placeholder="detail.basicPasswordSet ? $t('setting.secretConfiguredPlaceholder') : ''"
              />
              <el-tag v-if="detail.basicPasswordSet" type="success">{{ $t('setting.secretConfigured') }}</el-tag>
            </el-form-item>
          </template>

          <el-divider content-position="left">{{ $t('website.antiLeech') }}</el-divider>
          <el-form-item :label="$t('website.antiLeech')">
            <el-switch v-model="detail.antiLeech" />
          </el-form-item>
          <template v-if="detail.antiLeech">
            <el-form-item :label="$t('website.leechReferers')">
              <el-input v-model="detail.leechReferers" type="textarea" :rows="3" />
              <div class="form-tip">{{ $t('website.leechReferersHint') }}</div>
            </el-form-item>
          </template>

          <el-form-item>
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- 日志 -->
      <el-tab-pane :label="$t('website.logSetting')" name="log">
        <el-form :model="detail" label-width="120px" class="config-form">
          <el-form-item :label="$t('website.accessLog')">
            <el-switch v-model="detail.accessLog" />
          </el-form-item>
          <el-form-item :label="$t('website.errorLog')">
            <el-switch v-model="detail.errorLog" />
          </el-form-item>
          <el-form-item :label="$t('website.logRetentionDays')">
            <el-input-number
              v-model="detail.logRetentionDays"
              :min="0"
              :max="2147483647"
              :precision="0"
              :aria-label="$t('website.logRetentionDays')"
            />
            <div class="form-tip">{{ $t('website.logRetentionHint') }}</div>
          </el-form-item>
          <el-form-item>
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </el-form-item>
        </el-form>

        <el-divider />
        <div class="log-viewer-section">
          <div class="log-toolbar">
            <el-radio-group v-model="logType" size="small">
              <el-radio-button value="access">{{ $t('website.accessLog') }}</el-radio-button>
              <el-radio-button value="error">{{ $t('website.errorLog') }}</el-radio-button>
            </el-radio-group>
            <el-button size="small" @click="loadLog">{{ $t('website.viewLog') }}</el-button>
          </div>
          <div class="log-container" v-if="logContent !== null">
            <pre class="log-content">{{ logContent || '暂无日志' }}</pre>
          </div>
        </div>
      </el-tab-pane>

      <!-- 日志分析 -->
      <el-tab-pane :label="$t('website.logAnalysis')" name="logAnalysis">
        <div class="log-analysis-section">
          <div class="analysis-toolbar">
            <el-radio-group v-model="analysisDays" size="small" @change="loadLogAnalysis">
              <el-radio-button :value="1">{{ $t('website.today') }}</el-radio-button>
              <el-radio-button :value="7">{{ $t('website.last7days') }}</el-radio-button>
              <el-radio-button :value="30">{{ $t('website.last30days') }}</el-radio-button>
            </el-radio-group>
            <el-button size="small" @click="() => loadLogAnalysis(true)" :loading="analysisLoading">{{ $t('commons.refresh') }}</el-button>
            <IPLocationDatabase @updated="loadLogAnalysis(true)" />
          </div>
          <LogAnalysisMetaBanner :meta="logAnalysisData?.meta" :view="analysisView" :error="analysisError" />

          <!-- 概览卡片 -->
          <div v-if="logAnalysisData" class="analysis-overview">
            <el-row :gutter="16">
              <el-col :span="6">
                <el-card shadow="never" class="stat-card">
                  <div class="stat-value">{{ formatNumber(logAnalysisData.totalRequests) }}</div>
                  <div class="stat-label">{{ $t('website.totalRequests') }}</div>
                </el-card>
              </el-col>
              <el-col :span="6">
                <el-card shadow="never" class="stat-card">
                  <div class="stat-value">{{ formatNumber(logAnalysisData.uniqueIPs) }}</div>
                  <div class="stat-label">{{ $t('website.uniqueVisitors') }}</div>
                </el-card>
              </el-col>
              <el-col :span="6">
                <el-card shadow="never" class="stat-card">
                  <div class="stat-value">{{ formatBytes(logAnalysisData.totalBytes) }}</div>
                  <div class="stat-label">{{ $t('website.totalTraffic') }}</div>
                </el-card>
              </el-col>
              <el-col :span="6">
                <el-card shadow="never" class="stat-card" :class="{ 'error-card': logAnalysisData.errorRate > 5 }">
                  <div class="stat-value">{{ logAnalysisData.errorRate.toFixed(1) }}%</div>
                  <div class="stat-label">{{ $t('website.errorRate') }}</div>
                </el-card>
              </el-col>
            </el-row>
          </div>

          <!-- 图表 -->
          <div v-if="logAnalysisData" class="analysis-charts">
            <el-row :gutter="16">
              <el-col :span="16">
                <el-card shadow="never">
                  <template #header>{{ $t('website.requestTrend') }}</template>
                  <div ref="trendChartRef" class="chart-container" />
                </el-card>
              </el-col>
              <el-col :span="8">
                <el-card shadow="never">
                  <template #header>{{ $t('website.statusCodeDist') }}</template>
                  <div ref="statusChartRef" class="chart-container" />
                </el-card>
              </el-col>
            </el-row>
          </div>

          <SiteLogInsights v-if="logAnalysisData" :analysis="logAnalysisData" :site-id="siteId" :days="analysisDays" />

          <el-empty v-if="logAnalysisData && logAnalysisData.totalRequests === 0" :description="$t('website.noLogData')" />
        </div>
      </el-tab-pane>

      <el-tab-pane label="诊断" name="diagnostics">
        <div class="diagnostics-section">
          <div class="diagnostics-actions">
            <el-button size="small" type="primary" @click="loadDiagnostics" :loading="diagnosticsLoading">运行诊断</el-button>
            <el-button size="small" @click="handleDetectLogPaths">探测日志路径</el-button>
          </div>
          <el-alert v-for="item in logAlerts" :key="item.type + item.message" :type="item.level === 'danger' ? 'error' : 'warning'" :title="item.message" :description="`数量：${item.count}`" show-icon :closable="false" class="diag-alert" />
          <el-descriptions v-if="healthData" :column="2" border size="small" class="diag-block">
            <el-descriptions-item v-for="check in healthData.checks" :key="check.url" :label="check.url">
              <el-tag :type="check.ok ? 'success' : 'danger'" size="small">{{ check.ok ? check.statusCode : (check.error || '失败') }}</el-tag>
              <span class="ml-8">{{ check.latencyMs }}ms</span>
            </el-descriptions-item>
            <el-descriptions-item label="证书剩余天数">{{ healthData.certError || `${healthData.certDaysLeft} 天` }}</el-descriptions-item>
          </el-descriptions>
          <el-card v-if="inspectData" shadow="never" class="diag-block">
            <template #header>目录检查</template>
            <el-tag :type="inspectData.siteDirExists ? 'success' : 'danger'" size="small">目录{{ inspectData.siteDirExists ? '存在' : '异常' }}</el-tag>
            <el-tag :type="inspectData.readable ? 'success' : 'warning'" size="small" class="ml-8">可读{{ inspectData.readable ? '正常' : '异常' }}</el-tag>
            <div v-if="inspectData.indexFiles?.length" class="diag-line">首页文件：{{ inspectData.indexFiles.join(', ') }}</div>
            <el-alert v-for="issue in inspectData.issues || []" :key="issue" type="warning" :title="issue" show-icon :closable="false" class="diag-alert" />
          </el-card>
        </div>
      </el-tab-pane>

      <!-- 性能优化 -->
      <el-tab-pane :label="$t('website.performanceSetting')" name="performance">
        <el-form :model="detail" label-width="140px" class="config-form">
          <el-form-item :label="$t('website.gzipEnable')">
            <el-switch v-model="detail.gzipEnable" />
            <div class="form-tip">{{ $t('website.gzipEnableHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('website.securityHeaders')">
            <el-switch v-model="detail.securityHeaders" />
            <div class="form-tip">{{ $t('website.securityHeadersHint') }}</div>
          </el-form-item>
          <el-form-item :label="$t('website.staticCacheEnable')">
            <el-switch v-model="detail.staticCacheEnable" />
            <div class="form-tip">{{ $t('website.staticCacheEnableHint') }}</div>
          </el-form-item>
          <el-alert v-if="detail.type === 'reverse_proxy'" type="info" :closable="false" show-icon style="margin: 0 0 16px">
            <template #title>
              <span style="font-size:12px">{{ $t('website.proxyOptHint') }}</span>
            </template>
          </el-alert>
          <el-form-item>
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </el-form-item>
        </el-form>
      </el-tab-pane>

      <!-- 自定义配置 -->
      <el-tab-pane :label="$t('website.customSetting')" name="custom">
        <el-form :model="detail" label-width="0" class="config-form" style="max-width: 900px">
          <el-alert type="info" :closable="false" show-icon style="margin-bottom: 12px">
            <template #title>
              <span style="font-size:12px">{{ $t('website.customNginxHint') }}</span>
            </template>
          </el-alert>
          <el-input v-model="detail.customNginx" type="textarea" :rows="16" class="code-textarea" :placeholder="customNginxPlaceholder" />
          <div style="margin-top: 12px">
            <el-button type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
          </div>
        </el-form>
      </el-tab-pane>

      <!-- 配置预览 (托管模式) -->
      <el-tab-pane :label="$t('website.configPreview')" name="preview">
        <div class="config-preview" v-loading="previewLoading">
          <div class="source-editor-toolbar">
            <div class="source-file-meta">
              <span class="source-file-label">{{ nginxPreview?.path }}</span>
              <span class="source-file-note">{{ $t(nginxPreview?.generated ? 'website.configPreviewGenerated' : 'website.configPreviewReadOnly') }}</span>
            </div>
            <el-button size="small" :loading="previewLoading" @click="loadNginxPreview">{{ $t('commons.refresh') }}</el-button>
          </div>
          <pre v-if="nginxPreview" class="preview-content">{{ nginxPreview.content }}</pre>
        </div>
      </el-tab-pane>
    </el-tabs>

    <!-- 源码编辑模式 -->
    <div v-if="configMode === 'source'" class="source-editor-section">
      <el-tabs v-model="sourceActiveTab" class="source-tabs">
        <el-tab-pane :label="$t('website.sourceOverview')" name="overview">
          <el-form :model="detail" label-width="120px" class="config-form">
            <el-form-item :label="$t('website.domain')">
              <el-input v-model="detail.primaryDomain" :disabled="isExternalSite" />
            </el-form-item>
            <el-form-item :label="$t('website.otherDomains')">
              <DomainListInput v-model="detail.domains" :disabled="isExternalSite" />
            </el-form-item>
            <el-form-item :label="$t('website.siteDir')">
              <div style="display:flex; gap:8px; width:100%;">
                <el-input v-model="detail.siteDir" :disabled="isExternalSite" style="flex:1" />
                <el-button v-if="!isExternalSite" :icon="FolderOpened" @click="openConfigDirBrowser" title="浏览目录" />
                <el-button type="primary" plain @click="openSourceDir">{{ $t('website.openSourceDir') }}</el-button>
              </div>
            </el-form-item>
            <el-form-item :label="$t('website.accessLogPath')">
              <el-input v-model="detail.accessLogPath" :disabled="isExternalSite" placeholder="/var/log/nginx/example.com.access.log" />
            </el-form-item>
            <el-form-item :label="$t('website.errorLogPath')">
              <el-input v-model="detail.errorLogPath" :disabled="isExternalSite" placeholder="/var/log/nginx/example.com.error.log" />
            </el-form-item>
            <el-form-item :label="$t('commons.description')">
              <el-input v-model="detail.remark" :disabled="isExternalSite" type="textarea" :rows="2" />
            </el-form-item>
            <el-form-item>
              <el-button v-if="!isExternalSite" type="primary" @click="handleSave" :loading="saving">{{ $t('commons.save') }}</el-button>
              <el-button v-else type="primary" plain :loading="refreshingExternal" @click="handleRefreshExternal">{{ $t('website.refreshExternalConfig') }}</el-button>
              <el-button @click="loadDiagnostics" :loading="diagnosticsLoading">运行诊断</el-button>
              <el-button @click="handleDetectLogPaths">探测日志路径</el-button>
            </el-form-item>
          </el-form>
          <div class="diagnostics-section">
            <el-alert v-for="item in logAlerts" :key="item.type + item.message" :type="item.level === 'danger' ? 'error' : 'warning'" :title="item.message" :description="`数量：${item.count}`" show-icon :closable="false" class="diag-alert" />
            <el-card v-if="inspectData" shadow="never" class="diag-block">
              <template #header>目录检查</template>
              <el-tag :type="inspectData.siteDirExists ? 'success' : 'danger'" size="small">目录{{ inspectData.siteDirExists ? '存在' : '异常' }}</el-tag>
              <el-tag :type="inspectData.readable ? 'success' : 'warning'" size="small" class="ml-8">可读{{ inspectData.readable ? '正常' : '异常' }}</el-tag>
              <div v-if="inspectData.indexFiles?.length" class="diag-line">首页文件：{{ inspectData.indexFiles.join(', ') }}</div>
              <el-alert v-for="issue in inspectData.issues || []" :key="issue" type="warning" :title="issue" show-icon :closable="false" class="diag-alert" />
            </el-card>
          </div>
        </el-tab-pane>
        <el-tab-pane :label="$t('website.nginxConfig')" name="nginx">
      <div class="source-editor-toolbar">
        <div class="source-file-meta">
          <span class="source-file-label">{{ sourceConfPath || `${detail.alias}.conf` }}</span>
          <span v-if="isExternalSite" class="source-file-note">编辑会直接修改原始配置文件</span>
        </div>
        <div class="source-actions">
          <el-button size="small" @click="loadSourceConf">{{ $t('commons.refresh') }}</el-button>
          <el-button size="small" type="primary" @click="handleSaveSource" :loading="sourceSaving">{{ $t('commons.save') }}</el-button>
        </div>
      </div>
      <div ref="monacoContainerRef" class="source-editor-container" />
        </el-tab-pane>
        <el-tab-pane :label="$t('website.logSetting')" name="log">
          <div class="log-viewer-section">
            <div class="log-toolbar">
              <el-radio-group v-model="logType" size="small">
                <el-radio-button value="access">{{ $t('website.accessLog') }}</el-radio-button>
                <el-radio-button value="error">{{ $t('website.errorLog') }}</el-radio-button>
              </el-radio-group>
              <el-button size="small" @click="loadLog">{{ $t('website.viewLog') }}</el-button>
            </div>
            <div class="log-container" v-if="logContent !== null">
              <pre class="log-content">{{ logContent || '暂无日志' }}</pre>
            </div>
          </div>
        </el-tab-pane>
        <el-tab-pane :label="$t('website.logAnalysis')" name="logAnalysis">
          <div class="analysis-toolbar">
            <el-radio-group v-model="analysisDays" size="small" @change="loadLogAnalysis">
              <el-radio-button :value="1">{{ $t('website.today') }}</el-radio-button>
              <el-radio-button :value="7">{{ $t('website.last7days') }}</el-radio-button>
              <el-radio-button :value="30">{{ $t('website.last30days') }}</el-radio-button>
            </el-radio-group>
            <el-button size="small" @click="() => loadLogAnalysis(true)" :loading="analysisLoading">{{ $t('commons.refresh') }}</el-button>
            <IPLocationDatabase @updated="loadLogAnalysis(true)" />
          </div>
          <LogAnalysisMetaBanner :meta="logAnalysisData?.meta" :view="analysisView" :error="analysisError" />
          <div v-if="logAnalysisData" class="analysis-overview">
            <el-row :gutter="16">
              <el-col :span="6"><el-card shadow="never" class="stat-card"><div class="stat-value">{{ formatNumber(logAnalysisData.totalRequests) }}</div><div class="stat-label">{{ $t('website.totalRequests') }}</div></el-card></el-col>
              <el-col :span="6"><el-card shadow="never" class="stat-card"><div class="stat-value">{{ formatNumber(logAnalysisData.uniqueIPs) }}</div><div class="stat-label">{{ $t('website.uniqueVisitors') }}</div></el-card></el-col>
              <el-col :span="6"><el-card shadow="never" class="stat-card"><div class="stat-value">{{ formatBytes(logAnalysisData.totalBytes) }}</div><div class="stat-label">{{ $t('website.totalTraffic') }}</div></el-card></el-col>
              <el-col :span="6"><el-card shadow="never" class="stat-card"><div class="stat-value">{{ logAnalysisData.errorRate.toFixed(1) }}%</div><div class="stat-label">{{ $t('website.errorRate') }}</div></el-card></el-col>
            </el-row>
          </div>
          <SiteLogInsights v-if="logAnalysisData" :analysis="logAnalysisData" :site-id="siteId" :days="analysisDays" />
          <el-empty v-if="logAnalysisData && logAnalysisData.totalRequests === 0" :description="$t('website.noLogData')" />
        </el-tab-pane>
      </el-tabs>
    </div>

    <!-- 目录浏览器 Dialog -->
    <el-dialog v-model="dirBrowserVisible" title="选择目录" width="520px" destroy-on-close>
      <div class="dir-browser">
        <div class="dir-browser-bar">
          <el-input v-model="dirBrowserPath" size="small" style="flex:1" placeholder="输入路径" @keyup.enter="loadDirList" />
          <el-button size="small" :icon="RefreshRight" title="刷新" @click="loadDirList" />
          <el-button size="small" :icon="ArrowUp" title="上级目录" @click="goParentDir" />
        </div>
        <div class="dir-browser-list" v-loading="dirLoading">
          <div
            v-for="item in dirList"
            :key="item.path"
            class="dir-item"
            :class="{ 'dir-item--selected': dirBrowserPath === item.path }"
            @click="selectDir(item.path)"
            @dblclick="enterDir(item.path)"
          >
            <el-icon class="dir-folder-icon"><Folder /></el-icon>
            <span>{{ item.name }}</span>
          </div>
          <div v-if="dirList.length === 0 && !dirLoading" class="dir-empty">无子目录（双击目录进入，单击选中）</div>
        </div>
        <div class="dir-browser-current">当前选择：<code>{{ dirBrowserPath }}</code></div>
      </div>
      <template #footer>
        <el-button @click="dirBrowserVisible = false">取消</el-button>
        <el-button type="primary" @click="confirmDirSelect">选择此目录</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onBeforeUnmount, nextTick, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { ElMessage, ElMessageBox } from 'element-plus'
import { ArrowLeft, Delete, Plus, FolderOpened, RefreshRight, ArrowUp, Folder } from '@element-plus/icons-vue'
import { useGlobalStore } from '@/store/modules/global'
import {
  getWebsiteDetail, updateWebsite, enableWebsite, disableWebsite, getWebsiteLog,
  getSiteConfContent, saveSiteConfContent, switchConfigMode, analyzeNginxLog,
  checkWebsiteHealth, inspectWebsite, detectWebsiteLogPaths, getWebsiteLogAlerts,
  refreshExternalNginxSite, checkWebsiteCertificateHealth,
} from '@/api/modules/website'
import type { NginxLogAnalysisMeta } from '@/api/modules/website'
import IPLocationDatabase from '@/components/IPLocationDatabase.vue'
import LogAnalysisMetaBanner from '@/views/website/nginx/LogAnalysisMetaBanner.vue'
import SiteLogInsights from '@/views/website/nginx/SiteLogInsights.vue'
import { analysisViewState, abortAnalysisRequest, beginAnalysisRequest, createAnalysisRequestState, isCurrentAnalysisRequest } from '@/views/website/nginx/log-analysis-request'
import { listFiles } from '@/api/modules/file'
import { searchCertificate } from '@/api/modules/ssl'
import type { Certificate, CertificateHealthSnapshot, WebsiteCertificateHealth } from '@/api/interface'
import DomainListInput from '@/components/website/DomainListInput.vue'
import type * as Monaco from 'monaco-editor'
import * as echarts from 'echarts/core'
import { BarChart, PieChart, LineChart } from 'echarts/charts'
import { TitleComponent, TooltipComponent, LegendComponent, GridComponent } from 'echarts/components'
import { CanvasRenderer } from 'echarts/renderers'
import { applyMonacoWorkspaceTheme, chartTokens, onAppearanceChange } from '@/theme'
import { useAppearanceStore } from '@/store/modules/appearance'

echarts.use([BarChart, PieChart, LineChart, TitleComponent, TooltipComponent, LegendComponent, GridComponent, CanvasRenderer])

interface WebsiteDetail {
  id: number
  primaryDomain: string
  domains: string
  type: string
  status: string
  sslEnable: boolean
  remark: string
  siteDir: string
  indexFile: string
  httpPort: number
  httpsPort: number
  defaultServer: boolean
  webSocket: boolean
  certificateID: number
  skipCertAdapt: boolean
  httpConfig: string
  http2Enable: boolean
  hsts: boolean
  sslProtocols: string
  rewrite: string
  redirects: string
  limitRate: string
  limitConn: number
  basicAuth: boolean
  basicUser: string
  basicPassword: string
  basicPasswordSet: boolean
  antiLeech: boolean
  leechReferers: string
  accessLog: boolean
  logRetentionDays: number
  errorLog: boolean
  accessLogPath: string
  errorLogPath: string
  gzipEnable: boolean
  securityHeaders: boolean
  staticCacheEnable: boolean
  upstream: string
  customNginx: string
  proxyPass: string
  nginxConfig: string
  alias: string
  configMode: string
  nginxConfPath: string
  configActive: boolean
  configIssues: string[]
  configuredCertificate?: CertificateHealthSnapshot
}

interface RedirectItem {
  source: string
  target: string
  type: number
}

interface TimeStat {
  time: string
  requests: number
  bytes: number
}

interface LogAnalysisData {
  totalRequests: number
  uniqueIPs: number
  totalBytes: number
  errorRate: number
  hourlyStats: TimeStat[]
  dailyStats: TimeStat[]
  statusCodes: Record<string, number>
  topUrls: { name: string; count: number }[]
  topIps: { name: string; count: number }[]
  meta?: NginxLogAnalysisMeta
}

interface WebsiteHealthData {
  checks: { url: string; ok: boolean; statusCode: number; latencyMs: number; error: string }[]
  certDaysLeft: number
  certError: string
}

interface WebsiteInspectData {
  siteDirExists: boolean
  readable: boolean
  indexFiles: string[]
  issues: string[]
}

interface WebsiteLogAlert {
  level: string
  type: string
  message: string
  count: number
}

const route = useRoute()
const router = useRouter()
const { t } = useI18n()
const globalStore = useGlobalStore()
const appearanceStore = useAppearanceStore()

const loading = ref(false)
const saving = ref(false)
const activeTab = ref('basic')
const objectGroups = [
  { id: 'basic', titleKey: 'website.groupBasic', sections: [{ id: 'basic', titleKey: 'website.basicSetting' }] },
  {
    id: 'access',
    titleKey: 'website.groupAccess',
    sections: [
      { id: 'proxy', titleKey: 'website.proxySetting' },
      { id: 'rewrite', titleKey: 'website.rewriteSetting' },
      { id: 'redirect', titleKey: 'website.redirectSetting' },
    ],
  },
  { id: 'https', titleKey: 'website.groupHttps', sections: [{ id: 'https', titleKey: 'website.httpsSetting' }] },
  {
    id: 'security',
    titleKey: 'website.groupSecurity',
    sections: [
      { id: 'security', titleKey: 'website.securitySetting' },
      { id: 'traffic', titleKey: 'website.trafficSetting' },
      { id: 'performance', titleKey: 'website.performanceSetting' },
    ],
  },
  {
    id: 'logs',
    titleKey: 'website.groupLogs',
    sections: [
      { id: 'log', titleKey: 'website.logSetting' },
      { id: 'logAnalysis', titleKey: 'website.logAnalysis' },
      { id: 'diagnostics', titleKey: 'website.diagnostics' },
    ],
  },
  {
    id: 'advanced',
    titleKey: 'website.groupAdvanced',
    sections: [
      { id: 'custom', titleKey: 'website.customSetting' },
      { id: 'preview', titleKey: 'website.configPreview' },
    ],
  },
]
const activeGroup = computed(() => objectGroups.find((group) => group.sections.some((item) => item.id === activeTab.value))?.id || 'basic')
const activeGroupMeta = computed(() => objectGroups.find((group) => group.id === activeGroup.value) || objectGroups[0])
const selectObjectGroup = (id: string) => {
  const group = objectGroups.find((item) => item.id === id)
  if (group) activeTab.value = group.sections[0].id
}
const detail = ref<Partial<WebsiteDetail>>({})
const certList = ref<Certificate[]>([])
const redirects = ref<RedirectItem[]>([])

// Config mode
const configMode = ref<'managed' | 'source'>('managed')
const sourceActiveTab = ref('overview')
const sourceSaving = ref(false)
const sourceConfPath = ref('')
const nginxPreview = ref<Awaited<ReturnType<typeof getSiteConfContent>>['data']>()
const previewLoading = ref(false)

const loadNginxPreview = async () => {
  if (previewLoading.value) return
  previewLoading.value = true
  try {
    const res = await getSiteConfContent(siteId)
    nginxPreview.value = res.data
  } catch {
    nginxPreview.value = undefined
  } finally {
    previewLoading.value = false
  }
}
const sourceConfHash = ref('')
const refreshingExternal = ref(false)
const certificateChecking = ref(false)
const certificateHealth = ref<WebsiteCertificateHealth | null>(null)
const monacoContainerRef = ref<HTMLElement>()
let monacoEditor: Monaco.editor.IStandaloneCodeEditor | null = null
let monacoLoader: Promise<typeof Monaco> | null = null

const loadMonaco = async () => {
  if (!monacoLoader) monacoLoader = import('monaco-editor')
  return monacoLoader
}

watch(
  () => [
    appearanceStore.resolved.editorTheme,
    appearanceStore.resolved.terminalTheme,
    appearanceStore.resolved.termBgOpacity,
  ],
  async () => {
    if (!monacoEditor) return
    const monaco = await loadMonaco()
    applyMonacoWorkspaceTheme(
      monaco,
      appearanceStore.resolved.editorTheme,
      appearanceStore.resolved.terminalTheme,
      appearanceStore.resolved.termBgOpacity,
      appearanceStore.resolved.colors.bgSurface,
    )
  },
)

// 日志
const logType = ref('access')
const logContent = ref<string | null>(null)

// 日志分析
const analysisDays = ref(1)
const analysisLoading = ref(false)
const analysisError = ref<string | null>(null)
const logAnalysisData = ref<LogAnalysisData | null>(null)
const analysisReq = createAnalysisRequestState()
const analysisView = computed(() => analysisViewState({
  hasData: Boolean(logAnalysisData.value),
  loading: analysisLoading.value,
  error: analysisError.value,
}))
const trendChartRef = ref<HTMLElement>()
const statusChartRef = ref<HTMLElement>()
let trendChart: echarts.ECharts | null = null
let statusChart: echarts.ECharts | null = null

const diagnosticsLoading = ref(false)
const healthData = ref<WebsiteHealthData | null>(null)
const inspectData = ref<WebsiteInspectData | null>(null)
const logAlerts = ref<WebsiteLogAlert[]>([])

const siteId = Number(route.params.id)
const isExternalSite = computed(() => Boolean(detail.value.nginxConfPath))

const rewritePresets = [
  { name: 'Vue/React SPA', content: 'location / {\n    try_files $uri $uri/ /index.html;\n}' },
  { name: 'WordPress', content: 'location / {\n    try_files $uri $uri/ /index.php?$args;\n}' },
  { name: 'Laravel', content: 'location / {\n    try_files $uri $uri/ /index.php?$query_string;\n}' },
]

const customNginxPlaceholder = `# 自定义 location 块示例：
location /api/ {
    proxy_pass http://127.0.0.1:3000;
    proxy_set_header Host $host;
}

# 自定义 header 示例：
add_header X-Custom-Header "value" always;

# 覆盖面板默认的安全头：
add_header X-Frame-Options "DENY" always;

# 如需自定义 SSL 指令（如 ssl_ciphers），
# 面板会自动跳过已存在的指令，避免冲突`

// --- 目录浏览器 ---
const dirBrowserVisible = ref(false)
const dirBrowserPath = ref('/var/www')
const dirList = ref<{ name: string; path: string }[]>([])
const dirLoading = ref(false)

const loadDirList = async () => {
  dirLoading.value = true
  try {
    const res = await listFiles({ path: dirBrowserPath.value, showHidden: false })
    const items = res.data?.items || []
    dirList.value = items
      .filter((f: any) => f.isDir)
      .map((f: any) => ({ name: f.name, path: f.path }))
  } catch {
    dirList.value = []
  } finally {
    dirLoading.value = false
  }
}

const openConfigDirBrowser = () => {
  dirBrowserPath.value = detail.value.siteDir || '/var/www'
  dirBrowserVisible.value = true
  loadDirList()
}

const enterDir = (path: string) => {
  dirBrowserPath.value = path
  loadDirList()
}

const goParentDir = () => {
  const parts = dirBrowserPath.value.split('/').filter(Boolean)
  parts.pop()
  dirBrowserPath.value = '/' + parts.join('/')
  loadDirList()
}

const selectDir = (path: string) => {
  dirBrowserPath.value = path
}

const confirmDirSelect = () => {
  if (detail.value) {
    detail.value.siteDir = dirBrowserPath.value
  }
  dirBrowserVisible.value = false
}
// --- /目录浏览器 ---

const loadDetail = async () => {
  loading.value = true
  try {
    const res = await getWebsiteDetail(siteId)
    detail.value = res.data || {}
    try {
      redirects.value = detail.value.redirects ? JSON.parse(detail.value.redirects) : []
    } catch { redirects.value = [] }
  } catch {
    router.push('/website/websites')
  } finally {
    loading.value = false
  }
}

const openSourceDir = () => {
  if (!detail.value.siteDir) {
    ElMessage.warning('请先填写网站目录')
    return
  }
  router.push({ path: '/host/files', query: { path: detail.value.siteDir } })
}

const openSiteTerminal = () => {
  if (!detail.value.siteDir) {
    ElMessage.warning('请先填写网站目录')
    return
  }
  globalStore.openFloatTerminal(detail.value.siteDir)
}

const goToCerts = () => {
  router.push('/website/ssl')
}

const loadCerts = async () => {
  try {
    const res = await searchCertificate({ page: 1, pageSize: 100 })
    certList.value = res.data?.items || []
  } catch { certList.value = [] }
}

const handleSave = async () => {
  saving.value = true
  try {
    await updateWebsite({ ...detail.value })
    ElMessage.success(t('commons.success'))
    loadDetail()
  } catch {}
  finally { saving.value = false }
}

const handleSaveRedirects = async () => {
  detail.value.redirects = JSON.stringify(redirects.value)
  await handleSave()
}

const handleEnable = async () => {
  try {
    await ElMessageBox.confirm(t('website.enableConfirm'), t('commons.tip'))
    await enableWebsite(siteId)
    ElMessage.success(t('commons.success'))
    loadDetail()
  } catch {}
}

const handleDisable = async () => {
  try {
    await ElMessageBox.confirm(t('website.disableConfirm'), t('commons.tip'), { type: 'warning' })
    await disableWebsite(siteId)
    ElMessage.success(t('commons.success'))
    loadDetail()
  } catch {}
}

const addRedirect = () => {
  redirects.value.push({ source: '', target: '', type: 301 })
}

const loadLog = async () => {
  try {
    const res = await getWebsiteLog({ id: siteId, type: logType.value, tail: 200 })
    logContent.value = res.data || '暂无日志'
  } catch { logContent.value = '获取日志失败' }
}

// --- 日志分析 ---

const loadLogAnalysis = async (refresh = false) => {
  const { seq, signal } = beginAnalysisRequest(analysisReq)
  analysisLoading.value = true
  if (!logAnalysisData.value) analysisError.value = null
  try {
    const res = await analyzeNginxLog(siteId, analysisDays.value, Boolean(refresh), signal)
    if (!isCurrentAnalysisRequest(analysisReq, seq)) return
    logAnalysisData.value = res.data
    analysisError.value = null
    await nextTick()
    renderTrendChart()
    renderStatusChart()
  } catch (err: any) {
    if (!isCurrentAnalysisRequest(analysisReq, seq)) return
    if (err?.code === 'ERR_CANCELED' || err?.name === 'CanceledError' || err?.name === 'AbortError') return
    analysisError.value = err?.message || t('website.logAnalyzeFailed')
  } finally {
    if (isCurrentAnalysisRequest(analysisReq, seq)) analysisLoading.value = false
  }
}

const loadDiagnostics = async () => {
  diagnosticsLoading.value = true
  try {
    const [health, inspect, alerts] = await Promise.all([
      checkWebsiteHealth(siteId),
      inspectWebsite(siteId),
      getWebsiteLogAlerts(siteId, '24h'),
    ])
    healthData.value = health.data || null
    inspectData.value = inspect.data || null
    logAlerts.value = alerts.data || []
  } catch {}
  finally { diagnosticsLoading.value = false }
}

const handleDetectLogPaths = async () => {
  try {
    const res = await detectWebsiteLogPaths(siteId)
    const access = res.data?.access || []
    const error = res.data?.error || []
    if (access[0]) detail.value.accessLogPath = access[0]
    if (error[0]) detail.value.errorLogPath = error[0]
    if (!access.length && !error.length) {
      ElMessage.info('未探测到匹配日志文件')
      return
    }
    ElMessage.success('已填入探测到的日志路径，请保存')
  } catch {}
}

const renderTrendChart = () => {
  if (!trendChartRef.value || !logAnalysisData.value) return
  if (trendChart) trendChart.dispose()
  trendChart = echarts.init(trendChartRef.value)

  const data = analysisDays.value <= 1 ? logAnalysisData.value.hourlyStats : logAnalysisData.value.dailyStats
  if (!data || !data.length) { trendChart.clear(); return }

  const tokens = chartTokens()
  trendChart.setOption({
    tooltip: { trigger: 'axis', backgroundColor: tokens.tooltipBg, borderColor: 'transparent', textStyle: { color: tokens.tooltipText } },
    grid: { left: '3%', right: '4%', bottom: '3%', containLabel: true },
    xAxis: {
      type: 'category',
      data: data.map((p: TimeStat) => analysisDays.value <= 1 ? p.time.slice(11) : p.time.slice(5)),
      axisLabel: { fontSize: 11, color: tokens.muted },
    },
    yAxis: [
      { type: 'value', name: '请求数', axisLabel: { fontSize: 11, color: tokens.muted }, splitLine: { lineStyle: { color: tokens.borderLight } } },
      { type: 'value', name: '流量', axisLabel: { fontSize: 11, color: tokens.muted, formatter: (v: number) => formatBytes(v) } },
    ],
    series: [
      { name: '请求数', type: 'bar', data: data.map((p: TimeStat) => p.requests), itemStyle: { color: tokens.accent } },
      { name: '流量', type: 'line', yAxisIndex: 1, data: data.map((p: TimeStat) => p.bytes), itemStyle: { color: tokens.success }, smooth: true },
    ],
  })
}

const renderStatusChart = () => {
  if (!statusChartRef.value || !logAnalysisData.value) return
  if (statusChart) statusChart.dispose()
  statusChart = echarts.init(statusChartRef.value)

  const codes = logAnalysisData.value.statusCodes || {}
  const tokens = chartTokens()
  const colorMap = tokens.status
  const data = Object.entries(codes).map(([name, value]) => ({
    name,
    value,
    itemStyle: { color: colorMap[name] || colorMap[`${name.charAt(0)}xx`] || tokens.muted },
  }))

  if (!data.length) { statusChart.clear(); return }

  statusChart.setOption({
    tooltip: { trigger: 'item', formatter: '{b}: {c} ({d}%)' },
    series: [{
      type: 'pie',
      radius: ['40%', '70%'],
      data,
      label: { formatter: '{b}\n{d}%', fontSize: 12 },
    }],
  })
}

const formatNumber = (n: number) => {
  if (!n) return '0'
  if (n >= 1000000) return (n / 1000000).toFixed(1) + 'M'
  if (n >= 1000) return (n / 1000).toFixed(1) + 'K'
  return n.toString()
}

const formatBytes = (bytes: number) => {
  if (!bytes) return '0 B'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let i = 0
  let val = bytes
  while (val >= 1024 && i < units.length - 1) { val /= 1024; i++ }
  return val.toFixed(i === 0 ? 0 : 1) + ' ' + units[i]
}

// --- 源码模式 ---

const initMonacoEditor = async (content: string) => {
  if (monacoEditor) {
    monacoEditor.setValue(content)
    return
  }
  if (!monacoContainerRef.value) return
  const monaco = await loadMonaco()
  applyMonacoWorkspaceTheme(
    monaco,
    appearanceStore.resolved.editorTheme,
    appearanceStore.resolved.terminalTheme,
    appearanceStore.resolved.termBgOpacity,
    appearanceStore.resolved.colors.bgSurface,
  )
  monacoEditor = monaco.editor.create(monacoContainerRef.value, {
    value: content,
    language: 'plaintext',
    theme: 'xp-follow-term',
    fontSize: 13,
    fontFamily: "'JetBrains Mono', 'Fira Code', 'Consolas', monospace",
    minimap: { enabled: false },
    scrollBeyondLastLine: false,
    lineNumbers: 'on',
    automaticLayout: true,
    tabSize: 4,
    wordWrap: 'on',
  })
}

const disposeMonacoEditor = () => {
  if (monacoEditor) {
    monacoEditor.dispose()
    monacoEditor = null
  }
}

const loadSourceConf = async () => {
  try {
    const res = await getSiteConfContent(siteId)
    const source = res.data
    sourceConfPath.value = source.path
    sourceConfHash.value = source.hash
    await nextTick()
    await initMonacoEditor(source.content)
  } catch { ElMessage.error('加载配置失败') }
}

const handleSaveSource = async () => {
  if (!monacoEditor) return
  const content = monacoEditor.getValue()
  if (!content.trim()) { ElMessage.warning('配置内容不能为空'); return }
  sourceSaving.value = true
  try {
    await saveSiteConfContent(siteId, content, sourceConfHash.value)
    ElMessage.success(t('commons.success'))
    await loadSourceConf()
    await loadDetail()
  } catch (error) {
    if (error instanceof Error && error.message.includes('变化')) {
      try {
        await ElMessageBox.confirm(t('website.sourceConflictMessage'), t('website.sourceConflictTitle'), {
          confirmButtonText: t('website.reloadSource'),
          cancelButtonText: t('commons.cancel'),
          type: 'warning',
        })
        await loadSourceConf()
      } catch { /* keep current editor content */ }
    }
  }
  finally { sourceSaving.value = false }
}

const handleRefreshExternal = async () => {
  refreshingExternal.value = true
  try {
    await refreshExternalNginxSite(siteId)
    await loadDetail()
    await loadSourceConf()
    ElMessage.success(t('website.externalConfigRefreshed'))
  } finally { refreshingExternal.value = false }
}

const certificateTagType = (status: string): 'success' | 'warning' | 'info' | 'danger' => {
  if (status === 'valid') return 'success'
  if (status === 'expiring' || status === 'unavailable' || status === 'not_checked') return 'warning'
  if (status === 'not_configured') return 'info'
  return 'danger'
}

const certificateStatusLabel = (status: string) => {
  const labels: Record<string, string> = {
    valid: '有效', expiring: '即将过期', expired: '已过期', not_yet_valid: '尚未生效',
    domain_mismatch: '域名不匹配', key_mismatch: '私钥不匹配', unreadable: '无法读取',
    unavailable: '不可用', untrusted: '证书链不受信任', not_checked: '未检测', not_configured: '未配置',
  }
  return labels[status] || status
}

const handleCertificateHealth = async () => {
  certificateChecking.value = true
  try {
    const res = await checkWebsiteCertificateHealth(siteId)
    certificateHealth.value = res.data
  } finally { certificateChecking.value = false }
}

const formatCheckedAt = (value: string) => value ? new Date(value).toLocaleString() : ''

const handleModeSwitch = async (val: string | number | boolean) => {
  const mode = val as string
  if (mode === 'source') {
    try {
      await switchConfigMode(siteId, 'source')
      await nextTick()
      loadSourceConf()
    } catch {
      configMode.value = 'managed'
    }
  } else {
    try {
      await ElMessageBox.confirm(t('website.switchToManagedConfirm'), t('commons.tip'), { type: 'warning' })
      await switchConfigMode(siteId, 'managed')
      disposeMonacoEditor()
      loadDetail()
    } catch {
      configMode.value = 'source'
    }
  }
}

watch(configMode, (val) => {
  if (val !== 'source') {
    disposeMonacoEditor()
  }
})

watch(sourceActiveTab, (val) => {
  if (val === 'nginx') {
    nextTick(() => loadSourceConf())
  }
  if (val === 'logAnalysis' && !logAnalysisData.value) {
    loadLogAnalysis()
  }
})

watch(activeTab, (val) => {
  if (val === 'preview') {
    void loadNginxPreview()
  }
  if (val === 'logAnalysis' && !logAnalysisData.value) {
    loadLogAnalysis()
  }
  if (val === 'diagnostics' && !healthData.value && !inspectData.value) {
    loadDiagnostics()
  }
})

let stopAppearance: (() => void) | undefined
onMounted(() => {
  loadDetail().then(() => {
    configMode.value = detail.value.configMode === 'source' ? 'source' : 'managed'
    if (configMode.value === 'source') {
      nextTick(() => loadSourceConf())
    }
  })
  loadCerts()
  stopAppearance = onAppearanceChange(() => {
    if (logAnalysisData.value) {
      renderTrendChart()
      renderStatusChart()
    }
  })
})

onBeforeUnmount(() => {
  abortAnalysisRequest(analysisReq)
  disposeMonacoEditor()
  if (trendChart) { trendChart.dispose(); trendChart = null }
  if (statusChart) { statusChart.dispose(); statusChart = null }
  stopAppearance?.()
})
</script>

<style lang="scss" scoped>
.website-config-page {
  height: 100%;
}

.page-header .header-left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
}

.config-breadcrumb {
  display: flex;
  width: 100%;
  align-items: center;
  gap: 6px;
  color: var(--xp-text-muted);
  font-size: 13px;
}

.cert-select-row {
  display: flex;
  width: 100%;
  gap: 8px;
}

.config-tabs {
  :deep(.el-tabs__header) {
    margin-bottom: 16px;
  }

  &.is-object-plain :deep(.el-tabs__header) {
    display: none;
  }
}

.config-form {
  max-width: 700px;
}

.form-tip {
  font-size: 12px;
  color: var(--xp-text-muted);
  margin-top: 4px;
}

.code-textarea {
  :deep(textarea) {
    font-family: 'Fira Code', 'Cascadia Code', 'Consolas', monospace;
    font-size: 13px;
    line-height: 1.6;
  }
}

.rewrite-presets {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;

  .preset-label {
    font-size: 13px;
    color: var(--xp-text-secondary);
  }
}

.log-viewer-section {
  .log-toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 12px;
  }

  .log-container {
    background: var(--xp-bg-inset);
    border-radius: var(--xp-radius-sm);
    padding: 16px;
    max-height: 450px;
    overflow-y: auto;
  }

  .log-content {
    font-family: var(--xp-font-mono);
    font-size: 12px;
    line-height: 1.7;
    color: var(--xp-text-secondary);
    white-space: pre-wrap;
    word-break: break-all;
    margin: 0;
  }
}

.diagnostics-section {
  max-width: 900px;

  .diagnostics-actions {
    display: flex;
    gap: 8px;
    margin-bottom: 12px;
  }

  .diag-block {
    margin-top: 12px;
  }

  .diag-alert {
    margin-top: 8px;
  }

  .diag-line {
    margin-top: 10px;
    color: var(--xp-text-secondary);
  }
}

.config-preview {
  .preview-content {
    background: var(--xp-bg-inset);
    border-radius: var(--xp-radius-sm);
    padding: 16px;
    font-family: var(--xp-font-mono);
    font-size: 13px;
    line-height: 1.6;
    color: var(--xp-text-secondary);
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 600px;
    overflow-y: auto;
    margin: 0;
  }
}

.redirect-section {
  max-width: 900px;
}

.mode-switcher {
  margin-right: 12px;
}

.mode-alert {
  margin-bottom: 16px;
}

.certificate-health-panel {
  margin-bottom: 16px;
}

.certificate-health-header,
.configured-summary,
.public-endpoint {
  display: flex;
  align-items: center;
  gap: 10px;
}

.certificate-health-header {
  justify-content: space-between;
}

.certificate-health-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

.health-evidence {
  display: flex;
  flex-direction: column;
  gap: 8px;
  min-width: 0;
  padding: 14px;
  border: 1px solid var(--xp-border-light);
  border-radius: var(--xp-radius-sm);
  background: var(--xp-bg-inset);

  code {
    overflow: hidden;
    color: var(--xp-text-secondary);
    text-overflow: ellipsis;
    white-space: nowrap;
  }
}

.evidence-label {
  color: var(--xp-text-secondary);
  font-size: 13px;
}

.evidence-error {
  color: var(--xp-danger);
  font-size: 12px;
}

.evidence-ok {
  color: var(--xp-success);
  font-size: 12px;
}

.evidence-note {
  color: var(--xp-text-muted);
  font-size: 12px;
  line-height: 1.5;
}

.public-evidence {
  gap: 10px;
}

.public-endpoint {
  justify-content: space-between;

  code {
    flex: 1;
  }
}

.source-editor-section {
  display: flex;
  flex-direction: column;
  height: calc(100vh - 220px);
  min-height: 640px;
}

.source-tabs {
  flex: 1;
  min-height: 0;
  display: flex;
  flex-direction: column;

  :deep(.el-tabs__content) {
    flex: 1;
    min-height: 0;
    display: flex;
    flex-direction: column;
  }

  :deep(.el-tab-pane) {
    flex: 1;
    min-height: 0;
  }

  :deep(.el-tab-pane[aria-hidden='false']) {
    display: flex;
    flex-direction: column;
  }
}

.source-editor-toolbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 8px 0;
  margin-bottom: 8px;

  .source-file-label {
    font-size: 14px;
    font-weight: 500;
    color: var(--xp-accent);
    font-family: 'Fira Code', 'Consolas', monospace;
  }

  .source-file-meta {
    display: flex;
    min-width: 0;
    flex-direction: column;
    gap: 3px;
  }

  .source-file-note {
    color: var(--xp-text-muted);
    font-size: 12px;
  }

  .preset-actions {
    display: flex; gap: 6px; padding: 0 4px;
  }

  .dir-browser {
    display: flex;
    flex-direction: column;
    gap: 10px;

    .dir-browser-bar {
      display: flex;
      gap: 6px;
      align-items: center;
    }

    .dir-browser-list {
      height: 260px;
      overflow-y: auto;
      border: 1px solid var(--xp-border);
      border-radius: var(--xp-radius-sm);
      padding: 4px;

      .dir-folder-icon { color: var(--xp-warning); }

      .dir-item {
        display: flex;
        align-items: center;
        gap: 8px;
        padding: 6px 10px;
        border-radius: var(--xp-radius-sm);
        cursor: pointer;
        font-size: 13px;
        user-select: none;
        transition: background 0.15s;

        &:hover { background: var(--xp-bg-inset); }
        &--selected { background: var(--xp-accent-muted); color: var(--xp-accent); }
      }

      .dir-empty {
        text-align: center;
        color: var(--xp-text-muted);
        font-size: 13px;
        padding: 40px 0;
      }
    }

    .dir-browser-current {
      font-size: 12px;
      color: var(--xp-text-muted);
      code { font-size: 12px; color: var(--xp-accent); }
    }
  }

  .source-actions {
    display: flex;
    gap: 8px;
  }
}

.source-editor-container {
  flex: 1;
  min-height: 560px;
  border-radius: var(--xp-radius-sm);
  overflow: hidden;
  border: 1px solid var(--xp-border-light);
}

.log-analysis-section {
  .analysis-toolbar {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-bottom: 16px;
  }

  .analysis-overview {
    margin-bottom: 16px;
  }

  .stat-card {
    text-align: center;
    .stat-value {
      font-size: 28px;
      font-weight: 700;
      color: var(--xp-text-primary);
      line-height: 1.2;
    }
    .stat-label {
      font-size: 13px;
      color: var(--xp-text-secondary);
      margin-top: 4px;
    }
    &.error-card .stat-value { color: var(--xp-danger); }
  }

  .analysis-charts {
    margin-bottom: 16px;
  }

  .chart-container {
    height: 300px;
    width: 100%;
  }

  .analysis-rankings {
    margin-bottom: 16px;
  }
}

@media (max-width: 1000px) {
  .certificate-health-grid {
    grid-template-columns: 1fr;
  }
}
</style>
