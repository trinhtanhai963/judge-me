/**
 * Site theme, matching the original site's model rather than Tailwind's.
 *
 * VNOJ compiles two full stylesheets (style.css and dark/style.css) from the
 * same SCSS with different variables, so switching themes means swapping the
 * stylesheet href, not toggling a class. The choice is kept in a cookie so SSR
 * emits the correct <link> on the first byte and the page never flashes the
 * wrong theme.
 *
 * Django stores this per account in `users.site_theme`; that sync can come
 * later — the cookie already survives reloads and works while logged out.
 * ponytail: cookie-only. Wire to PUT /users/:username when settings lands.
 */
export type SiteTheme = 'light' | 'dark'

export function useTheme() {
  const cookie = useCookie<SiteTheme>('vnoj_theme', {
    default: () => 'light',
    maxAge: 60 * 60 * 24 * 365,
    sameSite: 'lax',
    path: '/',
  })

  const theme = computed(() => (cookie.value === 'dark' ? 'dark' : 'light'))
  const stylesheet = computed(() =>
    theme.value === 'dark' ? '/static/dark/style.css' : '/static/style.css',
  )

  function setTheme(next: SiteTheme) {
    cookie.value = next
  }

  return { theme, stylesheet, setTheme }
}
