const BYTES_PER_KB = 1024
const BYTES_PER_MB = 1024 * 1024
const BYTES_PER_GB = 1024 * 1024 * 1024

/**
 * 附件大小的显示格式：按量级选单位，最多一位小数。
 * 字节数由后端给出，这里只做单位换算。
 */
export function formatFileSize(bytes: number): string {
  if (bytes < BYTES_PER_KB) return `${bytes} B`
  if (bytes < BYTES_PER_MB) return `${(bytes / BYTES_PER_KB).toFixed(1)} KB`
  if (bytes < BYTES_PER_GB) return `${(bytes / BYTES_PER_MB).toFixed(1)} MB`
  return `${(bytes / BYTES_PER_GB).toFixed(1)} GB`
}

/**
 * 邮箱占用大小的显示格式：小于 1 GB 用 MB，达到 1 GB 用 GB。
 * 字节数由后端给出，这里只做单位换算。
 */
export function formatFolderSize(bytes: number): string {
  if (!Number.isFinite(bytes) || bytes <= 0) return '0 MB'
  if (bytes >= BYTES_PER_GB) {
    return `${(bytes / BYTES_PER_GB).toFixed(2)} GB`
  }
  return `${(bytes / BYTES_PER_MB).toFixed(2)} MB`
}
