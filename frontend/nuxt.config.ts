// https://nuxt.com/docs/api/configuration/nuxt-config
export default defineNuxtConfig({
  compatibilityDate: '2025-01-01',
  modules: ['@nuxt/ui'],
  icon: {
    provider: 'server',
    serverBundle: {
      collections: ['lucide']
    },
    clientBundle: {
      scan: true,
      includeCustomCollections: true
    }
  },

  // No Tailwind. The port serves the original site's compiled SCSS from
  // public/static (see scripts/build-style.mjs) so the markup can reuse the
  // Django class names verbatim.
  css: [],

  runtimeConfig: {
    // Server-side base URL for SSR fetches; overridden by NUXT_API_BASE.
    apiBase: 'http://localhost:8080',
    public: {
      // Browser-side base. Empty means "same origin", which routes through
      // the dev proxy below and avoids CORS entirely in development.
      apiBase: '',
    },
  },

  // Proxy /api and /ws to the Go backend so the browser sees one origin.
  // Production serves both behind the same reverse proxy, or relies on the
  // CORS config added in FE-0.1.
  nitro: {
    devProxy: {
      '/api/v1': { target: 'http://localhost:8080/api/v1', changeOrigin: true },
      '/sitemap.xml': { target: 'http://localhost:8080/sitemap.xml', changeOrigin: true },
      '/rss.xml': { target: 'http://localhost:8080/rss.xml', changeOrigin: true },
      // WebSocket is connected directly in dev by useJudgeStream.
    },
  },

  app: {
    head: {
      titleTemplate: '%s - judge-me',
      htmlAttrs: { lang: 'vi' },
      meta: [
        { name: 'viewport', content: 'width=device-width, initial-scale=1' },
        { name: 'theme-color', content: '#231F20' },
      ],
      link: [
        // Font Awesome 4 and Source Sans Pro, both copied out of the original
        // resources tree — the SCSS and the markup expect these exact fonts.
        { rel: 'stylesheet', href: '/static/libs/fontawesome/font-awesome.css' },
        { rel: 'stylesheet', href: '/static/source_sans_pro.css' },
        { rel: 'icon', type: 'image/png', sizes: '32x32', href: '/favicon-32x32.png' },
        { rel: 'icon', type: 'image/png', sizes: '16x16', href: '/favicon-16x16.png' },
        { rel: 'apple-touch-icon', sizes: '180x180', href: '/apple-touch-icon-180x180.png' },
      ],
    },
  },
})
