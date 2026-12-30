<script setup lang="ts">
/** 邮件详情页：工具条 + 信头 + 附件 + 投递状态 + 正文；可回复、转发、标记、移动、删除与撤回。 */
import {
  ElButton,
  ElDialog,
  ElDropdown,
  ElDropdownItem,
  ElDropdownMenu,
  ElMessage,
  ElMessageBox,
  ElOption,
  ElSelect,
} from 'element-plus'
import { ArrowDown, ArrowLeft, Delete, FolderOpened, Paperclip, Promotion, RefreshLeft, Share, View } from '@element-plus/icons-vue'
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

import { ApiError } from '@/api/client'
import { errorMessageFrom } from '@/api/errorMessages'
import {
  attachmentDownloadUrl,
  deleteMessage,
  getMessage,
  listMessages,
  markMessageRead,
  moveMessage,
  recallMessage,
  SYSTEM_FOLDER_LABEL_KEYS,
  SYSTEM_FOLDER_NAMES,
} from '@/api/mail'
import DeleteConfirmDialog from '@/components/dialogs/DeleteConfirmDialog.vue'
import MailBody from '@/components/mail/MailBody.vue'
import { useMailStore } from '@/stores/mail'
import type { Id, MailMessage, MailRecallRecipient } from '@/types'
import { formatDateTime } from '@/utils/datetime'
import { buildForwardDraft, buildReplyDraft } from '@/utils/mailDraft'
import { formatFileSize } from '@/utils/size'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const mail = useMailStore()

const message = ref<MailMessage | null>(null)
const loading = ref(false)
const loadError = ref('')

const deleting = ref(false)
const deleteBusy = ref(false)
const recalling = ref(false)
const moving = ref(false)
const moveTarget = ref('deleted')
const moveBusy = ref(false)
/** 投递状态的详情是否展开。 */
const deliveryDetailOpen = ref(false)

/** 上一封与下一封：连同它们所在的页码，跳过去时要把页码一起带上。 */
const prevTarget = ref<{ message: MailMessage; page: number } | null>(null)
const nextTarget = ref<{ message: MailMessage; page: number } | null>(null)
const neighborBusy = ref(false)

/** 列表页跳转时带的定位信息：详情页据此在同一批邮件里找前后邻居。 */
const listContext = ref({
  folder: queryText(route.query.folder) ?? 'inbox',
  page: queryNumber(route.query.page) ?? 1,
  pageSize: queryNumber(route.query.pageSize) ?? 20,
  keyword: queryText(route.query.keyword) ?? '',
  unreadOnly: route.query.unread === '1',
})

/** 「已删除」里的邮件再删是彻底删除，确认与提示文案要跟移入已删除区分开。 */
const inDeletedFolder = computed(() => listContext.value.folder === 'deleted')

function queryText(value: unknown): string | undefined {
  return typeof value === 'string' && value !== '' ? value : undefined
}

function queryNumber(value: unknown): number | undefined {
  const parsed = Number(value)
  return Number.isInteger(parsed) && parsed > 0 ? parsed : undefined
}

const attachments = computed(() => message.value?.attachments ?? [])
/** 发出去的信才有投递状态与撤回这回事。 */
const isSent = computed(() => message.value?.direction === 1)
const isRecalled = computed(() => (message.value?.recalled_at ?? 0) > 0)

/** 发件人缩写：取显示名的前两个字符，没有显示名就用地址的本地部分。 */
const senderMonogram = computed(() => {
  const current = message.value
  if (!current) return ''
  const source = current.from_name?.trim() || current.from_address.split('@')[0]
  return source.slice(0, 2).toUpperCase()
})

/** 收件人一栏要显示的人：收件人加抄送人。 */
const allRecipients = computed(() => {
  const current = message.value
  if (!current) return []
  return [...current.to_address, ...current.cc_address]
})

