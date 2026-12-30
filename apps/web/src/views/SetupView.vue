<script setup lang="ts">
/** 初始化向导页：硬失败步测不通不能继续，storage 为软失败。 */
import { ElAlert, ElButton, ElMessage, ElStep, ElSteps } from 'element-plus'
import { ArrowLeft, Check, Refresh, Right } from '@element-plus/icons-vue'
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'

import { errorMessageFrom } from '@/api/errorMessages'
import { waitUntilReady } from '@/api/health'
import { buildEnvelope, fetchPasswordTransport } from '@/api/passwordTransport'
import * as setupApi from '@/api/setup'
import {
  databaseBindLabel,
  SETUP_BIND_LABELS,
  withSetupSecrets,
} from '@/api/setupSecrets'
import IconButton from '@/components/IconButton.vue'
import SetupAdminStep from '@/components/setup/SetupAdminStep.vue'
import SetupCacheStep from '@/components/setup/SetupCacheStep.vue'
import SetupDatabaseStep from '@/components/setup/SetupDatabaseStep.vue'
import SetupLdapStep from '@/components/setup/SetupLdapStep.vue'
import SetupMailStep from '@/components/setup/SetupMailStep.vue'
import SetupMailServerStep from '@/components/setup/SetupMailServerStep.vue'
import SetupStorageStep from '@/components/setup/SetupStorageStep.vue'
import SetupTokenCard from '@/components/setup/SetupTokenCard.vue'
import {
  bootstrapTokenPersisted,
  getBootstrapToken,
  resetBootstrapToken,
} from '@/composables/useBootstrapToken'
import { useSetupProbes } from '@/composables/useSetupProbes'
import { SETUP_STEPS, useSetupWizard, type SetupStep } from '@/composables/useSetupWizard'
import { useSetupStore } from '@/stores/setup'
import type { MailServerCertificateInfo } from '@/types'
import { copyText } from '@/utils/clipboard'

/** 实例在提交响应发出 0.5 秒后发退出信号、随即停收新连接；先等过这个窗口再探测，
 * 免得把「还没退场的旧进程」当成已恢复。 */
const restartProbeStartDelayMs = 3000

const { t } = useI18n()
const router = useRouter()

const wizard = useSetupWizard()
const probes = useSetupProbes()
const setup = useSetupStore()
const { form, step, stepIndex } = wizard

/** 正在测试哪一步；解构到顶层，模板只自动解包顶层 ref，藏在对象里比较会报 TS2367。 */
const { testing } = probes

const token = ref('')

/** 初始化状态取自 setup store，与路由守卫共用。 */
const setupStatus = computed(() => setup.status)

const statusError = ref('')

const submitting = ref(false)
const submitError = ref('')
/** 提交成功、实例重启中；期间锁定界面并轮询探活接口。 */
const waitingRestart = ref(false)
/** 重启后探测超时未恢复的原因；出现时提供重试入口。 */
const restartError = ref('')

const probeResults = reactive<Partial<Record<SetupStep, { ok: boolean; blocking: boolean; message: string }>>>(
  {},
)

interface SetupStepFormHandle {
  validate: () => Promise<boolean>
}

/** 各步表单引用必须放在顶层：ref 只在顶层绑定里查得到，带点路径会让校验被静默跳过。 */
const databaseFormRef = ref<SetupStepFormHandle>()
const cacheFormRef = ref<SetupStepFormHandle>()
const storageFormRef = ref<SetupStepFormHandle>()
const ldapFormRef = ref<SetupStepFormHandle>()
const mailFormRef = ref<SetupStepFormHandle>()
const mailServerFormRef = ref<SetupStepFormHandle>()
const adminFormRef = ref<SetupStepFormHandle>()

const formRefs = computed<Record<SetupStep, SetupStepFormHandle | undefined>>(() => ({
  database: databaseFormRef.value,
  cache: cacheFormRef.value,
  storage: storageFormRef.value,
  ldap: ldapFormRef.value,
  mail: mailFormRef.value,
  mail_server: mailServerFormRef.value,
  admin: adminFormRef.value,
}))

