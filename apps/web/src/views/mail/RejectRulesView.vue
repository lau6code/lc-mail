<script setup lang="ts">
/** 个人拒收规则页：本人可维护个人规则，全局规则只读展示；对本人取两者并集生效。 */
import { ElMessage, ElMessageBox } from 'element-plus'
import {
  ElButton,
  ElDialog,
  ElForm,
  ElFormItem,
  ElInput,
  ElOption,
  ElSelect,
  ElSwitch,
  ElTable,
  ElTableColumn,
  ElTag,
} from 'element-plus'
import { Plus, Refresh } from '@element-plus/icons-vue'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import {
  createUserRejectRule,
  deleteUserRejectRule,
  listUserRejectRules,
  updateUserRejectRule,
} from '@/api/mailUserRejectRules'
import IconButton from '@/components/IconButton.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import type { MailRejectRule, MailUserRejectRule } from '@/types'

const { t } = useI18n()

const globalRules = ref<MailRejectRule[]>([])
const personalRules = ref<MailUserRejectRule[]>([])
const loading = ref(false)
const loadError = ref('')

const dialogVisible = ref(false)
const saving = ref(false)
const editingId = ref<number | null>(null)
const form = ref<{ kind: MailUserRejectRule['kind']; value: string; note: string; enabled: boolean }>({
  kind: 'domain',
  value: '',
  note: '',
  enabled: true,
})

const kindOptions = computed(() => [
  { value: 'domain' as const, label: t('mailRejectRules.kindDomain') },
  { value: 'email' as const, label: t('mailRejectRules.kindEmail') },
  { value: 'ip' as const, label: t('mailRejectRules.kindIP') },
])

// 提示语跟着类型走：三种类型要填的东西形状不一样。
const valuePlaceholder = computed(() => {
  switch (form.value.kind) {
    case 'domain':
      return t('mailRejectRules.valuePlaceholderDomain')
    case 'email':
      return t('mailRejectRules.valuePlaceholderEmail')
    case 'ip':
      return t('mailRejectRules.valuePlaceholderIP')
  }
})

function kindLabel(kind: MailRejectRule['kind']): string {
  return kindOptions.value.find((option) => option.value === kind)?.label ?? kind
}

async function load() {
  loading.value = true
  loadError.value = ''
  try {
    const result = await listUserRejectRules()
    globalRules.value = result.global
    personalRules.value = result.personal
  } catch (err) {
    loadError.value = errorMessageFrom(err)
  } finally {
    loading.value = false
  }
}

function openCreate() {
  editingId.value = null
  form.value = { kind: 'domain', value: '', note: '', enabled: true }
  dialogVisible.value = true
}

function openEdit(row: MailUserRejectRule) {
  editingId.value = row.id
  form.value = { kind: row.kind, value: row.value, note: row.note, enabled: row.enabled }
  dialogVisible.value = true
}

async function save() {
  saving.value = true
  try {
    if (editingId.value === null) {
      await createUserRejectRule({ ...form.value })
    } else {
      await updateUserRejectRule(editingId.value, { ...form.value })
    }
    ElMessage.success(t('mailRejectRules.saved'))
    dialogVisible.value = false
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  } finally {
    saving.value = false
  }
}

