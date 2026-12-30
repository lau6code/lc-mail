/** 拒收规则端点：实例级规则，只有管理员能维护。 */
import { del, get, post, put } from './client'
import type { MailRejectRule } from '@/types'

export const listMailRejectRules = () => get<MailRejectRule[]>('/api/v1/admin/mail-reject-rules')

export interface MailRejectRuleInput {
  kind: MailRejectRule['kind']
  value: string
  note: string
  enabled: boolean
}

export const createMailRejectRule = (body: MailRejectRuleInput) =>
  post<MailRejectRule>('/api/v1/admin/mail-reject-rules', body)

export const updateMailRejectRule = (id: number, body: MailRejectRuleInput) =>
  put<MailRejectRule>(`/api/v1/admin/mail-reject-rules/${id}`, body)

export const deleteMailRejectRule = (id: number) =>
  del<void>(`/api/v1/admin/mail-reject-rules/${id}`)
