<script setup lang="ts">
/** 收信规则页：列出本人的规则，支持新建、编辑、删除与启用开关。 */
import {
  ElButton,
  ElDialog,
  ElMessage,
  ElMessageBox,
  ElSwitch,
  ElTable,
  ElTableColumn,
} from 'element-plus'
import { ArrowLeft, Delete, Edit, Plus, Refresh } from '@element-plus/icons-vue'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'

import { errorMessageFrom } from '@/api/errorMessages'
import {
  createRule,
  deleteRule,
  folderKey,
  listRules,
  SYSTEM_FOLDER_LABEL_KEYS,
  updateRule,
} from '@/api/mail'
import { useMailStore } from '@/stores/mail'
import { formatDateTime } from '@/utils/datetime'
import IconButton from '@/components/IconButton.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import RuleForm from '@/components/mail/RuleForm.vue'
import type {
  Id,
  MailFolder,
  MailRule,
  MailRuleAction,
  MailRuleCondition,
  MailRuleInput,
} from '@/types'

const { t } = useI18n()
const router = useRouter()
const mail = useMailStore()

const rules = ref<MailRule[]>([])
/** 文件夹列表与侧栏的邮件菜单共用一份。 */
const folders = computed(() => mail.folders)
const loading = ref(false)
const loadError = ref('')

const dialogVisible = ref(false)
/** 正在编辑的规则；null = 新建。 */
const editingRule = ref<MailRule | null>(null)
const submitting = ref(false)
const togglingId = ref<Id | null>(null)

function folderLabel(key: string): string {
  const folder = folders.value.find((item: MailFolder) => folderKey(item) === key)
  if (!folder) return key
  const labelKey = SYSTEM_FOLDER_LABEL_KEYS[folder.name]
  return folder.system && labelKey ? t(labelKey) : folder.name
}

function conditionFieldLabel(condition: MailRuleCondition): string {
  switch (condition.field) {
    case 'from':
      return t('mail.ruleFieldFrom')
    case 'to':
      return t('mail.ruleFieldTo')
    case 'subject':
      return t('mail.ruleFieldSubject')
    case 'text':
      return t('mail.ruleFieldText')
    case 'content':
      return t('mail.ruleFieldContent')
  }
}

function conditionOpLabel(condition: MailRuleCondition): string {
  switch (condition.op) {
    case 'contains':
      return t('mail.ruleOpContains')
    case 'equals':
      return t('mail.ruleOpEquals')
    case 'regex':
      return t('mail.ruleOpRegex')
  }
}

function conditionSummary(rule: MailRule): string {
  return rule.conditions
    .map((condition) => `${conditionFieldLabel(condition)} ${conditionOpLabel(condition)} ${condition.value}`)
    .join('；')
}

function actionSummary(action: MailRuleAction): string {
  switch (action.type) {
    case 'mark_read':
      return t('mail.ruleActionMarkRead')
    case 'delete':
      return t('mail.ruleActionDelete')
    case 'move':
      return t('mail.ruleActionMoveTo', { folder: folderLabel(action.folder ?? '') })
    case 'forward':
      return t('mail.ruleActionForwardTo', { addresses: (action.addresses ?? []).join('、') })
  }
}

function actionsSummary(rule: MailRule): string {
  return rule.actions.map(actionSummary).join('；')
}

/** 转发动作没有目标地址说明这条规则还是旧数据，用户改一次才能生效。 */
function hasForwardWithoutAddress(rule: MailRule): boolean {
  return rule.actions.some(
    (action) => action.type === 'forward' && (action.addresses ?? []).length === 0,
  )
}

function forwardFailureSummary(rule: MailRule): string {
  if (rule.forward_fail_count <= 0) return ''
  return t('mail.ruleForwardFailure', {
    count: rule.forward_fail_count,
    time: formatDateTime(rule.forward_last_error_at),
    reason: rule.forward_last_error,
  })
}

async function loadRules() {
  loading.value = true
  loadError.value = ''
  try {
    rules.value = await listRules()
  } catch (err) {
    loadError.value = errorMessageFrom(err)
    rules.value = []
  } finally {
    loading.value = false
  }
}

async function loadFolders() {
  await mail.loadFolders()
}

async function toggleEnabled(rule: MailRule, enabled: boolean) {
  togglingId.value = rule.id
  try {
    const updated = await updateRule(rule.id, {
      name: rule.name,
      priority: rule.priority,
      enabled,
      conditions: rule.conditions,
      actions: rule.actions,
    })
    rules.value = rules.value.map((item) => (item.id === updated.id ? updated : item))
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    togglingId.value = null
  }
}

function openCreate() {
  editingRule.value = null
  dialogVisible.value = true
}

function openEdit(rule: MailRule) {
  editingRule.value = rule
  dialogVisible.value = true
}

