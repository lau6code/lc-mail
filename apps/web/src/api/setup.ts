import { get, post } from './client'
import type {
  SetupCache,
  SetupDatabase,
  SetupDatabaseInfo,
  SetupMail,
  SetupMailInfo,
  SetupMailServer,
  SetupMailServerInfo,
  SetupResult,
  SetupStatus,
  SetupStorage,
  SetupStorageInfo,
  StorageTestResult,
  MailServerCertificateJob,
  MailServerDNSGroup,
} from '@/types'
import type { PasswordEnvelope } from './passwordCrypto'

/** LDAP 段：关闭时细节字段不提交；缺字段后端按零值处理。 */
export interface SetupLdapPayload {
  enabled: boolean
  url?: string
  dc?: string
  user_segment?: string
  start_tls?: boolean
  allow_create?: boolean
  timeout_sec?: number
}

/** 数据库段：password 与 password_envelope 二选一；都不给表示没填，后端保留现值。 */
export interface SetupDatabaseSection extends SetupDatabase {
  password?: string
  password_envelope?: PasswordEnvelope
}

/** 缓存段：Redis 口令必须嵌套在 redis.password，平级会被后端静默忽略。 */
export interface SetupCacheSection extends SetupCache {
  redis: Omit<SetupCache['redis'], 'password'> & {
    password?: string
    password_envelope?: PasswordEnvelope
  }
}

/** 存储段：S3 两把钥匙必须嵌套在 s3.access_key / s3.secret_key。 */
export interface SetupStorageSection extends SetupStorage {
  s3: Omit<SetupStorage['s3'], 'access_key' | 'secret_key'> & {
    access_key?: string
    access_key_envelope?: PasswordEnvelope
    secret_key?: string
    secret_key_envelope?: PasswordEnvelope
  }
}

/** LDAP 连通性测试参数：不写入配置；信封字段叫 envelope，绑定标识是测试账号。 */
export interface SetupLdapSection extends SetupLdapPayload {
  password?: string
  envelope?: PasswordEnvelope
  test_username?: string
}

/** 邮件段：smtp_password 与 smtp_password_envelope 二选一；都不给表示没填。 */
export interface SetupMailSection extends Omit<SetupMail, 'smtp_password'> {
  smtp_password?: string
  smtp_password_envelope?: PasswordEnvelope
}

/** 邮件服务段：两个密文项各自与信封二选一；都不给表示没填，后端保留现值。 */
export interface SetupMailServerSection extends Omit<SetupMailServer, 'relay_password' | 'dkim_private_key'> {
  relay_password?: string
  relay_password_envelope?: PasswordEnvelope
  dkim_private_key?: string
  dkim_private_key_envelope?: PasswordEnvelope
}

/** 能走 setupSecrets.ts 的段；LDAP 信封字段名与绑定标识不同。 */
export type SetupSection =
  | SetupDatabaseSection
  | SetupCacheSection
  | SetupStorageSection
  | SetupMailSection
  | SetupMailServerSection

export interface SetupRequest {
  /** 引导令牌（客户端生成）；库里只存 sha256 摘要。 */
  bootstrap_token: string
  /** 外部访问根 URL（core.public_url）。 */
  public_url: string
  admin_username: string
  admin_display_name: string
  admin_email: string
  /** 管理员口令；mode=required 只收信封，mode=plaintext 只收明文。 */
  admin_password: PasswordEnvelope | string
  database?: SetupDatabaseSection
  cache?: SetupCacheSection
  storage?: SetupStorageSection
  ldap?: SetupLdapSection
  /** 邮件服务（可选）：向导开关关闭时不提交。 */
  mail?: SetupMailSection
  /** 邮件服务域（可选）：向导开关关闭时不提交，保留原配置。 */
  mail_server?: SetupMailServerSection
}

export interface SetupTestResult {
  ok: boolean
  detail?: string
  /** 非空 = 能连上但有风险。 */
  warnings?: string[]
}

export const setupStatus = () => get<SetupStatus>('/setup/status')

export const submitSetup = (payload: SetupRequest) => post<SetupResult>('/setup', payload)

