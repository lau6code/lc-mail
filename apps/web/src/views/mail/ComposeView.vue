<script setup lang="ts">
/** 写信页：填收件人与正文、上传附件，把信发出去；失败把后端原因显示给用户。 */
import { ElMessage } from 'element-plus'
import { ArrowLeft } from '@element-plus/icons-vue'
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'

import { ApiError } from '@/api/client'
import { errorMessageFrom } from '@/api/errorMessages'
import { sendMessage } from '@/api/mail'
import IconButton from '@/components/IconButton.vue'
import ComposeForm from '@/components/mail/ComposeForm.vue'
import PageHeader from '@/components/layout/PageHeader.vue'
import { useMailStore } from '@/stores/mail'
import type { MailSendRequest } from '@/types'

const { t } = useI18n()
const router = useRouter()
const mail = useMailStore()

const sending = ref(false)

/** 回复或转发带过来的草稿：进页面时取走一次，之后再进写信页是空白信。 */
const draft = mail.takeDraft()

/**
 * 发信失败：投递失败（502）要带上后端给出的原因，其余错误按错误码查文案。
 *
 * 投递失败分两种：本地收件人已收到、外部没送到（details.delivery=partial），
 * 与整封都没送到；文案要说清区别。
 */
function sendFailureText(err: unknown): string {
  if (err instanceof ApiError && err.code === 'mail_delivery_failed') {
    const details = err.details as { delivery?: string } | undefined
    if (details?.delivery === 'partial') {
      return t('mail.sendPartial')
    }
    return t('mail.deliveryFailed', { reason: err.message })
  }
  return errorMessageFrom(err)
}

async function onSubmit(request: MailSendRequest) {
  sending.value = true
  try {
    const result = await sendMessage(request)
    ElMessage.success(t('mail.sendSuccess'))
    // id 为 null = 按发信设置没留副本，跳「已发送」只会看到空列表，回收件箱。
    if (result.id === null) {
      await router.push({ name: 'mail-inbox' })
    } else {
      await router.push({ name: 'mail-inbox', query: { folder: 'sent' } })
    }
  } catch (err) {
    ElMessage.error(sendFailureText(err))
  } finally {
    sending.value = false
  }
}
</script>

<template>
  <div class="compose-view">
    <PageHeader :title="t('route.mailCompose')" :description="t('mail.composeDescription')">
      <IconButton
        :label="t('mail.backToInbox')"
        :icon="ArrowLeft"
        size="small"
        @click="router.push({ name: 'mail-inbox' })"
      />
    </PageHeader>

    <ComposeForm :sending="sending" :draft="draft" @submit="onSubmit" />
  </div>
</template>

<style scoped>
.compose-view {
  display: flex;
  flex-direction: column;
  min-height: 100%;
}

/* 表单铺满画布：右侧不留空白。 */
.compose-form {
  flex: 1;
}</style>
