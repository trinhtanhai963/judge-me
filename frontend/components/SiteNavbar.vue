<script setup lang="ts">
// Structural port of the navbar in vnoj/templates/base.html:232-376.
// The class names and nesting are load-bearing: navbar.scss styles by id and
// by descendant structure (#navigation > #nav-container > #nav-list), and the
// dropdowns open on `li:hover > ul` with no JavaScript involved.
//
// The Django site builds the list from the MPTT NavigationBar table. It is
// hardcoded here, but the items and nesting are copied from that table as it
// exists in vnoj_test_data.json (keys: problems, submit, user, contest, about
// with children status/checkers/github), and the Vietnamese labels are the
// msgstr values from vnoj/locale/vi/LC_MESSAGES/django.po — so the rendered
// menu matches the original site rather than an invented translation.
import type { NotificationItem, NotificationsResponse } from '~/types/api'

const { user, isLoggedIn, displayName, logout } = useAuth()
const { theme, setTheme } = useTheme()
const { locale, setLocale, t } = useLocale()
const route = useRoute()
const api = useApi()

const notifications = ref<NotificationItem[]>([])
const unreadCount = ref(0)

async function fetchNotifications() {
  if (!isLoggedIn.value) {
    notifications.value = []
    unreadCount.value = 0
    return
  }
  try {
    const res = await api.get<NotificationsResponse>('/notifications')
    notifications.value = res.notifications
    unreadCount.value = res.unread_count
  } catch {
    // non-fatal
  }
}

async function markAllNotificationsRead() {
  try {
    await api.post('/notifications/read', {})
    notifications.value = notifications.value.map(n => ({ ...n, read: true }))
    unreadCount.value = 0
  } catch {
    // ignore
  }
}

onMounted(() => {
  hydrated.value = true
  if (isLoggedIn.value) fetchNotifications()
  document.addEventListener('click', onDocumentClick)
  document.addEventListener('keydown', onDocumentKeydown)
})

onBeforeUnmount(() => {
  document.removeEventListener('click', onDocumentClick)
  document.removeEventListener('keydown', onDocumentKeydown)
})

watch(isLoggedIn, (logged) => {
  if (logged) fetchNotifications()
  else {
    notifications.value = []
    unreadCount.value = 0
  }
})

/** `nav_tab` in the original: the top-level key highlighted for the section. */
const navTab = computed(() => {
  const p = route.path
  if (p.startsWith('/problems') || (p.startsWith('/admin/problems/') && p.endsWith('/testdata'))) return 'problems'
  if (p.startsWith('/submissions')) return 'submit'
  if (p.startsWith('/users') || p.startsWith('/user/')) return 'user'
  if (p.startsWith('/contests') || p.startsWith('/contest/')) return 'contest'
  if (p.startsWith('/status') || p.startsWith('/custom_checkers') || p.startsWith('/organizations') || p.startsWith('/organization/') || p.startsWith('/tags') || p.startsWith('/runtimes')) return 'about'
  return p === '/' ? 'home' : ''
})

// Only the mobile (<=760px) layout needs state; on desktop the dropdowns are
// pure CSS hover.
const navRef = ref<HTMLElement | null>(null)
const navButtonRef = ref<HTMLButtonElement | null>(null)
const hydrated = ref(false)
const navOpen = ref(false)
const aboutOpen = ref(false)

const openMenuLabel = computed(() =>
  locale.value === 'en' ? 'Open navigation menu' : 'Mở menu điều hướng',
)
const closeMenuLabel = computed(() =>
  locale.value === 'en' ? 'Close navigation menu' : 'Đóng menu điều hướng',
)
const expandAboutLabel = computed(() =>
  locale.value === 'en' ? 'Expand About submenu' : 'Mở rộng mục Thông tin',
)
const collapseAboutLabel = computed(() =>
  locale.value === 'en' ? 'Collapse About submenu' : 'Thu gọn mục Thông tin',
)

function toggleNav() {
  navOpen.value = !navOpen.value
  if (!navOpen.value) aboutOpen.value = false
}

