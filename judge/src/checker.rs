use crate::config::SandboxMode;
use crate::executors::{
    compile_command_for, compile_submission_with_cpus, find_executor, is_header_file,
    probe_version_cached, CompileResult,
};
use crate::inityml::sanitize_rel_path;
use crate::pool::SharedLimits;
use crate::sandbox::{
    find_in_path, parse_isolate_meta, resolve_sandbox_mode, IsolateBoxGuard, TempDirGuard,
    TempFileGuard,
};
use anyhow::{bail, Context, Result};
use std::collections::{BTreeMap, HashMap};
use std::fs;
use std::io::{ErrorKind, Read};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicU64, Ordering};
use std::sync::{Arc, Mutex, OnceLock};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

fn checker_key_lock(key: &str) -> Arc<Mutex<()>> {
    static LOCKS: OnceLock<Mutex<HashMap<String, Arc<Mutex<()>>>>> = OnceLock::new();
    let map = LOCKS.get_or_init(|| Mutex::new(HashMap::new()));
    let mut guard = map.lock().unwrap_or_else(|e| e.into_inner());
    Arc::clone(guard.entry(key.to_string()).or_insert_with(|| Arc::new(Mutex::new(()))))
}

/// Leaf lock serializing cache eviction scans/unlinks and fast-path `is_file + touch_mtime`.
/// Lock ordering: `checker_key_lock` -> `compile_sem` -> `checker_evict_lock`.
/// Never acquire `checker_key_lock` or `compile_sem` while holding `checker_evict_lock`.
fn checker_evict_lock() -> &'static Mutex<()> {
    static EVICT_LOCK: OnceLock<Mutex<()>> = OnceLock::new();
    EVICT_LOCK.get_or_init(|| Mutex::new(()))
}

const CHECKER_TIMEOUT: Duration = Duration::from_secs(10);
const CHECKER_MAX_FEEDBACK: usize = 16 * 1024;
const DEFAULT_CHECKER_CACHE_MAX_BYTES: u64 = 256 * 1024 * 1024;

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct CheckResult {
    pub passed: bool,
    pub feedback: String,
}

#[derive(Debug, Clone, Default)]
pub struct CustomCheckResult {
    pub passed: bool,
    pub partial_ratio: Option<f64>,
    pub feedback: String,
    pub internal_error: Option<String>,
}

pub fn check_output(checker_name: &str, expected: &[u8], actual: &[u8]) -> CheckResult {
    match checker_name.trim().to_ascii_lowercase().as_str() {
        "identical" => check_identical(expected, actual),
        "linecount" => check_linecount(expected, actual),
        "floats" | "floatsabs" | "floatsrel" => check_floats(expected, actual, 1e-6),
        _ => check_standard(expected, actual),
    }
}

fn check_standard(expected: &[u8], actual: &[u8]) -> CheckResult {
    let exp_s = String::from_utf8_lossy(expected);
    let act_s = String::from_utf8_lossy(actual);

    let mut exp_tokens = exp_s.split_whitespace();
    let mut act_tokens = act_s.split_whitespace();

    let mut idx = 1usize;
    loop {
        match (exp_tokens.next(), act_tokens.next()) {
            (Some(e), Some(a)) => {
                if e != a {
                    return CheckResult {
                        passed: false,
                        feedback: format!("token {} differs: expected '{}', got '{}'", idx, trunc(e), trunc(a)),
                    };
                }
                idx += 1;
            }
            (None, None) => {
                return CheckResult {
                    passed: true,
                    feedback: String::new(),
                };
            }
            (Some(e), None) => {
                return CheckResult {
                    passed: false,
                    feedback: format!("unexpected EOF at token {} (expected '{}')", idx, trunc(e)),
                };
            }
            (None, Some(a)) => {
                return CheckResult {
                    passed: false,
                    feedback: format!("trailing token {} ('{}')", idx, trunc(a)),
                };
            }
        }
    }
}

fn check_identical(expected: &[u8], actual: &[u8]) -> CheckResult {
    if expected == actual {
        CheckResult {
            passed: true,
            feedback: String::new(),
        }
    } else {
        CheckResult {
            passed: false,
            feedback: "output does not match byte-for-byte".to_string(),
        }
    }
}

fn check_linecount(expected: &[u8], actual: &[u8]) -> CheckResult {
    let exp_s = String::from_utf8_lossy(expected);
    let act_s = String::from_utf8_lossy(actual);

    let mut exp_iter = exp_s.trim_end().lines().map(|l| l.trim_end());
    let mut act_iter = act_s.trim_end().lines().map(|l| l.trim_end());

    let mut exp_count = 0usize;
    let mut act_count = 0usize;
    loop {
        match (exp_iter.next(), act_iter.next()) {
            (Some(e), Some(a)) => {
                exp_count += 1;
                act_count += 1;
                if e != a {
                    exp_count += exp_iter.count();
                    act_count += act_iter.count();
                    return CheckResult {
                        passed: false,
                        feedback: format!(
                            "line comparison failed ({} vs {} lines)",
                            exp_count, act_count
                        ),
                    };
                }
            }
            (None, None) => {
                return CheckResult {
                    passed: true,
                    feedback: String::new(),
                };
            }
            (Some(_), None) => {
                exp_count += 1 + exp_iter.count();
                return CheckResult {
                    passed: false,
                    feedback: format!(
                        "line comparison failed ({} vs {} lines)",
                        exp_count, act_count
                    ),
                };
            }
            (None, Some(_)) => {
                act_count += 1 + act_iter.count();
                return CheckResult {
                    passed: false,
                    feedback: format!(
                        "line comparison failed ({} vs {} lines)",
                        exp_count, act_count
                    ),
                };
            }
        }
    }
}

fn check_floats(expected: &[u8], actual: &[u8], eps: f64) -> CheckResult {
    let exp_s = String::from_utf8_lossy(expected);
    let act_s = String::from_utf8_lossy(actual);

    let mut exp_tokens = exp_s.split_whitespace();
    let mut act_tokens = act_s.split_whitespace();

    let mut i = 0usize;
    loop {
        match (exp_tokens.next(), act_tokens.next()) {
            (Some(et), Some(at)) => {
                match (et.parse::<f64>(), at.parse::<f64>()) {
                    (Ok(ev), Ok(av)) => {
                        if !av.is_finite() {
                            return CheckResult {
                                passed: false,
                                feedback: format!("token {} is non-finite ({})", i + 1, at),
                            };
                        }
                        let diff = (ev - av).abs();
                        let rel = diff / ev.abs().max(1.0);
                        if diff > eps && rel > eps {
                            return CheckResult {
                                passed: false,
                                feedback: format!("float {} differs: {} vs {}", i + 1, et, at),
                            };
                        }
                    }
                    _ if et != at => {
                        return CheckResult {
                            passed: false,
                            feedback: format!(
                                "token {} differs: {} vs {}",
                                i + 1,
                                trunc(et),
                                trunc(at)
                            ),
                        };
                    }
                    _ => {}
                }
                i += 1;
            }
            (None, None) => {
                return CheckResult {
                    passed: true,
                    feedback: String::new(),
                };
            }
            (Some(_), None) => {
                let total_exp = i + 1 + exp_tokens.count();
                return CheckResult {
                    passed: false,
                    feedback: format!("expected {} tokens, got {}", total_exp, i),
                };
            }
            (None, Some(_)) => {
                let total_act = i + 1 + act_tokens.count();
                return CheckResult {
                    passed: false,
                    feedback: format!("expected {} tokens, got {}", i, total_act),
                };
            }
        }
    }
}