const ldapEnabled = computed(() => form.ldap.enabled)
const mailEnabled = computed(() => form.mail.enabled)

/** 已落盘的证书信息；签发成功后由步骤组件回传，用于显示到期时间。 */
const mailServerCertificate = ref<MailServerCertificateInfo | null>(null)

onMounted(async () => {
  try {
    token.value = getBootstrapToken()
  } catch {
    // 生成令牌失败原因带 code，直接查本地化文案。
    statusError.value = t('setup.token.cryptoUnavailable')
    return
  }

  await setup.ensureLoaded()
  if (!setup.status) {
    // 区分失败原因与「问到了但没状态」，不静默当成空向导。
    statusError.value = setup.error || t('setup.statusUnavailable')
    return
  }
  wizard.applyStatus(setup.status)

  // 预填生效配置；拉不到只影响预填，但必须告警。
  await prefillFromServer()
})

/** 重试读取引导状态；实例已初始化就离开向导，避免空转。 */
async function onRetryStatus() {
  statusError.value = ''
  await setup.reload()
  if (!setup.status) {
    statusError.value = setup.error || t('setup.statusUnavailable')
    return
  }
  if (setup.initialized === true) {
    await router.replace('/login')
    return
  }
  wizard.applyStatus(setup.status)
  await prefillFromServer()
}

/** 用生效配置预填表单；空串不覆盖默认值，env 钉死项不覆盖。 */
async function prefillFromServer() {
  const warnings: string[] = []

  try {
    const info = await setupApi.setupDatabase(token.value)
    const db = form.database
    if (info.driver && !pinned('database.driver')) db.driver = info.driver
    if (info.sqlite_path) db.sqlite_path = info.sqlite_path
    if (info.host) db.host = info.host
    if (info.port) db.port = info.port
    if (info.username) db.username = info.username
    if (info.name) db.name = info.name
    if (info.schema) db.schema = info.schema
    if (info.ssl_mode) db.ssl_mode = info.ssl_mode
    if (info.table_prefix) db.table_prefix = info.table_prefix
  } catch (err) {
    console.warn('[setup] 读取生效的数据库配置失败', err)
    warnings.push(t('setup.prefill.databaseFailed'))
  }

  try {
    const info = await setupApi.setupStorage(token.value)
    const st = form.storage
    if (info.driver && !pinned('storage.driver')) st.driver = info.driver
    if (info.local?.root && !pinned('storage.local.root')) st.local.root = info.local.root
    if (info.s3) {
      if (info.s3.endpoint && !pinned('storage.s3.endpoint')) st.s3.endpoint = info.s3.endpoint
      if (info.s3.region && !pinned('storage.s3.region')) st.s3.region = info.s3.region
      if (info.s3.bucket && !pinned('storage.s3.bucket')) st.s3.bucket = info.s3.bucket
      if (!pinned('storage.s3.path_style')) st.s3.path_style = info.s3.path_style
    }
  } catch (err) {
    console.warn('[setup] 读取生效的存储配置失败', err)
    warnings.push(t('setup.prefill.storageFailed'))
  }

  try {
    const info = await setupApi.setupMail(token.value)
    const mail = form.mail
    // 已有邮件配置时自动打开开关，否则提交时整段不写。
    if (info.smtp_host || info.from_address) mail.enabled = true
    if (info.smtp_host && !pinned('mail.smtp_host')) mail.smtp_host = info.smtp_host
    if (info.smtp_port > 0 && !pinned('mail.smtp_port')) mail.smtp_port = String(info.smtp_port)
    if (info.smtp_username && !pinned('mail.smtp_username')) {
      mail.smtp_username = info.smtp_username
    }
    if (info.smtp_security && !pinned('mail.smtp_security')) mail.smtp_security = info.smtp_security
    if (info.from_address && !pinned('mail.from_address')) mail.from_address = info.from_address
  } catch (err) {
    console.warn('[setup] 读取生效的邮件服务配置失败', err)
    warnings.push(t('setup.prefill.mailFailed'))
  }

  try {
    const info = await setupApi.setupMailServer(token.value)
    const server = form.mail_server
    if (info.domains.length > 0 && !pinned('mail_server.domains')) {
      server.domains = [...info.domains]
    }
    if (!pinned('mail_server.smtp_port')) server.smtp_port = info.smtp_port
    if (!pinned('mail_server.max_message_bytes')) server.max_message_bytes = info.max_message_bytes
    if (!pinned('mail_server.max_recipients')) server.max_recipients = info.max_recipients
    if (!pinned('mail_server.spam_filter_level')) server.spam_filter_level = info.spam_filter_level
    if (!pinned('mail_server.submission_port')) server.submission_port = info.submission_port
    if (!pinned('mail_server.smtps_port')) server.smtps_port = info.smtps_port
    if (!pinned('mail_server.imap_port')) server.imap_port = info.imap_port
    if (!pinned('mail_server.pop3_port')) server.pop3_port = info.pop3_port
    if (!pinned('mail_server.pop3s_port')) server.pop3s_port = info.pop3s_port
    if (info.outbound_mode && !pinned('mail_server.outbound_mode')) {
      server.outbound_mode = info.outbound_mode
    }
    if (info.relay_host && !pinned('mail_server.relay_host')) server.relay_host = info.relay_host
    if (info.relay_port > 0 && !pinned('mail_server.relay_port')) server.relay_port = info.relay_port
    if (info.relay_username && !pinned('mail_server.relay_username')) {
      server.relay_username = info.relay_username
    }
    if (info.relay_security && !pinned('mail_server.relay_security')) {
      server.relay_security = info.relay_security
    }
    if (!pinned('mail_server.plaintext_fallback')) {
      server.plaintext_fallback = info.plaintext_fallback
    }
    if (info.dkim_selector && !pinned('mail_server.dkim_selector')) {
      server.dkim_selector = info.dkim_selector
    }
    if (info.tls_cert && !pinned('mail_server.tls_cert')) server.tls_cert = info.tls_cert
    if (info.tls_key && !pinned('mail_server.tls_key')) server.tls_key = info.tls_key
    mailServerCertificate.value = info.certificate ?? null
  } catch (err) {
    console.warn('[setup] 读取生效的邮件服务域配置失败', err)
    warnings.push(t('setup.prefill.mailServerFailed'))
  }

  for (const w of warnings) {
    ElMessage.warning(w)
  }
}

