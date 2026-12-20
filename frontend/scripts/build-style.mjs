#!/usr/bin/env node
// Build the original VNOJ stylesheets and copy the static assets they
// reference into public/static, so the Nuxt port can reuse the Django site's
// CSS verbatim instead of reimplementing 6.8k lines of SCSS.
//
// Mirrors vnoj/make_style.sh: the same style.scss is compiled twice, once with
// vars-default.scss and once with vars-dark.scss, because the original theming
// is compile-time variables rather than runtime CSS custom properties.
// Light lands in static/, dark in static/dark/ — the relative url() paths in
// the SCSS ('.' vs '..') assume exactly that nesting.

import { execFileSync } from 'node:child_process'
import { cpSync, mkdirSync, rmSync, writeFileSync, appendFileSync, existsSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const root = resolve(here, '..')
const res = resolve(root, '../vnoj/resources')
const outDir = resolve(root, 'public/static')

if (!existsSync(res)) {
  const lightCss = resolve(outDir, 'style.css')
  const darkCss = resolve(outDir, 'dark/style.css')
  if (existsSync(lightCss) && existsSync(darkCss)) {
    console.log('Using prebuilt public/static stylesheets (vnoj/resources not present)')
    process.exit(0)
  }
  console.error(`Không tìm thấy ${res} và thiếu CSS dựng sẵn trong ${outDir}`)
  process.exit(1)
}

const sass = resolve(root, 'node_modules/sass/sass.js')
if (!existsSync(sass)) {
  console.error('Thiếu sass. Chạy: npm install')
  process.exit(1)
}

// Entry points from make_style.sh. style.scss pulls in everything shared;
// the rest are loaded separately by the pages that need them.
const entries = [
  'style',
  'ace-dmoj',
  'featherlight',
  'martor-description',
  'select2-dmoj',
  'blog-modern',
  'blog-post',
]

// make_style.sh drops vars.scss into the source tree and deletes it afterwards.
// A load path can't substitute for that: select2/_single.scss imports
// "../vars", and Sass resolves relative imports against the importing file
// before consulting load paths. So the SCSS is staged in a temp copy and the
// variant is written there, leaving the vnoj/ checkout untouched.
const stage = resolve(tmpdir(), 'vnoj-style-build')

function buildVariant(variant, dest) {
  rmSync(stage, { recursive: true, force: true })
  cpSync(res, stage, {
    recursive: true,
    filter: (src) => !/\.(png|jpg|gif|svg|woff2?|ttf|eot|json)$/i.test(src),
  })
  writeFileSync(resolve(stage, 'vars.scss'), `@forward "vars-${variant}";\n`)
  mkdirSync(dest, { recursive: true })

  for (const entry of entries) {
    execFileSync(
      process.execPath,
      [
        sass,
        '--no-source-map',
        '--quiet',
        '--silence-deprecation=import',
        resolve(stage, `${entry}.scss`),
        resolve(dest, `${entry}.css`),
      ],
      { stdio: ['ignore', 'inherit', 'inherit'] },
    )
  }
  const contestMediaCss = `\n/* Contest score cell styles from media-css.html & media-icpc-css.html */
.first-solve { background-color: #b7f993 !important; }
.full-score, .full-score a { font-weight: bold; color: green; }
.partial-score, .partial-score a { color: green; }
.failed-score, .failed-score a { color: red; }
.pretest-full-score, .pretest-full-score a { font-weight: bold; color: #2980b9; }
.pretest-partial-score, .pretest-partial-score a { color: #2980b9; }
.pretest-failed-score, .pretest-failed-score a { color: red; }
.user-points, .user-points a { font-weight: bold; }
.pending { background-color: #b0e8f4; }
.solving-time { color: gray; font-weight: normal; font-size: 0.75em; padding-bottom: -0.75em; }

.icpc .first-solve { background-color: #1daa1d !important; }
.icpc .full-score { color: black; background-color: #60e760; }
.icpc .failed-score { color: black; background-color: #e87272; }
.icpc .pending { background-color: #6666ff; }
.icpc .failed-score a, .icpc .full-score a, .icpc .pending a { color: black; }
.icpc .solving-time { display: none; }
.icpc .solving-time-minute { color: black; font-size: 1.25em; padding-bottom: -0.75em; }\n`
  try { appendFileSync(resolve(dest, 'style.css'), contestMediaCss) } catch {}
  console.log(`  ${variant} → ${dest.replace(root, 'frontend')}`)
}

// Assets referenced by the compiled CSS or loaded directly by base.html.
// Ace is excluded — Nuxt bundles its own copy from npm.
const assets = [
  ['libs/fontawesome', 'libs/fontawesome'],
  ['libs/latinmodernmath', 'libs/latinmodernmath'],
  ['libs/select2', 'libs/select2'],
  ['libs/clipboard', 'libs/clipboard'],
  ['vnoj/sourcesanspro', 'vnoj/sourcesanspro'],
  ['source_sans_pro.css', 'source_sans_pro.css'],
]

console.log('Compiling VNOJ stylesheets…')
try { rmSync(outDir, { recursive: true, force: true }) } catch {}
buildVariant('default', outDir)
buildVariant('dark', resolve(outDir, 'dark'))
try { rmSync(stage, { recursive: true, force: true }) } catch {}

console.log('Copying static assets…')
for (const [from, to] of assets) {
  const src = resolve(res, from)
  if (!existsSync(src)) {
    console.warn(`  bỏ qua ${from} (không có)`)
    continue
  }
  try { cpSync(src, resolve(outDir, to), { recursive: true }) } catch {}
}

// source_sans_pro.css points at /static/vnoj/sourcesanspro/..., which is where
// the copy above lands, so no path rewriting is needed.
console.log('Xong.')