fn trunc(s: &str) -> String {
    if s.len() <= 20 {
        s.to_string()
    } else {
        format!("{}...", &s[..17])
    }
}

/// Standard FIPS 180-4 SHA-256 hex digest (zero external dependencies).
pub fn sha256_hex(data: &[u8]) -> String {
    const K: [u32; 64] = [
        0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4,
        0xab1c5ed5, 0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe,
        0x9bdc06a7, 0xc19bf174, 0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f,
        0x4a7484aa, 0x5cb0a9dc, 0x76f988da, 0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7,
        0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967, 0x27b70a85, 0x2e1b2138, 0x4d2c6dfc,
        0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85, 0xa2bfe8a1, 0xa81a664b,
        0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070, 0x19a4c116,
        0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
        0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7,
        0xc67178f2,
    ];
    let mut h: [u32; 8] = [
        0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab,
        0x5be0cd19,
    ];

    let bit_len = (data.len() as u64).wrapping_mul(8);
    let mut msg = data.to_vec();
    msg.push(0x80);
    while (msg.len() % 64) != 56 {
        msg.push(0);
    }
    msg.extend_from_slice(&bit_len.to_be_bytes());

    let mut w = [0u32; 64];
    for chunk in msg.chunks_exact(64) {
        for i in 0..16 {
            w[i] = u32::from_be_bytes([
                chunk[i * 4],
                chunk[i * 4 + 1],
                chunk[i * 4 + 2],
                chunk[i * 4 + 3],
            ]);
        }
        for i in 16..64 {
            let s0 = w[i - 15].rotate_right(7) ^ w[i - 15].rotate_right(18) ^ (w[i - 15] >> 3);
            let s1 = w[i - 2].rotate_right(17) ^ w[i - 2].rotate_right(19) ^ (w[i - 2] >> 10);
            w[i] = w[i - 16]
                .wrapping_add(s0)
                .wrapping_add(w[i - 7])
                .wrapping_add(s1);
        }
        let [mut a, mut b, mut c, mut d, mut e, mut f, mut g, mut hh] = h;
        for i in 0..64 {
            let s1 = e.rotate_right(6) ^ e.rotate_right(11) ^ e.rotate_right(25);
            let ch = (e & f) ^ ((!e) & g);
            let temp1 = hh
                .wrapping_add(s1)
                .wrapping_add(ch)
                .wrapping_add(K[i])
                .wrapping_add(w[i]);
            let s0 = a.rotate_right(2) ^ a.rotate_right(13) ^ a.rotate_right(22);
            let maj = (a & b) ^ (a & c) ^ (b & c);
            let temp2 = s0.wrapping_add(maj);

            hh = g;
            g = f;
            f = e;
            e = d.wrapping_add(temp1);
            d = c;
            c = b;
            b = a;
            a = temp1.wrapping_add(temp2);
        }
        h[0] = h[0].wrapping_add(a);
        h[1] = h[1].wrapping_add(b);
        h[2] = h[2].wrapping_add(c);
        h[3] = h[3].wrapping_add(d);
        h[4] = h[4].wrapping_add(e);
        h[5] = h[5].wrapping_add(f);
        h[6] = h[6].wrapping_add(g);
        h[7] = h[7].wrapping_add(hh);
    }

    let mut hex = String::with_capacity(64);
    for word in h {
        hex.push_str(&format!("{:08x}", word));
    }
    hex
}

fn checker_cache_dir() -> PathBuf {
    if let Ok(v) = std::env::var("RUST_JUDGE_CHECKER_CACHE_DIR") {
        let trimmed = v.trim();
        if !trimmed.is_empty() {
            return PathBuf::from(trimmed);
        }
    }
    std::env::temp_dir().join("rust-judge-checker-cache")
}

fn checker_cache_max_bytes() -> u64 {
    std::env::var("RUST_JUDGE_CHECKER_CACHE_MAX_BYTES")
        .ok()
        .and_then(|v| v.trim().parse::<u64>().ok())
        .filter(|&n| n > 0)
        .unwrap_or(DEFAULT_CHECKER_CACHE_MAX_BYTES)
}

fn checker_cache_max_entries() -> Option<usize> {
    std::env::var("RUST_JUDGE_CHECKER_CACHE_MAX_ENTRIES")
        .ok()
        .and_then(|v| v.trim().parse::<usize>().ok())
        .filter(|&n| n > 0)
}

/// Collects header files (e.g., `testlib.h` and sibling `.h`/`.hpp`/`.hh`/`.hxx`)
/// sorted by filename for deterministic staging and cache keying.
fn collect_checker_headers(problem_dir: &Path, src_path: &Path) -> Result<Vec<(String, PathBuf)>> {
    let mut map: BTreeMap<String, PathBuf> = BTreeMap::new();
    if let Some(parent) = src_path.parent() {
        if let Ok(entries) = fs::read_dir(parent) {
            for entry in entries.flatten() {
                let p = entry.path();
                if p.is_file() && is_header_file(&p) {
                    if let Some(name) = p.file_name().and_then(|s| s.to_str()) {
                        map.insert(name.to_string(), p);
                    }
                }
            }
        }
    }
    let root_testlib = problem_dir.join("testlib.h");
    if root_testlib.is_file() {
        map.entry("testlib.h".to_string()).or_insert(root_testlib);
    }
    Ok(map.into_iter().collect())
}

fn push_len_prefixed(buf: &mut Vec<u8>, label: &[u8], data: &[u8]) {
    buf.extend_from_slice(&(label.len() as u32).to_be_bytes());
    buf.extend_from_slice(label);
    buf.extend_from_slice(&(data.len() as u64).to_be_bytes());
    buf.extend_from_slice(data);
}

fn compute_checker_cache_key(
    ext: &str,
    src_bytes: &[u8],
    compiler_version: &str,
    compiler_flags: &str,
    headers: &[(String, Vec<u8>)],
) -> String {
    let mut key_input = Vec::with_capacity(
        src_bytes.len() + ext.len() + compiler_version.len() + compiler_flags.len() + 128,
    );
    push_len_prefixed(&mut key_input, b"ver", b"v2");
    push_len_prefixed(&mut key_input, b"ext", ext.as_bytes());
    push_len_prefixed(&mut key_input, b"src", src_bytes);
    push_len_prefixed(&mut key_input, b"toolchain", compiler_version.as_bytes());
    push_len_prefixed(&mut key_input, b"flags", compiler_flags.as_bytes());
    for (name, bytes) in headers {
        let digest = sha256_hex(bytes);
        push_len_prefixed(&mut key_input, b"hdr_name", name.as_bytes());
        push_len_prefixed(&mut key_input, b"hdr_sha", digest.as_bytes());
    }
    sha256_hex(&key_input)
}

