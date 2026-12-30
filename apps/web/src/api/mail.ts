import { ApiError, del, get, patch, post, put } from './client'
import type {
  BatchMessageAction,
  Id,
  MailBatchResult,
  MailAttachmentUpload,
  MailFolder,
  MailFolderRecord,
  MailFolderStats,
  MailMessage,
  MailRule,
  MailRuleInput,
  MailRecallResult,
  MailSendRequest,
  MailSendResult,
  MailSettings,
} from '@/types'

export interface MailListResult {
  items: MailMessage[]
  total: number
  page: number
  page_size: number
}

export interface MailListQuery {
  /** 文件夹键：系统文件夹用 inbox/ads/sent/deleted/junk，自定义文件夹用十进制 id。 */
  folder: string
  page?: number
  pageSize?: number
  /** 关键词，匹配主题/发件人/正文。 */
  keyword?: string
}

/** 系统文件夹的固定名字；自定义文件夹用 mail_folders.id 区分。 */
export const SYSTEM_FOLDER_NAMES = ['inbox', 'ads', 'sent', 'deleted', 'junk'] as const

/** 系统文件夹的界面名对应的语言包键；自定义文件夹用用户自己起的名字。 */
export const SYSTEM_FOLDER_LABEL_KEYS: Record<string, string> = {
  inbox: 'mail.inbox',
  ads: 'mail.ads',
  sent: 'mail.sent',
  deleted: 'mail.deleted',
  junk: 'mail.junk',
}

/** 文件夹在列表接口里用的键：系统文件夹用名字，自定义文件夹用十进制 id。 */
export function folderKey(folder: MailFolder): string {
  return folder.system ? folder.name : String(folder.id)
}

/**
 * 已读状态缺失说明后端响应与契约不符：直接报错，不按「未读」糊弄过去。
 */
function requireReadState(message: MailMessage): MailMessage {
  if (typeof message.is_read !== 'boolean') {
    throw new ApiError(200, 'bad_response', '邮件响应缺少已读状态字段 is_read')
  }
  return message
}

export async function listMessages(query: MailListQuery): Promise<MailListResult> {
  const params = new URLSearchParams()
  params.set('folder', query.folder)
  params.set('page', String(query.page ?? 1))
  params.set('page_size', String(query.pageSize ?? 20))
  if (query.keyword) params.set('q', query.keyword)

  const result = await get<MailListResult>(`/api/v1/mail/messages?${params.toString()}`)
  return { ...result, items: result.items.map(requireReadState) }
}

export async function getMessage(id: Id): Promise<MailMessage> {
  return requireReadState(await get<MailMessage>(`/api/v1/mail/messages/${id}`))
}

export const markMessageRead = (id: Id, read: boolean) =>
  post<void>(`/api/v1/mail/messages/${id}/read`, { read })

export const deleteMessage = (id: Id) => del<void>(`/api/v1/mail/messages/${id}`)

export const moveMessage = (id: Id, folder: string) =>
  post<void>(`/api/v1/mail/messages/${id}/move`, { folder })

/**
 * 撤回发件人发出去的信。站内收件人撤得回来，站外收件人撤不回来：
 * 结果里逐个收件人说明撤没撤回来，撤不回来的带原因。
 */
export const recallMessage = (id: Id) =>
  post<MailRecallResult>(`/api/v1/mail/messages/${id}/recall`)

/**
 * 批量处理邮件：动作取 read / unread / move / delete。
 * move 必须带 folder；返回真正处理掉的邮件数（不是本人的邮件会被略过）。
 */
export const batchMessages = (ids: Id[], action: BatchMessageAction, folder?: string) =>
  post<MailBatchResult>('/api/v1/mail/messages/batch', { ids, action, folder })

export const listFolders = () => get<MailFolder[]>('/api/v1/mail/folders')

/** 各文件夹的邮件数量、未读数量与占用大小；空文件夹也会出现（数量 0）。 */
export const listFolderStats = () => get<MailFolderStats>('/api/v1/mail/folders/stats')

/** 新建自定义文件夹；parentId 为 0 表示挂在顶层。 */
export const createFolder = (name: string, parentId: Id = 0) =>
  post<MailFolderRecord>('/api/v1/mail/folders', { name, parent_id: parentId })

export const renameFolder = (id: Id, name: string) =>
  patch<MailFolderRecord>(`/api/v1/mail/folders/${id}`, { name })

export const deleteFolder = (id: Id) => del<void>(`/api/v1/mail/folders/${id}`)

/** 清空文件夹：删掉该文件夹下本人的全部邮件（不可恢复）。 */
export const clearFolder = (folder: string) =>
  del<void>(`/api/v1/mail/folders/${folder}/messages`)

/** 把文件夹里本人的邮件全部标为已读。 */
export const markFolderRead = (folder: string) =>
  post<void>(`/api/v1/mail/folders/${folder}/read-all`)

export const listRules = () => get<MailRule[]>('/api/v1/mail/rules')

export const createRule = (input: MailRuleInput) => post<MailRule>('/api/v1/mail/rules', input)

export const updateRule = (id: Id, input: MailRuleInput) =>
  put<MailRule>(`/api/v1/mail/rules/${id}`, input)

export const deleteRule = (id: Id) => del<void>(`/api/v1/mail/rules/${id}`)

/** 上传写信附件：multipart，字段名 file。返回的文件 id 随发信请求提交。 */
export function uploadMailAttachment(file: File): Promise<MailAttachmentUpload> {
  const formData = new FormData()
  formData.append('file', file)
  return post<MailAttachmentUpload>('/api/v1/mail/attachments', undefined, { formData })
}

/**
 * 发信。投递失败后端回 502 mail_delivery_failed，错误由 client 抛成 ApiError。
 */
export function sendMessage(request: MailSendRequest): Promise<MailSendResult> {
  return post<MailSendResult>('/api/v1/mail/messages', request).then(requireSentDelivery)
}

/**
 * 成功响应里只该有 delivery=sent：外部收件人投递失败时后端回 502，不走这条路。
 * 出现别的值说明响应与契约不符，直接报错，不能当成功。
 */
function requireSentDelivery(result: MailSendResult): MailSendResult {
  if (result.delivery !== 'sent') {
    throw new ApiError(200, 'bad_response', `发信响应里的投递状态不对：${result.delivery}`)
  }
  return result
}

/** 读本人的发信设置；后端在库里没有设置行时返回默认值。 */
export function getMailSettings(): Promise<MailSettings> {
  return get<MailSettings>('/api/v1/mail/settings')
}

/** 整份写回发信设置，后端回落库后的值。 */
export function updateMailSettings(settings: MailSettings): Promise<MailSettings> {
  return put<MailSettings>('/api/v1/mail/settings', settings)
}

/** 附件下载地址：同源相对地址，浏览器会带上会话 cookie。 */
export function attachmentDownloadUrl(messageId: Id, attachmentId: Id): string {
  return `/api/v1/mail/messages/${messageId}/attachments/${attachmentId}`
}
