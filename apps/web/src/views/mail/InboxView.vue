<script setup lang="ts">
/** 收件箱页：左侧自定义文件夹管理、右侧邮件列表；支持关键词搜索、标记已读、移动与删除。 */
import {
  ElButton,
  ElDialog,
  ElInput,
  ElMessage,
  ElOption,
  ElPagination,
  ElSelect,
} from 'element-plus'
import { Delete, EditPen, FolderOpened, Refresh, Search, Setting, View } from '@element-plus/icons-vue'
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

import { errorMessageFrom } from '@/api/errorMessages'
import {
  batchMessages,
  deleteMessage,
  listMessages,
  markMessageRead,
  moveMessage,
  SYSTEM_FOLDER_LABEL_KEYS,
  SYSTEM_FOLDER_NAMES,
} from '@/api/mail'
import { useMailStore } from '@/stores/mail'
import DeleteConfirmDialog from '@/components/dialogs/DeleteConfirmDialog.vue'
import IconButton from '@/components/IconButton.vue'
import MailTable from '@/components/mail/MailTable.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import type { BatchMessageAction, MailMessage } from '@/types'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const mail = useMailStore()

/** 文件夹键来自路由查询参数：侧栏的邮件子菜单切文件夹，写信成功后跳到已发送文件夹。 */
const activeFolder = ref(typeof route.query.folder === 'string' ? route.query.folder : 'inbox')

/** 「已删除」里的邮件再删是彻底删除，确认与提示文案要跟移入已删除区分开。 */
const inDeletedFolder = computed(() => activeFolder.value === 'deleted')

const messages = ref<MailMessage[]>([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)

/** 已提交的关键词；输入框里的内容在回车或点搜索前不生效。 */
const keyword = ref('')
const keywordInput = ref('')
/** 后端列表端点没有未读过滤参数，未读筛选只作用于当前页。 */
const unreadOnly = ref(false)

const loading = ref(false)
const loadError = ref('')

const deleting = ref<MailMessage | null>(null)
const deleteBusy = ref(false)

const moving = ref<MailMessage | null>(null)
const moveTarget = ref('')
const moveBusy = ref(false)

/** 批量操作：勾选的邮件（只限当前页）。 */
const tableRef = ref<InstanceType<typeof MailTable>>()
const selected = ref<MailMessage[]>([])
/** 批量移动的目标文件夹。 */
const batchMoveOpen = ref(false)
const batchMoveTarget = ref('')
/** 批量删除的确认框。 */
const batchDeleteOpen = ref(false)
const batchBusy = ref(false)

/** 移动目标下拉框的选项：系统文件夹用固定名字，自定义文件夹用用户起的名字。 */
const folderOptions = computed(() => [
  ...SYSTEM_FOLDER_NAMES.map((name) => ({
    key: name,
    label: t(SYSTEM_FOLDER_LABEL_KEYS[name]),
  })),
  ...mail.customFolders.map((folder) => ({ key: String(folder.id), label: folder.name })),
])

/** 当前文件夹的名字：系统文件夹用界面文案，自定义文件夹用用户起的名字。 */
const currentFolderLabel = computed(() => {
  const labelKey = SYSTEM_FOLDER_LABEL_KEYS[activeFolder.value]
  if (labelKey) return t(labelKey)
  const custom = mail.customFolders.find((folder) => String(folder.id) === activeFolder.value)
  return custom?.name ?? t(SYSTEM_FOLDER_LABEL_KEYS.inbox)
})

const visibleMessages = computed(() =>
  unreadOnly.value ? messages.value.filter((message) => !message.is_read) : messages.value,
)

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const result = await listMessages({
      folder: activeFolder.value,
      page: page.value,
      pageSize: pageSize.value,
      keyword: keyword.value,
    })
    messages.value = result.items
    total.value = result.total
    clearSelection()
  } catch (err) {
    loadError.value = errorMessageFrom(err)
    messages.value = []
    total.value = 0
  } finally {
    loading.value = false
  }
}

function applySearch() {
  keyword.value = keywordInput.value.trim()
  page.value = 1
  void load()
}

/** 全选：把当前页（筛选后）的邮件全勾上。 */
function selectAll() {
  visibleMessages.value.forEach((message) => tableRef.value?.toggleRowSelection(message, true))
}

/** 全不选：清空勾选。 */
function unselectAll() {
  clearSelection()
}

/** 反选：勾上的变没勾上的，没勾上的勾上；只作用于当前页。 */
function invertSelection() {
  const current = new Set(selected.value.map((message) => message.id))
  visibleMessages.value.forEach((message) => {
    tableRef.value?.toggleRowSelection(message, !current.has(message.id))
  })
}

/** 勾选变化：记录当前选中的邮件。 */
function onSelectionChange(messages: MailMessage[]) {
  selected.value = messages
}

/** 翻页、换文件夹或重新加载后清空勾选：批量操作只针对当前页。 */
function clearSelection() {
  selected.value = []
  tableRef.value?.clearSelection()
}