function onRegenerateToken() {
  try {
    token.value = resetBootstrapToken()
    ElMessage.success(t('setup.token.regenerated'))
  } catch {
    // 令牌模块抛普通 Error，用本地化文案避免把中文原文端到界面。
    console.warn('[setup] 生成新的引导令牌失败')
    ElMessage.error(t('setup.token.cryptoUnavailable'))
  }
}

async function onCopyToken() {
  if (await copyText(token.value)) {
    ElMessage.success(t('setup.token.copied'))
    return
  }
  console.warn('[setup] 复制引导令牌失败')
  ElMessage.error(t('setup.token.copyFailed'))
}

/** LDAP 测试载荷：信封字段是 envelope，绑定标识是 trim 后的测试账号。 */
async function ldapTestPayload(): Promise<setupApi.SetupLdapSection> {
  const username = form.ldap.test_username.trim()
  const transport = await fetchPasswordTransport()
  const payload: setupApi.SetupLdapSection = {
    enabled: form.ldap.enabled,
    url: form.ldap.url,
    dc: form.ldap.dc,
    user_segment: form.ldap.user_segment,
    start_tls: form.ldap.start_tls,
    allow_create: form.ldap.allow_create,
    timeout_sec: form.ldap.timeout_sec,
    test_username: username,
  }
  if (transport.mode === 'plaintext') {
    payload.password = form.ldap.test_password
  } else {
    payload.envelope = await buildEnvelope(transport.key, username, form.ldap.test_password)
  }
  return payload
}

