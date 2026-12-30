<script setup lang="ts">
/** 欢迎页：普通用户登录后的唯一落地页；展示账号信息与各邮件文件夹的占用统计。 */
import { ElButton, ElDescriptions, ElDescriptionsItem, ElTable, ElTableColumn, ElTag } from 'element-plus'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'

import PageHeader from '@/components/layout/PageHeader.vue'
import { ApiError } from '@/api/client'
import { errorMessageFrom } from '@/api/errorMessages'
import { listFolderStats, SYSTEM_FOLDER_LABEL_KEYS } from '@/api/mail'
import { useAuthStore } from '@/stores/auth'
import { useSystemStore } from '@/stores/system'
import type { MailFolderStat, MailFolderStats } from '@/types'
import { formatFolderSize } from '@/utils/size'

const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const system = useSystemStore()

const user = computed(() => auth.user)
const isAdmin = computed(() => auth.isAdmin)

/** 标题读不到时显示读取失败，不显示半截句子。 */
const welcomeSubtitle = computed(() =>
  system.title ? t('welcome.subtitle', { title: system.title }) : t('app.titleUnavailable'),
)

const roleNames: Record<string, string> = {
  admin: 'admin',
  user: 'user',
}

const stats = ref<MailFolderStats | null>(null)
const statsLoading = ref(false)
/** 统计读取失败时的提示；空串表示没出错。 */
const statsError = ref('')
/** 邮件服务未启用（后端返回 503）时置位：这时不显示统计表，改显示说明。 */
const mailUnavailable = ref(false)

const folders = computed(() => stats.value?.folders ?? [])
const totalCount = computed(() => stats.value?.total_count ?? 0)
const totalSize = computed(() => stats.value?.total_size_bytes ?? 0)

/** 系统文件夹用语言包里的界面名，自定义文件夹按「父/子」路径显示。 */
function folderLabel(stat: MailFolderStat): string {
  const key = SYSTEM_FOLDER_LABEL_KEYS[stat.folder]
  return key ? t(key) : stat.path
}

async function loadStats(): Promise<void> {
  statsLoading.value = true
  statsError.value = ''
  mailUnavailable.value = false
  try {
    stats.value = await listFolderStats()
  } catch (err) {
    stats.value = null
    if (err instanceof ApiError && err.code === 'service_unavailable') {
      mailUnavailable.value = true
    } else {
      statsError.value = errorMessageFrom(err)
    }
  } finally {
    statsLoading.value = false
  }
}

onMounted(loadStats)
</script>

<template>
  <div class="welcome-view">
    <PageHeader :title="t('welcome.title')" :description="welcomeSubtitle" />

    <span class="app-eyebrow">{{ t('route.welcome') }}</span>

    <ElDescriptions v-if="user" :column="1" border class="welcome-view__card">
      <ElDescriptionsItem :label="t('welcome.username')">{{ user.username }}</ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.displayName')">
        {{ user.display_name }}
      </ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.email')">
        {{ user.email || '-' }}
      </ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.source')">
        {{ user.source === 'ldap' ? t('welcome.sourceLdap') : t('welcome.sourceLocal') }}
      </ElDescriptionsItem>
      <ElDescriptionsItem :label="t('welcome.roles')">
        <ElTag v-if="user.roles.length === 0" size="small" type="info">
          {{ t('welcome.noRoles') }}
        </ElTag>
        <ElTag v-for="role in user.roles" :key="role" size="small" class="welcome-view__role">
          {{ roleNames[role] ?? role }}
        </ElTag>
      </ElDescriptionsItem>
    </ElDescriptions>

    <section class="welcome-view__stats">
      <header class="welcome-view__stats-header">
        <h2 class="welcome-view__stats-title">{{ t('welcome.statsTitle') }}</h2>
        <ElButton :loading="statsLoading" @click="loadStats">{{ t('common.refresh') }}</ElButton>
      </header>

      <p v-if="mailUnavailable" class="welcome-view__hint">{{ t('welcome.mailUnavailable') }}</p>

      <div v-else-if="statsError" class="welcome-view__stats-error">
        <span>{{ statsError }}</span>
        <ElButton :loading="statsLoading" @click="loadStats">{{ t('common.retry') }}</ElButton>
      </div>

      <ElTable v-else :data="folders" border class="welcome-view__stats-table">
        <ElTableColumn :label="t('welcome.statsFolder')" min-width="200">
          <template #default="{ row }">
            <ElButton
              link
              type="primary"
              class="welcome-view__stats-folder"
              :style="{ paddingLeft: `${(row as MailFolderStat).depth * 16}px` }"
              @click="router.push(`/mail?folder=${row.folder}`)"
            >
              {{ folderLabel(row as MailFolderStat) }}
            </ElButton>
          </template>
        </ElTableColumn>
        <ElTableColumn :label="t('welcome.statsCount')" width="140">
          <template #default="{ row }">{{ (row as MailFolderStat).count }}</template>
        </ElTableColumn>
        <ElTableColumn :label="t('welcome.statsSize')" width="180">
          <template #default="{ row }">{{ formatFolderSize((row as MailFolderStat).size_bytes) }}</template>
        </ElTableColumn>
      </ElTable>

      <p v-if="!mailUnavailable && !statsError" class="welcome-view__stats-total">
        {{ t('welcome.statsTotal', { count: totalCount, size: formatFolderSize(totalSize) }) }}
      </p>
    </section>

    <p v-if="!isAdmin" class="welcome-view__hint">{{ t('welcome.noAdmin') }}</p>
  </div>
</template>

<style scoped>
.welcome-view__card {
  max-width: 640px;
  margin-bottom: 16px;
  border-radius: var(--app-radius);
  overflow: hidden;
}

.welcome-view__role {
  margin-right: 6px;
}

.welcome-view__hint {
  margin: 0;
  font-size: 13px;
  color: var(--el-text-color-secondary);
}

.welcome-view__stats {
  max-width: 640px;
  margin-bottom: 16px;
}

.welcome-view__stats-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin-bottom: 10px;
}

.welcome-view__stats-title {
  margin: 0;
  font-size: 15px;
  font-weight: 600;
}

.welcome-view__stats-folder {
  width: 100%;
  justify-content: flex-start;
}

.welcome-view__stats-table {
  border-radius: var(--app-radius);
}

.welcome-view__stats-error {
  display: flex;
  align-items: center;
  gap: 12px;
  font-size: 13px;
  color: var(--el-color-danger);
}

.welcome-view__stats-total {
  margin: 10px 0 0;
  font-size: 13px;
  color: var(--el-text-color-secondary);
}
</style>
