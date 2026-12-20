use anyhow::{Context, Result};
use std::collections::BTreeSet;
use std::fs;
use std::path::{Path, PathBuf};
use std::time::UNIX_EPOCH;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum SandboxMode {
    Auto,
    Isolate,
    Direct,
}

impl SandboxMode {
    pub fn parse(raw: &str) -> Self {
        match raw.trim().to_ascii_lowercase().as_str() {
            "isolate" => Self::Isolate,
            "direct" => Self::Direct,
            "auto" => Self::Auto,
            _ => Self::Isolate,
        }
    }
}

#[derive(Debug, Clone)]
pub struct JudgeConfig {
    pub id: String,
    pub key: String,
    pub bridge_host: String,
    pub bridge_port: u16,
    pub problem_roots: Vec<PathBuf>,
    pub sandbox: SandboxMode,
    pub isolate_box_id: u32,
    pub aux_box_id: u32,
    pub workers: usize,
    pub box_id_base: u32,
    pub max_boxes: u32,
    pub max_concurrent_compiles: usize,
    pub max_concurrent_runs: usize,
    pub worker_ids: Vec<String>,
    pub worker_keys: Vec<String>,
    pub cpu_pinning: bool,
    pub worker_cpus: Vec<usize>,
    pub compile_cpus: Vec<usize>,
    pub pinned_cpu: Option<usize>,
    pub shutdown_timeout_sec: u64,
    pub checker_cache_dir: Option<PathBuf>,
    pub checker_cache_max_bytes: Option<u64>,
    pub checker_cache_max_entries: Option<usize>,
}

impl Default for JudgeConfig {
    fn default() -> Self {
        Self {
            id: "main".to_string(),
            key: String::new(),
            bridge_host: "localhost".to_string(),
            bridge_port: 1506,
            problem_roots: vec![PathBuf::from("/problems")],
            sandbox: SandboxMode::Isolate,
            isolate_box_id: 0,
            aux_box_id: 1,
            workers: 1,
            box_id_base: 0,
            max_boxes: 1000,
            max_concurrent_compiles: 0,
            max_concurrent_runs: 0,
            worker_ids: Vec::new(),
            worker_keys: Vec::new(),
            cpu_pinning: false,
            worker_cpus: Vec::new(),
            compile_cpus: Vec::new(),
            pinned_cpu: None,
            shutdown_timeout_sec: 30,
            checker_cache_dir: None,
            checker_cache_max_bytes: None,
            checker_cache_max_entries: None,
        }
    }
}

impl JudgeConfig {
    pub fn effective_max_compiles(&self) -> usize {
        if self.max_concurrent_compiles > 0 {
            self.max_concurrent_compiles
        } else {
            (self.workers / 2).max(1)
        }
    }

    pub fn effective_max_runs(&self) -> usize {
        if self.max_concurrent_runs > 0 {
            self.max_concurrent_runs
        } else {
            self.workers.max(1)
        }
    }

    pub fn for_worker_slot(&self, slot: &crate::pool::WorkerSlot) -> JudgeConfig {
        let mut cloned = self.clone();
        cloned.id = slot.id.clone();
        cloned.key = slot.key.clone();
        cloned.isolate_box_id = slot.submission_box;
        cloned.aux_box_id = slot.aux_box;
        cloned.pinned_cpu = slot.pinned_cpu;
        cloned
    }
}