#[cfg(unix)]
fn touch_mtime(path: &Path) {
    use std::ffi::CString;
    use std::os::unix::ffi::OsStrExt;
    let Ok(c_path) = CString::new(path.as_os_str().as_bytes()) else {
        return;
    };
    let times = [
        libc::timespec {
            tv_sec: 0,
            tv_nsec: libc::UTIME_NOW,
        },
        libc::timespec {
            tv_sec: 0,
            tv_nsec: libc::UTIME_NOW,
        },
    ];
    unsafe {
        let _ = libc::utimensat(libc::AT_FDCWD, c_path.as_ptr(), times.as_ptr(), 0);
    }
}

#[cfg(not(unix))]
fn touch_mtime(_path: &Path) {}

/// Evicts oldest cache entries (skipping `.tmp`/`.build` artifacts) until total size <= `max_bytes`
/// and entry count <= `max_entries` (when set).
#[cfg(test)]
pub(crate) fn evict_lru_cache(cache_dir: &Path, max_bytes: u64, keep_path: Option<&Path>) {
    evict_lru_cache_with_limits(cache_dir, max_bytes, None, keep_path);
}

pub(crate) fn evict_lru_cache_with_limits(
    cache_dir: &Path,
    max_bytes: u64,
    max_entries: Option<usize>,
    keep_path: Option<&Path>,
) {
    let _evict_guard = checker_evict_lock().lock().unwrap_or_else(|e| e.into_inner());
    let Ok(entries) = fs::read_dir(cache_dir) else {
        return;
    };
    let mut files: Vec<(SystemTime, String, u64, PathBuf)> = Vec::new();
    let mut total: u64 = 0;

    for entry in entries.flatten() {
        let path = entry.path();
        let Some(name) = path.file_name().and_then(|s| s.to_str()) else {
            continue;
        };
        if name.starts_with(".tmp") || name.starts_with(".build") || name.starts_with('.') {
            continue;
        }
        let Ok(meta) = entry.metadata() else {
            continue;
        };
        if !meta.is_file() {
            continue;
        }
        let len = meta.len();
        total = total.saturating_add(len);
        let mtime = meta.modified().unwrap_or(UNIX_EPOCH);
        files.push((mtime, name.to_string(), len, path));
    }

    let mut count = files.len();
    let over_bytes = total > max_bytes;
    let over_entries = max_entries.is_some_and(|m| count > m);
    if !over_bytes && !over_entries {
        return;
    }

    files.sort_by(|a, b| a.0.cmp(&b.0).then_with(|| a.1.cmp(&b.1)));
    for (_, _, len, path) in files {
        if total <= max_bytes && max_entries.is_none_or(|m| count <= m) {
            break;
        }
        if keep_path.is_some_and(|k| k == path) {
            continue;
        }
        match fs::remove_file(&path) {
            Ok(()) => {
                total = total.saturating_sub(len);
                count = count.saturating_sub(1);
            }
            Err(e) if e.kind() == ErrorKind::NotFound => {
                total = total.saturating_sub(len);
                count = count.saturating_sub(1);
            }
            Err(_) => {}
        }
    }
}

/// Compiles (or stages for Python) a custom checker or interactor once per unique
/// SHA-256 hash so repeated submissions never recompile unchanged problem checkers.
pub fn ensure_compiled_checker(
    problem_dir: &Path,
    checker_rel: &str,
    sandbox_mode: SandboxMode,
    aux_box_id: u32,
) -> Result<PathBuf> {
    ensure_compiled_checker_with_limits(problem_dir, checker_rel, sandbox_mode, aux_box_id, None)
}

pub fn ensure_compiled_checker_with_limits(
    problem_dir: &Path,
    checker_rel: &str,
    sandbox_mode: SandboxMode,
    aux_box_id: u32,
    limits: Option<&SharedLimits>,
) -> Result<PathBuf> {
    let cache_dir = checker_cache_dir();
    let max_bytes = checker_cache_max_bytes();
    let max_entries = checker_cache_max_entries();
    ensure_compiled_checker_with_full_config_and_limits(
        problem_dir,
        checker_rel,
        sandbox_mode,
        aux_box_id,
        &cache_dir,
        max_bytes,
        max_entries,
        limits,
    )
}

pub fn ensure_compiled_checker_with_config(
    problem_dir: &Path,
    checker_rel: &str,
    sandbox_mode: SandboxMode,
    aux_box_id: u32,
    cache_dir: &Path,
    max_bytes: u64,
) -> Result<PathBuf> {
    ensure_compiled_checker_with_config_and_limits(
        problem_dir,
        checker_rel,
        sandbox_mode,
        aux_box_id,
        cache_dir,
        max_bytes,
        None,
    )
}

#[allow(clippy::too_many_arguments)]
pub fn ensure_compiled_checker_with_config_and_limits(
    problem_dir: &Path,
    checker_rel: &str,
    sandbox_mode: SandboxMode,
    aux_box_id: u32,
    cache_dir: &Path,
    max_bytes: u64,
    limits: Option<&SharedLimits>,
) -> Result<PathBuf> {
    ensure_compiled_checker_with_full_config_and_limits(
        problem_dir,
        checker_rel,
        sandbox_mode,
        aux_box_id,
        cache_dir,
        max_bytes,
        None,
        limits,
    )
}