async function submitRule(input: MailRuleInput) {
  submitting.value = true
  try {
    if (editingRule.value) {
      await updateRule(editingRule.value.id, input)
      ElMessage.success(t('mail.ruleUpdated'))
    } else {
      await createRule(input)
      ElMessage.success(t('mail.ruleCreated'))
    }
    dialogVisible.value = false
    await loadRules()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    submitting.value = false
  }
}

async function removeRule(rule: MailRule) {
  try {
    await ElMessageBox.confirm(
      t('mail.ruleDeleteMessage', { name: rule.name }),
      t('mail.ruleDeleteTitle'),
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
    await deleteRule(rule.id)
    ElMessage.success(t('mail.ruleDeleted'))
    await loadRules()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

onMounted(async () => {
  await Promise.all([loadRules(), loadFolders()])
})
</script>

<template>
  <div class="rules-view">
    <PageHeader :title="t('route.mailRules')" :description="t('mail.rulesDescription')">
      <IconButton
        :label="t('mail.backToInbox')"
        :icon="ArrowLeft"
        size="small"
        @click="router.push({ name: 'mail-inbox' })"
      />
      <IconButton :label="t('common.refresh')" :icon="Refresh" size="small" @click="loadRules" />
      <ElButton type="primary" :icon="Plus" @click="openCreate">
        {{ t('mail.newRule') }}
      </ElButton>
    </PageHeader>

    <p v-if="mail.error" class="rules-view__error">
      {{ t('mail.foldersLoadFailed') }}：{{ mail.error }}
      <ElButton size="small" @click="loadFolders">{{ t('mail.retry') }}</ElButton>
    </p>

    <p v-if="loadError" class="rules-view__error">
      {{ t('mail.rulesLoadFailed') }}：{{ loadError }}
      <ElButton size="small" @click="loadRules">{{ t('mail.retry') }}</ElButton>
    </p>

    <ElTable v-else v-loading="loading" :data="rules" class="rules-view__table">
      <ElTableColumn :label="t('mail.ruleName')" min-width="160" prop="name" show-overflow-tooltip />
      <ElTableColumn :label="t('mail.rulePriority')" width="90" prop="priority" />
      <ElTableColumn :label="t('mail.ruleEnabled')" width="90">
        <template #default="{ row }">
          <ElSwitch
            :model-value="(row as MailRule).enabled"
            :loading="togglingId === (row as MailRule).id"
            @change="(value: string | number | boolean) => toggleEnabled(row as MailRule, value === true)"
          />
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('mail.ruleConditions')" min-width="220">
        <template #default="{ row }">{{ conditionSummary(row as MailRule) }}</template>
      </ElTableColumn>
      <ElTableColumn :label="t('mail.ruleActions')" min-width="220">
        <template #default="{ row }">{{ actionsSummary(row as MailRule) }}</template>
      </ElTableColumn>
      <ElTableColumn :label="t('mail.ruleForwardStatus')" min-width="220">
        <template #default="{ row }">
          <p
            v-if="hasForwardWithoutAddress(row as MailRule)"
            class="rules-view__forward-warning"
          >
            {{ t('mail.ruleForwardMissingAddress') }}
          </p>
          <p v-if="forwardFailureSummary(row as MailRule)" class="rules-view__forward-warning">
            {{ forwardFailureSummary(row as MailRule) }}
          </p>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('common.actions')" width="120" fixed="right">
        <template #default="{ row }">
          <div class="rules-view__actions">
            <IconButton
              :label="t('common.edit')"
              :icon="Edit"
              size="small"
              @click="openEdit(row as MailRule)"
            />
            <IconButton
              :label="t('common.delete')"
              :icon="Delete"
              size="small"
              type="danger"
              @click="removeRule(row as MailRule)"
            />
          </div>
        </template>
      </ElTableColumn>
      <template #empty>
        <div class="rules-view__empty">
          <p class="rules-view__empty-text">{{ t('mail.rulesEmpty') }}</p>
          <ElButton type="primary" :icon="Plus" @click="openCreate">
            {{ t('mail.newRule') }}
          </ElButton>
        </div>
      </template>
    </ElTable>

    <ElDialog
      v-model="dialogVisible"
      :title="editingRule ? t('mail.editRule') : t('mail.newRule')"
      width="720px"
      :close-on-click-modal="false"
    >
      <RuleForm
        v-if="dialogVisible"
        :key="editingRule ? String(editingRule.id) : 'new'"
        :initial="editingRule"
        :folders="folders"
        :folders-error="mail.error"
        :submitting="submitting"
        @submit="submitRule"
        @cancel="dialogVisible = false"
      />
    </ElDialog>
  </div>
</template>

<style scoped>
.rules-view__table {
  width: 100%;
}

.rules-view__actions {
  display: flex;
  align-items: center;
  gap: 4px;
}

.rules-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.rules-view__forward-warning {
  margin: 0 0 4px;
  color: var(--el-color-error);
  font-size: 12px;
  line-height: 1.5;
}

.rules-view__empty {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 10px;
  padding: 16px 0;
}

.rules-view__empty-text {
  margin: 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}
</style>
