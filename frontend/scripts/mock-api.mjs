// Minimal stand-in for the Go API, used to render pages during verification
// without booting PostgreSQL/Redis/RabbitMQ. Shapes come from
// refresh/internal/handlers/*.go and mirror types/api.ts.
import { createServer } from 'node:http'

const problems = [
  {
    id: 1,
    code: 'aplusb',
    name: 'A cộng B',
    points: 100,
    partial: false,
    is_public: true,
    is_organization_private: false,
    organization_id: null,
    ac_rate: 87.5,
    user_count: 1234,
    group_id: 1,
    date: '2020-01-01T00:00:00Z',
    created_at: '2020-01-01T00:00:00Z',
  },
  {
    id: 2,
    code: 'nksgame',
    name: 'Trò chơi với dãy số',
    points: 1.5,
    partial: true,
    is_public: false,
    is_organization_private: false,
    organization_id: null,
    ac_rate: 12.25,
    user_count: 17,
    group_id: 2,
    date: null,
    created_at: null,
  },
]

const routes = {
  '/api/v1/problems': { problems, total: 2, page: 1, per_page: 50 },
  '/api/v1/problem-groups': {
    groups: [
      { id: 1, name: 'basic', full_name: 'Cơ bản' },
      { id: 2, name: 'dp', full_name: 'Quy hoạch động' },
    ],
  },
  '/api/v1/problem-types': {
    types: [
      { id: 1, name: 'dp', full_name: 'Quy hoạch động' },
      { id: 2, name: 'graph', full_name: 'Đồ thị' },
    ],
  },
  '/api/v1/languages': {
    languages: [
      {
        id: 1,
        key: 'CPP17',
        name: 'C++17',
        short_name: 'CPP',
        common_name: 'C++',
        ace_mode: 'c_cpp',
        pygments_name: 'cpp',
        extension: 'cpp',
        file_only: false,
        file_size_limit: null,
      },
    ],
  },
  '/api/v1/problems/aplusb': {
    problem: {
      ...problems[0],
      description: '# Đề bài\n\nCho hai số $a$ và $b$.\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n> ! Gợi ý: cộng lại.\n',
      time_limit: 1,
      memory_limit: 262144,
      short_circuit: false,
      pdf_url: null,
      source: 'VNOI',
      summary: null,
      submission_source_visibility_mode: 'F',
      deleted_at: null,
    },
    name: 'A cộng B',
    description: '# Đề bài\n\nCho hai số $a$ và $b$.\n\n| A | B |\n|---|---|\n| 1 | 2 |\n\n> ! Gợi ý: cộng lại.\n',
    language_limits: [
      { id: 1, language_id: 1, language_key: 'CPP17', language_name: 'C++17', time_limit: 2, memory_limit: 524288 },
    ],
    allowed_languages: [
      {
        id: 1,
        key: 'CPP17',
        name: 'C++17',
        short_name: 'CPP',
        common_name: 'C++',
        ace_mode: 'c_cpp',
        pygments_name: 'cpp',
        extension: 'cpp',
        file_only: false,
        file_size_limit: null,
      },
    ],
    types: [{ id: 1, name: 'dp', full_name: 'Quy hoạch động' }],
    authors: [{ id: 2, username: 'ktqt', display_name: 'Kỳ Thủ' }],
    editable: false,
  },
  '/api/v1/submissions': {
    submissions: [
      {
        id: 900,
        user_id: 2,
        problem_id: 1,
        language_id: 1,
        date: new Date(Date.now() - 3600e3).toISOString(),
        time: 0.123,
        memory: 65536,
        points: 100,
        status: 'D',
        result: 'AC',
        contest_object_id: null,
        user_username: 'ktqt',
        problem_code: 'aplusb',
        problem_name: 'A cộng B',
        problem_points: 100,
        language_key: 'CPP17',
        language_name: 'C++17',
      },
      {
        id: 899,
        user_id: 3,
        problem_id: 2,
        language_id: 1,
        date: new Date(Date.now() - 7200e3).toISOString(),
        time: 1.5,
        memory: 1048576,
        points: 40,
        status: 'D',
        result: 'WA',
        contest_object_id: null,
        user_username: 'newbie',
        problem_code: 'nksgame',
        problem_name: 'Trò chơi với dãy số',
        problem_points: 100,
        language_key: 'CPP17',
        language_name: 'C++17',
      },
    ],
    total: 2,
    page: 1,
    per_page: 20,
    next_cursor: null,
  },
  '/api/v1/submissions/900': {
    submission: {
      id: 900,
      user_id: 2,
      problem_id: 1,
      language_id: 1,
      date: new Date(Date.now() - 3600e3).toISOString(),
      time: 0.123,
      memory: 65536,
      points: 100,
      status: 'D',
      result: 'AC',
      error: null,
      current_testcase: null,
      batch: false,
      case_points: 100,
      case_total: 100,
      judged_on_id: 1,
      judged_date: null,
      rejudged_date: null,
      is_pretested: false,
      locked_after: null,
      contest_object_id: null,
      problem_code: 'aplusb',
      problem_name: 'A cộng B',
      problem_points: 100,
      problem_partial: false,
      user_username: 'ktqt',
      language_key: 'CPP17',
      language_name: 'C++17',
    },
    test_cases: [
      { id: 1, submission_id: 900, case: 1, status: 'AC', time: 0.01, memory: 1024, points: 50, total: 50, batch: null, feedback: '', extended_feedback: null, output: null },
      { id: 2, submission_id: 900, case: 2, status: 'WA', time: 0.02, memory: 2048, points: 0, total: 50, batch: null, feedback: 'sai dòng 1', extended_feedback: null, output: null },
    ],
    source: '#include <bits/stdc++.h>\nint main(){}\n',
    can_see_source: true,
  },
  '/api/v1/users': {
    users: [
      { id: 2, username: 'ktqt', display_name: 'Kỳ Thủ', points: 1200.5, performance_points: 980.25, problem_count: 42, rating: 2450, max_rating: 2500, avatar_url: null, is_unlisted: false },
      { id: 3, username: 'newbie', display_name: null, points: 10, performance_points: 8, problem_count: 2, rating: null, max_rating: null, avatar_url: null, is_unlisted: false },
    ],
    total: 2,
    page: 1,
    per_page: 50,
  },
  '/api/v1/users/ktqt': {
    user: {
      id: 2,
      username: 'ktqt',
      email: 'ktqt@example.com',
      display_name: 'Kỳ Thủ',
      about: 'Xin chào',
      timezone: 'Asia/Ho_Chi_Minh',
      language_id: 'CPP17',
      ace_theme: 'github',
      site_theme: 'light',
      math_engine: 'mathjax',
      is_active: true,
      is_staff: false,
      is_superuser: false,
      is_unlisted: false,
      points: 1200.5,
      performance_points: 980.25,
      problem_count: 42,
      rating: 2450,
      max_rating: 2500,
      avatar_url: null,
      created_at: '2019-05-01T00:00:00Z',
      last_access: null,
    },
    solved_count: 42,
    organizations: [],
  },
  '/api/v1/users/ktqt/heatmap': {
    heatmap: [{ day: new Date().toISOString().slice(0, 10), count: 3 }],
  },
  '/api/v1/users/ktqt/solved': { solved: [1], total_count: 1 },
  '/api/v1/judges': {
    judges: [
      { id: 1, name: 'judge-hn-1', online: true, disabled: false, tier: 0, ping: 12.345, load: 0.25, description: null, uptime: 93600 },
      { id: 2, name: 'judge-hcm-1', online: false, disabled: false, tier: 1, ping: null, load: null, description: null, uptime: null },
    ],
    connected: 1,
    queued: 0,
  },
  '/api/v1/contests': {
    contests: [
      { id: 1, key: 'vnoi-cup-2024', name: 'VNOI Cup 2024 - Chung Kết', start_time: '2024-07-20T08:00:00Z', end_time: '2024-07-20T13:00:00Z', user_count: 50, is_rated: true, is_organization_private: false },
    ],
    total: 1,
    page: 1,
    per_page: 20,
  },
  '/api/v1/contests/vnoi-cup-2024': {
    contest: { id: 1, key: 'vnoi-cup-2024', name: 'VNOI Cup 2024 - Chung Kết', start_time: '2024-07-20T08:00:00Z', end_time: '2024-07-20T13:00:00Z', format_name: 'default', description: '# VNOI Cup 2024\n\nKỳ thi chung kết.\n', is_rated: true, is_user_joined: (process.env.MOCK_AUTH ?? 'out') === 'in-contest', has_joined: (process.env.MOCK_AUTH ?? 'out') === 'in-contest', is_virtual: false, requires_access_code: false, authors: ['ktqt'], announcements: [] },
  },
  '/api/v1/contests/vnoi-cup-2024/announcements': {
    announcements: [],
  },
  '/api/v1/contests/vnoi-cup-2024/problems': {
    problems: [{ id: 1, problem_code: 'aplusb', problem_name: 'A cộng B', short_name: 'A', points: 100, solved: true }],
  },
  '/api/v1/contests/vnoi-cup-2024/ranking': {
    contest: { id: 1, key: 'vnoi-cup-2024', name: 'VNOI Cup 2024 - Chung Kết', format_name: 'default' },
    problems: [{ problem_code: 'aplusb', problem_name: 'A cộng B', short_name: 'A', points: 100 }],
    rankings: [{ user_id: 2, username: 'ktqt', rating: 2450, full_name: 'Kỳ Thủ', organization: 'VNOI', rank: 1, score: 100, time_taken: 120, is_virtual: false, virtual: 0, is_disqualified: false, solutions: { aplusb: { points: 100, time: 120, is_first_solve: true, is_full: true, is_partial: false, is_failed: false } } }],
    total: 1,
    page: 1,
    per_page: 50,
    is_frozen: false,
  },
  '/api/v1/organizations': {
    organizations: [
      { id: 1, name: 'VNOI Club', slug: 'vnoi', short_name: 'VNOI', is_open: true, is_unlisted: false, member_count: 10, performance_points: 1200 },
    ],
    user_organizations: [],
    total: 1,
    page: 1,
    per_page: 50,
  },
  '/api/v1/organizations/vnoi': {
    organization: {
      id: 1,
      name: 'VNOI Club',
      slug: 'vnoi',
      short_name: 'VNOI',
      about: 'Tổ chức mẫu.',
      logo_override_image: null,
      is_open: true,
      is_unlisted: false,
      slots: 0,
      performance_points: 1200,
      member_count: 10,
      created_at: '2024-01-01T00:00:00Z',
      is_member: false,
      is_admin: false,
      has_pending_request: false,
      admins: [{ id: 2, username: 'ktqt', display_name: 'Kỳ Thủ' }],
    },
  },
}