async function runBatch(action: BatchMessageAction, folder?: string) {
  const ids = selected.value.map((message) => message.id)
  if (ids.length === 0) return
  batchBusy.value = true
  try {
    const result = await batchMessages(ids, action, folder)
    ElMessage.success(t('mail.batchDone', { count: result.affected }))
    clearSelection()
    await load()
    void mail.refreshFolderStats()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    batchBusy.value = false
  }
}

function openBatchMove() {
  batchMoveTarget.value = 'deleted'
  batchMoveOpen.value = true
}

async function confirmBatchMove() {
  if (!batchMoveTarget.value) return
  await runBatch('move', batchMoveTarget.value)
  batchMoveOpen.value = false
}

async function confirmBatchDelete() {
  await runBatch('delete')
  batchDeleteOpen.value = false
}

async function toggleRead(message: MailMessage) {
  try {
    await markMessageRead(message.id, !message.is_read)
    await load()
    void mail.refreshFolderStats()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

async function confirmDelete() {
  const target = deleting.value
  if (!target) return
  deleteBusy.value = true
  try {
    await deleteMessage(target.id)
    ElMessage.success(t(inDeletedFolder.value ? 'mail.purgedSuccess' : 'mail.deletedSuccess'))
    deleting.value = null
    await load()
    void mail.refreshFolderStats()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    deleteBusy.value = false
  }
}

function openMove(message: MailMessage) {
  moving.value = message
  moveTarget.value = 'deleted'
}

/**
 * 打开一封邮件：把列表的定位信息一起带过去，详情页据此找上一封与下一封。
 */
function openMessage(message: MailMessage) {
  router.push({
    name: 'mail-message',
    params: { id: String(message.id) },
    query: {
      folder: activeFolder.value,
      page: page.value,
      pageSize: pageSize.value,
      keyword: keyword.value,
      unread: unreadOnly.value ? '1' : '',
    },
  })
}

async function confirmMove() {
  const target = moving.value
  if (!target || !moveTarget.value) return
  moveBusy.value = true
  try {
    await moveMessage(target.id, moveTarget.value)
    ElMessage.success(t('mail.moved'))
    moving.value = null
    await load()
    void mail.refreshFolderStats()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    moveBusy.value = false
  }
}

/** 头部刷新按钮：邮件列表和侧栏未读角标一起取最新。 */
function refreshAll() {
  void mail.refreshFolderStats()
  void load()
}

onMounted(async () => {
  await Promise.all([mail.loadFolders(), load()])
})

// 列表内容变了（翻页、换筛选、重新加载）就清空勾选：
// 勾着的邮件要是已经不在列表里，批量操作会动到用户看不见的邮件。
watch(visibleMessages, () => {
  clearSelection()
})

// 侧栏里的清空、全部已读等操作改了邮件列表，跟着刷新一次。
watch(
  () => mail.revision,
  () => {
    void load()
  },
)

// 侧栏切文件夹会改写 ?folder=；没有参数时回到收件箱。
watch(
  () => route.query.folder,
  (folder) => {
    const next = typeof folder === 'string' && folder !== '' ? folder : 'inbox'
    if (next === activeFolder.value) return
    activeFolder.value = next
    page.value = 1
    void load()
  },
)
</script>

<template>
  <div class="inbox-view">
    <PageHeader :title="currentFolderLabel" :description="t('mail.subtitle')">
      <IconButton :label="t('common.refresh')" :icon="Refresh" size="small" @click="refreshAll" />
    </PageHeader>

    <div class="inbox-view__layout">
      <section class="inbox-view__list">
        <div class="inbox-view__toolbar">
          <ElInput
            v-model="keywordInput"
            class="inbox-view__search"
            :placeholder="t('mail.searchPlaceholder')"
            clearable
            @keyup.enter="applySearch"
            @clear="applySearch"
          />
          <ElButton :icon="Search" :loading="loading" @click="applySearch">
            {{ t('mail.search') }}
          </ElButton>
          <ElButton
            :type="unreadOnly ? 'primary' : 'default'"
            @click="unreadOnly = !unreadOnly"
          >
            {{ t('mail.allUnread') }}
          </ElButton>
          <ElButton :icon="Setting" @click="$router.push({ name: 'mail-rules' })">
            {{ t('mail.rules') }}
          </ElButton>
          <ElButton type="primary" :icon="EditPen" @click="$router.push({ name: 'mail-compose' })">
            {{ t('mail.compose') }}
          </ElButton>
        </div>
        <div class="inbox-view__select-bar">
          <ElButton size="small" @click="selectAll">{{ t('mail.selectAll') }}</ElButton>
          <ElButton size="small" @click="unselectAll">{{ t('mail.unselectAll') }}</ElButton>
          <ElButton size="small" @click="invertSelection">{{ t('mail.invertSelection') }}</ElButton>
        </div>

        <div v-if="selected.length > 0" class="inbox-view__batch">
          <span class="inbox-view__batch-count">
            {{ t('mail.batchSelected', { count: selected.length }) }}
          </span>
          <ElButton :icon="View" :loading="batchBusy" @click="runBatch('read')">
            {{ t('mail.batchMarkRead') }}
          </ElButton>
          <ElButton :icon="View" :loading="batchBusy" @click="runBatch('unread')">
            {{ t('mail.batchMarkUnread') }}
          </ElButton>
          <ElButton :icon="FolderOpened" :loading="batchBusy" @click="openBatchMove">
            {{ t('mail.batchMove') }}
          </ElButton>
          <ElButton :icon="Delete" type="danger" :loading="batchBusy" @click="batchDeleteOpen = true">
            {{ t('mail.batchDelete') }}
          </ElButton>
        </div>

        <p v-if="unreadOnly" class="inbox-view__hint">{{ t('mail.unreadFilterScope') }}</p>

        <p v-if="loadError" class="inbox-view__error">
          {{ t('mail.loadFailed') }}：{{ loadError }}
          <ElButton size="small" @click="load">{{ t('mail.retry') }}</ElButton>
        </p>

        <template v-else>
          <MailTable
            ref="tableRef"
            :messages="visibleMessages"
            :loading="loading"
            @open="openMessage"
            @toggle-read="toggleRead"
            @move="openMove"
            @remove="deleting = $event"
            @selection-change="onSelectionChange"
          />

          <ElPagination
            v-model:current-page="page"
            v-model:page-size="pageSize"
            class="inbox-view__pager"
            layout="prev, pager, next, sizes, total"
            :page-sizes="[10, 20, 50, 100]"
            :total="total"
            @current-change="load"
            @size-change="load"
          />
          <p class="inbox-view__total">{{ t('mail.total', { count: total }) }}</p>
        </template>
      </section>
    </div>

    <ElDialog
      :model-value="moving !== null"
      :title="t('mail.moveTitle')"
      width="420px"
      :close-on-click-modal="false"
      @update:model-value="(value: boolean) => { if (!value) moving = null }"
    >
      <ElSelect v-model="moveTarget" class="inbox-view__move-select" :placeholder="t('mail.moveTo')">
        <ElOption
          v-for="option in folderOptions"
          :key="option.key"
          :label="option.label"
          :value="option.key"
        />
      </ElSelect>
      <template #footer>
        <ElButton :disabled="moveBusy" @click="moving = null">{{ t('common.cancel') }}</ElButton>
        <ElButton type="primary" :loading="moveBusy" @click="confirmMove">
          {{ t('common.confirm') }}
        </ElButton>
      </template>
    </ElDialog>

    <ElDialog
      v-model="batchMoveOpen"
      :title="t('mail.moveTitle')"
      width="420px"
      :close-on-click-modal="false"
    >
      <ElSelect v-model="batchMoveTarget" class="inbox-view__move-select" :placeholder="t('mail.moveTo')">
        <ElOption
          v-for="option in folderOptions"
          :key="option.key"
          :label="option.label"
          :value="option.key"
        />
      </ElSelect>
      <template #footer>
        <ElButton :disabled="batchBusy" @click="batchMoveOpen = false">{{ t('common.cancel') }}</ElButton>
        <ElButton type="primary" :loading="batchBusy" @click="confirmBatchMove">
          {{ t('common.confirm') }}
        </ElButton>
      </template>
    </ElDialog>

    <DeleteConfirmDialog
      v-model="batchDeleteOpen"
      :title="t('mail.batchDeleteTitle')"
      :message="
        inDeletedFolder
          ? t('mail.batchPurgeMessage', { count: selected.length })
          : t('mail.batchDeleteMessage', { count: selected.length })
      "
      :loading="batchBusy"
      @confirm="confirmBatchDelete"
    />

    <DeleteConfirmDialog
      :model-value="deleting !== null"
      :title="t('mail.deleteTitle')"
      :message="inDeletedFolder ? t('mail.purgeMessage') : t('mail.deleteMessage')"
      :loading="deleteBusy"
      @update:model-value="(value: boolean) => { if (!value) deleting = null }"
      @confirm="confirmDelete"
    />
  </div>
</template>

<style scoped>
.inbox-view__layout {
  display: grid;
  grid-template-columns: 1fr;
  gap: 16px;
  align-items: start;
}

.inbox-view__toolbar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}

.inbox-view__search {
  max-width: 320px;
}

.inbox-view__select-bar {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
}

.inbox-view__batch {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 10px;
  padding: 8px 12px;
  border-left: 3px solid var(--app-signal);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
}

.inbox-view__batch-count {
  margin-right: auto;
  color: var(--app-ink-regular);
  font-size: 13px;
}

.inbox-view__hint {
  margin: 0 0 10px;
  color: var(--app-ink-muted);
  font-size: 12px;
}

.inbox-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.inbox-view__pager {
  margin-top: 12px;
  justify-content: flex-end;
}

.inbox-view__total {
  margin: 4px 0 0;
  color: var(--app-ink-muted);
  font-size: 12px;
  text-align: right;
}

.inbox-view__move-select {
  width: 100%;
}
</style>
