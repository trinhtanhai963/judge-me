<script setup lang="ts">
const route = useRoute()
const mobileMenuOpen = ref(false)
const { displayName, user } = useAuth()
const { theme, setTheme } = useTheme()
const colorMode = useColorMode()

watch(
  theme,
  (val) => {
    colorMode.preference = val
  },
  { immediate: true },
)

interface NavItem {
  label: string
  icon: string
  to: string
  exact?: boolean
  addTo?: string
  addLabel?: string
}

const defaultSection: NavItem = { label: 'Dashboard', icon: 'i-lucide-layout-dashboard', to: '/admin', exact: true }

const navigation: NavItem[] = [
  defaultSection,
  { label: 'Bài tập', icon: 'i-lucide-box', to: '/admin/problems', addTo: '/admin/problems/create', addLabel: 'Thêm bài tập' },
  { label: 'Import Polygon', icon: 'i-lucide-package-plus', to: '/admin/problems/polygon' },
  { label: 'Bài nộp', icon: 'i-lucide-square-check', to: '/admin/submissions' },
  { label: 'Kỳ thi', icon: 'i-lucide-trophy', to: '/admin/contests', addTo: '/admin/contests/create', addLabel: 'Thêm kỳ thi' },
  { label: 'Máy chấm', icon: 'i-lucide-server', to: '/admin/judges' },
  { label: 'Người dùng', icon: 'i-lucide-user', to: '/admin/users' },
  { label: 'Tổ chức', icon: 'i-lucide-users', to: '/admin/organizations' },
  { label: 'Bài viết', icon: 'i-lucide-newspaper', to: '/admin/posts' },
  { label: 'Cài đặt', icon: 'i-lucide-settings', to: '/admin/settings' },
]

function isActive(item: NavItem) {
  if (item.exact) return route.path === item.to
  if (item.to === '/admin/problems') {
    return route.path.startsWith('/admin/problems') && !route.path.startsWith('/admin/problems/polygon')
  }
  return route.path.startsWith(item.to)
}

const currentSection = computed<NavItem>(() => navigation.find((item) => isActive(item)) ?? defaultSection)

function toggleTheme() {
  setTheme(theme.value === 'dark' ? 'light' : 'dark')
}

watch(() => route.fullPath, () => {
  mobileMenuOpen.value = false
})
</script>

<template>
  <UApp>
    <div class="admin-shell" :data-theme="theme">
      <header class="admin-topbar">
        <div class="admin-topbar__left">
          <button
            type="button"
            class="admin-topbar__burger"
            aria-label="Mở menu điều hướng"
            @click="mobileMenuOpen = !mobileMenuOpen"
          >
            <UIcon :name="mobileMenuOpen ? 'i-lucide-x' : 'i-lucide-menu'" class="size-4" />
          </button>

          <NuxtLink to="/" class="admin-topbar__brand" title="Về trang chính">
            <span class="admin-topbar__brand-mark" aria-hidden="true">
              <UIcon name="i-lucide-globe" class="size-3.5" />
            </span>
            <span>judge-me</span>
          </NuxtLink>

          <NuxtLink to="/admin" class="admin-topbar__tab" :class="{ 'is-active': route.path === '/admin' }">
            <UIcon name="i-lucide-layout-dashboard" class="size-3.5" />
            <span>Dashboard</span>
          </NuxtLink>

          <span v-if="route.path !== '/admin'" class="admin-topbar__crumb">
            <span>›</span>
            <span>{{ currentSection.label }}</span>
          </span>
        </div>

        <div class="admin-topbar__right">
          <div v-if="user?.username" class="admin-topbar__welcome">
            Chào mừng, <strong>{{ displayName || user.username }}</strong>.
          </div>

          <button
            type="button"
            class="admin-topbar__btn"
            :title="theme === 'dark' ? 'Chuyển giao diện sáng' : 'Chuyển giao diện tối'"
            @click="toggleTheme"
          >
            <UIcon :name="theme === 'dark' ? 'i-lucide-sun' : 'i-lucide-moon'" class="size-3.5" />
            <span class="admin-topbar__btn-label">{{ theme === 'dark' ? 'Sáng' : 'Tối' }}</span>
          </button>

          <NuxtLink
            to="/"
            class="admin-topbar__btn"
            title="Xem trang chính"
          >
            <UIcon name="i-lucide-external-link" class="size-3.5" />
            <span class="admin-topbar__btn-label">Trang chính</span>
          </NuxtLink>
        </div>
      </header>

      <div class="admin-body">
        <div
          v-if="mobileMenuOpen"
          class="admin-backdrop"
          aria-hidden="true"
          @click="mobileMenuOpen = false"
        />

        <aside
          class="admin-sidebar"
          :class="{ 'is-open': mobileMenuOpen }"
          aria-label="Điều hướng quản trị"
        >
          <div class="admin-sidebar__mobile-head">
            <span>Quản trị</span>
            <button
              type="button"
              class="admin-sidebar__close"
              aria-label="Đóng menu điều hướng"
              @click="mobileMenuOpen = false"
            >
              <UIcon name="i-lucide-x" class="size-4" />
            </button>
          </div>

          <nav class="admin-sidebar__nav">
            <div
              v-for="item in navigation"
              :key="item.to"
              class="admin-nav-row"
              :class="{ 'is-active': isActive(item) }"
            >
              <NuxtLink :to="item.to" class="admin-nav-item">
                <UIcon :name="item.icon" class="admin-nav-item__icon" />
                <span>{{ item.label }}</span>
              </NuxtLink>
              <NuxtLink
                v-if="item.addTo"
                :to="item.addTo"
                class="admin-nav-add"
                :title="item.addLabel || `Thêm ${item.label}`"
                :aria-label="item.addLabel || `Thêm ${item.label}`"
              >
                +
              </NuxtLink>
            </div>
          </nav>
        </aside>

        <main class="admin-main">
          <div class="admin-main__inner">
            <slot />
          </div>
        </main>
      </div>
    </div>
  </UApp>