function mailSection() {
  return {
    smtp_host: form.mail.smtp_host,
    smtp_port: form.mail.smtp_port,
    smtp_username: form.mail.smtp_username,
    smtp_password: form.mail.smtp_password,
    smtp_security: form.mail.smtp_security,
    from_address: form.mail.from_address,
  }
}

/** 按段合成测试载荷，避免 database/cache 同名字段互相覆盖。 */
async function runProbe(target: SetupStep): Promise<boolean> {
  const t = token.value
  let outcome
  switch (target) {
    case 'database': {
      const payload = await withSetupSecrets(form.database, [
        {
          path: 'password',
          label: databaseBindLabel(form.database.driver, form.database.username),
        },
      ])
      outcome = await probes.testDatabase(payload, t)
      break
    }
    case 'cache': {
      const payload = await withSetupSecrets(form.cache, [
        { path: 'redis.password', label: SETUP_BIND_LABELS.cacheRedis },
      ])
      outcome = await probes.testCache(payload, t)
      break
    }
    case 'storage': {
      const payload = await withSetupSecrets(form.storage, [
        { path: 's3.access_key', label: SETUP_BIND_LABELS.s3AccessKey },
        {
          // S3 secret_key 的绑定标识是 access_key 的值（后端同口径）。
          path: 's3.secret_key',
          label: (form.storage.s3.access_key ?? '').trim(),
        },
      ])
      outcome = await probes.testStorage(payload, t)
      break
    }
    case 'ldap': {
      outcome = await probes.testLDAP(await ldapTestPayload(), t)
      break
    }
    case 'mail': {
      const payload = await withSetupSecrets(mailSection(), [
        { path: 'smtp_password', label: SETUP_BIND_LABELS.mailPassword },
      ])
      outcome = await probes.testMail(payload, form.mail.test_recipient.trim(), t)
      break
    }
    default:
      return true
  }
  probeResults[target] = outcome
  if (outcome.ok) {
    ElMessage.success(outcome.message)
    return true
  }
  if (outcome.blocking) {
    ElMessage.error(outcome.message)
  } else {
    // 软失败不阻断，但必须让用户看见。
    ElMessage.warning(outcome.message)
  }
  return outcome.ok
}

/** 测试当前步：ldap/mail 先校验表单，避免把缺测试账号/口令的请求发给后端。 */
async function onTest() {
  if (step.value === 'ldap' && form.ldap.enabled) {
    const ref = ldapFormRef.value
    if (ref && !(await ref.validate())) return
  }
  if (step.value === 'mail' && form.mail.enabled) {
    const ref = mailFormRef.value
    if (ref && !(await ref.validate())) return
  }
  await runProbe(step.value)
}

/** 「下一步」条件：硬失败步必须测通，storage 软失败可继续，admin 或未启用的 ldap/mail 直接放行。 */
const canAdvance = computed(() => {
  if (step.value === 'admin') return true
  if (step.value === 'ldap' && !form.ldap.enabled) return true
  if (step.value === 'mail' && !form.mail.enabled) return true
  // 邮件服务域没有连通性测试端点：收信端口在配置生效后才监听，向导期没有可测的东西。
  if (step.value === 'mail_server') return true
  const res = probeResults[step.value]
  if (!res) return false
  if (!res.blocking) return true
  return res.ok
})

async function onNext() {
  const ref = formRefs.value[step.value]
  if (ref && !(await ref.validate())) return
  if (!canAdvance.value) {
    ElMessage.warning(t('setup.test.required'))
    return
  }
  wizard.next()
}

function onPrev() {
  wizard.prev()
}

