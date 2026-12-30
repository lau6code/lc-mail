/** 回复与转发的草稿：从原信拼出收件人、主题与原文引用块。 */
import type { MailDraft, MailMessage } from '@/types'

import { formatDateTime } from './datetime'

/** 引用块里的字段名：文案由界面语言包给出，这里只管排版。 */
export interface QuoteLabels {
  from: string
  sentAt: string
  to: string
  cc: string
  subject: string
  body: string
  attachments: string
}

function escapeHtml(text: string): string {
  return text
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
}

/** 去重并去掉空地址：同一封信里同一个人只出现一次。 */
function uniqueAddresses(addresses: string[]): string[] {
  const seen = new Set<string>()
  return addresses.filter((address) => {
    const key = address.trim().toLowerCase()
    if (key === '' || seen.has(key)) return false
    seen.add(key)
    return true
  })
}

/** 引用块里的每一行：发件人、发送时间、收件人、抄送、主题、附件。 */
function quoteLines(message: MailMessage, labels: QuoteLabels): string[] {
  const lines = [
    `${labels.from}: ${message.from_name ? `${message.from_name} <${message.from_address}>` : message.from_address}`,
    `${labels.sentAt}: ${formatDateTime(message.received_at || message.sent_at || message.created_at)}`,
    `${labels.to}: ${message.to_address.join(', ')}`,
  ]
  if (message.cc_address.length) {
    lines.push(`${labels.cc}: ${message.cc_address.join(', ')}`)
  }
  lines.push(`${labels.subject}: ${message.subject}`)
  if (message.attachments?.length) {
    lines.push(`${labels.attachments}: ${message.attachments.map((a) => a.filename).join(', ')}`)
  }
  return lines
}

/** 引用块正文：纯文本版与 HTML 版各一份，表单两边都要用。 */
function quoteBody(message: MailMessage, labels: QuoteLabels): { text: string; html: string } {
  const lines = quoteLines(message, labels)
  const textParts = [...lines, '', `${labels.body}:`, '', message.text_body ?? '']
  const htmlParts = lines.map((line) => `<p>${escapeHtml(line)}</p>`)
  htmlParts.push(`<p>${escapeHtml(labels.body)}:</p>`)
  if (message.html_body) {
    // 原信正文由后端消毒过，直接嵌进来。
    htmlParts.push(`<blockquote>${message.html_body}</blockquote>`)
  } else {
    htmlParts.push(`<blockquote>${escapeHtml(message.text_body ?? '').replace(/\n/g, '<br>')}</blockquote>`)
  }
  return { text: textParts.join('\n'), html: htmlParts.join('') }
}

/** 主题前缀：已经有前缀的不重复加。 */
function withSubjectPrefix(subject: string, prefix: string): string {
  const trimmed = subject.trim()
  if (trimmed.toLowerCase().startsWith(prefix.toLowerCase())) return trimmed
  return `${prefix} ${trimmed}`.trim()
}

/**
 * 回复的收件人：收信的信回给发件人与原来的收件人、抄送人；
 * 自己发出去的信回给原来的收件人与抄送人。
 */
function replyRecipients(message: MailMessage): string[] {
  if (message.direction === 1) {
    return uniqueAddresses([...message.to_address, ...message.cc_address])
  }
  return uniqueAddresses([message.from_address, ...message.to_address, ...message.cc_address])
}

/** 回复全部：收件人是发件人与原来的收件人、抄送人，主题加 Re: 前缀，正文带上原文引用块。 */
export function buildReplyDraft(message: MailMessage, labels: QuoteLabels): MailDraft {
  const quote = quoteBody(message, labels)
  return {
    to: replyRecipients(message),
    cc: [],
    bcc: [],
    subject: withSubjectPrefix(message.subject, 'Re:'),
    body: quote.text,
    htmlBody: quote.html,
  }
}

/**
 * 转发：收件人留空由发信人自己填，主题加 Fwd: 前缀，正文带上原文引用块。
 * 附件不带过去：附件是文件存储里的对象，转发要复制文件内容，不在这次范围内。
 */
export function buildForwardDraft(message: MailMessage, labels: QuoteLabels): MailDraft {
  const quote = quoteBody(message, labels)
  return {
    to: [],
    cc: [],
    bcc: [],
    subject: withSubjectPrefix(message.subject, 'Fwd:'),
    body: quote.text,
    htmlBody: quote.html,
  }
}