function closeNav(restoreFocus = false) {
  const wasOpen = navOpen.value
  navOpen.value = false
  aboutOpen.value = false
  if (restoreFocus && wasOpen) {
    navButtonRef.value?.focus()
  }
}

function onNavListClick(event: MouseEvent) {
  const target = event.target as HTMLElement | null
  if (!target || target.closest('.nav-expand')) return
  if (target.closest('a')) {
    closeNav(false)
  }
}

function onDocumentClick(event: MouseEvent) {
  if (!navOpen.value && !aboutOpen.value) return
  const target = event.target as Node | null
  if (target && navRef.value?.contains(target)) return
  closeNav(false)
}

function onDocumentKeydown(event: KeyboardEvent) {
  if (event.key !== 'Escape') return
  if (!navOpen.value && !aboutOpen.value) return
  closeNav(true)
}

watch(() => route.fullPath, () => {
  closeNav(false)
})

async function onLogout() {
  await logout()
  await navigateTo('/')
}
</script>

<template>
  <nav id="navigation" ref="navRef" class="unselectable">
    <div id="nav-container">
      <button
        id="navicon"
        ref="navButtonRef"
        type="button"
        :class="{ hover: navOpen }"
        :aria-label="navOpen ? closeMenuLabel : openMenuLabel"
        :aria-expanded="navOpen"
        aria-controls="nav-list"
        :data-hydrated="hydrated ? 'true' : undefined"
        @click.stop="toggleNav"
      >
        <i class="fa fa-bars"></i>
      </button>

      <ul id="nav-list" :class="{ 'show-list': navOpen }" @click="onNavListClick">
        <li class="home-nav-element">
          <NuxtLink to="/">
            <!-- 130x40 + 4px top padding, matching site-logo-fragment.html -->
            <img src="/logo.svg" alt="judge-me" width="130" height="40" style="border: none; padding-top: 4px" />
          </NuxtLink>
        </li>
        <li class="home-nav-element"><span class="nav-divider"></span></li>
        <li class="home-menu-item">
          <NuxtLink to="/" class="nav-home" :class="{ active: navTab === 'home' }">{{ t('nav.home') }}</NuxtLink>
        </li>

        <li>
          <NuxtLink to="/problems" class="nav-problems" :class="{ active: navTab === 'problems' }">
            {{ t('nav.problems') }}
          </NuxtLink>
        </li>
        <li>
          <NuxtLink to="/submissions" class="nav-submit" :class="{ active: navTab === 'submit' }">
            {{ t('nav.submissions') }}
          </NuxtLink>
        </li>
        <li>
          <NuxtLink to="/users" class="nav-user" :class="{ active: navTab === 'user' }">
            {{ t('nav.users') }}
          </NuxtLink>
        </li>
        <li>
          <NuxtLink to="/contests" class="nav-contest" :class="{ active: navTab === 'contest' }">
            {{ t('nav.contests') }}
          </NuxtLink>
        </li>
        <li>
          <NuxtLink to="/status" class="nav-about" :class="{ active: navTab === 'about' }">
            {{ t('nav.about') }}
            <span
              class="nav-expand"
              role="button"
              tabindex="0"
              :aria-label="aboutOpen ? collapseAboutLabel : expandAboutLabel"
              :aria-expanded="aboutOpen"
              @click.prevent.stop="aboutOpen = !aboutOpen"
              @keydown.enter.prevent.stop="aboutOpen = !aboutOpen"
              @keydown.space.prevent.stop="aboutOpen = !aboutOpen"
            >&gt;</span>
          </NuxtLink>
          <ul :class="{ 'show-list': aboutOpen }">
            <li><NuxtLink to="/status" class="nav-status">{{ t('nav.status') }}</NuxtLink></li>
            <li><NuxtLink to="/tags">{{ t('nav.tags') }}</NuxtLink></li>
            <li><NuxtLink to="/contests/calendar">{{ t('nav.calendar') }}</NuxtLink></li>
            <li><NuxtLink to="/runtimes/matrix">{{ t('nav.runtimes') }}</NuxtLink></li>
            <li><NuxtLink to="/organizations">{{ t('nav.organizations') }}</NuxtLink></li>
            <li>
              <a class="nav-github" href="https://github.com/VNOI-Admin/OJ" target="_blank" rel="noopener">Github</a>
            </li>
          </ul>
        </li>
      </ul>

      <span id="user-links">
        <span class="nav-locale-switch" :title="t('nav.language')">
          <button type="button" :class="{ active: locale === 'vi' }" @click="setLocale('vi')">VI</button>
          <span class="nav-locale-sep">/</span>
          <button type="button" :class="{ active: locale === 'en' }" @click="setLocale('en')">EN</button>
        </span>

        <ul>
          <li>
            <a href="javascript:void(0)" style="margin-right: 5px">
              <span :title="t('nav.settings')">
                <i class="fa fa-gear" style="color: rgb(200, 200, 200); font-size: 1.15em"></i>
              </span>
            </a>
            <ul class="settings-popup" style="min-width: 210px; right: 0; left: auto">
              <li>
                <div class="nav-settings-row">
                  <span class="nav-settings-lbl">{{ t('nav.theme') }}</span>
                  <span class="nav-seg">
                    <span class="nav-seg-btn" :class="{ active: theme !== 'dark' }" @click="setTheme('light')">
                      <i class="fa fa-sun-o"></i>
                    </span>
                    <span class="nav-seg-btn" :class="{ active: theme === 'dark' }" @click="setTheme('dark')">
                      <i class="fa fa-moon-o"></i>
                    </span>
                  </span>
                </div>
              </li>
              <li>
                <div class="nav-settings-row">
                  <span class="nav-settings-lbl">{{ t('nav.language') }}</span>
                  <span class="nav-seg">
                    <span class="nav-seg-btn" :class="{ active: locale === 'vi' }" @click="setLocale('vi')">VI</span>
                    <span class="nav-seg-btn" :class="{ active: locale === 'en' }" @click="setLocale('en')">EN</span>
                  </span>
                </div>
              </li>
            </ul>
          </li>
        </ul>

        <a href="https://github.com/VNOI-Admin/OJ/issues" target="_blank" rel="noopener" style="margin-right: 5px">
          <span :title="t('nav.reportBug')">
            <i class="fa fa-exclamation-triangle" style="color: yellow"></i>
          </span>
        </a>

        <template v-if="isLoggedIn">
          <ul>
            <li class="nav-notif-item">
              <a href="javascript:void(0)" style="margin-right: 6px" :title="t('nav.notifications')" @click="fetchNotifications">
                <span>
                  <i class="fa fa-bell" :style="{ color: unreadCount ? '#faa700' : 'rgb(200, 200, 200)' }"></i>
                  <span v-if="unreadCount" class="nav-notif-badge">{{ unreadCount }}</span>
                </span>
              </a>
              <ul class="nav-notif-menu">
                <li class="nav-notif-head">
                  <span>{{ t('nav.notifications') }} ({{ unreadCount }} {{ t('nav.unread') }})</span>
                  <button v-if="unreadCount" type="button" @click="markAllNotificationsRead">{{ t('nav.markAllRead') }}</button>
                </li>
                <li v-if="!notifications.length" class="nav-notif-empty">
                  <span>{{ t('nav.noNotifications') }}</span>
                </li>
                <li v-for="n in notifications.slice(0, 8)" :key="n.id" :class="{ 'is-unread': !n.read }">
                  <NuxtLink :to="n.html_link || '/'">{{ n.body }}</NuxtLink>
                </li>
              </ul>
            </li>
          </ul>

          <ul>
            <li>
              <NuxtLink :to="`/user/${user?.username}`">
                <span>
                  <img :src="gravatar(user?.email, 32)" height="24" width="24" alt="" /><span><span
                      class="nav-greeting-prefix"
                      >{{ t('nav.greeting') }}&nbsp;</span
                    ><b class="nav-greeting-name">{{ displayName }}</b
                    ><span class="nav-greeting-prefix">.</span></span>
                </span>
              </NuxtLink>
              <ul style="width: 170px; right: 0; left: auto">
                <li v-if="user?.is_staff"><NuxtLink to="/admin">{{ t('nav.admin') }}</NuxtLink></li>
                <li><NuxtLink to="/tickets">{{ t('nav.tickets') }}</NuxtLink></li>
                <li><NuxtLink to="/settings">{{ t('nav.editProfile') }}</NuxtLink></li>
                <li><button type="button" @click="onLogout">{{ t('nav.logout') }}</button></li>
              </ul>
            </li>
          </ul>
        </template>

        <span v-else class="anon">
          <NuxtLink :to="`/login?next=${encodeURIComponent(route.fullPath)}`"><b>{{ t('nav.login') }}</b></NuxtLink>
          &nbsp;{{ t('nav.or') }}&nbsp;
          <NuxtLink to="/register"><b>{{ t('nav.register') }}</b></NuxtLink>
        </span>
      </span>
    </div>
    <div id="nav-shadow"></div>
  </nav>
