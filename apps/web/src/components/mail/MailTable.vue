<script setup lang="ts">
/** 邮件列表表格：点行进详情，行内做标记已读/移动/删除。 */
import { ElTable, ElTableColumn, ElTag, type TableInstance } from 'element-plus'
import { Delete, FolderOpened, Paperclip, View } from '@element-plus/icons-vue'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'

import IconButton from '@/components/IconButton.vue'
import type { MailMessage } from '@/types'
import { formatDateTime } from '@/utils/datetime'

const props = defineProps<{
  messages: MailMessage[]
  loading?: boolean
}>()

const emit = defineEmits<{
  open: [message: MailMessage]
  toggleRead: [message: MailMessage]
  move: [message: MailMessage]
  remove: [message: MailMessage]
  selectionChange: [messages: MailMessage[]]
}>()

const { t } = useI18n()

const tableRef = ref<TableInstance>()

/** 翻页或换文件夹后清空勾选：批量操作只针对当前页。 */
function clearSelection() {
  tableRef.value?.clearSelection()
}

/** 勾选或取消勾选指定邮件：全选与反选都要按行改，表格头部的勾选框管不了反选。 */
function toggleRowSelection(message: MailMessage, selected: boolean) {
  tableRef.value?.toggleRowSelection(message, selected)
}

defineExpose({ clearSelection, toggleRowSelection })

/** 收信时间优先；发信邮件没有收信时间，退回发送时间。 */
function messageTime(message: MailMessage): number {
  return message.received_at || message.sent_at || message.created_at
}
</script>

<template>
  <ElTable
    ref="tableRef"
    v-loading="loading"
    :data="messages"
    :empty-text="t('mail.empty')"
    @row-click="(row: MailMessage) => emit('open', row)"
    @selection-change="(rows: MailMessage[]) => emit('selectionChange', rows)"
  >
    <ElTableColumn type="selection" width="46" />
    <ElTableColumn :label="t('mail.readStatus')" width="90">
      <template #default="{ row }">
        <span v-if="!(row as MailMessage).is_read" class="mail-table__unread-dot" :title="t('mail.unread')"></span>
        <span v-else class="mail-table__read">{{ t('mail.read') }}</span>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('mail.sender')" min-width="180" show-overflow-tooltip>
      <template #default="{ row }">
        <span class="mail-table__sender">{{ (row as MailMessage).from_name }}</span>
        <span class="mail-table__address">{{ (row as MailMessage).from_address }}</span>
      </template>
    </ElTableColumn>
    <ElTableColumn prop="subject" :label="t('mail.subject')" min-width="240" show-overflow-tooltip>
      <template #default="{ row }">
        <span :class="{ 'mail-table__subject--unread': !(row as MailMessage).is_read }">
          {{ (row as MailMessage).subject || t('mail.noSubject') }}
        </span>
        <span v-if="(row as MailMessage).delivery_error" class="mail-table__delivery-error">
          {{ t('mail.deliveryFailed', { reason: (row as MailMessage).delivery_error }) }}
        </span>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('mail.time')" width="170">
      <template #default="{ row }">{{ formatDateTime(messageTime(row as MailMessage)) }}</template>
    </ElTableColumn>
    <ElTableColumn :label="t('mail.attachments')" width="90">
      <template #default="{ row }">
        <span v-if="(row as MailMessage).attachments?.length" class="mail-table__attachment">
          <el-icon><Paperclip /></el-icon>
          {{ (row as MailMessage).attachments?.length }}
        </span>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('mail.verification')" width="170">
      <template #default="{ row }">
        <template v-if="(row as MailMessage).direction === 0">
          <ElTag v-if="!(row as MailMessage).spf_pass" type="warning" size="small" disable-transitions>
            {{ t('mail.spfFailed') }}
          </ElTag>
          <ElTag v-if="!(row as MailMessage).dkim_pass" type="warning" size="small" disable-transitions>
            {{ t('mail.dkimFailed') }}
          </ElTag>
        </template>
      </template>
    </ElTableColumn>
    <ElTableColumn :label="t('common.actions')" width="140" fixed="right">
      <template #default="{ row }">
        <div class="mail-table__actions">
          <IconButton
            :label="(row as MailMessage).is_read ? t('mail.markUnread') : t('mail.markRead')"
            :icon="View"
            size="small"
            @click.stop="emit('toggleRead', row as MailMessage)"
          />
          <IconButton
            :label="t('mail.move')"
            :icon="FolderOpened"
            size="small"
            @click.stop="emit('move', row as MailMessage)"
          />
          <IconButton
            :label="t('common.delete')"
            :icon="Delete"
            size="small"
            type="danger"
            @click.stop="emit('remove', row as MailMessage)"
          />
        </div>
      </template>
    </ElTableColumn>
  </ElTable>
</template>

<style scoped>
.mail-table__unread-dot {
  display: inline-block;
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--app-signal);
}

.mail-table__read {
  color: var(--app-ink-faint);
  font-size: 12px;
}

.mail-table__sender {
  display: block;
  color: var(--app-ink);
}

.mail-table__address {
  display: block;
  color: var(--app-ink-muted);
  font-family: var(--app-font-mono);
  font-size: 12px;
}

.mail-table__subject--unread {
  font-weight: 650;
}

.mail-table__delivery-error {
  display: block;
  color: var(--el-color-error);
  font-size: 12px;
}

.mail-table__attachment {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  color: var(--app-ink-muted);
  font-size: 12px;
}

.mail-table__actions {
  display: flex;
  align-items: center;
  gap: 4px;
}
</style>
