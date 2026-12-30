<script setup lang="ts">
/** 富文本正文编辑器：所见即所得，输出 HTML 正文；纯文本由正文内容另存一份，供搜索与规则匹配用。 */
import { EditorContent, useEditor } from '@tiptap/vue-3'
import StarterKit from '@tiptap/starter-kit'
import Placeholder from '@tiptap/extension-placeholder'
import { TableKit } from '@tiptap/extension-table'
import { TextStyleKit } from '@tiptap/extension-text-style'
import { ElColorPicker, ElOption, ElSelect } from 'element-plus'
import { computed, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps<{
  /** 编辑器的 HTML 内容。 */
  modelValue: string
  placeholder: string
}>()

const emit = defineEmits<{
  'update:modelValue': [html: string]
  'update:text': [text: string]
}>()

const { t } = useI18n()

const editor = useEditor({
  content: props.modelValue,
  extensions: [
    StarterKit,
    Placeholder.configure({ placeholder: () => props.placeholder }),
    TableKit.configure({ table: { resizable: false } }),
    TextStyleKit,
  ],
  onUpdate: ({ editor: current }) => {
    emit('update:modelValue', current.getHTML())
    emit('update:text', current.getText())
  },
  // 光标移动或样式变化时刷新工具栏上的当前字体、字号、颜色。
  onTransaction: () => {
    selectionTick.value++
  },
})

/** 事务计数：用来在编辑器状态变化时重算工具栏上的当前值。 */
const selectionTick = ref(0)

onBeforeUnmount(() => {
  editor.value?.destroy()
})

interface ToolbarAction {
  key: string
  label: string
  glyph: string
  isActive: () => boolean
  run: () => void
}

const actions = computed<ToolbarAction[]>(() => {
  const current = editor.value
  if (!current) return []
  return [
    {
      key: 'bold',
      label: t('mail.editorBold'),
      glyph: 'B',
      isActive: () => current.isActive('bold'),
      run: () => current.chain().focus().toggleBold().run(),
    },
    {
      key: 'italic',
      label: t('mail.editorItalic'),
      glyph: 'I',
      isActive: () => current.isActive('italic'),
      run: () => current.chain().focus().toggleItalic().run(),
    },
    {
      key: 'underline',
      label: t('mail.editorUnderline'),
      glyph: 'U',
      isActive: () => current.isActive('underline'),
      run: () => current.chain().focus().toggleUnderline().run(),
    },
    {
      key: 'strike',
      label: t('mail.editorStrike'),
      glyph: 'S',
      isActive: () => current.isActive('strike'),
      run: () => current.chain().focus().toggleStrike().run(),
    },
    {
      key: 'bulletList',
      label: t('mail.editorBulletList'),
      glyph: '•',
      isActive: () => current.isActive('bulletList'),
      run: () => current.chain().focus().toggleBulletList().run(),
    },
    {
      key: 'orderedList',
      label: t('mail.editorOrderedList'),
      glyph: '1.',
      isActive: () => current.isActive('orderedList'),
      run: () => current.chain().focus().toggleOrderedList().run(),
    },
    {
      key: 'blockquote',
      label: t('mail.editorQuote'),
      glyph: '❝',
      isActive: () => current.isActive('blockquote'),
      run: () => current.chain().focus().toggleBlockquote().run(),
    },
    {
      key: 'codeBlock',
      label: t('mail.editorCodeBlock'),
      glyph: '</>',
      isActive: () => current.isActive('codeBlock'),
      run: () => current.chain().focus().toggleCodeBlock().run(),
    },
  ]
})

interface TableAction {
  key: string
  label: string
  glyph: string
  /** 只有光标在表格里时，这几个操作才可用。 */
  needsTable: boolean
  run: () => void
}

const tableActions = computed<TableAction[]>(() => {
  const current = editor.value
  if (!current) return []
  return [
    {
      key: 'insertTable',
      label: t('mail.editorInsertTable'),
      glyph: '▦',
      needsTable: false,
      run: () => current.chain().focus().insertTable({ rows: 3, cols: 3, withHeaderRow: true }).run(),
    },
    {
      key: 'addRow',
      label: t('mail.editorAddRow'),
      glyph: '行+',
      needsTable: true,
      run: () => current.chain().focus().addRowAfter().run(),
    },
    {
      key: 'deleteRow',
      label: t('mail.editorDeleteRow'),
      glyph: '行−',
      needsTable: true,
      run: () => current.chain().focus().deleteRow().run(),
    },
    {
      key: 'addColumn',
      label: t('mail.editorAddColumn'),
      glyph: '列+',
      needsTable: true,
      run: () => current.chain().focus().addColumnAfter().run(),
    },
    {
      key: 'deleteColumn',
      label: t('mail.editorDeleteColumn'),
      glyph: '列−',
      needsTable: true,
      run: () => current.chain().focus().deleteColumn().run(),
    },
    {
      key: 'deleteTable',
      label: t('mail.editorDeleteTable'),
      glyph: '⌫',
      needsTable: true,
      run: () => current.chain().focus().deleteTable().run(),
    },
  ]
})

/** 光标是否在表格里：决定行列操作能不能点。 */
const cursorInTable = computed(() => editor.value?.isActive('table') ?? false)

interface FontOption {
  value: string
  label: string
}

const fontOptions = computed<FontOption[]>(() => [
  { value: '', label: t('mail.editorFontDefault') },
  { value: 'sans-serif', label: t('mail.editorFontSans') },
  { value: 'serif', label: t('mail.editorFontSerif') },
  { value: 'monospace', label: t('mail.editorFontMono') },
  { value: "'Microsoft YaHei', 'PingFang SC', sans-serif", label: t('mail.editorFontYaHei') },
  { value: "'SimSun', 'Songti SC', serif", label: t('mail.editorFontSong') },
  { value: "'KaiTi', 'Kaiti SC', serif", label: t('mail.editorFontKai') },
  { value: "'Helvetica Neue', Helvetica, Arial, sans-serif", label: t('mail.editorFontHelvetica') },
])

const fontSizeOptions = ['12px', '13px', '14px', '16px', '18px', '20px', '24px']

/** 常用文字色：与站内设计变量同一套色相，另加一个标准蓝。 */
const colorOptions = ['#171f2a', '#3b4756', '#0b6e77', '#a8561b', '#b4341f', '#1f5fd0']

const currentFontFamily = computed(() => {
  void selectionTick.value
  return editor.value?.getAttributes('textStyle').fontFamily ?? ''
})

const currentFontSize = computed(() => {
  void selectionTick.value
  return editor.value?.getAttributes('textStyle').fontSize ?? ''
})

const currentColor = computed(() => {
  void selectionTick.value
  return editor.value?.getAttributes('textStyle').color ?? ''
})

function applyFontFamily(value: string) {
  const current = editor.value
  if (!current) return
  if (value === '') {
    current.chain().focus().unsetFontFamily().run()
    return
  }
  current.chain().focus().setFontFamily(value).run()
}

function applyFontSize(value: string) {
  const current = editor.value
  if (!current) return
  if (value === '') {
    current.chain().focus().unsetFontSize().run()
    return
  }
  current.chain().focus().setFontSize(value).run()
}

function applyColor(value: string | null) {
  const current = editor.value
  if (!current) return
  if (!value) {
    current.chain().focus().unsetColor().run()
    return
  }
  current.chain().focus().setColor(value).run()
}

function undo() {
  editor.value?.chain().focus().undo().run()
}

function redo() {
  editor.value?.chain().focus().redo().run()
}
</script>

<template>
  <div class="rich-text-editor">
    <div class="rich-text-editor__row rich-text-editor__row--format">
      <button
        v-for="action in actions"
        :key="action.key"
        type="button"
        class="rich-text-editor__tool"
        :class="{ 'rich-text-editor__tool--on': action.isActive() }"
        :aria-label="action.label"
        :aria-pressed="action.isActive()"
        :title="action.label"
        @click="action.run()"
      >
        {{ action.glyph }}
      </button>
      <span class="rich-text-editor__divider" />
      <button
        v-for="action in tableActions"
        :key="action.key"
        type="button"
        class="rich-text-editor__tool"
        :class="{ 'rich-text-editor__tool--text': action.glyph.length > 1 }"
        :disabled="action.needsTable && !cursorInTable"
        :aria-label="action.label"
        :title="action.label"
        @click="action.run()"
      >
        {{ action.glyph }}
      </button>

      <span class="rich-text-editor__spacer" />
      <button
        type="button"
        class="rich-text-editor__tool rich-text-editor__tool--wide"
        :aria-label="t('mail.editorUndo')"
        :title="t('mail.editorUndo')"
        @click="undo"
      >
        ↶
      </button>
      <button
        type="button"
        class="rich-text-editor__tool rich-text-editor__tool--wide"
        :aria-label="t('mail.editorRedo')"
        :title="t('mail.editorRedo')"
        @click="redo"
      >
        ↷
      </button>
    </div>

    <div class="rich-text-editor__row rich-text-editor__row--type">
      <span class="app-eyebrow rich-text-editor__type-label">{{ t('mail.editorFont') }}</span>
      <ElSelect
        :model-value="currentFontFamily"
        size="small"
        class="rich-text-editor__font"
        :aria-label="t('mail.editorFont')"
        @change="applyFontFamily"
      >
        <ElOption
          v-for="option in fontOptions"
          :key="option.value"
          :label="option.label"
          :value="option.value"
        />
      </ElSelect>

      <span class="app-eyebrow rich-text-editor__type-label">{{ t('mail.editorFontSize') }}</span>
      <ElSelect
        :model-value="currentFontSize"
        size="small"
        class="rich-text-editor__size"
        :aria-label="t('mail.editorFontSize')"
        @change="applyFontSize"
      >
        <ElOption :label="t('mail.editorFontDefault')" value="" />
        <ElOption v-for="size in fontSizeOptions" :key="size" :label="size" :value="size" />
      </ElSelect>

      <span class="app-eyebrow rich-text-editor__type-label">{{ t('mail.editorTextColor') }}</span>
      <span class="rich-text-editor__swatches">
        <button
          v-for="color in colorOptions"
          :key="color"
          type="button"
          class="rich-text-editor__swatch"
          :class="{ 'rich-text-editor__swatch--on': currentColor === color }"
          :style="{ background: color }"
          :aria-label="color"
          :title="color"
          @click="applyColor(color)"
        />
        <ElColorPicker
          size="small"
          :model-value="currentColor || undefined"
          :predefine="colorOptions"
          :aria-label="t('mail.editorTextColor')"
          @change="applyColor"
        />
      </span>
    </div>

    <EditorContent class="rich-text-editor__content" :editor="editor" />

    <p class="rich-text-editor__hint">{{ t('mail.htmlSanitizedHint') }}</p>
  </div>
</template>

<style scoped>
.rich-text-editor {
  display: flex;
  flex-direction: column;
  width: 100%;
  height: 100%;
  border: 1px solid var(--app-line);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface);
}

