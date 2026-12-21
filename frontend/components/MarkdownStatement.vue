<script setup lang="ts">
import { renderMarkdown } from '~/utils/markdown'

const props = defineProps<{ source: string; fullMarkup?: boolean }>()

// Rendered on the server too, so crawlers and no-JS clients see the statement.
const html = computed(() => renderMarkdown(props.source, Boolean(props.fullMarkup)))

const root = ref<HTMLElement | null>(null)

/**
 * MathJax runs client-side only. It is loaded once, lazily, and re-typesets
 * whenever the statement changes (SPA navigation between problems).
 */
async function typeset() {
  if (!import.meta.client) return
  const mj = (window as { MathJax?: { typesetPromise?: (els: HTMLElement[]) => Promise<void> } }).MathJax
  if (!mj?.typesetPromise || !root.value) return
  await mj.typesetPromise([root.value])
}

/** Click-to-reveal spoilers, as in vnoj/resources/common.js:321-324. */
function onClick(e: MouseEvent) {
  const target = (e.target as HTMLElement | null)?.closest('blockquote.spoiler')
  if (target) target.classList.toggle('is-visible')
}

onMounted(() => {
  if (!document.querySelector('script[src*="mathjax"]')) {
    useHead({
      script: [
        {
          key: 'mathjax-config',
          innerHTML: `if (!window.MathJax) {
            window.MathJax = {
              loader: {
                load: ['[tex]/color']
              },
              tex: {
                packages: { '[+]': ['color'] },
                inlineMath: [['$', '$'], ['~', '~'], ['\\\\(', '\\\\)']]
              },
              options: {
                enableMenu: false
              }
            };
          }`,
          type: 'text/javascript',
        },
        {
          key: 'mathjax',
          src: 'https://cdn.jsdelivr.net/npm/mathjax@3.2.2/es5/tex-chtml.min.js',
          async: true,
          onload: () => typeset(),
        },
      ],
    })
  }
  nextTick(typeset)
})

watch(() => props.source, () => nextTick(typeset))
</script>

<template>
  <!-- No scoped styles: content-description.scss already styles this subtree,
       which is why the wrapper keeps the original .content-description class. -->
  <!-- eslint-disable-next-line vue/no-v-html -- backend sanitizes statements -->
  <div ref="root" v-html="html" @click="onClick" />
</template>
