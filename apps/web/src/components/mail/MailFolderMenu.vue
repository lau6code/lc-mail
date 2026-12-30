<script setup lang="ts">
/** 侧栏里的邮件子菜单：列出各文件夹，点一项切到该文件夹的邮件列表；右键出操作菜单。 */
import { ElMenuItem, ElMessage, ElMessageBox, ElSubMenu } from 'element-plus'
import { Message } from '@element-plus/icons-vue'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'

import { errorMessageFrom } from '@/api/errorMessages'
import { SYSTEM_FOLDER_LABEL_KEYS, SYSTEM_FOLDER_NAMES } from '@/api/mail'
import { useMailStore } from '@/stores/mail'
import ContextMenu, { type ContextMenuItem } from '@/components/ContextMenu.vue'
import FolderNameDialog from '@/components/mail/FolderNameDialog.vue'
import type { MailFolder } from '@/types'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const mail = useMailStore()

/** 菜单项：系统文件夹用固定名字，自定义文件夹用十进制 ID。 */
interface MenuEntry {
  key: string
  label: string
  /** 系统文件夹不能改名、删除，也不能有子文件夹。 */
  system: boolean
  /** 自定义文件夹的层级深度，0 是顶层。 */
  depth: number
  /** 未读邮件数（父文件夹含子文件夹）；只有收件箱与自定义文件夹会带数字。 */
  unread: number
}

const menuVisible = ref(false)
const menuX = ref(0)
const menuY = ref(0)
/** 右键命中的菜单项；null = 在「邮件」菜单上右键（新增顶层文件夹）。 */
const menuTarget = ref<MenuEntry | null>(null)

const dialogVisible = ref(false)
/** 正在重命名的文件夹；null = 新建。 */
const editingFolder = ref<MailFolder | null>(null)
/** 新建时的父文件夹 ID；0 = 顶层。 */
const parentFolderId = ref(0)
const dialogBusy = ref(false)

onMounted(() => {
  void mail.loadFolders()
  void mail.refreshFolderStats()
})

/** 未读数超过 99 只显示 99+，具体数字在悬停提示里。 */
function formatUnreadCount(count: number): string {
  return count > 99 ? '99+' : String(count)
}

/** 自定义文件夹按父子关系排成带深度的列表：父文件夹后面紧跟它的子文件夹。 */
const customEntries = computed<MenuEntry[]>(() => {
  const folders = mail.customFolders
  const children = new Map<number, MailFolder[]>()
  for (const folder of folders) {
    const parentId = Number(folder.parent_id ?? 0)
    const bucket = children.get(parentId) ?? []
    bucket.push(folder)
    children.set(parentId, bucket)
  }
  const entries: MenuEntry[] = []
  const walk = (parentId: number, depth: number) => {
    for (const folder of children.get(parentId) ?? []) {
      entries.push({
        key: String(folder.id),
        label: folder.name,
        system: false,
        depth,
        unread: mail.unreadCounts.get(String(folder.id)) ?? 0,
      })
      walk(Number(folder.id), depth + 1)
    }
  }
  walk(0, 0)
  return entries
})

const entries = computed<MenuEntry[]>(() => [
  ...SYSTEM_FOLDER_NAMES.map((name) => ({
    key: name,
    label: t(SYSTEM_FOLDER_LABEL_KEYS[name]),
    system: true,
    depth: 0,
    // 角标只给收件箱与自定义文件夹：其余系统文件夹的未读不打扰侧栏。
    unread: name === 'inbox' ? (mail.unreadCounts.get(name) ?? 0) : 0,
  })),
  ...customEntries.value,
])

const dialogTitle = computed(() =>
  editingFolder.value ? t('mail.renameFolder') : t('mail.newFolder'),
)

/** 右键菜单的可选项：系统文件夹只给已读与清空，自定义文件夹给全套。 */
const menuItems = computed<ContextMenuItem[]>(() => {
  const target = menuTarget.value
  if (!target) return [{ key: 'new', label: t('mail.folderMenuNew') }]
  const items: ContextMenuItem[] = []
  if (!target.system) {
    items.push({ key: 'new-sub', label: t('mail.folderMenuNewSub') })
    items.push({ key: 'rename', label: t('mail.folderMenuRename') })
    items.push({ key: 'delete', label: t('mail.folderMenuDelete'), danger: true })
  }
  items.push({ key: 'mark-read', label: t('mail.folderMenuMarkRead') })
  items.push({ key: 'clear', label: t('mail.folderMenuClear'), danger: true })
  return items
})

function openMenu(event: MouseEvent, target: MenuEntry | null) {
  event.preventDefault()
  menuX.value = event.clientX
  menuY.value = event.clientY
  menuTarget.value = target
  menuVisible.value = true
}

function closeMenu() {
  menuVisible.value = false
  menuTarget.value = null
}

/** 在「邮件」菜单上右键：新增顶层文件夹。 */
function onMenuTitleContextMenu(event: MouseEvent) {
  openMenu(event, null)
}