#[allow(clippy::too_many_arguments)]
pub fn ensure_compiled_checker_with_full_config_and_limits(
    problem_dir: &Path,
    checker_rel: &str,
    sandbox_mode: SandboxMode,
    aux_box_id: u32,
    cache_dir: &Path,
    max_bytes: u64,
    max_entries: Option<usize>,
    limits: Option<&SharedLimits>,
) -> Result<PathBuf> {
    let clean_rel = sanitize_rel_path(checker_rel)?;
    let src_path = problem_dir.join(&clean_rel);
    let src_bytes = fs::read(&src_path)
        .with_context(|| format!("read custom checker {}", src_path.display()))?;
    let ext = src_path
        .extension()
        .and_then(|s| s.to_str())
        .unwrap_or("")
        .to_ascii_lowercase();

    let is_py = ext == "py";
    let header_paths = collect_checker_headers(problem_dir, &src_path)?;
    let mut header_data = Vec::with_capacity(header_paths.len());
    for (name, path) in &header_paths {
        let bytes = fs::read(path)
            .with_context(|| format!("read checker header {}", path.display()))?;
        header_data.push((name.clone(), bytes));
    }

    let (lang_opt, compiler_version, compiler_flags) = if is_py {
        let ver = probe_version_cached("python3", &["--version"]).unwrap_or_default();
        (None, ver, "python3".to_string())
    } else {
        let lang = match ext.as_str() {
            "cpp" | "cc" | "cxx" => "CPP17",
            "c" => "C",
            "rs" => "RUST",
            other => bail!("unsupported custom checker extension '.{}'", other),
        };
        let spec = find_executor(lang).context("checker compiler unavailable")?;
        let ver = probe_version_cached(spec.probe_bin, spec.probe_args).unwrap_or_default();
        let flags = compile_command_for(spec, &[])
            .map(|(bin, args)| format!("{} {}", bin, args.join(" ")))
            .unwrap_or_default();
        (Some(spec), ver, flags)
    };

    let hash = compute_checker_cache_key(&ext, &src_bytes, &compiler_version, &compiler_flags, &header_data);

    fs::create_dir_all(cache_dir).context("create checker cache dir")?;

    let cache_path = if is_py {
        cache_dir.join(format!("chk_{}.py", hash))
    } else {
        cache_dir.join(format!("chk_{}", hash))
    };

    {
        let _evict_guard = checker_evict_lock().lock().unwrap_or_else(|e| e.into_inner());
        if cache_path.is_file() {
            touch_mtime(&cache_path);
            return Ok(cache_path);
        }
    }

    let key_mutex = checker_key_lock(&cache_path.to_string_lossy());
    let _key_guard = key_mutex.lock().unwrap_or_else(|e| e.into_inner());
    {
        let _evict_guard = checker_evict_lock().lock().unwrap_or_else(|e| e.into_inner());
        if cache_path.is_file() {
            touch_mtime(&cache_path);
            return Ok(cache_path);
        }
    }

    static CACHE_TMP_SEQ: AtomicU64 = AtomicU64::new(0);
    let seq = CACHE_TMP_SEQ.fetch_add(1, Ordering::Relaxed);
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    if is_py {
        let tmp = cache_dir.join(format!(
            ".tmp_{}_{}_{}_{}.py",
            std::process::id(),
            aux_box_id,
            nanos,
            seq
        ));
        fs::write(&tmp, &src_bytes).context("stage python checker")?;
        fs::rename(&tmp, &cache_path).context("publish cached python checker")?;
        evict_lru_cache_with_limits(cache_dir, max_bytes, max_entries, Some(&cache_path));
        return Ok(cache_path);
    }

    let spec = lang_opt.context("checker compiler unavailable")?;
    let src_str = std::str::from_utf8(&src_bytes).context("checker source is not UTF-8")?;

    let compile_dir = cache_dir.join(format!(
        ".build_{}_{}_{}_{}",
        std::process::id(),
        aux_box_id,
        nanos,
        seq
    ));
    fs::create_dir_all(&compile_dir).context("create checker build dir")?;
    let _build_guard = TempDirGuard(compile_dir.clone());

    for (name, bytes) in &header_data {
        fs::write(compile_dir.join(name), bytes)
            .with_context(|| format!("stage checker header {}", name))?;
    }

    let _compile_permit = limits.map(|l| l.acquire_compile());
    let compile_cpus = limits.and_then(|l| l.compile_cpus.as_deref());
    let compile_res = compile_submission_with_cpus(
        spec,
        &compile_dir,
        src_str,
        sandbox_mode,
        aux_box_id,
        compile_cpus,
    )?;
    drop(_compile_permit);
    match compile_res {
        CompileResult::Error { log } => bail!("custom checker compile failed: {}", log),
        CompileResult::Ok { .. } => {
            let built = compile_dir.join("main");
            let tmp = cache_dir.join(format!(
                ".tmp_{}_{}_{}_{}",
                std::process::id(),
                aux_box_id,
                nanos,
                seq
            ));
            fs::copy(&built, &tmp).context("copy compiled checker to cache")?;
            #[cfg(unix)]
            {
                use std::os::unix::fs::PermissionsExt;
                let mut perms = fs::metadata(&tmp)?.permissions();
                perms.set_mode(0o755);
                fs::set_permissions(&tmp, perms)?;
            }
            fs::rename(&tmp, &cache_path).context("publish cached checker binary")?;
            evict_lru_cache_with_limits(cache_dir, max_bytes, max_entries, Some(&cache_path));
            Ok(cache_path)
        }
    }
}

const MAX_STAGE_ATTEMPTS: usize = 8;

/// Stages a stable run-local copy of a compiled checker or interactor into
/// `work_dir/.aux/{staged_stem}[.py]` so concurrent cache eviction cannot unlink
/// it mid-run and `executors.rs` top-level `work_dir` scanners ignore it.
#[allow(clippy::too_many_arguments)]
pub fn stage_compiled_checker_to_work_dir(
    problem_dir: &Path,
    checker_rel: &str,
    work_dir: &Path,
    staged_stem: &str,
    sandbox_mode: SandboxMode,
    aux_box_id: u32,
    cache_dir_override: Option<&Path>,
    max_bytes_override: Option<u64>,
    max_entries_override: Option<usize>,
    limits: Option<&SharedLimits>,
) -> Result<PathBuf> {
    stage_compiled_checker_with_hook(
        problem_dir,
        checker_rel,
        work_dir,
        staged_stem,
        sandbox_mode,
        aux_box_id,
        cache_dir_override,
        max_bytes_override,
        max_entries_override,
        limits,
        |_, _| {},
    )
}

#[allow(clippy::too_many_arguments)]
fn stage_compiled_checker_with_hook<F>(
    problem_dir: &Path,
    checker_rel: &str,
    work_dir: &Path,
    staged_stem: &str,
    sandbox_mode: SandboxMode,
    aux_box_id: u32,
    cache_dir_override: Option<&Path>,
    max_bytes_override: Option<u64>,
    max_entries_override: Option<usize>,
    limits: Option<&SharedLimits>,
    mut before_copy_hook: F,
) -> Result<PathBuf>
where
    F: FnMut(usize, &Path),
{
    let cache_dir = cache_dir_override
        .map(PathBuf::from)
        .unwrap_or_else(checker_cache_dir);
    let max_bytes = max_bytes_override.unwrap_or_else(checker_cache_max_bytes);
    let max_entries = max_entries_override.or_else(checker_cache_max_entries);
    let aux_dir = work_dir.join(".aux");
    fs::create_dir_all(&aux_dir).context("create aux staging dir")?;

    for attempt in 0..MAX_STAGE_ATTEMPTS {
        let cache_path = ensure_compiled_checker_with_full_config_and_limits(
            problem_dir,
            checker_rel,
            sandbox_mode,
            aux_box_id,
            &cache_dir,
            max_bytes,
            max_entries,
            limits,
        )?;
        before_copy_hook(attempt, &cache_path);

        let is_py = cache_path
            .extension()
            .and_then(|s| s.to_str())
            .is_some_and(|e| e.eq_ignore_ascii_case("py"));
        let dst = aux_dir.join(if is_py {
            format!("{}.py", staged_stem)
        } else {
            staged_stem.to_string()
        });
        let tmp = aux_dir.join(format!(".tmp_{}_{}", staged_stem, attempt));

        match fs::copy(&cache_path, &tmp) {
            Ok(_) => {
                #[cfg(unix)]
                {
                    use std::os::unix::fs::PermissionsExt;
                    let mut perms = fs::metadata(&tmp)?.permissions();
                    perms.set_mode(if is_py { 0o644 } else { 0o755 });
                    fs::set_permissions(&tmp, perms)?;
                }
                fs::rename(&tmp, &dst)
                    .with_context(|| format!("finalize staged checker {}", dst.display()))?;
                return Ok(dst);
            }
            Err(err) if err.kind() == ErrorKind::NotFound && attempt + 1 < MAX_STAGE_ATTEMPTS => {
                let _ = fs::remove_file(&tmp);
                std::thread::yield_now();
                continue;
            }
            Err(err) => {
                let _ = fs::remove_file(&tmp);
                return Err(err).with_context(|| {
                    format!(
                        "copy compiled checker {} to {}",
                        cache_path.display(),
                        dst.display()
                    )
                });
            }
        }
    }

    bail!(
        "failed to stage checker '{}' after {} attempts due to cache eviction",
        checker_rel,
        MAX_STAGE_ATTEMPTS
    )
}

