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
}

interface NavGroup {
  label: string
  items: NavItem[]
}

const defaultSection: NavItem = { label: 'Tổng quan', icon: 'i-lucide-layout-dashboard', to: '/admin', exact: true }

const navGroups: NavGroup[] = [
  {
    label: 'Quản lý',
    items: [
      defaultSection,
      { label: 'Bài tập', icon: 'i-lucide-box', to: '/admin/problems' },
      { label: 'Kỳ thi', icon: 'i-lucide-trophy', to: '/admin/contests' },
      { label: 'Bài nộp', icon: 'i-lucide-activity', to: '/admin/submissions' },
      { label: 'Bài viết', icon: 'i-lucide-newspaper', to: '/admin/posts' },
    ],
  },
  {
    label: 'Hệ thống',
    items: [
      { label: 'Máy chấm', icon: 'i-lucide-server', to: '/admin/judges' },
      { label: 'Người dùng', icon: 'i-lucide-users', to: '/admin/users' },
      { label: 'Tổ chức', icon: 'i-lucide-building-2', to: '/admin/organizations' },
      { label: 'Cài đặt', icon: 'i-lucide-settings', to: '/admin/settings' },
    ],
  },
]

const navigation = navGroups.flatMap((group) => group.items)

function isActive(item: NavItem) {
  return item.exact ? route.path === item.to : route.path.startsWith(item.to)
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

          <NuxtLink to="/admin" class="admin-topbar__logo" title="Trang quản trị">
            <img src="/logo.svg" alt="judge-me" width="118" height="36" />
          </NuxtLink>

          <span class="admin-topbar__divider" aria-hidden="true" />

          <div class="admin-topbar__section">
            <span class="admin-topbar__scope">Quản trị</span>
            <span class="admin-topbar__sep">/</span>
            <span class="admin-topbar__current">{{ currentSection.label }}</span>
          </div>
        </div>

        <div class="admin-topbar__right">
          <UButton
            to="/admin/problems/create"
            icon="i-lucide-plus"
            size="xs"
            label="Tạo bài tập"
            class="admin-topbar__create"
          />

          <NuxtLink
            to="/"
            class="admin-topbar__btn"
            title="Về trang chính"
          >
            <UIcon name="i-lucide-home" class="size-3.5" />
            <span>Trang chính</span>
          </NuxtLink>

          <button
            type="button"
            class="admin-topbar__btn"
            :title="theme === 'dark' ? 'Chuyển giao diện sáng' : 'Chuyển giao diện tối'"
            @click="toggleTheme"
          >
            <UIcon :name="theme === 'dark' ? 'i-lucide-sun' : 'i-lucide-moon'" class="size-4" />
            <span>{{ theme === 'dark' ? 'Sáng' : 'Tối' }}</span>
          </button>

          <div v-if="user?.username" class="admin-topbar__user">
            <UIcon name="i-lucide-user" class="size-3.5" />
            <span>{{ displayName || user.username }}</span>
          </div>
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
            <div v-for="group in navGroups" :key="group.label" class="admin-nav-group">
              <div class="admin-nav-group__label">
                {{ group.label }}
              </div>
              <NuxtLink
                v-for="item in group.items"
                :key="item.to"
                :to="item.to"
                class="admin-nav-item"
                :class="{ 'is-active': isActive(item) }"
              >
                <UIcon :name="item.icon" class="admin-nav-item__icon" />
                <span>{{ item.label }}</span>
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
  --ui-radius: 0.25rem;
  --ui-primary: #1958c1;
  --ui-bg: #ffffff;
  --ui-bg-muted: #f8f8f8;
  --ui-bg-elevated: #eeeeee;
  --ui-border: #cccccc;
  --ui-border-muted: #e2e2e2;
  --ui-border-accented: #aaaaaa;
  --ui-text: #231f20;
  --ui-text-highlighted: #111111;
  --ui-text-muted: #555555;
  --ui-text-dimmed: #808080;
  --ui-success: #173;
  --ui-warning: #863;
  --ui-error: #944;
  --color-primary-500: #1958c1;
  --color-primary-600: #0645ad;
  --adm-canvas: #eeeeee;
  --adm-sidebar-bg: #f8f8f8;
  --adm-sidebar-active-bg: #ffffff;
  --adm-accent: #faa700;

  display: flex;
  flex-direction: column;
  width: 100%;
  min-height: 100vh;
  background: var(--adm-canvas);
  color: var(--ui-text);
  font-family: 'Source Sans Pro', -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif;
  font-size: 14.5px;
  line-height: 1.5;
}

