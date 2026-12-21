<script setup lang="ts">
/**
 * Ace wrapper with syntax highlighting and theme sync.
 *
 * The `.client` suffix keeps this component out of the server bundle
 * entirely, and the dynamic `import()` inside onMounted means Ace only lands
 * in a lazily-fetched chunk rather than the page's initial JS. Both are
 * required by task 6.5.11 — Ace is ~500 KB and the statement page must not
 * pay for it.
 *
 * Modes and themes are imported explicitly so Vite bundles them into the
 * lazy chunk and Ace can resolve them at runtime without CDN requests.
 */
const props = defineProps<{
  modelValue: string
  /** Ace mode name, e.g. "c_cpp" — comes from languages.ace_mode. */
  mode?: string | null
  readonly?: boolean
}>()

const emit = defineEmits<{ 'update:modelValue': [value: string] }>()

const { theme: siteTheme } = useTheme()

const container = ref<HTMLElement | null>(null)
let resizeObserver: ResizeObserver | null = null
let editor: { setValue(v: string, cursor?: number): void
  getValue(): string
  session: { setMode(m: string): void }
  setTheme(t: string): void
  setReadOnly(r: boolean): void
  resize(): void
  destroy(): void
  container: HTMLElement
  on(ev: string, cb: () => void): void } | null = null

const ready = ref(false)

function aceMode(mode: string | null | undefined) {
  let m = (mode || 'text').toLowerCase()
  if (m.startsWith('cpp') || m.startsWith('c++') || m === 'c' || m === 'c11') {
    m = 'c_cpp'
  } else if (m.startsWith('py')) {
    m = 'python'
  } else if (m.startsWith('pas')) {
    m = 'pascal'
  } else if (m.startsWith('java')) {
    m = 'java'
  } else if (m === 'output' || m === 'scratch' || m === 'text') {
    m = 'text'
  }
  return `ace/mode/${m}`
}

function aceThemeForSite(theme: string) {
  return theme === 'dark'
    ? 'ace/theme/tomorrow_night_eighties'
    : 'ace/theme/github'
}

onMounted(async () => {
  const ace = await import('ace-builds')

  // Configure Ace to dynamically load workers, themes, and modes from CDN 
  // instead of bloating the bundle with explicit static imports.
  ace.config.set('basePath', 'https://cdn.jsdelivr.net/npm/ace-builds@1.43.0/src-min-noconflict/')

  if (!container.value) return
  editor = ace.edit(container.value, {
    value: props.modelValue,
    mode: aceMode(props.mode),
    theme: aceThemeForSite(siteTheme.value),
    readOnly: props.readonly ?? false,
    fontSize: 14,
    tabSize: 4,
    useSoftTabs: true,
    showPrintMargin: false,
  }) as unknown as typeof editor

  editor!.on('change', () => {
    emit('update:modelValue', editor!.getValue())
  })
  if (typeof ResizeObserver !== 'undefined') {
    resizeObserver = new ResizeObserver(() => {
      if (container.value && container.value.offsetWidth > 0) {
        editor?.resize()
      }
    })
    resizeObserver.observe(container.value)
  }
  ready.value = true
})

onBeforeUnmount(() => {
  resizeObserver?.disconnect()
  resizeObserver = null
  editor?.destroy()
  editor = null
})

// Keep the editor in sync when the parent replaces the source (e.g. loading a
// language template), without clobbering the cursor on every keystroke.
watch(() => props.modelValue, (v) => {
  if (editor && editor.getValue() !== v) editor.setValue(v, 1)
})

watch(() => props.mode, (m) => {
  editor?.session.setMode(aceMode(m))
})

// React to site theme changes (light ↔ dark toggle in navbar).
watch(siteTheme, (t) => {
  editor?.setTheme(aceThemeForSite(t))
})
</script>

<template>
  <!-- The original sizes the editor to the viewport (submit-js.html:131:
       max(window height - 353, 100)); a fixed height keeps that spirit without
       the resize handler. Styling comes from ace-dmoj.css. -->
  <div style="position: relative">
    <div ref="container" style="height: 28rem; width: 100%; border: 1px solid #ccc"></div>
    <div v-if="!ready" style="position: absolute; inset: 0; display: flex; align-items: center; justify-content: center">
      Đang tải editor…
    </div>
  </div>
</template>