async function remove(row: MailUserRejectRule) {
  try {
    await ElMessageBox.confirm(
      t('mailUserRejectRules.deleteConfirm'),
      t('mailUserRejectRules.deleteTitle'),
      { closeOnClickModal: false, type: 'warning' },
    )
  } catch {
    return
  }
  try {
    await deleteUserRejectRule(row.id)
    ElMessage.success(t('mailRejectRules.deleted'))
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

onMounted(load)
</script>

<template>
  <div class="user-rejects-view">
    <PageHeader
      :title="t('route.mailUserRejectRules')"
      :description="t('mailUserRejectRules.subtitle')"
    >
      <IconButton :label="t('common.refresh')" :icon="Refresh" size="small" @click="load" />
      <ElButton :icon="Plus" type="primary" @click="openCreate">
        {{ t('mailRejectRules.create') }}
      </ElButton>
    </PageHeader>

    <p v-if="loadError" class="user-rejects-view__error">{{ loadError }}</p>

    <h2 class="user-rejects-view__section">{{ t('mailUserRejectRules.personalTitle') }}</h2>
    <p class="user-rejects-view__hint">{{ t('mailUserRejectRules.personalDescription') }}</p>
    <ElTable :data="personalRules" v-loading="loading" border>
      <ElTableColumn :label="t('mailRejectRules.kind')" width="140">
        <template #default="{ row }">{{ kindLabel(row.kind) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="value" :label="t('mailRejectRules.value')" min-width="240" show-overflow-tooltip />
      <ElTableColumn prop="note" :label="t('mailRejectRules.note')" min-width="160" show-overflow-tooltip />
      <ElTableColumn :label="t('mailRejectRules.enabled')" width="100">
        <template #default="{ row }">
          <ElTag v-if="row.enabled" size="small">{{ t('common.yes') }}</ElTag>
          <span v-else>{{ t('common.no') }}</span>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('common.actions')" width="160">
        <template #default="{ row }">
          <ElButton link type="primary" @click="openEdit(row as MailUserRejectRule)">
            {{ t('common.edit') }}
          </ElButton>
          <ElButton link type="danger" @click="remove(row as MailUserRejectRule)">
            {{ t('common.delete') }}
          </ElButton>
        </template>
      </ElTableColumn>
      <template #empty>{{ t('mailUserRejectRules.personalEmpty') }}</template>
    </ElTable>

    <h2 class="user-rejects-view__section">{{ t('mailUserRejectRules.globalTitle') }}</h2>
    <p class="user-rejects-view__hint">{{ t('mailUserRejectRules.globalDescription') }}</p>
    <ElTable :data="globalRules" v-loading="loading" border>
      <ElTableColumn :label="t('mailRejectRules.kind')" width="140">
        <template #default="{ row }">{{ kindLabel(row.kind) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="value" :label="t('mailRejectRules.value')" min-width="240" show-overflow-tooltip />
      <ElTableColumn prop="note" :label="t('mailRejectRules.note')" min-width="160" show-overflow-tooltip />
      <ElTableColumn :label="t('mailRejectRules.enabled')" width="100">
        <template #default="{ row }">
          <ElTag v-if="row.enabled" size="small">{{ t('common.yes') }}</ElTag>
          <span v-else>{{ t('common.no') }}</span>
        </template>
      </ElTableColumn>
      <template #empty>{{ t('mailUserRejectRules.globalEmpty') }}</template>
    </ElTable>

    <ElDialog
      v-model="dialogVisible"
      :title="editingId === null ? t('mailRejectRules.create') : t('mailRejectRules.edit')"
      :close-on-click-modal="false"
      width="520px"
    >
      <ElForm label-width="90px">
        <ElFormItem :label="t('mailRejectRules.kind')">
          <ElSelect v-model="form.kind" class="user-rejects-view__field">
            <ElOption
              v-for="option in kindOptions"
              :key="option.value"
              :label="option.label"
              :value="option.value"
            />
          </ElSelect>
        </ElFormItem>
        <ElFormItem :label="t('mailRejectRules.value')">
          <ElInput v-model="form.value" :placeholder="valuePlaceholder" />
        </ElFormItem>
        <ElFormItem :label="t('mailRejectRules.note')">
          <ElInput v-model="form.note" type="textarea" :rows="2" />
        </ElFormItem>
        <ElFormItem :label="t('mailRejectRules.enabled')">
          <ElSwitch v-model="form.enabled" />
        </ElFormItem>
      </ElForm>
      <template #footer>
        <ElButton @click="dialogVisible = false">{{ t('common.cancel') }}</ElButton>
        <ElButton type="primary" :loading="saving" @click="save">{{ t('common.save') }}</ElButton>
      </template>
    </ElDialog>
  </div>
</template>

<style scoped>
.user-rejects-view__error {
  margin: 0 0 12px;
  color: var(--el-color-danger);
}

.user-rejects-view__section {
  margin: 20px 0 4px;
  font-size: 16px;
  font-weight: 600;
}

.user-rejects-view__section:first-of-type {
  margin-top: 0;
}

.user-rejects-view__hint {
  margin: 0 0 10px;
  color: var(--el-text-color-secondary);
  font-size: 13px;
}

.user-rejects-view__field {
  width: 100%;
}
</style>