async function onSubmit() {
  const ref = adminFormRef.value
  if (ref && !(await ref.validate())) return
  // 公共访问 URL 必须是绝对 http(s) URL。
  if (!/^https?:\/\/[^\s/]+/.test(form.public_url.trim())) {
    ElMessage.error(t('setup.publicUrlInvalid'))
    return
  }
  // redis 必须显式填 db（没有默认 0）。
  if (form.cache.driver === 'redis' && form.cache.redis.db === null) {
    ElMessage.error(t('setup.cache.dbRequired'))
    wizard.goTo('cache')
    return
  }

  submitting.value = true
  submitError.value = ''
  try {
    // 管理员口令按 mode 分叉：恒发信封会让 plaintext 实例无法初始化。
    const transport = await fetchPasswordTransport()
    const adminPassword: setupApi.SetupRequest['admin_password'] =
      transport.mode === 'plaintext'
        ? form.admin.password
        : await buildEnvelope(transport.key, form.admin.username, form.admin.password)

    // 只提交当前段用到的秘密；留空 = 没填，合成时删键。
    const database = await withSetupSecrets(form.database, [
      {
        path: 'password',
        label: databaseBindLabel(form.database.driver, form.database.username),
      },
    ])
    const cache = await withSetupSecrets(form.cache, [
      { path: 'redis.password', label: SETUP_BIND_LABELS.cacheRedis },
    ])
    const storage = await withSetupSecrets(form.storage, [
      { path: 's3.access_key', label: SETUP_BIND_LABELS.s3AccessKey },
      {
        path: 's3.secret_key',
        label: (form.storage.s3.access_key ?? '').trim(),
      },
    ])
    // 邮件关着时不提交 mail 段，避免抹掉已有配置。
    const mail = form.mail.enabled
      ? await withSetupSecrets(mailSection(), [
          { path: 'smtp_password', label: SETUP_BIND_LABELS.mailPassword },
        ])
      : undefined
    // 邮件服务域是必填段：实例本身就是邮件服务，这一段必须提交。
    const mailServer = await withSetupSecrets(form.mail_server, [
      { path: 'relay_password', label: SETUP_BIND_LABELS.mailServerRelayPassword },
      { path: 'dkim_private_key', label: SETUP_BIND_LABELS.mailServerDkimPrivateKey },
    ])

    const payload: setupApi.SetupRequest = {
      bootstrap_token: token.value,
      public_url: form.public_url,
      admin_username: form.admin.username,
      admin_display_name: form.admin.display_name,
      admin_email: form.admin.email,
      admin_password: adminPassword,
      database,
      cache,
      storage,
      // LDAP 关着时不提交细节字段，也不带测试账号/口令。
      ldap: form.ldap.enabled
        ? {
            enabled: form.ldap.enabled,
            url: form.ldap.url,
            dc: form.ldap.dc,
            user_segment: form.ldap.user_segment,
            start_tls: form.ldap.start_tls,
            allow_create: form.ldap.allow_create,
            timeout_sec: form.ldap.timeout_sec,
          }
        : { enabled: false },
      mail,
      mail_server: mailServer,
    }

    const result = await setupApi.submitSetup(payload)

    // 被 env 盖掉的值必须报出来。
    if (result.ignored_env_pinned.length > 0) {
      const names = result.ignored_env_pinned.map((i) => `${i.key}（${i.env_var}）`).join('、')
      ElMessage.warning(t('setup.ignoredEnvPinned', { names }))
    }
    ElMessage.success(t('setup.submitted'))
    // 立刻标成已初始化，否则路由守卫会把用户送回向导。
    setup.markInitialized()
    if (result.restarting) {
      await waitForRestartThenGoLogin()
      return
    }
    await router.replace('/login')
  } catch (err) {
    console.warn('[setup] 提交初始化失败', err)
    submitError.value = errorMessageFrom(err)
    ElMessage.error(submitError.value)
  } finally {
    submitting.value = false
  }
}

/** 等实例重启回来再整页跳转登录页：/readyz 回 200 即数据库与缓存已按新配置就绪。
 * 整页跳转而非站内导航，是为了把重启前的页面状态（引导令牌、传输密钥）一并丢掉。 */
