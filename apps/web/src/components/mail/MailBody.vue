<script setup lang="ts">
/** 邮件正文：优先渲染 HTML 正文，退回纯文本正文。 */
import { useI18n } from 'vue-i18n'

import type { MailMessage } from '@/types'

defineProps<{
  message: MailMessage
}>()

const { t } = useI18n()
</script>

<template>
  <section class="mail-body">
    <!--
      后端在入库前用 bluemonday 消毒了 HTML 正文（去掉 script、事件属性等），
      所以这里直接 v-html 渲染，不再套 iframe 隔离。
    -->
    <div v-if="message.html_body" class="mail-body__html" v-html="message.html_body"></div>
    <pre v-else-if="message.text_body" class="mail-body__text">{{ message.text_body }}</pre>
    <p v-else class="mail-body__empty">{{ t('mail.noBody') }}</p>
  </section>
</template>

<style scoped>
.mail-body {
  padding: 22px;
}

.mail-body__html {
  color: var(--app-ink-regular);
  font-size: 14.5px;
  line-height: 1.75;
  overflow-wrap: anywhere;
}

.mail-body__html :deep(img) {
  max-width: 100%;
  border-radius: var(--app-radius-sm);
}

.mail-body__html :deep(a) {
  color: var(--app-signal);
}

.mail-body__html :deep(table) {
  width: 100%;
  margin: 12px 0;
  border-collapse: collapse;
}

.mail-body__html :deep(th),
.mail-body__html :deep(td) {
  padding: 6px 10px;
  border: 1px solid var(--app-line);
  vertical-align: top;
}

.mail-body__html :deep(th) {
  background: var(--app-surface-sunken);
  font-weight: 600;
  text-align: left;
}

.mail-body__html :deep(blockquote) {
  margin: 12px 0;
  padding: 2px 0 2px 14px;
  border-left: 3px solid var(--app-line);
  color: var(--app-ink-muted);
}

.mail-body__html :deep(pre) {
  padding: 12px 14px;
  border: 1px solid var(--app-line-soft);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  font-family: var(--app-font-mono);
  font-size: 12.5px;
  overflow-x: auto;
}

.mail-body__text {
  margin: 0;
  color: var(--app-ink-regular);
  font-family: var(--app-font-mono);
  font-size: 13px;
  line-height: 1.75;
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}

.mail-body__empty {
  margin: 0;
  color: var(--app-ink-muted);
  font-size: 13px;
}
</style>