</template>

<style>
@layer theme, base, components, utilities;
@import "tailwindcss/theme" layer(theme);
@import "tailwindcss/utilities" layer(utilities);
@import "@nuxt/ui";

@layer base {
  .admin-shell,
  .admin-shell *,
  .admin-shell *::before,
  .admin-shell *::after {
    box-sizing: border-box;
    border-width: 0;
    border-style: solid;
    border-color: var(--ui-border);
  }

  .admin-shell button,
  .admin-shell input,
  .admin-shell select,
  .admin-shell textarea {
    font: inherit;
    color: inherit;
    margin: 0;
    padding: 0;
  }

  .admin-shell button,
  .admin-shell [role='button'] {
    background-color: transparent;
    background-image: none;
    cursor: pointer;
  }

  .admin-shell a {
    color: inherit;
    text-decoration: none;
  }
}

body {
  margin: 0;
}

.admin-shell {
  --ui-radius: 0.125rem;
  --ui-primary: #0076a3;
  --ui-bg: #ffffff;
  --ui-bg-muted: #f7f7f7;
  --ui-bg-elevated: #efefef;
  --ui-border: #d9d9d9;
  --ui-border-muted: #e6e6e6;
  --ui-border-accented: #bdbdbd;
  --ui-text: #333333;
  --ui-text-highlighted: #111111;
  --ui-text-muted: #666666;
  --ui-text-dimmed: #888888;
  --ui-success: #1b6e35;
  --ui-warning: #8a5a00;
  --ui-error: #a52828;
  --color-primary-500: #0076a3;
  --color-primary-600: #006086;
  --adm-canvas: #f0f0f0;
  --adm-chrome-bg: #222222;
  --adm-chrome-hover: #333333;
  --adm-chrome-border: #111111;
  --adm-chrome-text: #cccccc;
  --adm-active: #0076a3;
  --adm-bar-h: 34px;
  --adm-rail-w: 168px;

  display: flex;
  flex-direction: column;
  width: 100%;
  min-height: 100vh;
  background: var(--adm-canvas);
  color: var(--ui-text);
  font-family: 'Source Sans Pro', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
  font-size: 13px;
  line-height: 1.4;
}

