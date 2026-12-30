<script setup lang="ts">
/** 通用右键菜单：跟随鼠标位置浮出的一层菜单项，点击别处或按 ESC 关闭。 */
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'

export interface ContextMenuItem {
  key: string
  label: string
  /** 危险操作用红色显示。 */
  danger?: boolean
  disabled?: boolean
}

const props = defineProps<{
  visible: boolean
  /** 菜单左上角相对视口的位置。 */
  x: number
  y: number
  items: ContextMenuItem[]
}>()

const emit = defineEmits<{
  select: [key: string]
  close: []
}>()

const menuRef = ref<HTMLElement | null>(null)
/** 实际落点：贴到视口边缘时把菜单挪回来。 */
const position = ref({ left: 0, top: 0 })

function updatePosition() {
  const el = menuRef.value
  const width = el?.offsetWidth ?? 180
  const height = el?.offsetHeight ?? 0
  const maxLeft = window.innerWidth - width - 8
  const maxTop = window.innerHeight - height - 8
  position.value = {
    left: Math.max(8, Math.min(props.x, maxLeft)),
    top: Math.max(8, Math.min(props.y, maxTop)),
  }
}

function onPointerDown(event: MouseEvent) {
  if (!props.visible) return
  if (menuRef.value?.contains(event.target as Node)) return
  emit('close')
}

function onKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape') return
  if (!props.visible) return
  emit('close')
}

watch(
  () => props.visible,
  async (visible) => {
    if (!visible) return
    await nextTick()
    updatePosition()
  },
)

onMounted(() => {
  document.addEventListener('pointerdown', onPointerDown)
  document.addEventListener('keydown', onKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('pointerdown', onPointerDown)
  document.removeEventListener('keydown', onKeydown)
})
</script>

<template>
  <Teleport to="body">
    <div
      v-if="props.visible"
      ref="menuRef"
      class="context-menu"
      :style="{ left: `${position.left}px`, top: `${position.top}px` }"
      role="menu"
    >
      <button
        v-for="item in props.items"
        :key="item.key"
        type="button"
        class="context-menu__item"
        :class="{ 'context-menu__item--danger': item.danger }"
        :disabled="item.disabled"
        role="menuitem"
        @click="emit('select', item.key)"
      >
        {{ item.label }}
      </button>
    </div>
  </Teleport>
</template>

<style scoped>
.context-menu {
  position: fixed;
  z-index: 3000;
  min-width: 160px;
  padding: 4px;
  border: 1px solid var(--app-line);
  border-radius: var(--app-radius-sm);
  background: var(--app-surface);
  box-shadow: var(--app-shadow);
}

.context-menu__item {
  display: block;
  width: 100%;
  padding: 7px 10px;
  border: none;
  border-radius: var(--app-radius-sm);
  background: transparent;
  color: var(--app-ink-regular);
  font-size: 13px;
  text-align: left;
  cursor: pointer;
}

.context-menu__item:hover:not(:disabled) {
  background: var(--app-surface-sunken);
  color: var(--app-ink-regular);
}

.context-menu__item:disabled {
  color: var(--app-ink-muted);
  cursor: not-allowed;
}

.context-menu__item--danger {
  color: var(--el-color-error);
}

.context-menu__item--danger:hover:not(:disabled) {
  background: var(--el-color-error-light-9);
  color: var(--el-color-error);
}
</style>
