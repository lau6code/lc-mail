<script setup lang="ts">
/** 拒收规则：命中规则的外来邮件在收信阶段被拒收，不会进入任何邮箱。 */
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
  createMailRejectRule,
  deleteMailRejectRule,
  listMailRejectRules,
  updateMailRejectRule,
} from '@/api/mailRejectRules'
import IconButton from '@/components/IconButton.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import type { MailRejectRule } from '@/types'

const { t } = useI18n()

const items = ref<MailRejectRule[]>([])
const loading = ref(false)
const loadError = ref('')

const dialogVisible = ref(false)
const saving = ref(false)
const editingId = ref<number | null>(null)
const form = ref<{ kind: MailRejectRule['kind']; value: string; note: string; enabled: boolean }>({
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

// 提示语跟着类型走：三种类型要填的东西形状不一样，写成一句「域名 / 邮箱 / IP」等于没提示。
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
    items.value = await listMailRejectRules()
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

function openEdit(row: MailRejectRule) {
  editingId.value = row.id
  form.value = { kind: row.kind, value: row.value, note: row.note, enabled: row.enabled }
  dialogVisible.value = true
}

async function save() {
  saving.value = true
  try {
    if (editingId.value === null) {
      await createMailRejectRule({ ...form.value })
    } else {
      await updateMailRejectRule(editingId.value, { ...form.value })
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

async function remove(row: MailRejectRule) {
  try {
    await ElMessageBox.confirm(t('mailRejectRules.deleteConfirm'), t('mailRejectRules.deleteTitle'), {
      closeOnClickModal: false,
      type: 'warning',
    })
  } catch {
    return
  }
  try {
    await deleteMailRejectRule(row.id)
    ElMessage.success(t('mailRejectRules.deleted'))
    await load()
  } catch (err) {
    ElMessage.error(errorMessageFrom(err))
  }
}

onMounted(load)
</script>

<template>
  <div class="rejects-view">
    <PageHeader :title="t('route.mailRejectRules')" :description="t('mailRejectRules.subtitle')">
      <IconButton :label="t('common.refresh')" :icon="Refresh" size="small" @click="load" />
      <ElButton :icon="Plus" type="primary" @click="openCreate">{{ t('mailRejectRules.create') }}</ElButton>
    </PageHeader>

    <p v-if="loadError" class="rejects-view__error">{{ loadError }}</p>

    <ElTable :data="items" v-loading="loading" border>
      <ElTableColumn :label="t('mailRejectRules.kind')" width="140">
        <template #default="{ row }">{{ kindLabel(row.kind) }}</template>
      </ElTableColumn>
      <ElTableColumn prop="value" :label="t('mailRejectRules.value')" min-width="260" show-overflow-tooltip />
      <ElTableColumn prop="note" :label="t('mailRejectRules.note')" min-width="180" show-overflow-tooltip />
      <ElTableColumn :label="t('mailRejectRules.enabled')" width="100">
        <template #default="{ row }">
          <ElTag v-if="row.enabled" size="small">{{ t('common.yes') }}</ElTag>
          <span v-else>{{ t('common.no') }}</span>
        </template>
      </ElTableColumn>
      <ElTableColumn :label="t('common.actions')" width="160">
        <template #default="{ row }">
          <ElButton link type="primary" @click="openEdit(row as MailRejectRule)">{{ t('common.edit') }}</ElButton>
          <ElButton link type="danger" @click="remove(row as MailRejectRule)">{{ t('common.delete') }}</ElButton>
        </template>
      </ElTableColumn>
      <template #empty>{{ t('mailRejectRules.empty') }}</template>
    </ElTable>

    <ElDialog
      v-model="dialogVisible"
      :title="editingId === null ? t('mailRejectRules.create') : t('mailRejectRules.edit')"
      :close-on-click-modal="false"
      width="520px"
    >
      <ElForm label-width="90px">
        <ElFormItem :label="t('mailRejectRules.kind')">
          <ElSelect v-model="form.kind" class="rejects-view__field">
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
.rejects-view__error {
  margin: 0 0 12px;
  padding: 8px 12px;
  border-left: 3px solid var(--el-color-error);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  color: var(--el-color-error);
  font-size: 13px;
}

.rejects-view__field {
  width: 100%;
}
</style>
