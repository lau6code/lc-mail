<script setup lang="ts">
/** 写信表单：收件人、抄送、密送、主题、正文与附件；校验通过后把请求体交给外部发送。 */
import {
  ElButton,
  ElForm,
  ElFormItem,
  ElInput,
  ElMessage,
  ElSelect,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { Delete, Paperclip, Upload } from '@element-plus/icons-vue'
import { computed, defineAsyncComponent, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'

import { errorMessageFrom } from '@/api/errorMessages'
import { uploadMailAttachment } from '@/api/mail'
import IconButton from '@/components/IconButton.vue'
import type { MailAttachmentUpload, MailDraft, MailSendRequest } from '@/types'
import { formatFileSize } from '@/utils/size'

const props = defineProps<{
  /** 发送进行中：禁用发送按钮，防重复提交。 */
  sending: boolean
  /** 预填内容：回复或转发带过来的收件人、主题与正文；没有就是空白信。 */
  draft?: MailDraft | null
}>()

const emit = defineEmits<{
  submit: [request: MailSendRequest]
}>()

// 编辑器按需加载：写信页打开时才拉 TipTap，主包不受影响。
const RichTextEditor = defineAsyncComponent(() => import('@/components/mail/RichTextEditor.vue'))

const { t } = useI18n()

const formRef = ref<FormInstance>()
const form = reactive({
  to: [...(props.draft?.to ?? [])],
  cc: [...(props.draft?.cc ?? [])],
  bcc: [...(props.draft?.bcc ?? [])],
  subject: props.draft?.subject ?? '',
  replyTo: '',
  /** 正文的纯文本，用于校验与搜索；HTML 正文另存一份。 */
  body: props.draft?.body ?? '',
  htmlBody: props.draft?.htmlBody ?? '',
})

const attachments = ref<MailAttachmentUpload[]>([])
const uploading = ref(false)
const fileInput = ref<HTMLInputElement | null>(null)

/** 收件地址格式：本地部分 @ 域名，域名至少有一段点号。本地部分带 @ 时按 RFC 加引号写。 */
const ADDRESS_PATTERN = /^("[^"]+"|[^\s"@]+)@[^\s@]+\.[^\s@]+$/

function invalidAddress(addresses: string[]): string {
  return addresses.find((address) => !ADDRESS_PATTERN.test(address)) ?? ''
}