.admin-shell[data-theme='dark'] {
  --ui-primary: #66bbff;
  --ui-bg: #181818;
  --ui-bg-muted: #222222;
  --ui-bg-elevated: #2a2a2a;
  --ui-border: #3b3b3b;
  --ui-border-muted: #2c2c2c;
  --ui-border-accented: #555555;
  --ui-text: #eeeeee;
  --ui-text-highlighted: #f8f8f8;
  --ui-text-muted: #aaaaaa;
  --ui-text-dimmed: #808080;
  --ui-success: #6f8;
  --ui-warning: #fd6;
  --ui-error: #f99;
  --color-primary-500: #4da3ff;
  --color-primary-600: #66bbff;
  --adm-canvas: #0f0f0f;
  --adm-sidebar-bg: #1c1c1c;
  --adm-sidebar-active-bg: #262626;
  --adm-accent: #faa700;
}

/* Classic VNOJ dark topbar (#231f20 / #181818) — admin-only controls */
.admin-topbar {
  position: sticky;
  top: 0;
  z-index: 40;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  height: 46px;
  padding: 0 16px;
  background: #231f20;
  border-bottom: 1px solid #111111;
  color: #dddddd;
}

.admin-shell[data-theme='dark'] .admin-topbar {
  background: #181818;
  border-bottom-color: #3b3b3b;
}

.admin-topbar__left {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
  height: 100%;
}

.admin-topbar__burger {
  display: none;
  align-items: center;
  justify-content: center;
  border-radius: 4px;
  padding: 6px;
  color: #dddddd;
  flex-shrink: 0;
}

.admin-topbar__burger:hover {
  background: rgb(255 255 255 / 10%);
}

.admin-topbar__logo {
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
}

.admin-topbar__logo img {
  display: block;
}

.admin-topbar__divider {
  width: 1px;
  height: 22px;
  background: rgb(255 255 255 / 18%);
  flex-shrink: 0;
}