/// Runs a compiled custom checker (or `.py` checker) following testlib exit codes:
/// `0` = AC, `1`/`2` = WA, `7` = partial points (`points <ratio>`), `3`/timeout/crash/`XX` = IE.
pub fn run_custom_checker(
    checker_bin: &Path,
    input: &[u8],
    actual: &[u8],
    expected: &[u8],
    sandbox_mode: SandboxMode,
    isolate_box_id: u32,
) -> Result<CustomCheckResult> {
    run_custom_checker_with_args(
        checker_bin,
        input,
        actual,
        expected,
        &[],
        sandbox_mode,
        isolate_box_id,
    )
}

#[allow(clippy::too_many_arguments)]
pub fn run_custom_checker_with_args(
    checker_bin: &Path,
    input: &[u8],
    actual: &[u8],
    expected: &[u8],
    checker_args: &[String],
    sandbox_mode: SandboxMode,
    isolate_box_id: u32,
) -> Result<CustomCheckResult> {
    let is_py = checker_bin
        .extension()
        .and_then(|s| s.to_str())
        .is_some_and(|e| e.eq_ignore_ascii_case("py"));

    match resolve_sandbox_mode(sandbox_mode) {
        SandboxMode::Isolate => run_custom_checker_isolate(
            checker_bin,
            is_py,
            input,
            actual,
            expected,
            checker_args,
            isolate_box_id,
        ),
        SandboxMode::Direct | SandboxMode::Auto => {
            run_custom_checker_direct(checker_bin, is_py, input, actual, expected, checker_args)
        }
    }
}

fn run_custom_checker_isolate(
    checker_bin: &Path,
    is_py: bool,
    input: &[u8],
    actual: &[u8],
    expected: &[u8],
    checker_args: &[String],
    box_id: u32,
) -> Result<CustomCheckResult> {
    let box_flag = format!("--box-id={}", box_id);
    let _ = Command::new("isolate")
        .args([&box_flag, "--cg", "--cleanup"])
        .output();

    let init_out = Command::new("isolate")
        .args([&box_flag, "--cg", "--init"])
        .output()
        .context("isolate --init for custom checker")?;
    if !init_out.status.success() {
        return Ok(CustomCheckResult {
            internal_error: Some(format!(
                "checker isolate --init failed: {}",
                String::from_utf8_lossy(&init_out.stderr).trim()
            )),
            ..Default::default()
        });
    }
    let _box_guard = IsolateBoxGuard(box_id);

    let box_root = PathBuf::from(String::from_utf8_lossy(&init_out.stdout).trim());
    let box_dir = box_root.join("box");
    let meta_path = std::env::temp_dir().join(format!(
        "rust-judge-chkmeta-{}-{}.txt",
        std::process::id(),
        box_id
    ));
    let _ = fs::remove_file(&meta_path);
    let _meta_guard = TempFileGuard(meta_path.clone());

    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let data_dir = std::env::temp_dir().join(format!(
        "rust-judge-chkdata-{}-{}-{}",
        std::process::id(),
        box_id,
        nanos
    ));
    fs::create_dir_all(&data_dir).context("create checker data dir")?;
    let _data_guard = TempDirGuard(data_dir.clone());

    let local_chk = if is_py { "_checker.py" } else { "_checker" };
    let dst_chk = box_dir.join(local_chk);
    fs::copy(checker_bin, &dst_chk).context("stage checker into box")?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mut perms = fs::metadata(&dst_chk)?.permissions();
        perms.set_mode(if is_py { 0o444 } else { 0o555 });
        fs::set_permissions(&dst_chk, perms)?;
    }

    for (name, data) in [("in.txt", input), ("out.txt", actual), ("ans.txt", expected)] {
        let p = data_dir.join(name);
        fs::write(&p, data).with_context(|| format!("write checker {}", name))?;
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            let mut perms = fs::metadata(&p)?.permissions();
            perms.set_mode(0o444);
            fs::set_permissions(&p, perms)?;
        }
    }
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mut perms = fs::metadata(&data_dir)?.permissions();
        perms.set_mode(0o555);
        fs::set_permissions(&data_dir, perms)?;
    }

    let mut args = vec![
        box_flag.clone(),
        "--cg".to_string(),
        "--silent".to_string(),
        format!("--time={}", CHECKER_TIMEOUT.as_secs()),
        format!("--wall-time={}", CHECKER_TIMEOUT.as_secs() + 5),
        "--cg-mem=524288".to_string(),
        "--fsize=65536".to_string(),
        "--processes=1".to_string(),
        format!("--dir=/chkdata={}:noexec", data_dir.display()),
        format!("--meta={}", meta_path.display()),
        "--env=PATH=/usr/local/bin:/usr/bin:/bin".to_string(),
        "--run".to_string(),
        "--".to_string(),
    ];
    if is_py {
        args.push(find_in_path("python3").unwrap_or_else(|| "/usr/bin/python3".to_string()));
        args.push(local_chk.to_string());
    } else {
        args.push(format!("./{}", local_chk));
    }
    args.push("/chkdata/in.txt".to_string());
    args.push("/chkdata/out.txt".to_string());
    args.push("/chkdata/ans.txt".to_string());
    args.extend(checker_args.iter().cloned());

    let mut cmd = Command::new("isolate");
    cmd.args(&args);
    let (timed_out, _exit_code, _sig, msg) =
        run_checker_cmd(cmd, CHECKER_TIMEOUT + Duration::from_secs(5))?;
    let meta = fs::read_to_string(&meta_path).unwrap_or_default();
    let parsed = parse_isolate_meta(&meta, 524288);
    if timed_out || parsed.tle {
        return Ok(CustomCheckResult {
            internal_error: Some("custom checker timed out".to_string()),
            ..Default::default()
        });
    }
    if parsed.mle {
        return Ok(CustomCheckResult {
            internal_error: Some("custom checker exceeded memory limit".to_string()),
            ..Default::default()
        });
    }
    if let Some(err) = parsed.internal_error {
        return Ok(CustomCheckResult {
            internal_error: Some(format!("custom checker sandbox error: {}", err)),
            ..Default::default()
        });
    }
    if let Some(sig) = parsed.signal {
        return Ok(CustomCheckResult {
            internal_error: Some(format!("custom checker crashed with signal {}", sig)),
            ..Default::default()
        });
    }
    Ok(interpret_checker_exit(parsed.exit_code, &msg))
}