// MOCK_AUTH lets the snapshot pass render the logged-in branches, which are a
// different code path entirely: the in-contest banner, Join/Virtual-join vs
// Leave, the Submit tab, and the "this submission counts for the contest"
// notices. Without it every page renders as anonymous and those never execute.
//   MOCK_AUTH=out          → 401 (default, matches the original run)
//   MOCK_AUTH=in           → logged in, not in any contest
//   MOCK_AUTH=in-contest   → logged in and sitting in vnoi-cup-2024
const MOCK_AUTH = process.env.MOCK_AUTH ?? 'out'

const mockUser = {
  id: 2,
  username: 'ktqt',
  email: 'ktqt@example.com',
  display_name: 'Kỳ Thủ',
  is_staff: false,
  is_superuser: false,
  points: 1234,
  performance_points: 1200,
  problem_count: 12,
  rating: 2450,
  current_contest: MOCK_AUTH === 'in-contest'
    ? {
        id: 7,
        contest_id: 1,
        key: 'vnoi-cup-2024',
        name: 'VNOI Cup 2024 - Chung Kết',
        virtual: 0,
        real_start: new Date(Date.now() - 30 * 60_000).toISOString(),
        end_time: new Date(Date.now() + 90 * 60_000).toISOString(),
        seconds_remaining: 90 * 60,
      }
    : null,
  ace_theme: 'github',
  site_theme: 'light',
  math_engine: 'mathjax',
  timezone: 'Asia/Ho_Chi_Minh',
  language_id: 'CPP17',
}