.admin-shell[data-theme='dark'] {
  --ui-primary: #4db4e0;
  --ui-bg: #1e1e1e;
  --ui-bg-muted: #262626;
  --ui-bg-elevated: #2e2e2e;
  --ui-border: #383838;
  --ui-border-muted: #2c2c2c;
  --ui-border-accented: #505050;
  --ui-text: #e0e0e0;
  --ui-text-highlighted: #f5f5f5;
  --ui-text-muted: #a3a3a3;
  --ui-text-dimmed: #808080;
  --ui-success: #6f8;
  --ui-warning: #fd6;
  --ui-error: #f99;
  --color-primary-500: #2a9fd0;
  --color-primary-600: #4db4e0;
  --adm-canvas: #141414;
  --adm-chrome-bg: #181818;
  --adm-chrome-hover: #2c2c2c;
  --adm-chrome-border: #0e0e0e;
  --adm-chrome-text: #cfcfcf;
  --adm-active: #0076a3;
}

/* WPAdmin-style compact dark top bar (34px) */
.admin-topbar {
  position: sticky;
  top: 0;
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  height: var(--adm-bar-h);
  padding: 0 12px 0 0;
  background: var(--adm-chrome-bg);
  border-bottom: 1px solid var(--adm-chrome-border);
  color: var(--adm-chrome-text);
  font-size: 12.5px;
}

.admin-topbar__left {
  display: flex;
  align-items: center;
  min-width: 0;
  height: 100%;
}

.admin-topbar__burger {
  display: none;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: var(--adm-bar-h);
  color: #e5e5e5;
  flex-shrink: 0;
}

.admin-topbar__burger:hover {
  background: var(--adm-chrome-hover);
}

.admin-topbar__brand {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  width: var(--adm-rail-w);
  height: 100%;
  padding: 0 12px;
  color: #f3f3f3;
  font-size: 13.5px;
  font-weight: 600;
  white-space: nowrap;
  flex-shrink: 0;
}

.admin-topbar__brand:hover {
  background: var(--adm-chrome-hover);
}

.admin-topbar__brand-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  color: #9ecae1;
}

.admin-topbar__tab {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 100%;
  padding: 0 12px;
  color: var(--adm-chrome-text);
  font-size: 12.5px;
  font-weight: 600;
  white-space: nowrap;
  border-right: 1px solid rgb(255 255 255 / 8%);
}

.admin-topbar__tab:hover {
  background: var(--adm-chrome-hover);
  color: #ffffff;
}

.admin-topbar__tab.is-active {
  background: var(--adm-active);
  color: #ffffff;
}

.admin-topbar__crumb {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  padding: 0 10px;
  color: #b5b5b5;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.admin-topbar__right {
  display: flex;
  align-items: center;
  gap: 10px;
  flex-shrink: 0;
}

.admin-topbar__welcome {
  color: #d0d0d0;
  font-size: 12px;
  white-space: nowrap;
}

.admin-topbar__welcome strong {
  color: #ffffff;
  font-weight: 600;
}

.admin-topbar__btn {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  height: 24px;
  padding: 0 7px;
  border-radius: 2px;
  color: #d0d0d0;
  font-size: 12px;
  white-space: nowrap;
}

.admin-topbar__btn:hover {
  background: var(--adm-chrome-hover);
  color: #ffffff;
}

.admin-topbar__btn:focus-visible,
.admin-nav-item:focus-visible,
.admin-nav-add:focus-visible {
  outline: 2px solid #4db4e0;
  outline-offset: -2px;
}

/* Body split: narrow dark left rail + light-gray workspace */
.admin-body {
  display: flex;
  flex: 1;
  min-width: 0;
}

.admin-backdrop {
  position: fixed;
  inset: var(--adm-bar-h) 0 0;
  z-index: 35;
  background: rgb(0 0 0 / 45%);
}

.admin-sidebar {
  position: sticky;
  top: var(--adm-bar-h);
  z-index: 36;
  display: flex;
  flex-direction: column;
  width: var(--adm-rail-w);
  height: calc(100vh - var(--adm-bar-h));
  flex-shrink: 0;
  background: var(--adm-chrome-bg);
  border-right: 1px solid var(--adm-chrome-border);
}

.admin-sidebar__mobile-head {
  display: none;
  align-items: center;
  justify-content: space-between;
  height: 36px;
  padding: 0 12px;
  border-bottom: 1px solid rgb(255 255 255 / 10%);
  color: #f0f0f0;
  font-size: 12px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.admin-sidebar__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 26px;
  height: 26px;
  border-radius: 2px;
  color: #cccccc;
}

.admin-sidebar__close:hover {
  background: var(--adm-chrome-hover);
  color: #ffffff;
}

.admin-sidebar__nav {
  flex: 1;
  overflow-y: auto;
  padding: 6px 0;
  display: flex;
  flex-direction: column;
}