fn run_custom_checker_direct(
    checker_bin: &Path,
    is_py: bool,
    input: &[u8],
    actual: &[u8],
    expected: &[u8],
    checker_args: &[String],
) -> Result<CustomCheckResult> {
    static CHK_DIR_SEQ: AtomicU64 = AtomicU64::new(0);
    let seq = CHK_DIR_SEQ.fetch_add(1, Ordering::Relaxed);
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let dir = std::env::temp_dir().join(format!(
        "rust-judge-chkrun-{}-{}-{}",
        std::process::id(),
        nanos,
        seq
    ));
    fs::create_dir_all(&dir).context("create direct checker dir")?;
    let _dir_guard = TempDirGuard(dir.clone());

    fs::write(dir.join("in.txt"), input)?;
    fs::write(dir.join("out.txt"), actual)?;
    fs::write(dir.join("ans.txt"), expected)?;

    let mut cmd = if is_py {
        let mut c = Command::new("python3");
        c.arg(checker_bin);
        c
    } else {
        Command::new(checker_bin)
    };
    cmd.args(["in.txt", "out.txt", "ans.txt"])
        .args(checker_args)
        .current_dir(&dir);

    let (timed_out, exit_code, signal, msg) = run_checker_cmd(cmd, CHECKER_TIMEOUT)?;
    if timed_out {
        return Ok(CustomCheckResult {
            internal_error: Some("custom checker timed out".to_string()),
            ..Default::default()
        });
    }
    if let Some(sig) = signal {
        return Ok(CustomCheckResult {
            internal_error: Some(format!("custom checker crashed with signal {}", sig)),
            ..Default::default()
        });
    }
    Ok(interpret_checker_exit(exit_code, &msg))
}

fn run_checker_cmd(
    mut cmd: Command,
    timeout: Duration,
) -> Result<(bool, Option<i32>, Option<i32>, String)> {
    cmd.stdout(Stdio::piped()).stderr(Stdio::piped());
    let mut child = crate::sandbox::spawn_retry_busy(&mut cmd).context("spawn custom checker")?;
    let out_pipe = child.stdout.take();
    let err_pipe = child.stderr.take();

    let out_t = std::thread::spawn(move || out_pipe.map(read_limited).unwrap_or_default());
    let err_t = std::thread::spawn(move || err_pipe.map(read_limited).unwrap_or_default());

    let deadline = Instant::now() + timeout;
    let mut timed_out = false;
    let status = loop {
        if let Some(st) = child.try_wait()? {
            break st;
        }
        if Instant::now() >= deadline {
            timed_out = true;
            let _ = child.kill();
            break child.wait()?;
        }
        std::thread::sleep(Duration::from_millis(10));
    };

    let out_b = out_t.join().unwrap_or_default();
    let err_b = err_t.join().unwrap_or_default();
    let mut msg = String::new();
    msg.push_str(&String::from_utf8_lossy(&err_b));
    if msg.trim().is_empty() {
        msg.push_str(&String::from_utf8_lossy(&out_b));
    }
    #[cfg(unix)]
    let signal = {
        use std::os::unix::process::ExitStatusExt;
        status.signal()
    };
    #[cfg(not(unix))]
    let signal: Option<i32> = None;

    Ok((timed_out, status.code(), signal, msg.trim().to_string()))
}

fn read_limited<R: Read>(mut reader: R) -> Vec<u8> {
    let mut kept = Vec::new();
    let mut buf = [0u8; 4096];
    loop {
        match reader.read(&mut buf) {
            Ok(0) | Err(_) => break,
            Ok(n) => {
                if kept.len() < CHECKER_MAX_FEEDBACK {
                    let take = (CHECKER_MAX_FEEDBACK - kept.len()).min(n);
                    kept.extend_from_slice(&buf[..take]);
                }
            }
        }
    }
    kept
}

pub fn interpret_checker_exit(code: Option<i32>, msg: &str) -> CustomCheckResult {
    let feedback = msg.lines().next().unwrap_or("").trim().to_string();
    match code {
        Some(0) => CustomCheckResult {
            passed: true,
            feedback,
            ..Default::default()
        },
        Some(1) | Some(2) => CustomCheckResult {
            passed: false,
            feedback,
            ..Default::default()
        },
        Some(7) => {
            let ratio = parse_partial_points(msg).unwrap_or(0.0).clamp(0.0, 1.0);
            CustomCheckResult {
                passed: ratio >= 1.0 - 1e-9,
                partial_ratio: Some(ratio),
                feedback,
                internal_error: None,
            }
        }
        other => CustomCheckResult {
            internal_error: Some(if feedback.is_empty() {
                format!("custom checker failed with exit code {:?}", other)
            } else {
                format!("custom checker failed ({:?}): {}", other, feedback)
            }),
            ..Default::default()
        },
    }
}