.rich-text-editor__row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px;
  padding: 6px 8px;
  border-bottom: 1px solid var(--app-line-soft);
  background: var(--app-surface-sunken);
}

.rich-text-editor__spacer {
  flex: 1;
}

.rich-text-editor__divider {
  width: 1px;
  height: 16px;
  margin: 0 4px;
  background: var(--app-line);
}

/* 工具按钮用等宽字形，一眼能看出是排版控制。 */
.rich-text-editor__tool {
  min-width: 26px;
  height: 26px;
  padding: 0 6px;
  border: 1px solid transparent;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--app-ink-regular);
  font-family: var(--app-font-mono);
  font-size: 12.5px;
  line-height: 1;
  cursor: pointer;
  transition:
    background-color 0.15s ease,
    border-color 0.15s ease,
    color 0.15s ease;
}

.rich-text-editor__tool:disabled {
  color: var(--app-ink-faint);
  cursor: not-allowed;
  opacity: 0.55;
}

.rich-text-editor__tool:not(:disabled):hover {
  border-color: var(--app-line);
  background: var(--app-surface);
  color: var(--app-ink);
}

.rich-text-editor__tool--on {
  border-color: var(--app-signal);
  background: var(--app-signal-soft);
  color: var(--app-signal);
}

.rich-text-editor__tool--wide {
  font-size: 15px;
}