/** 移动到的目标文件夹：系统文件夹加自定义文件夹。 */
const folderOptions = computed(() => [
  ...SYSTEM_FOLDER_NAMES.map((name) => ({
    key: name,
    label: t(SYSTEM_FOLDER_LABEL_KEYS[name]),
  })),
  ...mail.customFolders.map((folder) => ({ key: String(folder.id), label: folder.name })),
])

/** 引用块里的字段名：文案随语言走。 */
const quoteLabels = computed(() => ({
  from: t('mail.sender'),
  sentAt: t('mail.sentAt'),
  to: t('mail.recipient'),
  cc: t('mail.cc'),
  subject: t('mail.subject'),
  body: t('mail.body'),
  attachments: t('mail.attachments'),
}))

/** 最近一次打开的邮件 id：只有第一次点开未读邮件才自动标已读。 */
let viewedMessageId: Id | null = null

async function load() {
  const id = route.params.id
  if (typeof id !== 'string' || id === '') {
    loadError.value = t('mail.loadFailed')
    return
  }
  loading.value = true
  loadError.value = ''
  try {
    message.value = await getMessage(id)
    const opened = message.value
    if (opened) {
      const isNewlyOpened = opened.id !== viewedMessageId
      viewedMessageId = opened.id
      // 换邮件才算新查看：手动标未读后的同页重读不能把用户操作标回去。
      if (isNewlyOpened && !opened.is_read) await markAsReadOnOpen(opened)
    }
  } catch (err) {
    loadError.value = errorMessageFrom(err)
    message.value = null
  } finally {
    loading.value = false
  }
}

