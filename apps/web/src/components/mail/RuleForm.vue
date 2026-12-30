<script setup lang="ts">
/** 收信规则表单：名称、优先级、启用开关、条件与动作；校验通过后把请求体交给外部提交。 */
import {
  ElButton,
  ElForm,
  ElFormItem,
  ElInput,
  ElInputNumber,
  ElSwitch,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { folderKey, SYSTEM_FOLDER_LABEL_KEYS } from '@/api/mail'
import RuleActionEditor from '@/components/mail/RuleActionEditor.vue'
import RuleConditionEditor from '@/components/mail/RuleConditionEditor.vue'
import type {
  MailFolder,
  MailRule,
  MailRuleAction,
  MailRuleCondition,
  MailRuleInput,
} from '@/types'

const props = defineProps<{
  /** 正在编辑的规则；null = 新建。 */
  initial: MailRule | null
  folders: MailFolder[]
  /** 文件夹列表加载失败的原因；非空时在表单里明确提示。 */
  foldersError?: string
  submitting: boolean
}>()

const emit = defineEmits<{
  submit: [input: MailRuleInput]
  cancel: []
}>()

const { t } = useI18n()

/** 转发地址格式：本地部分 @ 域名，域名至少有一段点号。 */
const ADDRESS_PATTERN = /^[^\s@]+@[^\s@]+\.[^\s@]+$/

/** 转发动作的目标地址列表。老数据没有地址字段，这里按空列表处理，由校验拦下。 */
function forwardAddresses(action: MailRuleAction): string[] {
  return action.addresses ?? []
}

const formRef = ref<FormInstance>()
const form = reactive({
  name: props.initial?.name ?? '',
  priority: props.initial?.priority ?? 0,
  enabled: props.initial?.enabled ?? true,
  conditions: (props.initial
    ? props.initial.conditions.map((condition) => ({ ...condition }))
    : [{ field: 'from', op: 'contains', value: '' }]) as MailRuleCondition[],
  actions: (props.initial
    ? props.initial.actions.map((action) => ({
        ...action,
        addresses: action.addresses ? [...action.addresses] : undefined,
      }))
    : [{ type: 'mark_read' }]) as MailRuleAction[],
})

const folderOptions = computed<{ key: string; label: string }[]>(() =>
  props.folders.map((folder) => {
    const labelKey = SYSTEM_FOLDER_LABEL_KEYS[folder.name]
    return {
      key: folderKey(folder),
      label: folder.system && labelKey ? t(labelKey) : folder.name,
    }
  }),
)

const rules = computed<FormRules>(() => ({
  name: [
    {
      validator: (_rule, value: string, callback: (error?: Error) => void) => {
        if (!value || !value.trim()) {
          callback(new Error(t('mail.ruleNameRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  conditions: [
    {
      validator: (_rule, value: MailRuleCondition[], callback: (error?: Error) => void) => {
        if (!value || value.length === 0) {
          callback(new Error(t('mail.ruleConditionsRequired')))
          return
        }
        if (value.some((condition) => !condition.value.trim())) {
          callback(new Error(t('mail.ruleConditionValueRequired')))
          return
        }
        callback()
      },
      trigger: 'change',
    },
  ],
  actions: [
    {
      validator: (_rule, value: MailRuleAction[], callback: (error?: Error) => void) => {
        if (!value || value.length === 0) {
          callback(new Error(t('mail.ruleActionsRequired')))
          return
        }
        if (value.some((action) => action.type === 'move' && !(action.folder ?? '').trim())) {
          callback(new Error(t('mail.ruleMoveFolderRequired')))
          return
        }
        if (
          value.some(
            (action) =>
              action.type === 'forward' &&
              forwardAddresses(action).some((address) => !ADDRESS_PATTERN.test(address.trim())),
          )
        ) {
          callback(new Error(t('mail.ruleForwardAddressInvalid')))
          return
        }
        if (value.some((action) => action.type === 'forward' && forwardAddresses(action).length === 0)) {
          callback(new Error(t('mail.ruleForwardAddressRequired')))
          return
        }
        callback()
      },
      trigger: 'change',
    },
  ],
}))

async function submit() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  emit('submit', {
    name: form.name.trim(),
    priority: form.priority,
    enabled: form.enabled,
    conditions: form.conditions.map((condition) => ({
      field: condition.field,
      op: condition.op,
      value: condition.value.trim(),
    })),
    actions: form.actions.map((action) => {
      if (action.type === 'move') {
        return { type: action.type, folder: (action.folder ?? '').trim() }
      }
      if (action.type === 'forward') {
        return {
          type: action.type,
          addresses: forwardAddresses(action).map((address) => address.trim()),
          remove_original: action.remove_original === true,
        }
      }
      return { type: action.type }
    }),
  })
}
</script>

<template>
  <ElForm
    ref="formRef"
    :model="form"
    :rules="rules"
    label-width="90px"
    :validate-on-rule-change="false"
    class="rule-form"
  >
    <ElFormItem :label="t('mail.ruleName')" prop="name">
      <ElInput v-model="form.name" :placeholder="t('mail.ruleNamePlaceholder')" />
    </ElFormItem>

    <ElFormItem :label="t('mail.rulePriority')" prop="priority">
      <ElInputNumber v-model="form.priority" :step="1" :precision="0" :value-on-clear="0" />
    </ElFormItem>

    <ElFormItem :label="t('mail.ruleEnabled')">
      <ElSwitch v-model="form.enabled" />
    </ElFormItem>

    <ElFormItem :label="t('mail.ruleConditions')" prop="conditions">
      <RuleConditionEditor v-model="form.conditions" />
    </ElFormItem>

    <ElFormItem :label="t('mail.ruleActions')" prop="actions">
      <div class="rule-form__actions">
        <RuleActionEditor v-model="form.actions" :folders="folderOptions" />
        <p v-if="props.foldersError" class="rule-form__folders-error">
          {{ t('mail.foldersLoadFailed') }}：{{ props.foldersError }}
        </p>
      </div>
    </ElFormItem>

    <ElFormItem>
      <ElButton :disabled="props.submitting" @click="emit('cancel')">{{ t('common.cancel') }}</ElButton>
      <ElButton type="primary" :loading="props.submitting" @click="submit">
        {{ t('common.save') }}
      </ElButton>
    </ElFormItem>
  </ElForm>
</template>

<style scoped>
.rule-form__actions {
  width: 100%;
}

.rule-form__folders-error {
  margin: 8px 0 0;
  color: var(--el-color-error);
  font-size: 12px;
}
</style>
