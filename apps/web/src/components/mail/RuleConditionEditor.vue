<script setup lang="ts">
/** 收信规则的条件编辑器：每行是 字段 + 匹配方式 + 值。 */
import { ElInput, ElOption, ElSelect } from 'element-plus'
import { Delete, Plus } from '@element-plus/icons-vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import IconButton from '@/components/IconButton.vue'
import type { MailRuleCondition, MailRuleField, MailRuleOp } from '@/types'

const conditions = defineModel<MailRuleCondition[]>({ required: true })

const { t } = useI18n()

const fieldOptions = computed<{ value: MailRuleField; label: string }[]>(() => [
  { value: 'from', label: t('mail.ruleFieldFrom') },
  { value: 'to', label: t('mail.ruleFieldTo') },
  { value: 'subject', label: t('mail.ruleFieldSubject') },
  { value: 'text', label: t('mail.ruleFieldText') },
  { value: 'content', label: t('mail.ruleFieldContent') },
])

const opOptions = computed<{ value: MailRuleOp; label: string }[]>(() => [
  { value: 'contains', label: t('mail.ruleOpContains') },
  { value: 'equals', label: t('mail.ruleOpEquals') },
  { value: 'regex', label: t('mail.ruleOpRegex') },
])

function addCondition() {
  conditions.value = [...conditions.value, { field: 'from', op: 'contains', value: '' }]
}

function removeCondition(index: number) {
  conditions.value = conditions.value.filter((_, position) => position !== index)
}
</script>

<template>
  <div class="rule-condition-editor">
    <div
      v-for="(condition, index) in conditions"
      :key="index"
      class="rule-condition-editor__row"
    >
      <ElSelect v-model="condition.field" class="rule-condition-editor__field">
        <ElOption
          v-for="option in fieldOptions"
          :key="option.value"
          :label="option.label"
          :value="option.value"
        />
      </ElSelect>
      <ElSelect v-model="condition.op" class="rule-condition-editor__op">
        <ElOption
          v-for="option in opOptions"
          :key="option.value"
          :label="option.label"
          :value="option.value"
        />
      </ElSelect>
      <ElInput
        v-model="condition.value"
        class="rule-condition-editor__value"
        :placeholder="t('mail.ruleConditionValuePlaceholder')"
      />
      <IconButton
        :label="t('mail.ruleRemoveCondition')"
        :icon="Delete"
        size="small"
        type="danger"
        @click="removeCondition(index)"
      />
    </div>
    <ElButton :icon="Plus" size="small" @click="addCondition">
      {{ t('mail.ruleAddCondition') }}
    </ElButton>
  </div>
</template>

<style scoped>
.rule-condition-editor {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  width: 100%;
}

.rule-condition-editor__row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.rule-condition-editor__field {
  width: 120px;
}

.rule-condition-editor__op {
  width: 110px;
}

.rule-condition-editor__value {
  flex: 1;
  min-width: 0;
}
</style>