createServer((req, res) => {
  const path = (req.url ?? '').split('?')[0]
  res.setHeader('content-type', 'application/json')
  if (path === '/api/v1/auth/me') {
    if (MOCK_AUTH === 'out') {
      res.statusCode = 401
      res.end(JSON.stringify({ error: 'unauthorized' }))
      return
    }
    res.end(JSON.stringify(mockUser))
    return
  }
  if (path === '/api/v1/judges' && req.method === 'POST') {
    res.statusCode = 201
    res.end(JSON.stringify({
      judge: { id: 99, name: 'judge-new', online: false, disabled: false, tier: 1, ping: null, load: null, description: null, uptime: null },
      auth_key: 'mock-auth-key-hex-123456',
    }))
    return
  }
  if (path.startsWith('/api/v1/judges/') && req.method === 'DELETE') {
    res.end(JSON.stringify({ message: 'judge deleted' }))
    return
  }
  if (path === '/api/v1/admin/settings') {
    if (req.method === 'PUT') {
      res.end(JSON.stringify({
        site_name: 'VNOJ',
        site_url: 'http://localhost:8080',
        site_default_language: 'vi',
        require_email_verified: false,
        judge_min_time_limit: 0.1,
        judge_max_time_limit: 10,
        judge_min_memory_limit: 16384,
        judge_max_memory_limit: 1048576,
        judge_min_points: 0,
        smtp_host: 'smtp.example.com',
        smtp_port: 587,
        smtp_username: 'noreply@example.com',
        smtp_password_set: true,
      }))
      return
    }
    res.end(JSON.stringify({
      site_name: 'VNOJ',
      site_url: 'http://localhost:8080',
      site_default_language: 'vi',
      require_email_verified: false,
      judge_min_time_limit: 0.1,
      judge_max_time_limit: 10,
      judge_min_memory_limit: 16384,
      judge_max_memory_limit: 1048576,
      judge_min_points: 0,
      smtp_host: '',
      smtp_port: 587,
      smtp_username: '',
      smtp_password_set: false,
    }))
    return
  }
  if (path === '/api/v1/admin/settings/test-email' && req.method === 'POST') {
    res.end(JSON.stringify({ message: 'test email sent' }))
    return
  }
  if (path === '/api/v1/setup/status') {
    res.end(JSON.stringify({ needs_setup: false, site_name: 'VNOJ', site_url: 'http://localhost:8080' }))
    return
  }
  if (path === '/api/v1/posts') {
    if (req.method === 'POST') {
      res.statusCode = 201
      res.end(JSON.stringify({ post: { id: 1, title: 'Chào mừng đến VNOJ', slug: 'chao-mung', summary: 'Bài viết mẫu', content: 'Nội dung mẫu', publish_on: new Date().toISOString(), is_visible: true, author_id: 1, author_username: 'admin', organization_id: null, score: 1 } }))
      return
    }
    res.end(JSON.stringify({ posts: [], total: 0, page: 1, per_page: 20 }))
    return
  }
  if (path.startsWith('/api/v1/posts/')) {
    if (path.endsWith('/vote')) {
      res.end(JSON.stringify({ score: 1, user_vote: 1 }))
      return
    }
    res.end(JSON.stringify({ post: { id: 1, title: 'Chào mừng đến VNOJ', slug: 'chao-mung', summary: 'Bài viết mẫu', content: 'Nội dung mẫu', publish_on: new Date().toISOString(), is_visible: true, author_id: 1, author_username: 'admin', organization_id: null, score: 1, user_vote: 0 } }))
    return
  }
  if (path === '/api/v1/comments') {
    if (req.method === 'POST') {
      res.statusCode = 201
      res.end(JSON.stringify({ comment: { id: 1, author_id: 1, author_username: 'admin', author_display_name: null, time: new Date().toISOString(), page: 'p:aplusb', score: 0, body: 'Bình luận mẫu', parent_id: null } }))
      return
    }
    res.end(JSON.stringify({ comments: [], locked: false }))
    return
  }
  if (path === '/api/v1/notifications') {
    res.end(JSON.stringify({ notifications: [], unread_count: 0 }))
    return
  }
  if (path === '/api/v1/notifications/read' || path === '/api/v1/notifications/mark-read') {
    res.end(JSON.stringify({ message: 'marked as read' }))
    return
  }
  if (path === '/api/v1/tickets') {
    if (req.method === 'POST') {
      res.statusCode = 201
      res.end(JSON.stringify({ ticket: { id: 1, title: 'Hỗ trợ', user_id: 1, user_username: 'admin', time: new Date().toISOString(), content_type: null, object_id: null, is_open: true, linked_item: null } }))
      return
    }
    res.end(JSON.stringify({ tickets: [] }))
    return
  }
  const body = routes[path]
  if (!body) {
    // Language templates: the submit pages prefill from here. Any language is
    // valid, so answer generically instead of enumerating them.
    if (path.startsWith('/api/v1/templates/')) {
      res.end(JSON.stringify({ template: '' }))
      return
    }
    res.statusCode = 404
    res.end(JSON.stringify({ error: 'not found' }))
    return
  }
  res.end(JSON.stringify(body))
}).listen(8080)
