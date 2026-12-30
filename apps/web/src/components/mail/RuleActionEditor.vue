<script setup lang="ts">
/** 收信规则的动作编辑器：每行是动作类型；move 选文件夹，forward 填多个目标地址。 */
import { ElButton, ElInput, ElOption, ElSelect, ElSwitch } from 'element-plus'
import { Delete, Plus } from '@element-plus/icons-vue'
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

import IconButton from '@/components/IconButton.vue'
import type { MailRuleAction, MailRuleActionType } from '@/types'

const props = defineProps<{
  folders: { key: string; label: string }[]
}>()

const actions = defineModel<MailRuleAction[]>({ required: true })

const { t } = useI18n()

const typeOptions = computed<{ value: MailRuleActionType; label: string }[]>(() => [
  { value: 'mark_read', label: t('mail.ruleActionMarkRead') },
  { value: 'delete', label: t('mail.ruleActionDelete') },
  { value: 'move', label: t('mail.ruleActionMove') },
  { value: 'forward', label: t('mail.ruleActionForward') },
])

function addAction() {
  actions.value = [...actions.value, { type: 'mark_read' }]
}

function removeAction(index: number) {
  actions.value = actions.value.filter((_, position) => position !== index)
}

function changeType(index: number, type: MailRuleActionType) {
  const next: MailRuleAction = { type }
  if (type === 'move') next.folder = ''
  if (type === 'forward') next.addresses = ['']
  actions.value = actions.value.map((action, position) => (position === index ? next : action))
}

/** 转发动作的目标地址列表；老数据没有地址时从一行空地址开始。 */
function forwardAddresses(action: MailRuleAction): string[] {
  return action.addresses ?? ['']
}

function setForwardAddresses(index: number, addresses: string[]) {
  actions.value = actions.value.map((action, position) =>
    position === index ? { ...action, addresses } : action,
  )
}

function addForwardAddress(index: number) {
  setForwardAddresses(index, [...forwardAddresses(actions.value[index]), ''])
}

function removeForwardAddress(index: number, addressIndex: number) {
  const addresses = forwardAddresses(actions.value[index]).filter(
    (_, position) => position !== addressIndex,
  )
  setForwardAddresses(index, addresses)
}

function setRemoveOriginal(index: number, value: boolean) {
  actions.value = actions.value.map((action, position) =>
    position === index ? { ...action, remove_original: value } : action,
  )
}
</script>

<template>
  <div class="rule-action-editor">
    <div v-for="(action, index) in actions" :key="index" class="rule-action-editor__row">
      <ElSelect
        :model-value="action.type"
        class="rule-action-editor__type"
        @update:model-value="(value: MailRuleActionType) => changeType(index, value)"
      >
        <ElOption
          v-for="option in typeOptions"
          :key="option.value"
          :label="option.label"
          :value="option.value"
        />
      </ElSelect>
      <ElSelect
        v-if="action.type === 'move'"
        v-model="action.folder"
        class="rule-action-editor__target"
        :placeholder="t('mail.ruleSelectFolder')"
      >
        <ElOption
          v-for="folder in props.folders"
          :key="folder.key"
          :label="folder.label"
          :value="folder.key"
        />
      </ElSelect>
      <div v-else-if="action.type === 'forward'" class="rule-action-editor__forward">
        <div
          v-for="(address, addressIndex) in forwardAddresses(action)"
          :key="addressIndex"
          class="rule-action-editor__forward-row"
        >
          <ElInput
            :model-value="address"
            class="rule-action-editor__target"
            :placeholder="t('mail.ruleForwardPlaceholder')"
            @update:model-value="
              (value: string) => {
                const next = [...forwardAddresses(action)]
                next[addressIndex] = value
                setForwardAddresses(index, next)
              }
            "
          />
          <IconButton
            :label="t('mail.ruleRemoveForwardAddress')"
            :icon="Delete"
            size="small"
            type="danger"
            @click="removeForwardAddress(index, addressIndex)"
          />
        </div>
        <div class="rule-action-editor__forward-row">
          <ElButton :icon="Plus" size="small" @click="addForwardAddress(index)">
            {{ t('mail.ruleAddForwardAddress') }}
          </ElButton>
          <span class="rule-action-editor__remove-original">
            <ElSwitch
              :model-value="action.remove_original === true"
              @change="
                (value: string | number | boolean) => setRemoveOriginal(index, value === true)
              "
            />
            <span class="rule-action-editor__remove-original-label">
              {{ t('mail.ruleForwardRemoveOriginal') }}
            </span>
          </span>
        </div>
      </div>
      <span v-else class="rule-action-editor__spacer"></span>
      <IconButton
        :label="t('mail.ruleRemoveAction')"
        :icon="Delete"
        size="small"
        type="danger"
        @click="removeAction(index)"
      />
    </div>
    <ElButton :icon="Plus" size="small" @click="addAction">
      {{ t('mail.ruleAddAction') }}
    </ElButton>
  </div>
</template>

<style scoped>
.rule-action-editor {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 8px;
  width: 100%;
}

.rule-action-editor__row {
  display: flex;
  align-items: flex-start;
  gap: 8px;
  width: 100%;
}

.rule-action-editor__type {
  width: 140px;
}

.rule-action-editor__target {
  flex: 1;
  min-width: 0;
}

.rule-action-editor__forward {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 6px;
  min-width: 0;
}

.rule-action-editor__forward-row {
  display: flex;
  align-items: center;
  gap: 8px;
  width: 100%;
}

.rule-action-editor__remove-original {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-left: auto;
}

.rule-action-editor__remove-original-label {
  color: var(--app-ink-muted);
  font-size: 12px;
}

.rule-action-editor__spacer {
  flex: 1;
}
</style>