.admin-topbar__section {
  display: inline-flex;
  align-items: center;
  gap: 7px;
  height: 100%;
  padding: 0 4px;
  font-size: 13.5px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.admin-topbar__scope {
  display: inline-flex;
  align-items: center;
  height: 100%;
  color: #ffffff;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.03em;
  box-shadow: inset 0 -3px 0 var(--adm-accent);
}

.admin-topbar__sep {
  color: rgb(255 255 255 / 35%);
}

.admin-topbar__current {
  color: #eeeeee;
  font-weight: 600;
  overflow: hidden;
  text-overflow: ellipsis;
}

.admin-topbar__right {
  display: flex;
  align-items: center;
  gap: 8px;
  flex-shrink: 0;
}

.admin-topbar__btn,
.admin-topbar__user {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  height: 28px;
  padding: 0 10px;
  border: 1px solid rgb(255 255 255 / 18%);
  border-radius: 4px;
  background: rgb(255 255 255 / 6%);
  color: #eeeeee;
  font-size: 13px;
  font-weight: 600;
  white-space: nowrap;
}

.admin-topbar__btn:hover {
  background: rgb(255 255 255 / 14%);
  color: #ffffff;
}

.admin-topbar__user {
  cursor: default;
}

/* Body split: vertical sidebar + fluid content */
.admin-body {
  display: flex;
  flex: 1;
  min-width: 0;
}

.admin-backdrop {
  position: fixed;
  inset: 46px 0 0;
  z-index: 35;
  background: rgb(0 0 0 / 45%);
}

/* Left vertical sidebar in VNOJ flat style */
.admin-sidebar {
  position: sticky;
  top: 46px;
  z-index: 36;
  display: flex;
  flex-direction: column;
  width: 228px;
  height: calc(100vh - 46px);
  flex-shrink: 0;
  background: var(--adm-sidebar-bg);
  border-right: 1px solid var(--ui-border);
}

.admin-sidebar__mobile-head {
  display: none;
  align-items: center;
  justify-content: space-between;
  height: 44px;
  padding: 0 14px;
  border-bottom: 1px solid var(--ui-border);
  color: var(--ui-text-highlighted);
  font-size: 13px;
  font-weight: 700;
  text-transform: uppercase;
  letter-spacing: 0.04em;
}

.admin-sidebar__close {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  border-radius: 3px;
  color: var(--ui-text-muted);
}

.admin-sidebar__close:hover {
  background: var(--ui-bg-elevated);
  color: var(--ui-text-highlighted);
}

.admin-sidebar__nav {
  flex: 1;
  overflow-y: auto;
  padding: 12px 10px;
  display: flex;
  flex-direction: column;
  gap: 16px;
}

.admin-nav-group {
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.admin-nav-group__label {
  padding: 0 10px 5px;
  color: var(--ui-text-dimmed);
  font-size: 11px;
  font-weight: 700;
  letter-spacing: 0.05em;
  text-transform: uppercase;
}

.admin-nav-item {
  position: relative;
  display: flex;
  align-items: center;
  gap: 9px;
  height: 36px;
  padding: 0 11px;
  border-left: 3px solid transparent;
  border-radius: 3px;
  color: var(--ui-text-muted);
  font-size: 14px;
  font-weight: 600;
  white-space: nowrap;
  transition: background 120ms ease, color 120ms ease, border-color 120ms ease;
}

.admin-nav-item__icon {
  width: 16px;
  height: 16px;
  flex-shrink: 0;
  opacity: 0.85;
}

.admin-nav-item:hover {
  background: var(--ui-bg-elevated);
  color: var(--ui-text-highlighted);
}

.admin-nav-item.is-active {
  border-left-color: var(--adm-accent);
  background: var(--adm-sidebar-active-bg);
  color: var(--ui-primary);
  font-weight: 700;
}

.admin-nav-item.is-active .admin-nav-item__icon {
  opacity: 1;
}

/* Main workspace */
.admin-main {
  flex: 1;
  width: 100%;
  min-width: 0;
  padding: 20px 24px 36px;
  background: var(--ui-bg);
}

.admin-main__inner {
  width: 100%;
  max-width: 1200px;
  margin: 0 auto;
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
  border-radius: 4px;
  background: var(--ui-bg);
}

.adm-card-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-muted);
  padding: 10px 14px;
}

.adm-card-head h2,
.adm-card-head h3 {
  margin: 0;
  color: var(--ui-text-highlighted);
  font-size: 15px;
  font-weight: 700;
  line-height: 1.3;
}

.adm-card-head p {
  margin: 2px 0 0;
  color: var(--ui-text-muted);
  font-size: 12.5px;
}

.adm-card-body {
  padding: 14px 16px;
}

.adm-toolbar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-muted);
  padding: 10px 14px;
}

.adm-search {
  width: min(300px, 100%);
}

.adm-select {
  height: 32px;
  border: 1px solid var(--ui-border);
  border-radius: 4px;
  outline: 0;
  background: var(--ui-bg);
  padding: 0 10px;
  color: var(--ui-text);
  font: inherit;
  font-size: 13.5px;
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
  overflow-x: auto;
}

.adm-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 13.5px;
}

.adm-table th {
  height: 36px;
  border-bottom: 1px solid var(--ui-border);
  background: var(--ui-bg-elevated);
  padding: 0 12px;
  color: var(--ui-text-highlighted);
  font-size: 12.5px;
  font-weight: 700;
  text-align: left;
  white-space: nowrap;
}

.adm-table td {
  border-top: 1px solid var(--ui-border-muted);
  padding: 9px 12px;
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

  .admin-sidebar {
    position: fixed;
    left: 0;
    top: 46px;
    height: calc(100vh - 46px);
    transform: translateX(-100%);
    transition: transform 180ms ease;
    box-shadow: 4px 0 20px rgb(0 0 0 / 24%);
  }

  .admin-sidebar.is-open {
    transform: translateX(0);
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
  .admin-topbar__divider,
  .admin-topbar__section,
  .admin-topbar__user,
  .admin-topbar__create {
    display: none;
  }

  .admin-main {
    padding: 16px 14px 28px;
  }

  .adm-form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
