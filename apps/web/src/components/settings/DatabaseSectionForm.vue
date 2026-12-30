<script setup lang="ts">
import {
  ElForm,
  ElFormItem,
  ElInput,
  ElOption,
  ElSelect,
  type FormInstance,
  type FormRules,
} from 'element-plus'
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

import type { SetupDatabase } from '@/types'

/** 各驱动的默认端口；sqlite 不连 TCP，没有端口。 */
const DRIVER_PORTS: Record<string, string> = {
  mysql: '3306',
  postgres: '5432',
}

/** 默认库名；mysql 里库名即 schema。 */
const DEFAULT_DB_NAME = 'lc_mail'

const section = defineModel<SetupDatabase>({ required: true })
const props = withDefaults(
  defineProps<{ pinned?: (key: string) => boolean; showTablePrefix?: boolean }>(),
  { pinned: () => false, showTablePrefix: true },
)

const { t } = useI18n()
const formRef = ref<FormInstance>()

const sqliteSelected = computed(() => section.value.driver === 'sqlite')

// 换驱动时补上该驱动的默认端口与默认库名：端口填错和库名填错都连不上，
// 让用户每次手打一遍只是徒增输错的机会。
// 只填空字段：用户自己填过的值不动。端口原先是上一个驱动的默认端口时跟着换，
// 否则从 mysql 切到 postgres 会留着 3306。
watch(
  () => section.value.driver,
  (driver, previous) => {
    const port = DRIVER_PORTS[driver]
    if (!port) return
    const current = section.value.port.trim()
    const previousPort = DRIVER_PORTS[previous ?? '']
    if (!current || current === previousPort) {
      section.value.port = port
    }
    if (!section.value.name.trim()) {
      section.value.name = DEFAULT_DB_NAME
    }
  },
)

/** 规则文案随语言切换换对象；必须用绑定形式 :validate-on-rule-change="false"（裸写传字符串不生效），否则空表单冒必填错误。 */
const rules = computed<FormRules>(() => ({
  driver: [{ required: true, message: t('setup.database.driverRequired'), trigger: 'change' }],
  sqlite_path: [
    {
      validator: (_rule, value, callback) => {
        if (section.value.driver === 'sqlite' && !String(value ?? '').trim()) {
          callback(new Error(t('setup.database.sqlitePathRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  host: [
    {
      validator: (_rule, value, callback) => {
        if (section.value.driver !== 'sqlite' && !String(value ?? '').trim()) {
          callback(new Error(t('setup.database.hostRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  name: [
    {
      validator: (_rule, value, callback) => {
        if (section.value.driver !== 'sqlite' && !String(value ?? '').trim()) {
          callback(new Error(t('setup.database.nameRequired')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
  table_prefix: [
    {
      validator: (_rule, value, callback) => {
        const v = String(value ?? '').trim()
        if (v && !/^[A-Za-z][A-Za-z0-9_]{0,31}$/.test(v)) {
          callback(new Error(t('setup.database.tablePrefixInvalid')))
          return
        }
        callback()
      },
      trigger: 'blur',
    },
  ],
}))

defineExpose({
  /** 校验通过返回 true；异常不向上抛。 */
  validate: async () => {
    if (!formRef.value) return true
    return formRef.value.validate().catch(() => false)
  },
})
</script>

<template>
  <el-form
    ref="formRef"
    :model="section"
    :rules="rules"
    label-width="160px"
    :validate-on-rule-change="false"
  >
    <el-form-item :label="t('setup.database.driver')" prop="driver">
      <el-select v-model="section.driver" :disabled="props.pinned('database.driver')">
        <el-option value="sqlite" label="SQLite" />
        <el-option value="mysql" label="MySQL" />
        <el-option value="postgres" label="PostgreSQL" />
      </el-select>
    </el-form-item>
    <el-form-item v-if="sqliteSelected" :label="t('setup.database.sqlitePath')" prop="sqlite_path">
      <el-input v-model="section.sqlite_path" :disabled="props.pinned('database.sqlite_path')" />
    </el-form-item>
    <template v-else>
      <el-form-item :label="t('setup.database.host')" prop="host">
        <el-input v-model="section.host" :disabled="props.pinned('database.host')" />
      </el-form-item>
      <el-form-item :label="t('setup.database.port')" prop="port">
        <el-input v-model="section.port" :disabled="props.pinned('database.port')" />
      </el-form-item>
      <el-form-item :label="t('setup.database.username')" prop="username">
        <el-input v-model="section.username" :disabled="props.pinned('database.username')" />
      </el-form-item>
      <el-form-item :label="t('setup.database.password')" prop="password">
        <el-input
          v-model="section.password"
          type="password"
          show-password
          :disabled="props.pinned('database.password')"
        />
      </el-form-item>
      <el-form-item :label="t('setup.database.name')" prop="name">
        <el-input v-model="section.name" :disabled="props.pinned('database.name')" />
      </el-form-item>
      <el-form-item v-if="section.driver === 'postgres'" :label="t('setup.database.schema')" prop="schema">
        <el-input v-model="section.schema" :disabled="props.pinned('database.schema')" />
      </el-form-item>
      <el-form-item v-if="props.showTablePrefix" :label="t('setup.database.tablePrefix')" prop="table_prefix">
        <el-input
          v-model="section.table_prefix"
          :disabled="props.pinned('database.table_prefix')"
          placeholder="lc_"
        />
      </el-form-item>
      <el-form-item v-if="section.driver === 'postgres'" :label="t('setup.database.sslMode')" prop="ssl_mode">
        <el-input v-model="section.ssl_mode" :disabled="props.pinned('database.ssl_mode')" />
      </el-form-item>
    </template>
  </el-form>
</template>