/** 打开未读邮件即视为已查看：自动标为已读，并刷新侧栏的未读角标。 */
async function markAsReadOnOpen(current: MailMessage) {
  try {
    await markMessageRead(current.id, true)
    if (message.value?.id === current.id) message.value = { ...current, is_read: true }
    void mail.refreshFolderStats()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

/** 取某页邮件；未读筛选是列表页的当页筛选，这里同样只作用在这一页。 */
async function fetchPageItems(page: number): Promise<MailMessage[]> {
  const result = await listMessages({
    folder: listContext.value.folder,
    page,
    pageSize: listContext.value.pageSize,
    keyword: listContext.value.keyword,
  })
  return result.items
}

/**
 * 找上一封与下一封：先在当前页里找，页边上的话去相邻页找。
 * 当前邮件不在筛选后的列表里（它已被标为已读）时退回不筛选的顺序。
 */
async function loadNeighbors() {
  const currentID = message.value?.id
  if (currentID === undefined) return
  neighborBusy.value = true
  try {
    const raw = await fetchPageItems(listContext.value.page)
    const filtered = listContext.value.unreadOnly ? raw.filter((item) => !item.is_read) : raw
    let list = filtered
    let position = filtered.findIndex((item) => item.id === currentID)
    if (position < 0) {
      list = raw
      position = raw.findIndex((item) => item.id === currentID)
    }
    prevTarget.value = position > 0 ? { message: list[position - 1], page: listContext.value.page } : null
    nextTarget.value =
      position >= 0 && position < list.length - 1
        ? { message: list[position + 1], page: listContext.value.page }
        : null

    // 当前邮件不在这批邮件里（从别的文件夹打开的、或已被删除）：没有前后邻居可找。
    if (position < 0) {
      return
    }

    if (!prevTarget.value && listContext.value.page > 1) {
      const previous = await fetchPageItems(listContext.value.page - 1)
      const candidates = listContext.value.unreadOnly ? previous.filter((item) => !item.is_read) : previous
      if (candidates.length) {
        prevTarget.value = { message: candidates[candidates.length - 1], page: listContext.value.page - 1 }
      }
    }
    if (!nextTarget.value) {
      const following = await fetchPageItems(listContext.value.page + 1)
      const candidates = listContext.value.unreadOnly ? following.filter((item) => !item.is_read) : following
      if (candidates.length) {
        nextTarget.value = { message: candidates[0], page: listContext.value.page + 1 }
      }
    }
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    neighborBusy.value = false
  }
}

async function goTo(target: { message: MailMessage; page: number } | null) {
  if (!target) return
  listContext.value.page = target.page
  await router.push({
    name: 'mail-message',
    params: { id: String(target.message.id) },
    query: {
      folder: listContext.value.folder,
      page: target.page,
      pageSize: listContext.value.pageSize,
      keyword: listContext.value.keyword,
      unread: listContext.value.unreadOnly ? '1' : '',
    },
  })
}

function backToList() {
  router.push({ name: 'mail-inbox', query: { folder: listContext.value.folder } })
}

async function setRead(read: boolean) {
  const current = message.value
  if (!current) return
  try {
    await markMessageRead(current.id, read)
    await load()
    void mail.refreshFolderStats()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

function openMove() {
  moveTarget.value = 'deleted'
  moving.value = true
}

async function confirmMove() {
  const current = message.value
  if (!current || !moveTarget.value) return
  moveBusy.value = true
  try {
    await moveMessage(current.id, moveTarget.value)
    ElMessage.success(t('mail.moved'))
    moving.value = false
    await load()
    await loadNeighbors()
    void mail.refreshFolderStats()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    moveBusy.value = false
  }
}

async function confirmDelete() {
  const current = message.value
  if (!current) return
  deleteBusy.value = true
  try {
    await deleteMessage(current.id)
    ElMessage.success(t(inDeletedFolder.value ? 'mail.purgedSuccess' : 'mail.deletedSuccess'))
    void mail.refreshFolderStats()
    await router.push({ name: 'mail-inbox', query: { folder: listContext.value.folder } })
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    deleteBusy.value = false
  }
}

/** 撤回：站内收件人撤得回来，站外撤不回来，结果逐个收件人说明。 */
async function recall() {
  const current = message.value
  if (!current) return
  recalling.value = true
  try {
    const result = await recallMessage(current.id)
    await showRecallResult(result.recipients)
    await load()
  } catch (err) {
    const details = err instanceof ApiError ? (err.details as { recipients?: MailRecallRecipient[] } | undefined) : undefined
    if (details?.recipients?.length) {
      await showRecallResult(details.recipients)
      return
    }
    ElMessage.error(errorMessageFrom(err))
  } finally {
    recalling.value = false
  }
}

/** 把撤回结果说清楚：撤回来了几个，谁没撤回来、为什么。 */
async function showRecallResult(recipients: MailRecallRecipient[]) {
  const failed = recipients.filter((item) => !item.recalled)
  const lines = recipients.map((item) =>
    item.recalled
      ? `${item.address}：${t('mail.recallDone')}`
      : `${item.address}：${item.reason || t('mail.recallFailed')}`,
  )
  if (failed.length === 0) {
    ElMessage.success(t('mail.recallAllDone'))
    return
  }
  await ElMessageBox.alert(lines.join('\n'), t('mail.recallPartialTitle'), {
    confirmButtonText: t('common.confirm'),
    closeOnClickModal: false,
    type: 'warning',
  }).catch(() => undefined)
}

function replyAll() {
  const current = message.value
  if (!current) return
  mail.setDraft(buildReplyDraft(current, quoteLabels.value))
  router.push({ name: 'mail-compose' })
}

function forward() {
  const current = message.value
  if (!current) return
  mail.setDraft(buildForwardDraft(current, quoteLabels.value))
  router.push({ name: 'mail-compose' })
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success(t('mail.copied'))
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

onMounted(async () => {
  await Promise.all([mail.loadFolders(), load()])
  await loadNeighbors()
})

// 切到另一封邮件：重新读邮件与它的前后邻居。
watch(
  () => route.params.id,
  async () => {
    prevTarget.value = null
    nextTarget.value = null
    await load()
    await loadNeighbors()
  },
)
</script>

<template>
  <div class="message-detail-view">
    <div class="letter-toolbar">
      <div class="letter-toolbar__group">
        <ElButton text :icon="ArrowLeft" @click="backToList">{{ t('mail.backToInbox') }}</ElButton>
        <ElButton :icon="Promotion" @click="replyAll">{{ t('mail.replyAll') }}</ElButton>
        <ElButton :icon="Share" @click="forward">{{ t('mail.forward') }}</ElButton>

        <ElDropdown @command="(command: string) => setRead(command === 'read')">
          <ElButton :icon="View">
            {{ t('mail.markAs') }}
            <el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </ElButton>
          <template #dropdown>
            <ElDropdownMenu>
              <ElDropdownItem command="read">{{ t('mail.markRead') }}</ElDropdownItem>
              <ElDropdownItem command="unread">{{ t('mail.markUnread') }}</ElDropdownItem>
            </ElDropdownMenu>
          </template>
        </ElDropdown>

        <ElDropdown @command="(command: string) => { moveTarget = command; openMove() }">
          <ElButton :icon="FolderOpened">
            {{ t('mail.moveTo') }}
            <el-icon class="el-icon--right"><ArrowDown /></el-icon>
          </ElButton>
          <template #dropdown>
            <ElDropdownMenu>
              <ElDropdownItem v-for="option in folderOptions" :key="option.key" :command="option.key">
                {{ option.label }}
              </ElDropdownItem>
            </ElDropdownMenu>
          </template>
        </ElDropdown>

        <ElButton type="danger" :icon="Delete" @click="deleting = true">{{ t('common.delete') }}</ElButton>

        <ElButton
          v-if="isSent && !isRecalled"
          :icon="RefreshLeft"
          :loading="recalling"
          @click="recall"
        >
          {{ t('mail.recall') }}
        </ElButton>
      </div>

      <div class="letter-toolbar__group letter-toolbar__group--end">
        <ElButton text :disabled="!prevTarget || neighborBusy" @click="goTo(prevTarget)">
          {{ t('mail.previousMessage') }}
        </ElButton>
        <ElButton text :disabled="!nextTarget || neighborBusy" @click="goTo(nextTarget)">
          {{ t('mail.nextMessage') }}
        </ElButton>
      </div>
    </div>

    <p v-if="loadError" class="message-detail-view__error">
      {{ t('mail.loadFailed') }}：{{ loadError }}
      <ElButton size="small" @click="load">{{ t('mail.retry') }}</ElButton>
    </p>

    <template v-else-if="message">
      <article class="letter app-panel">
        <header class="letter__head">
          <h1 class="letter__subject">
            <span v-if="!message.is_read" class="letter__unread-dot" aria-hidden="true" />
            {{ message.subject || t('mail.noSubject') }}
          </h1>

          <div class="letter__parties">
            <span class="letter__monogram" aria-hidden="true">{{ senderMonogram }}</span>

            <div class="letter__party">
              <p class="letter__line">
                <span class="letter__label">{{ t('mail.sender') }}</span>
                <span class="letter__name">{{ message.from_name || message.from_address }}</span>
                <span class="letter__address app-mono">&lt;{{ message.from_address }}&gt;</span>
              </p>
              <p class="letter__line">
                <span class="letter__label">{{ t('mail.recipient') }}</span>
                <span v-for="(address, index) in allRecipients" :key="address" class="letter__address">
                  {{ address }}<span v-if="index < allRecipients.length - 1" class="letter__separator">,</span>
                </span>
              </p>
              <p v-if="message.reply_to" class="letter__line">
                <span class="letter__label">{{ t('mail.replyTo') }}</span>
                <span class="letter__address app-mono">{{ message.reply_to }}</span>
              </p>
            </div>

            <div class="letter__meta">
              <time class="letter__time app-mono">
                {{ formatDateTime(message.received_at || message.sent_at || message.created_at) }}
              </time>
              <ElDropdown @command="(command: string) => copyText(command)">
                <ElButton text size="small">{{ t('mail.moreActions') }}</ElButton>
                <template #dropdown>
                  <ElDropdownMenu>
                    <ElDropdownItem :command="message.from_address">
                      {{ t('mail.copySenderAddress') }}
                    </ElDropdownItem>
                    <ElDropdownItem
                      v-for="address in allRecipients"
                      :key="address"
                      :command="address"
                    >
                      {{ t('mail.copyRecipientAddress', { address }) }}
                    </ElDropdownItem>
                  </ElDropdownMenu>
                </template>
              </ElDropdown>
            </div>
          </div>

          <p v-if="attachments.length" class="letter__attachments">
            <span class="letter__label">{{ t('mail.attachments') }}</span>
            <span v-for="attachment in attachments" :key="String(attachment.id)" class="letter__attachment">
              <Paperclip class="letter__attachment-icon" />
              <a
                class="letter__attachment-link"
                :href="attachmentDownloadUrl(message.id, attachment.id)"
                :download="attachment.filename"
              >
                {{ attachment.filename }}
              </a>
              <span class="app-mono letter__attachment-size">{{ formatFileSize(attachment.size_bytes) }}</span>
            </span>
          </p>
        </header>

        <div v-if="isSent" class="letter__delivery">
          <span class="letter__delivery-state" :class="{ 'letter__delivery-state--failed': message.delivery_error }">
            {{ t('mail.deliveryStatus') }}：
            {{ message.delivery_error ? t('mail.deliveryFailed', { reason: message.delivery_error }) : t('mail.deliverySucceeded') }}
          </span>
          <ElButton text size="small" @click="deliveryDetailOpen = !deliveryDetailOpen">
            {{ deliveryDetailOpen ? t('mail.hideDeliveryDetail') : t('mail.showDeliveryDetail') }}
          </ElButton>
          <span v-if="isRecalled" class="letter__recalled">{{ t('mail.recalledBadge') }}</span>

          <dl v-if="deliveryDetailOpen" class="letter__delivery-detail">
            <dt>{{ t('mail.sentAt') }}</dt>
            <dd class="app-mono">{{ formatDateTime(message.sent_at || message.created_at) }}</dd>
            <dt>{{ t('mail.size') }}</dt>
            <dd class="app-mono">{{ formatFileSize(message.size_bytes) }}</dd>
            <dt>Message-ID</dt>
            <dd class="app-mono">{{ message.message_id }}</dd>
          </dl>
        </div>

        <div class="letter__body">
          <MailBody :message="message" />
        </div>
      </article>
    </template>

    <ElDialog
      :model-value="moving"
      :title="t('mail.moveTitle')"
      width="420px"
      :close-on-click-modal="false"
      @update:model-value="(value: boolean) => { if (!value) moving = false }"
    >
      <ElSelect v-model="moveTarget" class="message-detail-view__move-select" :placeholder="t('mail.moveTo')">
        <ElOption
          v-for="option in folderOptions"
          :key="option.key"
          :label="option.label"
          :value="option.key"
        />
      </ElSelect>
      <template #footer>
        <ElButton :disabled="moveBusy" @click="moving = false">{{ t('common.cancel') }}</ElButton>
        <ElButton type="primary" :loading="moveBusy" @click="confirmMove">
          {{ t('common.confirm') }}
        </ElButton>
      </template>
    </ElDialog>

    <DeleteConfirmDialog
      :model-value="deleting"
      :title="t('mail.deleteTitle')"
      :message="inDeletedFolder ? t('mail.purgeMessage') : t('mail.deleteMessage')"
      :loading="deleteBusy"
      @update:model-value="(value: boolean) => { deleting = value }"
      @confirm="confirmDelete"
    />
  </div>
</template>

<style scoped>
.message-detail-view {
  display: flex;
  flex-direction: column;
  min-height: 100%;
  gap: 10px;
}

.message-detail-view__error {
  margin: 0;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.message-detail-view__move-select {
  width: 100%;
}

/* ── 工具条 ── */

.letter-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}

.letter-toolbar__group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
}

/* ── 信头 ── */

.letter {
  padding: 0;
  overflow: hidden;
}

.letter__head {
  padding: 16px 20px 12px;
  border-bottom: 1px solid var(--app-line-soft);
}

.letter__subject {
  display: flex;
  align-items: baseline;
  gap: 8px;
  margin: 0 0 10px;
  color: var(--app-ink);
  font-size: 20px;
  font-weight: 650;
  letter-spacing: -0.01em;
  line-height: 1.35;
  overflow-wrap: anywhere;
}

/* 未读：主题前一枚青色点。 */
.letter__unread-dot {
  flex-shrink: 0;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--app-signal);
}

.letter__parties {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: start;
  gap: 12px;
}

/* 发件人缩写：像信封上的邮戳方章。 */
.letter__monogram {
  display: grid;
  place-items: center;
  width: 38px;
  height: 38px;
  border: 1px solid var(--app-signal);
  border-radius: 50%;
  background: var(--app-signal-soft);
  color: var(--app-signal);
  font-family: var(--app-font-mono);
  font-size: 14px;
  font-weight: 700;
}

.letter__party {
  min-width: 0;
}

.letter__line {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px;
  margin: 0 0 4px;
  font-size: 13px;
  line-height: 1.6;
}

.letter__label {
  flex-shrink: 0;
  color: var(--app-ink-muted);
  font-size: 12px;
}

.letter__name {
  color: var(--app-ink);
  font-weight: 600;
}

.letter__address {
  color: var(--app-ink-regular);
  overflow-wrap: anywhere;
}

.letter__separator {
  margin-right: 4px;
  color: var(--app-ink-faint);
}

.letter__meta {
  display: flex;
  flex-direction: column;
  align-items: flex-end;
  gap: 4px;
}

.letter__time {
  color: var(--app-ink-muted);
  font-size: 12px;
  white-space: nowrap;
}

/* ── 附件 ── */

.letter__attachments {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  margin: 10px 0 0;
  font-size: 13px;
}

.letter__attachment {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 3px 10px;
  border: 1px solid var(--app-line);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
}

.letter__attachment-icon {
  width: 13px;
  height: 13px;
  color: var(--app-ink-muted);
}

.letter__attachment-link {
  color: var(--app-signal);
  max-width: 240px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.letter__attachment-size {
  color: var(--app-ink-muted);
  font-size: 11.5px;
}

/* ── 投递状态 ── */

.letter__delivery {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  padding: 8px 20px;
  border-bottom: 1px solid var(--app-line-soft);
  background: var(--app-surface-sunken);
  font-size: 13px;
}

.letter__delivery-state {
  color: var(--app-ink-regular);
}

.letter__delivery-state--failed {
  color: var(--el-color-error);
}

.letter__recalled {
  padding: 1px 8px;
  border: 1px solid var(--app-signal);
  border-radius: var(--app-radius-sm);
  color: var(--app-signal);
  font-size: 12px;
}

.letter__delivery-detail {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 2px 12px;
  width: 100%;
  margin: 4px 0 0;
  font-size: 12px;
}

.letter__delivery-detail dt {
  color: var(--app-ink-muted);
}

.letter__delivery-detail dd {
  margin: 0;
  color: var(--app-ink-regular);
  overflow-wrap: anywhere;
}

/* ── 正文 ── */

.letter__body {
  padding: 18px 20px 22px;
}

@media (max-width: 720px) {
  .letter__parties {
    grid-template-columns: auto minmax(0, 1fr);
  }

  .letter__meta {
    grid-column: 1 / -1;
    align-items: flex-start;
  }
}
</style>