const rules = computed<FormRules>(() => ({
  to: [
    {
      validator: (_rule, value: string[], callback: (error?: Error) => void) => {
        if (!value || value.length === 0) {
          callback(new Error(t('mail.recipientRequired')))
          return
        }
        const bad = invalidAddress(value)
        if (bad) {
          callback(new Error(t('mail.invalidAddress', { address: bad })))
          return
        }
        callback()
      },
      trigger: 'change',
    },
  ],
  cc: [
    {
      validator: (_rule, value: string[], callback: (error?: Error) => void) => {
        const bad = invalidAddress(value ?? [])
        if (bad) {
          callback(new Error(t('mail.invalidAddress', { address: bad })))
          return
        }
        callback()
      },
      trigger: 'change',
    },
  ],
  bcc: [
    {
      validator: (_rule, value: string[], callback: (error?: Error) => void) => {
        const bad = invalidAddress(value ?? [])
        if (bad) {
          callback(new Error(t('mail.invalidAddress', { address: bad })))
          return
        }
        callback()
      },
      trigger: 'change',
    },
  ],
  replyTo: [
    {
      validator: (_rule, value: string, callback: (error?: Error) => void) => {
        if (value && !ADDRESS_PATTERN.test(value)) {
          callback(new Error(t('mail.invalidAddress', { address: value })))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  body: [
    {
      validator: (_rule, _value: string, callback: (error?: Error) => void) => {
        if (!form.body.trim()) {
          callback(new Error(t('mail.bodyRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

function pickFiles() {
  fileInput.value?.click()
}

async function onFilesSelected(event: Event) {
  const input = event.target as HTMLInputElement
  const files = Array.from(input.files ?? [])
  // 选完就把 input 清空，否则同一个文件再选一次不会触发 change。
  input.value = ''
  for (const file of files) {
    await uploadOne(file)
  }
}

async function uploadOne(file: File) {
  uploading.value = true
  try {
    const uploaded = await uploadMailAttachment(file)
    attachments.value = [...attachments.value, uploaded]
  } catch (err) {
    ElMessage.error(`${t('mail.attachmentUploadFailed')}：${errorMessageFrom(err)}`)
  } finally {
    uploading.value = false
  }
}

function removeAttachment(fileId: string | number) {
  attachments.value = attachments.value.filter((item) => item.file_id !== fileId)
}

async function submit() {
  if (!formRef.value) return
  const valid = await formRef.value.validate().catch(() => false)
  if (!valid) return

  emit('submit', {
    to: [...form.to],
    cc: [...form.cc],
    bcc: [...form.bcc],
    subject: form.subject,
    text_body: form.body,
    html_body: form.htmlBody,
    reply_to: form.replyTo,
    attachment_file_ids: attachments.value.map((item) => item.file_id),
  })
}
</script>

<template>
  <ElForm
    ref="formRef"
    :model="form"
    :rules="rules"
    label-width="0"
    :validate-on-rule-change="false"
    class="compose-form"
  >
    <div class="compose-form__sheet app-panel app-seam">
      <header class="compose-form__head">
        <span class="app-eyebrow compose-form__head-title">{{ t('mail.composeEyebrow') }}</span>
        <span class="app-mono compose-form__head-meta">
          {{ t('mail.recipientCount', { count: form.to.length }) }}
        </span>
      </header>

      <section class="compose-form__routing">
        <div class="compose-form__row">
          <span class="app-eyebrow">{{ t('mail.recipient') }}</span>
          <ElFormItem prop="to" class="compose-form__item">
            <ElSelect
              v-model="form.to"
              multiple
              filterable
              allow-create
              :default-first-option="false"
              :placeholder="t('mail.recipientPlaceholder')"
            />
          </ElFormItem>
        </div>

        <div class="compose-form__grid">
          <div class="compose-form__row">
            <span class="app-eyebrow">{{ t('mail.cc') }}</span>
            <ElFormItem prop="cc" class="compose-form__item">
              <ElSelect
                v-model="form.cc"
                multiple
                filterable
                allow-create
                :default-first-option="false"
                :placeholder="t('mail.ccPlaceholder')"
              />
            </ElFormItem>
          </div>

          <div class="compose-form__row">
            <span class="app-eyebrow">{{ t('mail.bcc') }}</span>
            <ElFormItem prop="bcc" class="compose-form__item">
              <ElSelect
                v-model="form.bcc"
                multiple
                filterable
                allow-create
                :default-first-option="false"
                :placeholder="t('mail.bccPlaceholder')"
              />
            </ElFormItem>
          </div>

          <div class="compose-form__row">
            <span class="app-eyebrow">{{ t('mail.subject') }}</span>
            <ElFormItem prop="subject" class="compose-form__item">
              <ElInput v-model="form.subject" :placeholder="t('mail.subjectPlaceholder')" />
            </ElFormItem>
          </div>

          <div class="compose-form__row">
            <span class="app-eyebrow">{{ t('mail.replyTo') }}</span>
            <ElFormItem prop="replyTo" class="compose-form__item">
              <ElInput v-model="form.replyTo" :placeholder="t('mail.replyToPlaceholder')" />
            </ElFormItem>
          </div>
        </div>
      </section>

      <section class="compose-form__row compose-form__row--body">
        <span class="app-eyebrow">{{ t('mail.body') }}</span>
        <ElFormItem prop="body" class="compose-form__item">
          <RichTextEditor
            v-model="form.htmlBody"
            :placeholder="t('mail.bodyPlaceholder')"
            @update:text="form.body = $event"
          />
        </ElFormItem>
      </section>

      <section class="compose-form__row">
        <span class="app-eyebrow">{{ t('mail.attachments') }}</span>
        <ElFormItem class="compose-form__item">
          <div class="compose-form__attachments">
            <input
              ref="fileInput"
              class="compose-form__file-input"
              type="file"
              multiple
              :aria-label="t('mail.addAttachment')"
              @change="onFilesSelected"
            />
            <IconButton
              :label="t('mail.addAttachment')"
              :icon="Upload"
              size="small"
              :loading="uploading"
              @click="pickFiles"
            />
            <ul v-if="attachments.length" class="compose-form__attachment-list">
              <li v-for="item in attachments" :key="String(item.file_id)" class="compose-form__attachment">
                <Paperclip class="compose-form__attachment-icon" />
                <span class="compose-form__attachment-name">{{ item.filename }}</span>
                <span class="compose-form__attachment-size app-mono">{{ formatFileSize(item.size_bytes) }}</span>
                <IconButton
                  :label="t('mail.removeAttachment')"
                  :icon="Delete"
                  size="small"
                  @click="removeAttachment(item.file_id)"
                />
              </li>
            </ul>
          </div>
        </ElFormItem>
      </section>

      <footer class="compose-form__footer">
        <span class="app-mono compose-form__footer-meta">
          {{ t('mail.attachmentCount', { count: attachments.length }) }}
        </span>
        <ElButton type="primary" :loading="props.sending" :disabled="props.sending" @click="submit">
          {{ props.sending ? t('mail.sending') : t('mail.send') }}
        </ElButton>
      </footer>
    </div>
  </ElForm>
</template>

<style scoped>
.compose-form__sheet {
  display: flex;
  flex-direction: column;
  padding: 0;
  overflow: hidden;
}

.compose-form__head {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  justify-content: space-between;
  gap: 4px 12px;
  padding: 14px 20px;
  border-bottom: 1px solid var(--app-line-soft);
  background: var(--app-surface-sunken);
}

.compose-form__head-title {
  margin: 0;
}

.compose-form__head-meta {
  color: var(--app-ink-muted);
  white-space: nowrap;
}

/* 每一行是一格「接线端子」：左侧等宽小标签，右侧输入区，中间一条发丝线。 */
.compose-form__row {
  display: grid;
  grid-template-columns: 88px minmax(0, 1fr);
  align-items: start;
  gap: 0 18px;
  padding: 14px 20px;
  border-bottom: 1px solid var(--app-line-soft);
}

/* 收件区的次要字段两列排布，宽屏上不留大片空白。 */
.compose-form__grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  border-bottom: 1px solid var(--app-line-soft);
}

.compose-form__grid .compose-form__row {
  border-bottom: none;
}

.compose-form__grid .compose-form__row:nth-child(even) {
  border-left: 1px solid var(--app-line-soft);
}

.compose-form__row .app-eyebrow {
  margin: 6px 0 0;
}

.compose-form__item {
  margin-bottom: 0;
}

.compose-form__item :deep(.el-form-item__content) {
  margin-left: 0;
}

.compose-form__item :deep(.el-form-item__error) {
  position: static;
  padding-top: 4px;
  font-size: 12px;
}

.compose-form__row--body {
  flex: 1;
  align-items: stretch;
}

.compose-form__row--body .compose-form__item,
.compose-form__row--body .compose-form__item :deep(.el-form-item__content) {
  height: 100%;
}

.compose-form__row--body .compose-form__item :deep(.el-form-item__content) {
  display: block;
}

.compose-form__attachments {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 10px;
  width: 100%;
}

.compose-form__file-input {
  position: absolute;
  width: 1px;
  height: 1px;
  overflow: hidden;
  clip: rect(0 0 0 0);
  clip-path: inset(50%);
  white-space: nowrap;
}

.compose-form__attachment-list {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 0;
  padding: 0;
  list-style: none;
}

.compose-form__attachment {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 4px 6px 4px 10px;
  border: 1px dashed var(--app-line);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  font-size: 13px;
}

.compose-form__attachment-icon {
  width: 14px;
  height: 14px;
  color: var(--app-ink-muted);
}

.compose-form__attachment-name {
  max-width: 220px;
  overflow: hidden;
  color: var(--app-ink-regular);
  text-overflow: ellipsis;
  white-space: nowrap;
}

.compose-form__attachment-size {
  color: var(--app-ink-muted);
}

.compose-form__footer {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 20px;
  background: var(--app-surface-sunken);
}

.compose-form__footer-meta {
  color: var(--app-ink-muted);
}

@media (max-width: 720px) {
  .compose-form__row {
    grid-template-columns: minmax(0, 1fr);
    gap: 4px;
  }

  .compose-form__grid {
    grid-template-columns: minmax(0, 1fr);
  }

  .compose-form__grid .compose-form__row:nth-child(even) {
    border-left: none;
  }

  /* 窄屏上正文按内容高度显示，不占满整屏。 */
  .compose-form__row--body {
    flex: none;
  }
}</style>