.admin-nav-row {
  display: flex;
  align-items: center;
  min-height: 32px;
  color: var(--adm-chrome-text);
  border-bottom: 1px solid rgb(255 255 255 / 4%);
}

.admin-nav-row:hover {
  background: var(--adm-chrome-hover);
  color: #ffffff;
}

.admin-nav-row.is-active {
  background: var(--adm-active);
  color: #ffffff;
}

.admin-nav-item {
  display: flex;
  align-items: center;
  gap: 8px;
  flex: 1;
  min-width: 0;
  padding: 7px 8px 7px 12px;
  color: inherit;
  font-size: 12.5px;
  font-weight: 500;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.admin-nav-row.is-active .admin-nav-item {
  font-weight: 600;
}

.admin-nav-item__icon {
  width: 14px;
  height: 14px;
  flex-shrink: 0;
  opacity: 0.88;
}

.admin-nav-add {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 24px;
  height: 32px;
  color: rgb(255 255 255 / 60%);
  font-size: 14px;
  font-weight: 700;
  flex-shrink: 0;
}

.admin-nav-add:hover {
  background: rgb(255 255 255 / 12%);
  color: #ffffff;
}

/* Main workspace */
.admin-main {
  flex: 1;
  width: 100%;
  min-width: 0;
  padding: 16px 20px 32px;
  background: var(--adm-canvas);
}

.admin-main__inner {
  width: 100%;
  max-width: 1180px;
  margin: 0;
}

/* Shared VNOJ-harmonized admin primitives (.adm-*) */
.adm-metrics {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 12px;
}

.adm-card {
  min-width: 0;
  overflow: hidden;
  border: 1px solid var(--ui-border);
  border-radius: 2px;
  background: var(--ui-bg);
}

.adm-card-head {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-muted);
  padding: 7px 12px;
}

.adm-card-head h2,
.adm-card-head h3 {
  margin: 0;
  color: var(--ui-text-highlighted);
  font-size: 13px;
  font-weight: 700;
  line-height: 1.3;
  text-transform: uppercase;
  letter-spacing: 0.02em;
}

.adm-card-head p {
  margin: 1px 0 0;
  color: var(--ui-text-muted);
  font-size: 12px;
}

.adm-card-body {
  padding: 12px;
}

.adm-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-muted);
  padding: 7px 12px;
}

.adm-search {
  width: min(280px, 100%);
}

.adm-select {
  height: 28px;
  border: 1px solid var(--ui-border);
  border-radius: 2px;
  outline: 0;
  background: var(--ui-bg);
  padding: 0 8px;
  color: var(--ui-text);
  font: inherit;
  font-size: 12.5px;
}

.adm-select:focus {
  border-color: var(--ui-primary);
}

.adm-bulkbar {
  display: flex;
  align-items: center;
  gap: 8px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-elevated);
  padding: 8px 14px;
  font-size: 13px;
}

.adm-bulkbar strong {
  margin-right: auto;
  color: var(--ui-text-highlighted);
  font-weight: 600;
}

.adm-table-wrap {
  width: 100%;
  max-width: 100%;
  overflow-x: auto;
}

.adm-table {
  width: 100%;
  table-layout: auto;
  border-collapse: collapse;
  font-size: 12.5px;
}

.adm-table th {
  height: 30px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-elevated);
  padding: 0 10px;
  color: var(--ui-text-highlighted);
  font-size: 11.5px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.02em;
  text-align: left;
  white-space: nowrap;
}

.adm-table td {
  border-top: 1px solid var(--ui-border-muted);
  padding: 6px 10px;
  color: var(--ui-text);
  vertical-align: middle;
}

.adm-table tbody tr:hover,
.adm-row--selected {
  background: var(--ui-bg-muted);
}

.adm-link {
  color: var(--ui-primary);
  font-weight: 600;
  text-decoration: none;
}

.adm-link:hover {
  text-decoration: underline;
}

.adm-subtext {
  display: block;
  margin-top: 2px;
  color: var(--ui-text-dimmed);
  font-size: 12px;
}

.adm-mono {
  font-family: Consolas, "DejaVu Sans Mono", "Liberation Mono", Menlo, monospace;
  font-size: 12.5px;
}

.adm-num {
  color: var(--ui-text-highlighted);
  font-variant-numeric: tabular-nums;
  white-space: nowrap;
}