fn parse_partial_points(msg: &str) -> Option<f64> {
    let mut tokens = msg.split_whitespace();
    while let Some(tok) = tokens.next() {
        if tok.eq_ignore_ascii_case("points") {
            if let Some(val) = tokens.next() {
                if let Ok(n) = val.parse::<f64>() {
                    if n.is_finite() {
                        return Some(n);
                    }
                }
            }
        }
    }
    msg.trim().parse::<f64>().ok().filter(|n| n.is_finite())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn test_checkers() {
        assert!(check_output("standard", b"1  2\n3\n", b"1 2 3").passed);
        assert!(!check_output("standard", b"1 2", b"1 3").passed);
        assert!(check_output("identical", b"abc\n", b"abc\n").passed);
        assert!(!check_output("identical", b"abc\n", b"abc\r\n").passed);
        assert!(check_output("linecount", b"a \nb\n\n", b"a\nb").passed);
        assert!(check_output("linecount", b"\na\n  \n", b"\na").passed);
        assert!(!check_output("linecount", b"a\nb\n", b"a\n").passed);
        assert!(check_output("floats", b"1.000000", b"1.0000004").passed);
        assert!(!check_output("floats", b"1.0", b"1.01").passed);
        assert!(!check_output("floats", b"1.0 2.0", b"1.0").passed);
        assert!(!check_output("floats", b"1.0", b"1.0 2.0").passed);
    }

    #[test]
    fn sha256_matches_standard_vector() {
        assert_eq!(
            sha256_hex(b"abc"),
            "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
        );
    }

    #[test]
    fn custom_python_checker_cache_and_exit_codes() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let dir = std::env::temp_dir().join(format!("rust-judge-chktest-{}", nanos));
        fs::create_dir_all(&dir).unwrap();
        fs::write(
            dir.join("chk.py"),
            "import sys\nout=open(sys.argv[2]).read().strip()\n\
             if out=='ok': sys.exit(0)\n\
             if out=='part': sys.stderr.write('points 0.5 half credit\\n'); sys.exit(7)\n\
             if out=='ie': sys.stderr.write('checker bug\\n'); sys.exit(3)\n\
             sys.stderr.write('wrong answer\\n'); sys.exit(1)\n",
        )
        .unwrap();

        let p1 = ensure_compiled_checker(&dir, "chk.py", SandboxMode::Direct, 1).unwrap();
        let p2 = ensure_compiled_checker(&dir, "chk.py", SandboxMode::Direct, 1).unwrap();
        assert_eq!(p1, p2, "identical checker source must hit SHA-256 cache");

        let ac = run_custom_checker(&p1, b"", b"ok", b"", SandboxMode::Direct, 1).unwrap();
        assert!(ac.passed && ac.internal_error.is_none());

        let wa = run_custom_checker(&p1, b"", b"no", b"", SandboxMode::Direct, 1).unwrap();
        assert!(!wa.passed && wa.internal_error.is_none());
        assert_eq!(wa.feedback, "wrong answer");

        let part = run_custom_checker(&p1, b"", b"part", b"", SandboxMode::Direct, 1).unwrap();
        assert!(!part.passed && part.partial_ratio == Some(0.5));

        let ie = run_custom_checker(&p1, b"", b"ie", b"", SandboxMode::Direct, 1).unwrap();
        assert!(ie.internal_error.is_some());

        let _ = fs::remove_dir_all(&dir);
    }

    #[test]
    fn cache_key_changes_on_header_flags_or_version() {
        let h1 = vec![("testlib.h".to_string(), b"// v1".to_vec())];
        let h2 = vec![("testlib.h".to_string(), b"// v2".to_vec())];

        let k_base = compute_checker_cache_key("cpp", b"int main(){}", "g++ 14.2.0", "g++ -O2", &h1);
        let k_hdr = compute_checker_cache_key("cpp", b"int main(){}", "g++ 14.2.0", "g++ -O2", &h2);
        let k_flags = compute_checker_cache_key("cpp", b"int main(){}", "g++ 14.2.0", "g++ -O3", &h1);
        let k_ver = compute_checker_cache_key("cpp", b"int main(){}", "g++ 13.3.0", "g++ -O2", &h1);

        assert_ne!(k_base, k_hdr, "header change must invalidate cache key");
        assert_ne!(k_base, k_flags, "compiler flags change must invalidate cache key");
        assert_ne!(k_base, k_ver, "compiler version change must invalidate cache key");
    }

    #[test]
    fn bounded_lru_cache_evicts_oldest_and_skips_tmp() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let dir = std::env::temp_dir().join(format!("rust-judge-lrutest-{}", nanos));
        fs::create_dir_all(dir.join(".build_123")).unwrap();
        let _guard = TempDirGuard(dir.clone());

        let a = dir.join("chk_a");
        let b = dir.join("chk_b");
        let c = dir.join("chk_c");
        let tmp = dir.join(".tmp_inprogress");
        let build_file = dir.join(".build_123").join("main.cpp");

        fs::write(&a, vec![b'a'; 100]).unwrap();
        std::thread::sleep(Duration::from_millis(20));
        fs::write(&b, vec![b'b'; 100]).unwrap();
        std::thread::sleep(Duration::from_millis(20));
        fs::write(&c, vec![b'c'; 100]).unwrap();
        fs::write(&tmp, vec![b't'; 100]).unwrap();
        fs::write(&build_file, vec![b'x'; 100]).unwrap();

        // Touch `a` so `b` becomes the least recently used entry.
        std::thread::sleep(Duration::from_millis(20));
        touch_mtime(&a);

        evict_lru_cache(&dir, 200, Some(&c));
        assert!(a.exists(), "recently touched entry must stay");
        assert!(!b.exists(), "oldest unused entry must be evicted");
        assert!(c.exists(), "just-published keep_path must stay");
        assert!(tmp.exists(), ".tmp files must be skipped");
        assert!(build_file.exists(), ".build dirs must be skipped");
    }

    #[test]
    fn real_cpp_custom_checker_cache_and_testlib_modes() {
        if find_in_path("g++").is_none() {
            eprintln!("skipping C++ custom checker test: g++ missing");
            return;
        }
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-cppchk-{}", nanos));
        let prob = root.join("prob");
        let cache = root.join("cache");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        let stub_testlib_v1 = r#"
#pragma once
#include <cmath>
#include <csignal>
#include <cstdlib>
#include <fstream>
#include <iostream>
#include <string>
#include <vector>

struct InStream {
    std::ifstream ifs;
    explicit InStream(const char* path) : ifs(path) {}
    bool readToken(std::string& s) { return static_cast<bool>(ifs >> s); }
};
inline void quitf(int code, const char* msg) {
    std::cerr << msg << "\n";
    std::exit(code);
}
inline void quitp(double ratio, const char* msg) {
    std::cerr << "points " << ratio << " " << msg << "\n";
    std::exit(7);
}
inline std::vector<std::string> readAll(const char* path) {
    InStream in(path);
    std::vector<std::string> v;
    std::string s;
    while (in.readToken(s)) v.push_back(s);
    return v;
}
"#;
        let chk_src = r#"
#include "testlib.h"
#include <cstring>
int main(int argc, char** argv) {
    if (argc < 4) quitf(3, "missing args");
    std::string mode = "wcmp";
    for (int i = 4; i + 1 < argc; ++i) {
        if (std::strcmp(argv[i], "--mode") == 0) mode = argv[i + 1];
    }
    if (mode == "fail") quitf(3, "internal fail");
    if (mode == "crash") std::raise(SIGSEGV);
    if (mode == "partial") quitp(0.75, "three quarters");

    auto out = readAll(argv[2]);
    auto ans = readAll(argv[3]);
    if (out.size() != ans.size()) quitf(1, "token count mismatch");

    if (mode == "ncmp") {
        for (size_t i = 0; i < ans.size(); ++i) {
            if (std::stoll(out[i]) != std::stoll(ans[i])) quitf(1, "int mismatch");
        }
        quitf(0, "ok ncmp");
    } else if (mode == "rcmp6") {
        for (size_t i = 0; i < ans.size(); ++i) {
            double e = std::stod(ans[i]), a = std::stod(out[i]);
            double diff = std::fabs(e - a);
            double rel = diff / std::max(1.0, std::fabs(e));
            if (diff > 1e-6 && rel > 1e-6) quitf(1, "float mismatch");
        }
        quitf(0, "ok rcmp6");
    } else {
        for (size_t i = 0; i < ans.size(); ++i) {
            if (out[i] != ans[i]) quitf(1, "word mismatch");
        }
        quitf(0, "ok wcmp");
    }
}
"#;
        fs::write(prob.join("testlib.h"), stub_testlib_v1).unwrap();
        fs::write(prob.join("chk.cpp"), chk_src).unwrap();

        let p1 = ensure_compiled_checker_with_config(
            &prob,
            "chk.cpp",
            SandboxMode::Direct,
            1,
            &cache,
            256 * 1024 * 1024,
        )
        .unwrap();
        let p2 = ensure_compiled_checker_with_config(
            &prob,
            "chk.cpp",
            SandboxMode::Direct,
            1,
            &cache,
            256 * 1024 * 1024,
        )
        .unwrap();
        assert_eq!(p1, p2, "identical C++ checker + testlib.h must hit cache");

        // ncmp
        let n_ac = run_custom_checker_with_args(
            &p1, b"", b"1  2\n3", b"1 2 3", &["--mode".into(), "ncmp".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(n_ac.passed && n_ac.internal_error.is_none());
        let n_wa = run_custom_checker_with_args(
            &p1, b"", b"1 9", b"1 2", &["--mode".into(), "ncmp".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(!n_wa.passed && n_wa.internal_error.is_none());

        // wcmp
        let w_ac = run_custom_checker_with_args(
            &p1, b"", b"foo\nbar", b"foo bar", &["--mode".into(), "wcmp".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(w_ac.passed && w_ac.internal_error.is_none());
        let w_wa = run_custom_checker_with_args(
            &p1, b"", b"foo baz", b"foo bar", &["--mode".into(), "wcmp".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(!w_wa.passed && w_wa.internal_error.is_none());

        // rcmp6
        let r_ac = run_custom_checker_with_args(
            &p1, b"", b"1.0000005", b"1.0", &["--mode".into(), "rcmp6".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(r_ac.passed && r_ac.internal_error.is_none());
        let r_wa = run_custom_checker_with_args(
            &p1, b"", b"1.001", b"1.0", &["--mode".into(), "rcmp6".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(!r_wa.passed && r_wa.internal_error.is_none());

        // partial exit 7
        let part = run_custom_checker_with_args(
            &p1, b"", b"", b"", &["--mode".into(), "partial".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(!part.passed && part.partial_ratio == Some(0.75) && part.internal_error.is_none());

        // exit 3 -> IE
        let fail = run_custom_checker_with_args(
            &p1, b"", b"", b"", &["--mode".into(), "fail".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(fail.internal_error.is_some());

        // SIGSEGV crash -> IE
        let crash = run_custom_checker_with_args(
            &p1, b"", b"", b"", &["--mode".into(), "crash".into()], SandboxMode::Direct, 1,
        ).unwrap();
        assert!(crash.internal_error.is_some());

        // Header modification must invalidate cache key and produce a different binary path.
        fs::write(prob.join("testlib.h"), format!("{stub_testlib_v1}// changed\n")).unwrap();
        let p3 = ensure_compiled_checker_with_config(
            &prob,
            "chk.cpp",
            SandboxMode::Direct,
            1,
            &cache,
            256 * 1024 * 1024,
        )
        .unwrap();
        assert_ne!(p1, p3, "modified testlib.h must miss old cache entry");
    }

    #[test]
    #[ignore]
    fn isolate_custom_checker_smoke() {
        if !crate::sandbox::is_isolate_available() {
            eprintln!("skipping isolate checker smoke: isolate missing");
            return;
        }
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-isochk-{}", nanos));
        let prob = root.join("prob");
        let cache = root.join("cache");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(
            prob.join("chk.py"),
            "import sys\nout=open(sys.argv[2]).read().strip()\nans=open(sys.argv[3]).read().strip()\n\
             sys.exit(0 if out == ans else 1)\n",
        )
        .unwrap();
        let bin = ensure_compiled_checker_with_config(
            &prob,
            "chk.py",
            SandboxMode::Isolate,
            10,
            &cache,
            256 * 1024 * 1024,
        )
        .unwrap();
        let ac = run_custom_checker_with_args(&bin, b"", b"42", b"42", &[], SandboxMode::Isolate, 10).unwrap();
        assert!(ac.passed && ac.internal_error.is_none());
        let wa = run_custom_checker_with_args(&bin, b"", b"41", b"42", &[], SandboxMode::Isolate, 10).unwrap();
        assert!(!wa.passed && wa.internal_error.is_none());
    }

    #[test]
    fn concurrent_checker_cache_compiles_once_safely() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-conc-chk-{}", nanos));
        let prob = root.join("prob");
        let cache = root.join("cache");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(
            prob.join("chk.cpp"),
            "#include <iostream>\nint main(){return 0;}\n",
        )
        .unwrap();

        let limits = Arc::new(SharedLimits::new(1, 4, None));
        let mut handles = Vec::new();
        for i in 0..4 {
            let prob = prob.clone();
            let cache = cache.clone();
            let limits = Arc::clone(&limits);
            handles.push(std::thread::spawn(move || {
                ensure_compiled_checker_with_config_and_limits(
                    &prob,
                    "chk.cpp",
                    SandboxMode::Direct,
                    (i * 2 + 1) as u32,
                    &cache,
                    64 * 1024 * 1024,
                    Some(&limits),
                )
                .unwrap()
            }));
        }

        let paths: Vec<PathBuf> = handles.into_iter().map(|h| h.join().unwrap()).collect();
        for p in &paths[1..] {
            assert_eq!(p, &paths[0]);
        }
        assert!(paths[0].is_file());
    }

    #[test]
    fn eviction_before_copy_retries_and_succeeds() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-evict-retry-{}", nanos));
        let prob = root.join("prob");
        let cache = root.join("cache");
        let work_py = root.join("work_py");
        fs::create_dir_all(&prob).unwrap();
        fs::create_dir_all(&work_py).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(
            prob.join("chk.py"),
            "import sys\nout=open(sys.argv[2]).read().strip()\nans=open(sys.argv[3]).read().strip()\n\
             sys.exit(0 if out == ans else 1)\n",
        )
        .unwrap();

        let mut py_attempts = 0usize;
        let staged_py = stage_compiled_checker_with_hook(
            &prob,
            "chk.py",
            &work_py,
            "checker",
            SandboxMode::Direct,
            1,
            Some(&cache),
            Some(64 * 1024 * 1024),
            Some(1),
            None,
            |attempt, cache_path| {
                py_attempts += 1;
                if attempt == 0 {
                    fs::remove_file(cache_path).unwrap();
                }
            },
        )
        .unwrap();
        assert_eq!(py_attempts, 2, "must retry once after NotFound eviction");
        assert_eq!(staged_py, work_py.join(".aux").join("checker.py"));
        assert!(staged_py.is_file());

        let res = run_custom_checker_with_args(
            &staged_py,
            b"",
            b"42\n",
            b"42\n",
            &[],
            SandboxMode::Direct,
            1,
        )
        .unwrap();
        assert!(res.passed && res.internal_error.is_none());

        if find_in_path("g++").is_some() {
            let work_cpp = root.join("work_cpp");
            fs::create_dir_all(&work_cpp).unwrap();
            fs::write(
                prob.join("chk.cpp"),
                "#include <fstream>\n#include <string>\nint main(int c,char** v){\n\
                 if(c<4)return 3;\nstd::ifstream o(v[2]),a(v[3]);\n\
                 std::string os,as; o>>os; a>>as;\nreturn os==as?0:1;\n}\n",
            )
            .unwrap();

            let mut cpp_attempts = 0usize;
            let staged_cpp = stage_compiled_checker_with_hook(
                &prob,
                "chk.cpp",
                &work_cpp,
                "checker",
                SandboxMode::Direct,
                1,
                Some(&cache),
                Some(64 * 1024 * 1024),
                Some(1),
                None,
                |attempt, cache_path| {
                    cpp_attempts += 1;
                    if attempt == 0 {
                        fs::remove_file(cache_path).unwrap();
                    }
                },
            )
            .unwrap();
            assert_eq!(cpp_attempts, 2, "native checker must retry once after eviction");
            assert_eq!(staged_cpp, work_cpp.join(".aux").join("checker"));
            assert!(staged_cpp.is_file());

            let res_cpp = run_custom_checker_with_args(
                &staged_cpp,
                b"",
                b"42\n",
                b"42\n",
                &[],
                SandboxMode::Direct,
                1,
            )
            .unwrap();
            assert!(res_cpp.passed && res_cpp.internal_error.is_none());
        }
    }
}