</template>

<style scoped>
.anon {
  color: #c8c8c8;
}

.anon a {
  color: #fff;
}

.nav-notif-badge {
  display: inline-block;
  margin-left: 3px;
  border-radius: 999px;
  background: #d93025;
  padding: 0 5px;
  color: #fff;
  font-size: 11px;
  font-weight: 700;
  line-height: 15px;
}

.nav-notif-menu {
  width: 290px !important;
  right: 0 !important;
  left: auto !important;
  max-height: 360px;
  overflow-y: auto;
}

.nav-notif-head {
  display: flex !important;
  align-items: center;
  justify-content: space-between;
  padding: 6px 10px !important;
  border-bottom: 1px solid rgba(128, 128, 128, 0.25);
  font-size: 12px;
  font-weight: 700;
}

.nav-notif-head button {
  border: 0;
  background: transparent;
  color: #1958c1;
  font-size: 12px;
  cursor: pointer;
}

.nav-notif-empty {
  padding: 10px !important;
  font-size: 12.5px;
  opacity: 0.75;
}

.nav-notif-menu li.is-unread > a {
  font-weight: 700;
}

.nav-locale-switch {
  display: inline-flex;
  align-items: center;
  gap: 2px;
  margin-right: 8px;
  font-size: 11px;
  vertical-align: middle;
}

