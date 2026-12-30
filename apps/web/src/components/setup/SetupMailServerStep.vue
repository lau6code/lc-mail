<script setup lang="ts">
/** 初始化向导的邮件服务步骤：收信域名、外发方式、DKIM 签名与证书签发。 */
import {
  ElAlert,
  ElButton,
  ElCard,
  ElDivider,
  ElForm,
  ElFormItem,
  ElInput,
  ElInputNumber,
  ElMessage,
  ElRadio,
  ElRadioGroup,
  ElSwitch,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { CopyDocument } from '@element-plus/icons-vue'

import { errorMessageFrom } from '@/api/errorMessages'
import IconButton from '@/components/IconButton.vue'
import * as setupApi from '@/api/setup'
import type {
  MailServerCertificateInfo,
  MailServerCertificateJob,
  MailServerDNSGroup,
  SetupMailServer,
} from '@/types'
import { copyText } from '@/utils/clipboard'

const section = defineModel<SetupMailServer>({ required: true })
const props = defineProps<{
  pinned: (key: string) => boolean
  token: string
  /** 已落盘的证书信息；向导里签发成功后由本组件回传。 */
  certificate?: MailServerCertificateInfo | null
}>()

const emit = defineEmits<{ certificate: [info: MailServerCertificateInfo | null] }>()

const { t } = useI18n()
const formRef = ref<FormInstance>()

/** 证书签发进度轮询间隔与总时长。 */
const POLL_INTERVAL_MS = 3000
// 后端的签发任务没有时限，前端这边设个上限，免得页面一直转圈。
const POLL_TIMEOUT_MS = 900000

const relayMode = computed(() => section.value.outbound_mode === 'relay')
const autoCertificate = computed(() => section.value.certificate_mode !== '')

/** 域名输入框保留原始文本（含末尾分隔符），避免输入分隔符时被回写吃掉；多个域名用逗号、分号或空白分隔。 */
const domainsInput = ref(section.value.domains.join(', '))

function parseDomainsInput(raw: string): string[] {
  return raw
    .split(/[,;，；\s]+/)
    .map((item) => item.trim())
    .filter((item) => item.length > 0)
}

watch(domainsInput, (raw) => {
  section.value.domains = parseDomainsInput(raw)
})

// 外部回填或重置时同步输入框；用户自己输入时两边解析结果一致，不回写原始文本。
watch(
  () => section.value.domains.join(','),
  () => {
    if (parseDomainsInput(domainsInput.value).join(',') === section.value.domains.join(',')) return
    domainsInput.value = section.value.domains.join(', ')
  },
)

/** 与后端一致的域名格式校验：至少两段标签，标签只含字母、数字与连字符，且不以连字符开头或结尾。 */
function isValidMailDomain(domain: string): boolean {
  if (!domain || domain.length > 253) return false
  const labels = domain.split('.')
  if (labels.length < 2) return false
  return labels.every((label) => {
    if (!label || label.length > 63) return false
    if (label.startsWith('-') || label.endsWith('-')) return false
    return /^[\p{L}\p{N}-]+$/u.test(label)
  })
}

/** 规则文案随语言切换换对象；必须用绑定形式 :validate-on-rule-change="false"，否则空表单冒必填错误。 */
const rules = computed<FormRules>(() => ({
  domains: [
    {
      validator: (_rule, value, callback) => {
        const list = Array.isArray(value) ? value : []
        if (list.length === 0) {
          callback(new Error(t('setup.mailServer.requiredDomains')))
          return
        }
        const invalidDomain = list.find((item) => !isValidMailDomain(item))
        if (invalidDomain) {
          callback(new Error(t('setup.mailServer.invalidDomains', { domain: invalidDomain })))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  relay_host: [
    {
      validator: (_rule, value, callback) => {
        if (relayMode.value && !String(value ?? '').trim()) {
          callback(new Error(t('setup.mailServer.requiredRelayHost')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

/** 自动生成的 DKIM 公钥记录：私钥直接进表单随提交落库，这里只用来把公钥补进 DNS 记录表。 */
const dkimPublicRecord = ref('')

/**
 * 自动生成 DKIM 密钥，界面上没有任何 DKIM 输入项：
 * 已有密钥（env 预置或本会话已生成）不重复生成；被 env 钉死的不动；
 * 失败只提示不静默——令牌重新生成后本函数会再跑一次。
 */
async function ensureDKIMKey() {
  if (section.value.dkim_private_key || props.pinned('mail_server.dkim_private_key')) return
  try {
    const info = await setupApi.setupMailServer(props.token)
    if (info.dkim_private_key_set) return
    const result = await setupApi.setupMailServerDKIM(props.token)
    section.value.dkim_private_key = result.private_key
    dkimPublicRecord.value = result.public_record
    if (!section.value.dkim_selector.trim()) {
      section.value.dkim_selector = 'default'
    }
  } catch (err) {
    console.warn('[setup] 自动生成 DKIM 密钥失败', err)
    ElMessage.error(errorMessageFrom(err))
  }
}

const certificateJob = ref<MailServerCertificateJob | null>(null)
const certificateLoading = ref(false)
const certificateContactEmail = ref('')
let pollTimer: number | undefined

/** 任务还在跑时不能再点签发：重新发起会换一批挑战值，上一次签发就白跑了。 */
const certificateBusy = computed(
  () => certificateJob.value !== null && certificateJob.value.state === 'running',
)

function stopPolling() {
  if (pollTimer !== undefined) {
    window.clearTimeout(pollTimer)
    pollTimer = undefined
  }
}

/** 复制 DNS 记录值：给人照抄到 DNS 控制台用。 */
async function onCopyRecordValue(value: string) {
  const copied = await copyText(value)
  if (copied) {
    ElMessage.success(t('setup.mailServer.dnsValueCopied'))
    return
  }
  ElMessage.error(t('setup.mailServer.dnsValueCopyFailed'))
}

async function onIssueCertificate() {
  if (certificateBusy.value) {
    ElMessage.info(t('setup.mailServer.certificateInProgress'))
    return
  }
  certificateLoading.value = true
  try {
    const job = await setupApi.setupMailServerCertificate(
      props.token,
      certificateContactEmail.value.trim(),
      section.value.domains,
    )
    certificateJob.value = job
    ElMessage.info(t('setup.mailServer.certificateIssuing'))
    pollCertificate(job.id, Date.now() + POLL_TIMEOUT_MS)
  } catch (err) {
    console.warn('[setup] 发起证书签发失败', err)
    ElMessage.error(errorMessageFrom(err))
  } finally {
    certificateLoading.value = false
  }
}

/** 轮询签发进度；到点或拿到终态就停，超时的任务不算成功。 */
function pollCertificate(jobId: string, deadline: number) {
  stopPolling()
  pollTimer = window.setTimeout(async () => {
    try {
      const job = await setupApi.setupMailServerCertificateStatus(props.token, jobId)
      certificateJob.value = job
      if (job.state === 'succeeded') {
        emit('certificate', job.info)
        ElMessage.success(t('setup.mailServer.certificateSucceeded'))
        stopPolling()
        return
      }
      if (job.state === 'failed') {
        ElMessage.error(t('setup.mailServer.certificateFailed', { message: job.message }))
        stopPolling()
        return
      }
    } catch (err) {
      console.warn('[setup] 读取证书签发进度失败', err)
      ElMessage.error(errorMessageFrom(err))
      stopPolling()
      return
    }
    if (Date.now() >= deadline) {
      ElMessage.error(t('setup.mailServer.certificateFailed', { message: t('setup.mailServer.certificateTimeout') }))
      stopPolling()
      return
    }
    pollCertificate(jobId, deadline)
  }, POLL_INTERVAL_MS)
}

/** 记录的用途说明；后端只给稳定的 role 标识，说明文字在语言包里。 */
function dnsRoleTip(role: string): string {
  const key = `setup.mailServer.dnsRole.${role}`
  return t(key) === key ? t('setup.mailServer.dnsRole.other') : t(key)
}

/** 指引步骤：文案在语言包里，切换语言时跟着换。 */
const dnsGuideSteps = computed(() => [
  t('setup.mailServer.dnsGuideStep1'),
  t('setup.mailServer.dnsGuideStep2'),
  t('setup.mailServer.dnsGuideStep3'),
  t('setup.mailServer.dnsGuideStep4'),
  t('setup.mailServer.dnsGuideStep5'),
])

/** 收信域名清单；DKIM 公钥记录只加在这些域名下面。 */
const receivingDomains = computed(() => section.value.domains.map((d) => d.trim().toLowerCase()).filter(Boolean))

/** 用户手动切换过的“是否子域”选择，键是小写域名；没有记录的域名按清单自动判断。 */
const subdomainOverrides = ref<Record<string, boolean>>({})

/** 子域相对父区域的主机前缀：support.test.com 相对 test.com 是 support；不是子域时返回空串。 */
function subdomainPrefix(domain: string, zone: string): string {
  const normalizedZone = zone.trim().toLowerCase()
  if (!normalizedZone || normalizedZone === domain.toLowerCase()) return ''
  const suffix = `.${normalizedZone}`
  if (!domain.toLowerCase().endsWith(suffix)) return ''
  return domain.slice(0, domain.length - suffix.length)
}

/** 在收信域名清单里找 domain 最外层的父域；没有父域时返回空串。 */
function listedParentZone(domain: string, domains: string[]): string {
  let zone = ''
  for (const candidate of domains) {
    if (!subdomainPrefix(domain, candidate)) continue
    if (!zone || candidate.length < zone.length) zone = candidate
  }
  return zone
}

/** 子域可用的父区域：优先清单里的父域，否则取去掉最左标签后的直接父域（剩余部分还需含点号）。 */
function subdomainParentZone(domain: string, domains: string[]): string {
  const listed = listedParentZone(domain, domains)
  if (listed) return listed
  const dot = domain.indexOf('.')
  if (dot > 0) {
    const rest = domain.slice(dot + 1)
    if (rest.includes('.')) return rest
  }
  return ''
}

/** 收信域名实际写入的 DNS 区域：按是否选为子域决定，选为子域时取父区域，否则就是它自己。 */
function effectiveZoneFor(domain: string, domains: string[], overrides: Record<string, boolean>): string {
  const key = domain.toLowerCase()
  const isSubdomain = key in overrides ? overrides[key] : listedParentZone(domain, domains) !== ''
  if (!isSubdomain) return domain
  const parent = listedParentZone(domain, domains)
  if (parent) return effectiveZoneFor(parent, domains, overrides)
  const dot = domain.indexOf('.')
  if (dot > 0) {
    const rest = domain.slice(dot + 1)
    if (rest.includes('.')) return rest
  }
  return domain
}

const dnsGroups = ref<MailServerDNSGroup[]>([])

/**
 * DKIM 公钥记录补进记录表。
 * 向导里私钥还没落库，后端从生效配置里算不出公钥，所以用生成密钥时拿到的公钥记录直接补一行，
 * 免得用户在 DNS 表里看不到该加哪条 DKIM 记录。
 */
const dnsGroupsWithDKIM = computed<MailServerDNSGroup[]>(() => {
  const selector = section.value.dkim_selector.trim()
  if (!dkimPublicRecord.value || !selector) return dnsGroups.value
  return dnsGroups.value.map((group) => {
    if (!receivingDomains.value.includes(group.domain.toLowerCase())) return group
    const prefix = groupHostPrefix(group)
    const dkimHost = prefix ? `${selector}._domainkey.${prefix}` : `${selector}._domainkey`
    return {
      ...group,
      records: [
        ...group.records,
        {
          type: 'TXT',
          host: dkimHost,
          value: dkimPublicRecord.value,
          ttl: 3600,
          role: 'dkim',
        },
      ],
    }
  })
})

/** 这一组是否按子域填写：用户手动选择优先，否则按后端返回的 zone 判断。 */
function isSubdomainGroup(group: MailServerDNSGroup): boolean {
  const key = group.domain.trim().toLowerCase()
  if (key in subdomainOverrides.value) return subdomainOverrides.value[key]
  const zone = group.zone.trim().toLowerCase()
  return zone !== '' && zone !== key
}

/** 子域组按父区域填写时的前缀；独立域名返回空串。 */
function groupHostPrefix(group: MailServerDNSGroup): string {
  if (!isSubdomainGroup(group)) return ''
  const zone = effectiveZoneFor(group.domain, receivingDomains.value, subdomainOverrides.value)
  return subdomainPrefix(group.domain, zone)
}

/** 当前应发给后端的子域清单：显式覆盖优先，否则按域名清单自动判断。 */
function selectedSubdomains(): string[] {
  const domains = section.value.domains.map((d) => d.trim()).filter(Boolean)
  return domains.filter((domain) => {
    const key = domain.toLowerCase()
    if (key in subdomainOverrides.value) return subdomainOverrides.value[key]
    return listedParentZone(domain, receivingDomains.value) !== ''
  })
}

async function onToggleSubdomain(group: MailServerDNSGroup) {
  if (!subdomainParentZone(group.domain, receivingDomains.value)) return
  const key = group.domain.trim().toLowerCase()
  subdomainOverrides.value = { ...subdomainOverrides.value, [key]: !isSubdomainGroup(group) }
  await onLoadDNS()
}

const dnsLoading = ref(false)
const publicIp = ref('')
/** 用户手改过公网 IP 后就以用户填的为准，不再用探测值覆盖。 */
const publicIpEdited = ref(false)

/** 收信域名还没填完整：一个没填，或有填到一半的。 */
const domainsIncomplete = computed(() => {
  const domains = section.value.domains.map((item) => item.trim()).filter(Boolean)
  if (domains.length === 0) return true
  return domains.some((item) => !isValidMailDomain(item))
})

/**
 * 拉 DNS 记录清单。
 * 域名还没填完时不发请求：清单是按域名生成的，半截域名只会被后端判为非法，
 * 白弹一次「读取邮件服务配置失败」，看着像配置坏了，其实只是还没填完。
 * manual 为 true 表示是人点了按钮，这时给一句提示；后台自动刷新就不打扰。
 */
async function onLoadDNS(manual = false) {
  if (domainsIncomplete.value) {
    dnsGroups.value = []
    if (manual) ElMessage.warning(t('setup.mailServer.dnsDomainsIncomplete'))
    return
  }
  dnsLoading.value = true
  try {
    const result = await setupApi.setupMailServerDNS(
      props.token,
      section.value.domains,
      publicIp.value,
      selectedSubdomains(),
    )
    dnsGroups.value = result.groups
    if (!publicIpEdited.value && result.public_ip) {
      publicIp.value = result.public_ip
    }
  } catch (err) {
    console.warn('[setup] 读取 DNS 记录清单失败', err)
    ElMessage.error(t('setup.mailServer.loadFailed'))
  } finally {
    dnsLoading.value = false
  }
}

// 令牌由父组件挂载后才填进来，本组件 onMounted 时它还是空串，直接发请求必然「引导令牌无效」。
// 等令牌就绪再拉 DNS 清单、生成 DKIM 密钥；重新生成令牌后也会自动重跑。
watch(
  () => props.token,
  (value) => {
    if (!value) return
    void onLoadDNS()
    void ensureDKIMKey()
  },
  { immediate: true },
)

// 域名改了，记录清单要跟着重出；改动频繁，等一下再拉。
let dnsReloadTimer: number | undefined
watch(
  () => section.value.domains.join(','),
  () => {
    for (const key of Object.keys(subdomainOverrides.value)) {
      if (!receivingDomains.value.includes(key)) delete subdomainOverrides.value[key]
    }
    window.clearTimeout(dnsReloadTimer)
    dnsReloadTimer = window.setTimeout(() => {
      void onLoadDNS()
    }, 600)
  },
)

onUnmounted(() => {
  stopPolling()
  window.clearTimeout(dnsReloadTimer)
})

/** 有可用证书：向导预填带回来的，或这一步刚签发成功的。 */
const certificateAvailable = computed(
  () => props.certificate != null || certificateJob.value?.state === 'succeeded',
)

defineExpose({
  /** 校验通过返回 true；异常不向上抛。 */
  validate: async () => {
    if (!formRef.value) return true
    const formOk = await formRef.value.validate().catch(() => false)
    if (!formOk) return false
    // 选了自动签发却还没有证书：提交会被后端拒掉（实例起来时读证书会失败），
    // 这里先把话说清楚，别让人填完一整页最后才看到一句没头没尾的参数不合法。
    if (section.value.certificate_mode !== '' && !certificateAvailable.value) {
      ElMessage.error(t('setup.mailServer.certificateRequired'))
      return false
    }
    return true
  },
})
</script>

<template>
  <el-card class="setup__step" shadow="never">
    <template #header>{{ t('setup.steps.mail_server') }}</template>

    <el-form
      ref="formRef"
      :model="section"
      :rules="rules"
      label-width="180px"
      :validate-on-rule-change="false"
    >
      <el-divider>{{ t('setup.mailServer.sectionReceive') }}</el-divider>

      <el-form-item :label="t('setup.mailServer.domains')" prop="domains">
        <el-input
          v-model="domainsInput"
          :disabled="props.pinned('mail_server.domains')"
        />
      </el-form-item>
      <p class="setup__hint">{{ t('setup.mailServer.domainsHint') }}</p>
      <el-form-item :label="t('setup.mailServer.smtpPort')" prop="smtp_port">
        <el-input-number
          v-model="section.smtp_port"
          :min="0"
          :max="65535"
          :disabled="props.pinned('mail_server.smtp_port')"
        />
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.maxMessageBytes')" prop="max_message_bytes">
        <el-input-number
          v-model="section.max_message_bytes"
          :min="0"
          :disabled="props.pinned('mail_server.max_message_bytes')"
        />
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.maxRecipients')" prop="max_recipients">
        <el-input-number
          v-model="section.max_recipients"
          :min="0"
          :disabled="props.pinned('mail_server.max_recipients')"
        />
        <span class="setup__hint">{{ t('setup.mailServer.maxRecipientsHint') }}</span>
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.spamFilterLevel')" prop="spam_filter_level">
        <el-input-number
          v-model="section.spam_filter_level"
          :min="0"
          :max="10"
          :disabled="props.pinned('mail_server.spam_filter_level')"
        />
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.submissionPort')" prop="submission_port">
        <el-input-number
          v-model="section.submission_port"
          :min="0"
          :max="65535"
          :disabled="props.pinned('mail_server.submission_port')"
        />
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.smtpsPort')" prop="smtps_port">
        <el-input-number
          v-model="section.smtps_port"
          :min="0"
          :max="65535"
          :disabled="props.pinned('mail_server.smtps_port')"
        />
        <span class="setup__hint">{{ t('setup.mailServer.smtpsPortHint') }}</span>
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.imapPort')" prop="imap_port">
        <el-input-number
          v-model="section.imap_port"
          :min="0"
          :max="65535"
          :disabled="props.pinned('mail_server.imap_port')"
        />
        <span class="setup__hint">{{ t('setup.mailServer.imapPortHint') }}</span>
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.pop3Port')" prop="pop3_port">
        <el-input-number
          v-model="section.pop3_port"
          :min="0"
          :max="65535"
          :disabled="props.pinned('mail_server.pop3_port')"
        />
        <span class="setup__hint">{{ t('setup.mailServer.pop3PortHint') }}</span>
      </el-form-item>
      <el-form-item :label="t('setup.mailServer.pop3sPort')" prop="pop3s_port">
        <el-input-number
          v-model="section.pop3s_port"
          :min="0"
          :max="65535"
          :disabled="props.pinned('mail_server.pop3s_port')"
        />
        <span class="setup__hint">{{ t('setup.mailServer.pop3sPortHint') }}</span>
      </el-form-item>

      <el-divider>{{ t('setup.mailServer.sectionOutbound') }}</el-divider>

      <el-form-item :label="t('setup.mailServer.outboundMode')" prop="outbound_mode">
        <el-radio-group
          v-model="section.outbound_mode"
          :disabled="props.pinned('mail_server.outbound_mode')"
        >
          <el-radio value="direct">{{ t('setup.mailServer.outboundModeDirect') }}</el-radio>
          <el-radio value="relay">{{ t('setup.mailServer.outboundModeRelay') }}</el-radio>
        </el-radio-group>
      </el-form-item>

      <template v-if="relayMode">
        <el-form-item :label="t('setup.mailServer.relayHost')" prop="relay_host">
          <el-input v-model="section.relay_host" :disabled="props.pinned('mail_server.relay_host')" />
        </el-form-item>
        <el-form-item :label="t('setup.mailServer.relayPort')" prop="relay_port">
          <el-input-number
            v-model="section.relay_port"
            :min="0"
            :max="65535"
            :disabled="props.pinned('mail_server.relay_port')"
          />
        </el-form-item>
        <el-form-item :label="t('setup.mailServer.relayUsername')" prop="relay_username">
          <el-input
            v-model="section.relay_username"
            :disabled="props.pinned('mail_server.relay_username')"
          />
        </el-form-item>
        <el-form-item :label="t('setup.mailServer.relayPassword')" prop="relay_password">
          <el-input
            v-model="section.relay_password"
            type="password"
            show-password
            autocomplete="new-password"
            :disabled="props.pinned('mail_server.relay_password')"
          />
        </el-form-item>
        <el-form-item :label="t('setup.mailServer.relaySecurity')" prop="relay_security">
          <el-select
            v-model="section.relay_security"
            :disabled="props.pinned('mail_server.relay_security')"
          >
            <el-option value="none" :label="t('setup.mailServer.relaySecurityNone')" />
            <el-option value="starttls" :label="t('setup.mailServer.relaySecurityStartTls')" />
            <el-option value="tls" :label="t('setup.mailServer.relaySecurityTls')" />
          </el-select>
        </el-form-item>
      </template>

      <!-- 明文回退只在直投时才有意义：中继的对端安全模式由 relay_security 决定。 -->
      <el-form-item v-else :label="t('setup.mailServer.plaintextFallback')" prop="plaintext_fallback">
        <el-switch
          v-model="section.plaintext_fallback"
          :disabled="props.pinned('mail_server.plaintext_fallback')"
        />
      </el-form-item>

      <el-divider>{{ t('setup.mailServer.sectionCertificate') }}</el-divider>

      <el-form-item :label="t('setup.mailServer.certificateMode')" prop="certificate_mode">
        <el-radio-group
          v-model="section.certificate_mode"
          :disabled="props.pinned('mail_server.certificate_mode')"
        >
          <el-radio value="">{{ t('setup.mailServer.certificateModeManual') }}</el-radio>
          <el-radio value="http">{{ t('setup.mailServer.certificateModeHttp') }}</el-radio>
        </el-radio-group>
      </el-form-item>

      <template v-if="!autoCertificate">
        <el-form-item :label="t('setup.mailServer.tlsCert')" prop="tls_cert">
          <el-input v-model="section.tls_cert" :disabled="props.pinned('mail_server.tls_cert')" />
        </el-form-item>
        <el-form-item :label="t('setup.mailServer.tlsKey')" prop="tls_key">
          <el-input v-model="section.tls_key" :disabled="props.pinned('mail_server.tls_key')" />
        </el-form-item>
      </template>

      <template v-else>
        <el-form-item :label="t('setup.mailServer.certificateContactEmail')" prop="contact_email">
          <el-input v-model="certificateContactEmail" />
        </el-form-item>
        <el-form-item v-if="section.certificate_mode === 'http'">
          <el-alert
            :title="t('setup.mailServer.certificateModeHttpHint')"
            type="info"
            :closable="false"
            show-icon
          />
        </el-form-item>
        <el-form-item :label="t('setup.mailServer.certificateIssue')">
          <el-button
            type="primary"
            :loading="certificateLoading"
            :disabled="certificateBusy"
            @click="onIssueCertificate"
          >
            {{ t('setup.mailServer.certificateIssue') }}
          </el-button>
        </el-form-item>
      </template>

      <el-form-item v-if="props.certificate" :label="t('setup.mailServer.certificateExpiresAt')">
        <span class="setup__hint">
          {{ props.certificate.not_after }} ·
          {{ t('setup.mailServer.certificateDaysLeft', { days: props.certificate.days_left }) }}
        </span>
      </el-form-item>

      <el-divider>{{ t('setup.mailServer.dnsRecords') }}</el-divider>

      <el-form-item label-width="0">
        <div class="setup__dns-guide">
          <p class="setup__dns-guide-title">{{ t('setup.mailServer.dnsGuideTitle') }}</p>
          <ol class="setup__dns-guide-steps">
            <li v-for="step in dnsGuideSteps" :key="step">{{ step }}</li>
          </ol>
        </div>
      </el-form-item>

      <el-form-item :label="t('setup.mailServer.publicIp')" prop="public_ip">
        <el-input v-model="publicIp" @input="publicIpEdited = true" />
      </el-form-item>
      <el-form-item>
        <span class="setup__hint">{{ t('setup.mailServer.publicIpHint') }}</span>
      </el-form-item>
      <el-form-item>
        <el-button :loading="dnsLoading" @click="onLoadDNS(true)">
          {{ t('setup.mailServer.dnsLoad') }}
        </el-button>
      </el-form-item>

      <el-form-item v-if="dnsGroups.length === 0">
        <span class="setup__hint">
          {{
            domainsIncomplete
              ? t('setup.mailServer.dnsDomainsIncomplete')
              : t('setup.mailServer.dnsRecordsEmpty')
          }}
        </span>
      </el-form-item>
      <el-form-item v-for="group in dnsGroupsWithDKIM" :key="group.domain" label-width="0">
        <div class="setup__dns-group">
          <div class="setup__dns-group-header">
            <p class="setup__dns-domain">{{ group.domain }}</p>
            <el-tooltip
              :content="
                subdomainParentZone(group.domain, receivingDomains)
                  ? t('setup.mailServer.subdomainToggleHint')
                  : t('setup.mailServer.subdomainUnavailable')
              "
              placement="top"
            >
              <span>
                <el-button
                  size="small"
                  :type="isSubdomainGroup(group) ? 'primary' : 'default'"
                  :disabled="!subdomainParentZone(group.domain, receivingDomains)"
                  :loading="dnsLoading"
                  @click="onToggleSubdomain(group)"
                >
                  {{
                    isSubdomainGroup(group)
                      ? t('setup.mailServer.subdomainYes')
                      : t('setup.mailServer.subdomainNo')
                  }}
                </el-button>
              </span>
            </el-tooltip>
          </div>
          <p v-if="groupHostPrefix(group)" class="setup__hint">
            {{
              t('setup.mailServer.dnsSubdomainHint', {
                domain: group.domain,
                zone: group.zone,
                prefix: groupHostPrefix(group),
              })
            }}
          </p>
          <!-- 不用 el-table：列最小宽度合计会撑破表单内容区，窄屏下出现横向滚动条；网格列可收缩、值超长省略。 -->
          <div class="setup__dns-table">
            <div class="setup__dns-row setup__dns-row--head">
              <span>{{ t('setup.mailServer.dnsHost') }}</span>
              <span>{{ t('setup.mailServer.dnsType') }}</span>
              <span>{{ t('setup.mailServer.dnsValue') }}</span>
              <span>{{ t('setup.mailServer.dnsTtl') }}</span>
              <span aria-hidden="true"></span>
            </div>
            <div
              v-for="(record, index) in group.records"
              :key="`${record.host}-${record.type}-${index}`"
              class="setup__dns-row"
            >
              <el-tooltip :content="dnsRoleTip(record.role)" placement="top">
                <span class="setup__dns-host">{{ record.host }}</span>
              </el-tooltip>
              <span>{{ record.type }}</span>
              <el-tooltip :content="record.value" placement="top">
                <code class="setup__dns-value-text">{{ record.value }}</code>
              </el-tooltip>
              <span>{{ record.ttl }}</span>
              <IconButton
                size="small"
                :label="t('setup.mailServer.dnsValueCopy')"
                :icon="CopyDocument"
                placement="top"
                @click="onCopyRecordValue(record.value)"
              />
            </div>
          </div>
        </div>
      </el-form-item>
    </el-form>
  </el-card>
</template>

<style scoped>
.setup__step {
  border-radius: var(--app-radius);
}

.setup__dns-guide {
  width: 100%;
  padding: 12px 16px;
  border-radius: var(--app-radius);
  background: var(--el-fill-color-light);
}

.setup__dns-host {
  border-bottom: 1px dashed var(--el-text-color-placeholder);
  cursor: help;
  word-break: break-all;
}

.setup__dns-table {
  width: 100%;
  border: 1px solid var(--el-border-color-lighter);
  border-radius: var(--app-radius-sm);
  font-size: 12px;
}

.setup__dns-row {
  display: grid;
  grid-template-columns: minmax(0, 1.4fr) 52px minmax(0, 2fr) 48px auto;
  gap: 6px;
  align-items: center;
  padding: 6px 8px;
}

.setup__dns-row + .setup__dns-row {
  border-top: 1px solid var(--el-border-color-lighter);
}

.setup__dns-row--head {
  font-weight: 600;
  color: var(--el-text-color-secondary);
  background: var(--el-fill-color-light);
  border-radius: calc(var(--app-radius-sm) - 1px) calc(var(--app-radius-sm) - 1px) 0 0;
}

.setup__dns-value-text {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--el-font-family-monospace, monospace);
}

.setup__dns-guide-title {
  margin: 0 0 6px;
  font-weight: 600;
}

.setup__dns-guide-steps {
  margin: 0;
  padding-left: 20px;
  line-height: 1.8;
}

.setup__hint {
  color: var(--app-ink-muted);
  font-size: 13px;
  word-break: break-all;
}

.setup__dns-group-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 4px;
}

.setup__dns-domain {
  margin: 0;
  font-weight: 600;
}
</style>