pub fn load_config(args: &[String]) -> Result<JudgeConfig> {
    let mut cfg = JudgeConfig::default();
    let mut config_path: Option<PathBuf> = None;
    let mut cli_host: Option<String> = None;
    let mut cli_port: Option<u16> = None;
    let mut cli_sandbox: Option<SandboxMode> = None;
    let mut cli_workers: Option<usize> = None;
    let mut cli_box_id_base: Option<u32> = None;

    let mut i = 0;
    while i < args.len() {
        match args[i].as_str() {
            "-c" | "--config" if i + 1 < args.len() => {
                config_path = Some(PathBuf::from(&args[i + 1]));
                i += 2;
            }
            "-p" | "--port" if i + 1 < args.len() => {
                if let Ok(p) = args[i + 1].parse::<u16>() {
                    cli_port = Some(p);
                }
                i += 2;
            }
            "--host" if i + 1 < args.len() => {
                cli_host = Some(args[i + 1].clone());
                i += 2;
            }
            "--sandbox" if i + 1 < args.len() => {
                cli_sandbox = Some(SandboxMode::parse(&args[i + 1]));
                i += 2;
            }
            "--workers" if i + 1 < args.len() => {
                if let Ok(w) = args[i + 1].parse::<usize>() {
                    cli_workers = Some(w);
                }
                i += 2;
            }
            "--box-id-base" if i + 1 < args.len() => {
                if let Ok(b) = args[i + 1].parse::<u32>() {
                    cli_box_id_base = Some(b);
                }
                i += 2;
            }
            other if !other.starts_with('-') && cli_host.is_none() => {
                // Compatibility with DMOJ CLI style: `run -p 1506 -c /problems/judge.yml <host>`
                if other != "run" {
                    cli_host = Some(other.to_string());
                }
                i += 1;
            }
            _ => {
                i += 1;
            }
        }
    }

    if let Some(path) = config_path {
        let content = fs::read_to_string(&path)
            .with_context(|| format!("read config {}", path.display()))?;
        apply_judge_yml(&mut cfg, &content);
    }

    if let Ok(v) = std::env::var("JUDGE_ID") {
        if !v.trim().is_empty() {
            cfg.id = v.trim().to_string();
        }
    }
    if let Ok(v) = std::env::var("JUDGE_KEY") {
        if !v.trim().is_empty() {
            cfg.key = v.trim().to_string();
        }
    }
    if let Ok(v) = std::env::var("BRIDGE_HOST") {
        if !v.trim().is_empty() {
            cfg.bridge_host = v.trim().to_string();
        }
    }
    if let Ok(v) = std::env::var("BRIDGE_PORT") {
        if let Ok(p) = v.trim().parse::<u16>() {
            cfg.bridge_port = p;
        }
    }
    if let Ok(v) = std::env::var("PROBLEM_ROOT") {
        let roots: Vec<PathBuf> = v
            .split(':')
            .filter(|s| !s.trim().is_empty())
            .map(PathBuf::from)
            .collect();
        if !roots.is_empty() {
            cfg.problem_roots = roots;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_SANDBOX") {
        cfg.sandbox = SandboxMode::parse(&v);
    }
    if let Ok(v) = std::env::var("ISOLATE_BOX_ID") {
        if let Ok(id) = v.trim().parse::<u32>() {
            cfg.isolate_box_id = id;
            cfg.box_id_base = id;
            cfg.aux_box_id = id.saturating_add(1);
        }
    }
    if let Ok(v) = std::env::var("JUDGE_BOX_ID_BASE") {
        if let Ok(id) = v.trim().parse::<u32>() {
            cfg.box_id_base = id;
            cfg.isolate_box_id = id;
            cfg.aux_box_id = id.saturating_add(1);
        }
    }
    if let Ok(v) = std::env::var("JUDGE_WORKERS") {
        if let Ok(w) = v.trim().parse::<usize>() {
            cfg.workers = w;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_MAX_BOXES") {
        if let Ok(m) = v.trim().parse::<u32>() {
            cfg.max_boxes = m;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_MAX_CONCURRENT_COMPILES") {
        if let Ok(m) = v.trim().parse::<usize>() {
            cfg.max_concurrent_compiles = m;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_MAX_CONCURRENT_RUNS") {
        if let Ok(m) = v.trim().parse::<usize>() {
            cfg.max_concurrent_runs = m;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_WORKER_IDS") {
        let ids: Vec<String> = v
            .split(',')
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .collect();
        if !ids.is_empty() {
            cfg.worker_ids = ids;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_WORKER_KEYS") {
        let keys: Vec<String> = v
            .split(',')
            .map(|s| s.trim().to_string())
            .filter(|s| !s.is_empty())
            .collect();
        if !keys.is_empty() {
            cfg.worker_keys = keys;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_CPU_PINNING") {
        cfg.cpu_pinning = parse_bool(&v);
    }
    if let Ok(v) = std::env::var("JUDGE_WORKER_CPUS") {
        let cpus = parse_cpu_list(&v);
        if !cpus.is_empty() {
            cfg.worker_cpus = cpus;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_COMPILE_CPUS") {
        let cpus = parse_cpu_list(&v);
        if !cpus.is_empty() {
            cfg.compile_cpus = cpus;
        }
    }
    if let Ok(v) = std::env::var("JUDGE_SHUTDOWN_TIMEOUT") {
        if let Ok(s) = v.trim().parse::<u64>() {
            cfg.shutdown_timeout_sec = s;
        }
    }
    apply_checker_cache_env(
        &mut cfg,
        std::env::var("RUST_JUDGE_CHECKER_CACHE_DIR").ok().as_deref(),
        std::env::var("RUST_JUDGE_CHECKER_CACHE_MAX_BYTES").ok().as_deref(),
        std::env::var("RUST_JUDGE_CHECKER_CACHE_MAX_ENTRIES").ok().as_deref(),
    );

    if let Some(h) = cli_host {
        cfg.bridge_host = h;
    }
    if let Some(p) = cli_port {
        cfg.bridge_port = p;
    }
    if let Some(s) = cli_sandbox {
        cfg.sandbox = s;
    }
    if let Some(w) = cli_workers {
        cfg.workers = w;
    }
    if let Some(b) = cli_box_id_base {
        cfg.box_id_base = b;
        cfg.isolate_box_id = b;
        cfg.aux_box_id = b.saturating_add(1);
    }

    Ok(cfg)
}

fn apply_judge_yml(cfg: &mut JudgeConfig, yaml: &str) {
    let mut section = "";
    let mut roots: Vec<PathBuf> = Vec::new();

    for raw_line in yaml.lines() {
        let line = strip_comment(raw_line).trim_end();
        let trimmed = line.trim();
        if trimmed.is_empty() {
            continue;
        }

        if let Some(item) = trimmed.strip_prefix('-') {
            if section == "roots" {
                let mut val = unquote(item.trim());
                if let Some(stripped) = val.strip_suffix("/*") {
                    val = stripped.to_string();
                } else if let Some(stripped) = val.strip_suffix('*') {
                    val = stripped.trim_end_matches('/').to_string();
                }
                if !val.is_empty() {
                    roots.push(PathBuf::from(val));
                }
            }
            continue;
        }

        let Some((k, v)) = trimmed.split_once(':') else {
            continue;
        };
        let key = k.trim();
        let val = unquote(v.trim());
        match key {
            "id" if !val.is_empty() => cfg.id = val,
            "key" => cfg.key = val,
            "bridge_host" if !val.is_empty() => cfg.bridge_host = val,
            "bridge_port" => {
                if let Ok(p) = val.parse::<u16>() {
                    cfg.bridge_port = p;
                }
            }
            "sandbox" => cfg.sandbox = SandboxMode::parse(&val),
            "isolate_box_id" => {
                if let Ok(b) = val.parse::<u32>() {
                    cfg.isolate_box_id = b;
                    cfg.box_id_base = b;
                    cfg.aux_box_id = b.saturating_add(1);
                }
            }
            "box_id_base" => {
                if let Ok(b) = val.parse::<u32>() {
                    cfg.box_id_base = b;
                    cfg.isolate_box_id = b;
                    cfg.aux_box_id = b.saturating_add(1);
                }
            }
            "workers" => {
                if let Ok(w) = val.parse::<usize>() {
                    cfg.workers = w;
                }
            }
            "max_boxes" => {
                if let Ok(m) = val.parse::<u32>() {
                    cfg.max_boxes = m;
                }
            }
            "max_concurrent_compiles" => {
                if let Ok(m) = val.parse::<usize>() {
                    cfg.max_concurrent_compiles = m;
                }
            }
            "max_concurrent_runs" => {
                if let Ok(m) = val.parse::<usize>() {
                    cfg.max_concurrent_runs = m;
                }
            }
            "shutdown_timeout_sec" => {
                if let Ok(s) = val.parse::<u64>() {
                    cfg.shutdown_timeout_sec = s;
                }
            }
            "problem_storage_root" | "problem_storage_globs" => {
                section = "roots";
                if !val.is_empty() {
                    roots.push(PathBuf::from(val.trim_end_matches("/*")));
                }
            }
            _ => {
                section = "";
            }
        }
    }

    if !roots.is_empty() {
        cfg.problem_roots = roots;
    }
}

/// Scans configured problem roots for subdirectories containing `init.yml`.
pub fn scan_problems(roots: &[PathBuf]) -> Vec<(String, f64)> {
    let mut seen = BTreeSet::new();
    let mut out = Vec::new();

    for root in roots {
        let Ok(entries) = fs::read_dir(root) else {
            continue;
        };
        for entry in entries.flatten() {
            let path = entry.path();
            if !path.is_dir() {
                continue;
            }
            let init_path = path.join("init.yml");
            let Ok(meta) = fs::metadata(&init_path) else {
                continue;
            };
            let Some(code) = path.file_name().and_then(|s| s.to_str()) else {
                continue;
            };
            if !seen.insert(code.to_string()) {
                continue;
            }
            let mtime = meta
                .modified()
                .ok()
                .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
                .map(|d| d.as_secs_f64())
                .unwrap_or(0.0);
            out.push((code.to_string(), mtime));
        }
    }

    out.sort_by(|a, b| a.0.cmp(&b.0));
    out
}

pub fn find_problem_dir(roots: &[PathBuf], problem_code: &str) -> Option<PathBuf> {
    if problem_code.is_empty()
        || problem_code.contains("..")
        || problem_code.contains('/')
        || problem_code.contains('\\')
    {
        return None;
    }
    for root in roots {
        let candidate = root.join(problem_code);
        if candidate.join("init.yml").is_file() {
            return Some(candidate);
        }
    }
    None
}

pub fn read_system_load_avg() -> f64 {
    let Ok(raw) = fs::read_to_string("/proc/loadavg") else {
        return 0.0;
    };
    raw.split_whitespace()
        .next()
        .and_then(|s| s.parse::<f64>().ok())
        .unwrap_or(0.0)
}

pub(crate) fn strip_comment(line: &str) -> &str {
    let mut in_single = false;
    let mut in_double = false;
    for (idx, ch) in line.char_indices() {
        match ch {
            '\'' if !in_double => in_single = !in_single,
            '"' if !in_single => in_double = !in_double,
            '#' if !in_single && !in_double => {
                let prev_space = idx == 0 || line[..idx].ends_with(char::is_whitespace);
                if prev_space {
                    return &line[..idx];
                }
            }
            _ => {}
        }
    }
    line
}

pub(crate) fn unquote(s: &str) -> String {
    let s = s.trim();
    if s.len() >= 2
        && ((s.starts_with('"') && s.ends_with('"')) || (s.starts_with('\'') && s.ends_with('\'')))
    {
        return s[1..s.len() - 1].to_string();
    }
    s.to_string()
}

fn parse_bool(raw: &str) -> bool {
    matches!(
        raw.trim().to_ascii_lowercase().as_str(),
        "1" | "true" | "yes" | "on"
    )
}

fn parse_cpu_list(raw: &str) -> Vec<usize> {
    raw.split(',')
        .filter_map(|s| s.trim().parse::<usize>().ok())
        .collect()
}

fn apply_checker_cache_env(
    cfg: &mut JudgeConfig,
    cache_dir: Option<&str>,
    max_bytes: Option<&str>,
    max_entries: Option<&str>,
) {
    if let Some(v) = cache_dir {
        let trimmed = v.trim();
        if !trimmed.is_empty() {
            cfg.checker_cache_dir = Some(PathBuf::from(trimmed));
        }
    }
    if let Some(v) = max_bytes {
        if let Ok(n) = v.trim().parse::<u64>() {
            if n > 0 {
                cfg.checker_cache_max_bytes = Some(n);
            }
        }
    }
    if let Some(v) = max_entries {
        if let Ok(n) = v.trim().parse::<usize>() {
            if n > 0 {
                cfg.checker_cache_max_entries = Some(n);
            }
        }
    }
}

pub fn problem_exists(roots: &[PathBuf], code: &str) -> bool {
    find_problem_dir(roots, code)
        .map(|p| Path::new(&p).join("init.yml").is_file())
        .unwrap_or(false)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_judge_yml_with_globs() {
        let mut cfg = JudgeConfig::default();
        apply_judge_yml(
            &mut cfg,
            "id: rust-1\nkey: secret\nproblem_storage_globs:\n  - /problems/*\nbridge_host: api\nbridge_port: 1506\n",
        );
        assert_eq!(cfg.id, "rust-1");
        assert_eq!(cfg.key, "secret");
        assert_eq!(cfg.bridge_host, "api");
        assert_eq!(cfg.bridge_port, 1506);
        assert_eq!(cfg.problem_roots, vec![PathBuf::from("/problems")]);
    }

    #[test]
    fn isolate_is_fail_closed_default() {
        assert_eq!(JudgeConfig::default().sandbox, SandboxMode::Isolate);
        assert_eq!(SandboxMode::parse(""), SandboxMode::Isolate);
        assert_eq!(SandboxMode::parse("invalid"), SandboxMode::Isolate);
        assert_eq!(SandboxMode::parse("auto"), SandboxMode::Auto);
        assert_eq!(SandboxMode::parse("direct"), SandboxMode::Direct);
    }

    #[test]
    fn worker_slot_preserves_checker_cache_overrides() {
        let mut cfg = JudgeConfig::default();
        assert!(cfg.checker_cache_dir.is_none());
        assert!(cfg.checker_cache_max_bytes.is_none());
        assert!(cfg.checker_cache_max_entries.is_none());

        cfg.checker_cache_dir = Some(PathBuf::from("/tmp/chk-cache"));
        cfg.checker_cache_max_bytes = Some(1024 * 1024);
        cfg.checker_cache_max_entries = Some(4);
        let slot = crate::pool::WorkerSlot {
            index: 0,
            id: "w1".into(),
            key: "k1".into(),
            submission_box: 2,
            aux_box: 3,
            pinned_cpu: None,
        };
        let wcfg = cfg.for_worker_slot(&slot);
        assert_eq!(wcfg.checker_cache_dir, Some(PathBuf::from("/tmp/chk-cache")));
        assert_eq!(wcfg.checker_cache_max_bytes, Some(1024 * 1024));
        assert_eq!(wcfg.checker_cache_max_entries, Some(4));
    }

    #[test]
    fn checker_cache_env_ignores_zero_and_empty_and_parses_valid() {
        let mut cfg = JudgeConfig::default();
        apply_checker_cache_env(&mut cfg, Some("   "), Some("0"), Some("notanint"));
        assert!(cfg.checker_cache_dir.is_none());
        assert!(cfg.checker_cache_max_bytes.is_none());
        assert!(cfg.checker_cache_max_entries.is_none());

        apply_checker_cache_env(&mut cfg, Some(" /var/cache/chk "), Some("4096"), Some("3"));
        assert_eq!(cfg.checker_cache_dir, Some(PathBuf::from("/var/cache/chk")));
        assert_eq!(cfg.checker_cache_max_bytes, Some(4096));
        assert_eq!(cfg.checker_cache_max_entries, Some(3));
    }
}