.nav-locale-switch button {
  border: 0;
  background: transparent;
  color: rgb(190, 190, 190);
  padding: 1px 3px;
  font-size: 11px;
  font-weight: 600;
  cursor: pointer;
}

.nav-locale-switch button.active {
  color: #fff;
  text-decoration: underline;
}

.nav-locale-sep {
  color: rgb(140, 140, 140);
}

#navicon {
  appearance: none;
  -webkit-appearance: none;
  background: transparent;
  border: 0;
  cursor: pointer;
  font-family: inherit;
  position: relative;
  z-index: 2;
}

#navicon:focus-visible {
  outline: 2px solid #4db7fe;
  outline-offset: 2px;
}

.nav-expand:focus-visible {
  outline: 2px solid #4db7fe;
  outline-offset: -2px;
}

@media (max-width: 760px) {
  #nav-list > li > ul:not(.show-list) {
    display: none !important;
  }

  #user-links {
    max-width: calc(100% - 54px);
    padding-right: 6px;
  }

  .nav-greeting-prefix {
    display: none;
  }

  .nav-greeting-name {
    display: inline-block;
    max-width: 85px;
    overflow: hidden;
    text-overflow: ellipsis;
    vertical-align: bottom;
  }

  .nav-locale-switch {
    margin-right: 4px;
  }

  #user-links > ul > li {
    position: static;
  }

  #user-links > ul > li > ul,
  #user-links .settings-popup,
  #user-links .nav-notif-menu {
    top: 100%;
    right: 6px !important;
    left: auto !important;
    max-width: calc(100vw - 12px);
  }
}
</style>