.adm-actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 2px;
}

.adm-empty {
  padding: 36px 16px !important;
  color: var(--ui-text-dimmed) !important;
  font-size: 13.5px;
  text-align: center;
}

.adm-empty strong,
.adm-empty span {
  display: block;
}

.adm-empty strong {
  color: var(--ui-text);
  margin-bottom: 3px;
}

.adm-pagination {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  border-top: 1px solid var(--ui-border);
  background: var(--ui-bg-muted);
  padding: 9px 14px;
  color: var(--ui-text-muted);
  font-size: 13px;
}

.adm-pagination > div {
  display: flex;
  align-items: center;
  gap: 6px;
}

.adm-pill {
  display: inline-flex;
  align-items: center;
  border: 1px solid var(--ui-border);
  border-radius: 4px;
  background: var(--ui-bg-elevated);
  padding: 1px 7px;
  color: var(--ui-text-muted);
  font-size: 12px;
  font-weight: 600;
  line-height: 1.4;
  white-space: nowrap;
}

.adm-pill[data-tone='success'] {
  border-color: #adb;
  background: #ded;
  color: #173;
}
.adm-pill[data-tone='warning'] {
  border-color: #feb;
  background: #ffd;
  color: #863;
}
.adm-pill[data-tone='danger'] {
  border-color: #dbb;
  background: #edd;
  color: #944;
}
.adm-pill[data-tone='primary'] {
  border-color: #bdf;
  background: #def;
  color: #368;
}

.admin-shell[data-theme='dark'] .adm-pill[data-tone='success'] {
  border-color: #172;
  background: #031;
  color: #6f8;
}
.admin-shell[data-theme='dark'] .adm-pill[data-tone='warning'] {
  border-color: #960;
  background: #320;
  color: #fd6;
}
.admin-shell[data-theme='dark'] .adm-pill[data-tone='danger'] {
  border-color: #822;
  background: #311;
  color: #f99;
}
.admin-shell[data-theme='dark'] .adm-pill[data-tone='primary'] {
  border-color: #068;
  background: #023;
  color: #7df;
}

.adm-modal {
  overflow: hidden;
  border-radius: 4px;
  background: var(--ui-bg);
}

.adm-modal-head {
  display: flex;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-muted);
  padding: 12px 16px;
}

.adm-modal-head h3 {
  margin: 0;
  color: var(--ui-text-highlighted);
  font-size: 15px;
  font-weight: 700;
}

.adm-modal-head p {
  margin: 3px 0 0;
  color: var(--ui-text-muted);
  font-size: 13px;
  line-height: 1.45;
}

.adm-modal-head--danger h3 {
  color: var(--ui-error);
}

.adm-modal-body {
  display: grid;
  gap: 14px;
  padding: 16px;
  font-size: 13.5px;
}

.adm-modal-foot {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  border-top: 1px solid var(--ui-border);
  background: var(--ui-bg-muted);
  padding: 10px 16px;
}

.adm-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.adm-form-grid--3 {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}

.adm-loading {
  display: flex;
  min-height: 220px;
  align-items: center;
  justify-content: center;
  gap: 8px;
  color: var(--ui-text-muted);
  font-size: 13.5px;
}

@media (max-width: 960px) {
  .admin-topbar__burger {
    display: inline-flex;
  }

  .admin-topbar__brand {
    width: auto;
    padding: 0 10px 0 4px;
  }

  .admin-sidebar {
    position: fixed;
    left: 0;
    top: var(--adm-bar-h);
    width: 210px;
    height: calc(100vh - var(--adm-bar-h));
    transform: translateX(-100%);
    visibility: hidden;
    pointer-events: none;
    box-shadow: none;
    transition: transform 180ms ease, visibility 180ms ease;
  }

  .admin-sidebar.is-open {
    transform: translateX(0);
    visibility: visible;
    pointer-events: auto;
    box-shadow: 4px 0 20px rgb(0 0 0 / 28%);
  }

  .admin-sidebar__mobile-head {
    display: flex;
  }

  .adm-metrics {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .adm-form-grid--3 {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 767px) {
  .admin-topbar__crumb,
  .admin-topbar__welcome,
  .admin-topbar__btn-label {
    display: none;
  }

  .admin-main {
    padding: 12px 12px 24px;
  }

  .adm-form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