.rich-text-editor__tool--text {
  font-size: 11.5px;
}

.rich-text-editor__row--type {
  border-top: 1px solid var(--app-line-soft);
  border-bottom: none;
}

.rich-text-editor__type-label {
  margin: 0 2px 0 4px;
}

.rich-text-editor__font {
  width: 150px;
}

.rich-text-editor__size {
  width: 96px;
}

.rich-text-editor__swatches {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.rich-text-editor__swatch {
  width: 20px;
  height: 20px;
  padding: 0;
  border: 1px solid var(--app-line);
  border-radius: 4px;
  cursor: pointer;
  transition: box-shadow 0.15s ease;
}

.rich-text-editor__swatch--on {
  box-shadow: 0 0 0 2px var(--app-signal);
}

.rich-text-editor__content {
  flex: 1;
  min-height: 0;
  overflow-y: auto;
}

.rich-text-editor__content :deep(.tiptap) {
  min-height: 260px;
  padding: 14px 16px;
  color: var(--app-ink-regular);
  font-size: 14px;
  line-height: 1.7;
  outline: none;
  overflow-wrap: anywhere;
}

.rich-text-editor__content :deep(.tiptap p) {
  margin: 0 0 10px;
}

.rich-text-editor__content :deep(.tiptap p:last-child) {
  margin-bottom: 0;
}

.rich-text-editor__content :deep(.tiptap ul),
.rich-text-editor__content :deep(.tiptap ol) {
  margin: 0 0 10px;
  padding-left: 22px;
}

.rich-text-editor__content :deep(.tiptap blockquote) {
  margin: 10px 0;
  padding: 2px 0 2px 14px;
  border-left: 3px solid var(--app-line);
  color: var(--app-ink-muted);
}

.rich-text-editor__content :deep(.tiptap pre) {
  margin: 10px 0;
  padding: 12px 14px;
  border: 1px solid var(--app-line-soft);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface-sunken);
  font-family: var(--app-font-mono);
  font-size: 12.5px;
  overflow-x: auto;
}