async function waitForRestartThenGoLogin() {
  waitingRestart.value = true
  restartError.value = ''
  await new Promise((resolve) => setTimeout(resolve, restartProbeStartDelayMs))
  try {
    await waitUntilReady()
  } catch (err) {
    console.warn('[setup] 探测实例重启恢复失败', err)
    waitingRestart.value = false
    restartError.value = t('setup.restartTimeout')
    return
  }
  window.location.replace(router.resolve({ name: 'login' }).href)
}

function pinned(key: string): boolean {
  return wizard.isEnvPinned(key)
}

watch(step, () => {
  submitError.value = ''
})

/** 表单一改，该步测试结果就作废，避免拿旧的通过结果放行新配置。 */
watch(
  () => form.database,
  () => {
    probeResults.database = undefined
  },
  { deep: true },
)
watch(
  () => form.cache,
  () => {
    probeResults.cache = undefined
  },
  { deep: true },
)
watch(
  () => form.storage,
  () => {
    probeResults.storage = undefined
  },
  { deep: true },
)
watch(
  () => form.ldap,
  () => {
    probeResults.ldap = undefined
  },
  { deep: true },
)
watch(
  () => form.mail,
  () => {
    probeResults.mail = undefined
  },
  { deep: true },
)
</script>

<template>
  <div class="setup">
    <span class="app-eyebrow">{{ t('route.setup') }}</span>
    <h1 class="setup__title">{{ t('setup.title') }}</h1>
    <p class="setup__subtitle">{{ t('setup.subtitle') }}</p>

    <div v-if="statusError" class="setup__status-error">
      <el-alert
        class="setup__alert"
        type="error"
        :title="statusError"
        :closable="false"
        show-icon
      />
      <IconButton :label="t('setup.retry')" :icon="Refresh" @click="onRetryStatus" />
    </div>

    <SetupTokenCard
      :token="token"
      :persisted="bootstrapTokenPersisted"
      @copy="onCopyToken"
      @regenerate="onRegenerateToken"
    />

    <el-steps :active="stepIndex" align-center finish-status="success" class="setup__steps">
      <el-step v-for="s in SETUP_STEPS" :key="s" :title="t(`setup.steps.${s}`)" />
    </el-steps>

    <!-- 被 env 钉死的项只读，必须告知用户。 -->
    <el-alert
      v-if="setupStatus && setupStatus.env_pinned.length > 0"
      class="setup__alert"
      type="info"
      :title="t('setup.envPinnedTitle')"
      :closable="false"
      show-icon
    >
      <ul class="setup__env-pinned">
        <li v-for="item in setupStatus.env_pinned" :key="item.key">
          <code>{{ item.key }}</code> — {{ item.env_var }}
        </li>
      </ul>
    </el-alert>

    <p v-if="setupStatus && setupStatus.steps_completed.length > 0" class="setup__hint">
      {{ t('setup.stepsCompleted', { names: setupStatus.steps_completed.join('、') }) }}
    </p>

    <SetupDatabaseStep
      v-show="step === 'database'"
      ref="databaseFormRef"
      v-model="form.database"
      :pinned="pinned"
    />

    <SetupCacheStep
      v-show="step === 'cache'"
      ref="cacheFormRef"
      v-model="form.cache"
      :pinned="pinned"
    />

    <SetupStorageStep
      v-show="step === 'storage'"
      ref="storageFormRef"
      v-model="form.storage"
      :pinned="pinned"
    />

    <SetupLdapStep v-show="step === 'ldap'" ref="ldapFormRef" v-model="form.ldap" :pinned="pinned" />

    <SetupMailStep v-show="step === 'mail'" ref="mailFormRef" v-model="form.mail" :pinned="pinned" />

    <SetupMailServerStep
      v-show="step === 'mail_server'"
      ref="mailServerFormRef"
      v-model="form.mail_server"
      :pinned="pinned"
      :token="token"
      :certificate="mailServerCertificate"
      @certificate="mailServerCertificate = $event"
    />

    <SetupAdminStep
      v-show="step === 'admin'"
      ref="adminFormRef"
      v-model:admin="form.admin"
      v-model:public-url="form.public_url"
      :pinned="pinned"
    />

    <el-alert
      v-if="submitError"
      class="setup__alert"
      type="error"
      :title="submitError"
      :closable="false"
      show-icon
    />

    <el-alert
      v-if="waitingRestart"
      class="setup__alert"
      type="success"
      :title="t('setup.restarting')"
      :closable="false"
      show-icon
    />

    <div v-if="restartError" class="setup__status-error">
      <el-alert
        class="setup__alert"
        type="error"
        :title="restartError"
        :closable="false"
        show-icon
      />
      <IconButton :label="t('setup.retry')" :icon="Refresh" @click="waitForRestartThenGoLogin" />
    </div>

    <div class="setup__actions">
      <IconButton
        :label="t('setup.prev')"
        :icon="ArrowLeft"
        :disabled="stepIndex === 0 || waitingRestart"
        @click="onPrev"
      />
      <ElButton
        v-if="
          step !== 'admin' &&
          step !== 'mail_server' &&
          !(step === 'ldap' && !ldapEnabled) &&
          !(step === 'mail' && !mailEnabled)
        "
        :loading="testing === step"
        @click="onTest"
      >
        {{ t('setup.test.button') }}
      </ElButton>
      <el-button v-if="step !== 'admin'" type="primary" :icon="Right" :disabled="!canAdvance" @click="onNext">
        {{ t('setup.next') }}
      </el-button>
      <el-button
        v-else
        type="primary"
        :icon="Check"
        :loading="submitting"
        :disabled="setup.initialized === true"
        @click="onSubmit"
      >
        {{ t('setup.submit') }}
      </el-button>
    </div>

    <p v-if="probeResults[step]" class="setup__probe-result">
      {{ probeResults[step]?.message }}
    </p>
  </div>
