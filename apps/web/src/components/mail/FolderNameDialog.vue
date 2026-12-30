<script setup lang="ts">
/** 新建 / 重命名文件夹的输入弹窗；只负责收集去首尾空白后的名字。 */
import {
  ElButton,
  ElDialog,
  ElForm,
  ElFormItem,
  ElInput,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  title: string
  initialName: string
  submitting: boolean
}>()

const visible = defineModel<boolean>({ required: true })

const emit = defineEmits<{
  submit: [name: string]
}>()

const { t } = useI18n()

const formRef = ref<FormInstance>()
const form = reactive({ name: '' })

const rules = computed<FormRules>(() => ({
  name: [
    {
      validator: (_rule, value: string, callback: (error?: Error) => void) => {
        if (!value || !value.trim()) {
          callback(new Error(t('mail.folderNameRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

watch(visible, (open) => {
  if (!open) return
  form.name = props.initialName
  formRef.value?.clearValidate()
})

async function submit() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return
  emit('submit', form.name.trim())
}
</script>

<template>
  <ElDialog v-model="visible" :title="title" width="420px" :close-on-click-modal="false">
    <ElForm
      ref="formRef"
      :model="form"
      :rules="rules"
      label-width="90px"
      :validate-on-rule-change="false"
    >
      <ElFormItem :label="t('mail.folderName')" prop="name">
        <ElInput v-model="form.name" :placeholder="t('mail.folderNamePlaceholder')" />
      </ElFormItem>
    </ElForm>
    <template #footer>
      <ElButton :disabled="submitting" @click="visible = false">{{ t('common.cancel') }}</ElButton>
      <ElButton type="primary" :loading="submitting" @click="submit">
        {{ t('common.save') }}
      </ElButton>
    </template>
  </ElDialog>
</template>
