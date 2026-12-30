/** 个人拒收规则端点：只操作本人的规则；GET 同时返回全局只读规则。 */
import { del, get, post, put } from './client'
import type { MailRejectRulesUnion, MailUserRejectRule } from '@/types'

export const listUserRejectRules = () =>
  get<MailRejectRulesUnion>('/api/v1/mail/reject-rules')

export interface UserRejectRuleInput {
  kind: MailUserRejectRule['kind']
  value: string
  note: string
  enabled: boolean
}

export const createUserRejectRule = (body: UserRejectRuleInput) =>
  post<MailUserRejectRule>('/api/v1/mail/reject-rules', body)

export const updateUserRejectRule = (id: number, body: UserRejectRuleInput) =>
  put<MailUserRejectRule>(`/api/v1/mail/reject-rules/${id}`, body)

export const deleteUserRejectRule = (id: number) =>
  del<void>(`/api/v1/mail/reject-rules/${id}`)