</template>

<style scoped>
.setup {
  max-width: 760px;
  margin: 0 auto;
  padding: 24px 16px 64px;
  /* 以向导列宽而非视口宽判断是否窄屏：内容区宽度才是溢出的真正参照。 */
  container-type: inline-size;
}

.setup__title {
  margin: 0 0 4px;
  font-size: 22px;
  letter-spacing: 0.01em;
}

.setup__subtitle {
  margin: 0 0 16px;
  color: var(--el-text-color-secondary);
}

.setup__steps {
  margin: 16px 0 24px;
}

.setup__step {
  margin-bottom: 16px;
}

.setup__hint {
  margin: 0;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

.setup__env-pinned {
  margin: 4px 0 0;
  padding-left: 20px;
  font-size: 12px;
}

.setup__alert {
  margin-bottom: 16px;
}

.setup__status-error {
  margin-bottom: 16px;
}

.setup__status-error .setup__alert {
  margin-bottom: 8px;
}

.setup__actions {
  display: flex;
  gap: 8px;
  margin-top: 16px;
}

.setup__probe-result {
  margin-top: 8px;
  color: var(--el-text-color-secondary);
  font-size: 12px;
}

/* 窄屏下单选组与数字输入框不得撑破卡片内容区：允许换行、收缩。 */
.setup :deep(.el-radio-group) {
  flex-wrap: wrap;
}

.setup :deep(.el-input-number) {
  max-width: 100%;
}
</style>

<!-- Vue 的 scoped 编译会丢弃 @container 块，窄列响应规则只能放非 scoped 样式；选择器已限定 .setup 子树。 -->
<style>
@container (max-width: 560px) {
  .setup .el-form-item {
    flex-wrap: wrap;
  }

  .setup .el-form-item__label {
    /* 用 flex-basis 整行占满把内容挤到下一行；只改 width 会和内容同行互挤 */
    flex: 0 0 100%;
    text-align: left;
    justify-content: flex-start;
  }

  .setup .el-form-item__content {
    /* 无标签项的 content 带内联 margin-left（label 宽度），窄列下要清掉才能整行 */
    flex: 1 1 100%;
    margin-left: 0 !important;
  }

  .setup .el-form-item__label:empty {
    display: none;
  }
}
</style>