/** 测试数据库；硬失败。令牌放请求体。 */
export const testDatabase = (payload: SetupDatabaseSection, token: string) =>
  post<SetupTestResult>('/setup/test/database', { ...payload, bootstrap_token: token })

/** 测试缓存；硬失败（选了 redis 连不上实例起不来）。令牌放请求体。 */
export const testCache = (payload: SetupCacheSection, token: string) =>
  post<SetupTestResult>('/setup/test/cache', { ...payload, bootstrap_token: token })

/** 测试存储（写探针对象、读回、删除）；软失败，返回 warnings 不阻断。令牌放请求体。 */
export const testStorage = (payload: SetupStorageSection, token: string) =>
  post<StorageTestResult>('/setup/test/storage', { ...payload, bootstrap_token: token })

/** 测试 LDAP（真实账号认证）；硬失败。令牌放请求体。 */
export const testLDAP = (payload: SetupLdapSection, token: string) =>
  post<SetupTestResult>('/setup/test/ldap', { ...payload, bootstrap_token: token })

/** 测试邮件（真发一封）；硬失败。recipient 不落库，令牌放请求体。 */
export const testMail = (payload: SetupMailSection, recipient: string, token: string) =>
  post<SetupTestResult>('/setup/test/mail', {
    ...payload,
    recipient,
    bootstrap_token: token,
  })

/** 生效数据库连接信息（不含口令，预填用）；GET 令牌走查询参数。 */
export const setupDatabase = (token: string) =>
  get<SetupDatabaseInfo>(`/setup/database?bootstrap_token=${encodeURIComponent(token)}`)

/** 生效存储配置（不含凭据，预填用）；GET 令牌走查询参数。 */
export const setupStorage = (token: string) =>
  get<SetupStorageInfo>(`/setup/storage?bootstrap_token=${encodeURIComponent(token)}`)

/** 生效邮件配置（不含口令，预填用）；GET 令牌走查询参数。 */
export const setupMail = (token: string) =>
  get<SetupMailInfo>(`/setup/mail?bootstrap_token=${encodeURIComponent(token)}`)

/** 生效的邮件服务配置（不含密文，预填用）；GET 令牌走查询参数。 */
export const setupMailServer = (token: string) =>
  get<SetupMailServerInfo>(`/setup/mail-server?bootstrap_token=${encodeURIComponent(token)}`)

/**
 * 收信域名要发布的 DNS 记录；domains 必传，向导期配置还没落库。
 * subdomains 显式列出按子域处理的域名（空数组表示都不按子域）；ip 留空时后端探测本机出网地址。
 */
export const setupMailServerDNS = (
  token: string,
  domains: string[],
  ip: string,
  subdomains: string[],
) => {
  const query = new URLSearchParams({ bootstrap_token: token })
  if (ip.trim()) query.set('ip', ip.trim())
  if (domains.length > 0) query.set('domains', domains.join(','))
  query.set('subdomains', subdomains.join(','))
  return get<{ public_ip: string; groups: MailServerDNSGroup[] }>(
    `/setup/mail-server/dns?${query.toString()}`,
  )
}

/** 生成一对 DKIM 密钥；私钥只在这里回给向导，随后进密文设置项。 */
export const setupMailServerDKIM = (token: string) =>
  post<{ private_key: string; public_record: string }>('/setup/mail-server/dkim', {
    bootstrap_token: token,
  })

/** 起一个证书签发任务；挑战方式固定为 HTTP-01，domains 是要签进证书的收信域名。 */
export const setupMailServerCertificate = (
  token: string,
  contactEmail: string,
  domains: string[],
) =>
  post<MailServerCertificateJob>('/setup/mail-server/certificate', {
    bootstrap_token: token,
    contact_email: contactEmail,
    domains,
  })

/** 查证书签发任务的进度。 */
export const setupMailServerCertificateStatus = (token: string, id: string) =>
  get<MailServerCertificateJob>(
    `/setup/mail-server/certificate/${encodeURIComponent(id)}?bootstrap_token=${encodeURIComponent(token)}`,
  )
