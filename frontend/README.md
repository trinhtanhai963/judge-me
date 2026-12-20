# VNOJ Frontend (Nuxt)

Frontend cho backend Go tại [`../refresh/`](../refresh/). Thay thế bộ Django
template ở [`../vnoj/`](../vnoj/) — mục tiêu là **bản clone giao diện**, không
phải thiết kế lại.

Spec chi tiết: [`../.agent/tasks-frontend.md`](../.agent/tasks-frontend.md).

## Chạy dev

Cần Node 20+ và backend Go chạy ở `localhost:8080`.

```bash
npm install        # postinstall tự compile CSS từ ../vnoj/resources
npm run dev        # http://localhost:3000
```

`nuxt.config.ts` proxy `/api` sang `localhost:8080`, nên trong dev browser chỉ
thấy một origin và không vướng CORS. Production dựa vào CORS đã bật ở backend
(`HTTP_CORS_ORIGINS`) hoặc đặt cả hai sau cùng một reverse proxy.

## Lệnh

| Lệnh | Việc |
|---|---|
| `npm run dev` | Dev server, HMR |
| `npm run build` | Compile CSS rồi build production (SSR) |
| `npm run style` | Chỉ compile lại CSS từ `../vnoj/resources` |
| `npm run typecheck` | `vue-tsc` qua Nuxt |
| `npm run check` | Self-check cho `utils/` (rating, gravatar, memory, heatmap) |
| `npm run verify:ui` | Build → chạy mock API → render mọi trang → so cấu trúc với template Django |

## Chiến lược: dùng lại CSS gốc

Đây là quyết định trung tâm và mọi thứ khác đi theo nó.

`scripts/build-style.mjs` compile thẳng `../vnoj/resources/*.scss` thành
`public/static/style.css` (light) và `public/static/dark/style.css` (dark),
đúng như `vnoj/make_style.sh` làm. Markup Vue vì thế phải giữ **nguyên id và
class của template Django** — `#content-left`, `.sub-result`, `.problem-info-entry`
… — thì CSS mới bám được.

Hệ quả cần nhớ khi sửa code:

- **Không thêm Tailwind hay utility class.** Không có build step nào sinh ra
  chúng; class lạ sẽ không có style.
- **Khi port một trang, đọc cả `{% block media %}`** của template gốc. Vài
  trang (problem detail, register, settings, status) có `<style>` inline chứ
  không nằm trong `style.scss` — phần đó chuyển thành khối `<style>` không
  `scoped` trong file `.vue` tương ứng. `npm run verify:ui` sẽ bắt được nếu bỏ sót.
- **Đổi theme = đổi stylesheet**, không phải toggle class. Bản gốc compile hai
  file CSS riêng từ cùng bộ SCSS với biến khác nhau, nên `useTheme` chỉ ghi
  cookie `vnoj_theme` và `app.vue` đổi `href`. SSR nhờ vậy trả đúng theme ngay
  từ byte đầu.
- **Chuỗi tiếng Việt lấy từ `../vnoj/locale/vi/LC_MESSAGES/django.po`** (giá trị
  `msgstr`), không tự dịch, để chữ trên UI khớp bản cũ.

## Cấu trúc

```
scripts/build-style.mjs  Compile SCSS gốc → public/static
scripts/verify-ui.mjs    Nghiệm thu: render mọi trang rồi đối chiếu template gốc
scripts/check-*.ts       Self-check cho logic port từ Python
components/              SiteNavbar, PageTabs, SubmissionRow, UserLink,
                         RatingNumber, MarkdownStatement, ui/VPagination
components/CodeEditor.client.vue   Ace, client-only + dynamic import
composables/useApi.ts    Fetch wrapper, forward cookie khi SSR
composables/useAuth.ts   State user hiện tại (useState → có trong SSR payload)
composables/useTheme.ts  Cookie theme + chọn stylesheet
composables/useJudgeStream.ts   WebSocket judge event + auto-reconnect
layouts/default.vue      Port của base.html (#page-container, #content, footer)
pages/                   /, /login, /register, /problems, /problems/[code],
                         /problems/[code]/submit, /submissions, /submissions/[id],
                         /users, /user/[username], /settings, /status, /contests
types/api.ts             Contract API, verify theo code Go
utils/                   markdown, rating, submission, activity, gravatar
```

## Quyết định đáng lưu ý

**Auth bằng cookie.** `POST /auth/login` không truyền `mode` nên backend set
cookie `vnoj_session` (HttpOnly, 30 ngày). SSR đọc được cookie này, nên trang
render sẵn trạng thái đăng nhập. Mode `{access_token, refresh_token}` để dành
cho client không phải browser.

**Nullable là `T | null`.** Backend đã chuyển sqlc sang pointer type (FE-0.3),
nên không còn `{String, Valid}` trong response.

**WebSocket là kênh thông báo, không phải kênh dữ liệu.** Payload chỉ có
`{type, submission_id}` — nhận event thì refetch REST. `useJudgeStream`
debounce 300ms vì judge bắn một event mỗi test case, trừ `grading-end` được
đẩy ngay.

**Ace tải lazy.** Hậu tố `.client` giữ Ace khỏi server bundle, `import()` trong
`onMounted` đẩy nó sang chunk riêng.

**Phân trang submissions dùng keyset.** Backend chặn `page` vượt
`MaxListOffset` (10000), nên dùng `?before=<id nhỏ nhất>` với `next_cursor`.

**Logic port từ Python có test.** `utils/rating.ts` (bisect thresholds),
`utils/gravatar.ts` (MD5), `utils/submission.ts` (`kbsimpleformat`),
`utils/activity.ts` (heatmap level) đều là port 1-1 từ `vnoj/judge/**`, và
`npm run check` pin lại kết quả bằng giá trị lấy từ chính bản Python.

## Chưa làm (chờ backend)

Trang chủ chưa có feed blog, navbar chưa có chuông thông báo, `/contests` mới
là khung rỗng, `/organizations` và `/admin` chưa dựng — các endpoint tương ứng
chưa có handler bên Go (xem FE-0.5→0.9 trong spec). Đổi mật khẩu và
2FA-trong-login cũng chưa có API.
