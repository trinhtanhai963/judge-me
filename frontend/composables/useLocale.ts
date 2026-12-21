export type SiteLocale = 'vi' | 'en'

const STORAGE_KEY = 'vnoj_locale'

const messages: Record<SiteLocale, Record<string, string>> = {
  vi: {
    'nav.home': 'Trang chủ',
    'nav.problems': 'Danh sách bài',
    'nav.submissions': 'Các bài nộp',
    'nav.users': 'Thành viên',
    'nav.contests': 'Các kỳ thi',
    'nav.about': 'Thông tin',
    'nav.status': 'Máy chấm',
    'nav.organizations': 'Các tổ chức',
    'nav.tags': 'Thẻ bài tập',
    'nav.calendar': 'Lịch kỳ thi',
    'nav.runtimes': 'Bảng ngôn ngữ',
    'nav.settings': 'Cài đặt',
    'nav.theme': 'Giao diện',
    'nav.language': 'Ngôn ngữ',
    'nav.reportBug': 'Báo lỗi',
    'nav.notifications': 'Thông báo',
    'nav.unread': 'chưa đọc',
    'nav.markAllRead': 'Đọc hết',
    'nav.noNotifications': 'Không có thông báo nào.',
    'nav.greeting': 'Xin chào,',
    'nav.admin': 'Quản trị',
    'nav.tickets': 'Phiếu hỗ trợ',
    'nav.editProfile': 'Chỉnh sửa hồ sơ',
    'nav.logout': 'Đăng xuất',
    'nav.login': 'Đăng nhập',
    'nav.register': 'Đăng ký',
    'nav.or': 'hoặc',
  },
  en: {
    'nav.home': 'Home',
    'nav.problems': 'Problems',
    'nav.submissions': 'Submissions',
    'nav.users': 'Users',
    'nav.contests': 'Contests',
    'nav.about': 'About',
    'nav.status': 'Status',
    'nav.organizations': 'Organizations',
    'nav.tags': 'Tags',
    'nav.calendar': 'Contest calendar',
    'nav.runtimes': 'Runtime matrix',
    'nav.settings': 'Settings',
    'nav.theme': 'Theme',
    'nav.language': 'Language',
    'nav.reportBug': 'Report bug',
    'nav.notifications': 'Notifications',
    'nav.unread': 'unread',
    'nav.markAllRead': 'Mark all read',
    'nav.noNotifications': 'No notifications.',
    'nav.greeting': 'Hello,',
    'nav.admin': 'Admin',
    'nav.tickets': 'Tickets',
    'nav.editProfile': 'Edit profile',
    'nav.logout': 'Log out',
    'nav.login': 'Log in',
    'nav.register': 'Sign up',
    'nav.or': 'or',
  },
}

export function useLocale() {
  const cookie = useCookie<SiteLocale>(STORAGE_KEY, {
    default: () => 'vi',
    maxAge: 60 * 60 * 24 * 365,
    sameSite: 'lax',
    path: '/',
  })

  const locale = computed<SiteLocale>(() => (cookie.value === 'en' ? 'en' : 'vi'))

  function setLocale(next: SiteLocale) {
    cookie.value = next
  }

  function t(key: string): string {
    return messages[locale.value][key] ?? messages.vi[key] ?? key
  }

  return { locale, setLocale, t }
}