.rich-text-editor__content :deep(.tiptap code) {
  font-family: var(--app-font-mono);
  font-size: 12.5px;
}

.rich-text-editor__content :deep(.tiptap table) {
  width: 100%;
  margin: 10px 0;
  border-collapse: collapse;
  table-layout: fixed;
}

.rich-text-editor__content :deep(.tiptap th),
.rich-text-editor__content :deep(.tiptap td) {
  min-width: 60px;
  padding: 6px 10px;
  border: 1px solid var(--app-line);
  vertical-align: top;
}

.rich-text-editor__content :deep(.tiptap th) {
  background: var(--app-surface-sunken);
  font-weight: 600;
  text-align: left;
}

.rich-text-editor__content :deep(.tiptap .selectedCell::after) {
  background: var(--app-signal-soft);
}

.rich-text-editor__content :deep(.tiptap a) {
  color: var(--app-signal);
  text-decoration: underline;
}

.rich-text-editor__content :deep(.tiptap p.is-editor-empty:first-child::before) {
  content: attr(data-placeholder);
  float: left;
  height: 0;
  color: var(--app-ink-faint);
  pointer-events: none;
}

.rich-text-editor__hint {
  margin: 0;
  padding: 6px 12px;
  border-top: 1px solid var(--app-line-soft);
  background: var(--app-surface-sunken);
  color: var(--app-ink-muted);
  font-size: 11.5px;
}
</style>