async function onMenuSelect(key: string) {
  const target = menuTarget.value
  closeMenu()
  if (!target) {
    if (key === 'new') openCreate(0)
    return
  }
  switch (key) {
    case 'new-sub':
      openCreate(Number(target.key))
      break
    case 'rename': {
      const folder = mail.customFolders.find((item) => String(item.id) === target.key)
      if (!folder) {
        ElMessage.error(t('mail.folderNotFound'))
        return
      }
      editingFolder.value = folder
      parentFolderId.value = 0
      dialogVisible.value = true
      break
    }
    case 'delete':
      await deleteFolder(target)
      break
    case 'mark-read':
      await markFolderRead(target)
      break
    case 'clear':
      await clearFolder(target)
      break
  }
}

function openCreate(parentId: number) {
  editingFolder.value = null
  parentFolderId.value = parentId
  dialogVisible.value = true
}

async function submitName(name: string) {
  dialogBusy.value = true
  try {
    if (editingFolder.value) {
      await mail.renameFolder(editingFolder.value.id, name)
      ElMessage.success(t('mail.folderRenamed'))
    } else {
      await mail.createFolder(name, parentFolderId.value)
      ElMessage.success(t('mail.folderCreated'))
    }
    dialogVisible.value = false
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    dialogBusy.value = false
  }
}

async function deleteFolder(target: MenuEntry) {
  try {
    await ElMessageBox.confirm(
      t('mail.folderDeleteMessage', { name: target.label }),
      t('mail.folderDeleteTitle'),
      {
        type: 'warning',
        confirmButtonText: t('common.delete'),
        cancelButtonText: t('common.cancel'),
        closeOnClickModal: false,
      },
    )
  } catch {
    return
  }

  try {
    await mail.deleteFolder(target.key)
    ElMessage.success(t('mail.folderDeleted'))
    await leaveIfCurrentFolder(target.key)
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

async function clearFolder(target: MenuEntry) {
  try {
    await ElMessageBox.confirm(
      t('mail.folderClearMessage', { name: target.label }),
      t('mail.folderClearTitle'),
      {
        type: 'warning',
        confirmButtonText: t('mail.folderMenuClear'),
        cancelButtonText: t('common.cancel'),
        closeOnClickModal: false,
      },
    )
  } catch {
    return
  }

  try {
    await mail.clearFolder(target.key)
    ElMessage.success(t('mail.folderCleared'))
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

async function markFolderRead(target: MenuEntry) {
  try {
    await mail.markFolderRead(target.key)
    ElMessage.success(t('mail.folderMarkedRead'))
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

/** 删掉的正是当前正在看的文件夹时回到收件箱，免得停在一个不存在的文件夹上。 */
async function leaveIfCurrentFolder(folderKey: string) {
  if (route.query.folder !== folderKey) return
  await router.push({ name: 'mail-inbox' })
}
</script>

<template>
  <ElSubMenu index="/mail">
    <template #title>
      <el-icon><Message /></el-icon>
      <span
        class="app-sidebar__label"
        :title="t('route.mailInbox')"
        @contextmenu="onMenuTitleContextMenu"
      >
        {{ t('route.mailInbox') }}
      </span>
    </template>
    <ElMenuItem
      v-for="entry in entries"
      :key="entry.key"
      :index="`/mail?folder=${entry.key}`"
      @contextmenu="(event: MouseEvent) => openMenu(event, entry)"
    >
      <span
        class="app-sidebar__label"
        :style="{ paddingLeft: `${entry.depth * 14}px` }"
        :title="entry.label"
      >
        {{ entry.label }}
      </span>
      <span
        v-if="entry.unread > 0"
        class="folder-menu__unread"
        :title="t('mail.unreadCount', { count: entry.unread })"
      >
        {{ formatUnreadCount(entry.unread) }}
      </span>
    </ElMenuItem>
    <ElMenuItem index="/mail/reject-rules">
      <span class="app-sidebar__label" :title="t('route.mailUserRejectRules')">
        {{ t('route.mailUserRejectRules') }}
      </span>
    </ElMenuItem>
    <ElMenuItem v-if="mail.error" index="/mail?folder=load-error" disabled>
      <span class="app-sidebar__label" :title="mail.error">{{ mail.error }}</span>
    </ElMenuItem>
    <!-- 文件夹列表也失败时上面那条已经把原因说过了，不重复贴一条。 -->
    <ElMenuItem v-else-if="mail.statsError" index="/mail?folder=stats-error" disabled>
      <span class="app-sidebar__label" :title="mail.statsError">{{ mail.statsError }}</span>
    </ElMenuItem>
  </ElSubMenu>

  <ContextMenu
    :visible="menuVisible"
    :x="menuX"
    :y="menuY"
    :items="menuItems"
    @select="onMenuSelect"
    @close="closeMenu"
  />

  <FolderNameDialog
    v-model="dialogVisible"
    :title="dialogTitle"
    :initial-name="editingFolder?.name ?? ''"
    :submitting="dialogBusy"
    @submit="submitName"
  />
</template>

<style scoped>
/* 未读角标：实底信号色小胶囊。选中项的底色是 signal-soft，
   再用 soft 胶囊会分不出来，所以这里用实底配白字。 */
.folder-menu__unread {
  flex-shrink: 0;
  min-width: 20px;
  height: 18px;
  margin-left: 6px;
  padding: 0 6px;
  border-radius: 9px;
  background: var(--app-signal);
  color: var(--el-color-white);
  font-family: var(--app-font-mono);
  font-size: 11px;
  line-height: 18px;
  text-align: center;
}
</style>
