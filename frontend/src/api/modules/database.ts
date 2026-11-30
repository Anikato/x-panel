import http from '../http'
import type { SearchReq, DatabaseServerForm, DatabaseInstanceForm, DatabaseServer, DatabaseInstance } from '../interface'

export const createDatabaseServer = (data: DatabaseServerForm) => http.post('/databases/servers', data)
export const updateDatabaseServer = (data: DatabaseServerForm) => http.post('/databases/servers/update', data)
export const deleteDatabaseServer = (data: { id: number }) => http.post('/databases/servers/del', data)
export const searchDatabaseServer = (data: SearchReq & { type: string }) =>
  http.post('/databases/servers/search', data)
export const testDatabaseConnection = (data: { id: number }) => http.post('/databases/servers/test', data)

export const createDatabaseInstance = (data: DatabaseInstanceForm) => http.post('/databases/instances', data)
export const deleteDatabaseInstance = (data: { id: number }) => http.post('/databases/instances/del', data)
export const searchDatabaseInstance = (data: SearchReq & { serverID: number }) =>
  http.post('/databases/instances/search', data)

export type DatabaseOption = Pick<DatabaseInstance, 'id' | 'name'> & { serverName: string; serverAddress: string }

async function allDatabasePages<T>(fetchPage: (page: number, pageSize: number) => Promise<{ data: { items: T[] | null; total: number } }>) {
  const rows: T[] = []
  for (let page = 1; ; page++) {
    const { data } = await fetchPage(page, 100)
    rows.push(...(data.items || []))
    if (!data.items?.length || rows.length >= data.total) return rows
  }
}

export async function listDatabaseOptions(type: string): Promise<DatabaseOption[]> {
  const servers = await allDatabasePages<DatabaseServer>((page, pageSize) => searchDatabaseServer({ page, pageSize, type }))
  const groups = await Promise.all(servers.map(async server => {
    const instances = await allDatabasePages<DatabaseInstance>((page, pageSize) => searchDatabaseInstance({ page, pageSize, serverID: server.id }))
    return instances.map(({ id, name }) => ({
      id, name, serverName: server.name, serverAddress: server.address + ':' + server.port,
    }))
  }))
  return groups.flat()
}

export function formatDatabaseOption(item: DatabaseOption) {
  return item.name + ' (' + item.serverName + ' / ' + item.serverAddress + ')'
}

export const syncDatabaseInstances = (data: { id: number }) => http.post('/databases/instances/sync', data)
export const changeInstancePassword = (data: { id: number; password: string }) =>
  http.post('/databases/instances/password', data)
export const changeInstancePrivileges = (data: { id: number; superUser: boolean }) =>
  http.post('/databases/instances/privileges', data)
export const backupDatabaseInstance = (data: { id: number }) => http.post('/databases/instances/backup', data)
export const uploadDatabaseRestoreFile = (file: File, onProgress?: (percent: number) => void) => {
  const formData = new FormData()
  formData.append('file', file)
  return http.post('/databases/instances/restore/upload', formData, {
    headers: { 'Content-Type': undefined },
    timeout: 0,
    onUploadProgress: onProgress
      ? (e: { loaded: number; total?: number }) => {
          if (e.total) onProgress(Math.round((e.loaded / e.total) * 100))
        }
      : undefined,
  })
}
export const restoreDatabaseInstance = (data: { id: number; file?: string; backupRecordID?: number; password?: string }) =>
  http.post('/databases/instances/restore', data, { timeout: 0 })
