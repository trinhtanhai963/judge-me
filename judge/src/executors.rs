use crate::config::SandboxMode;
use crate::pool::pin_command_cpus;
use crate::sandbox::{find_in_path, resolve_sandbox_mode, IsolateBoxGuard};
use anyhow::{bail, Context, Result};
use serde_json::{json, Value};
use std::collections::{BTreeMap, HashMap};
use std::fs;
use std::io::Read;
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::{Mutex, OnceLock};
use std::time::{Duration, Instant};

#[derive(Debug, Clone)]
pub struct ExecutorSpec {
    pub key: &'static str,
    pub runtime_name: &'static str,
    pub probe_bin: &'static str,
    pub probe_args: &'static [&'static str],
    pub source_file: &'static str,
    pub compile_cmd: Option<CompileTemplate>,
    pub run_cmd: RunTemplate,
    pub allow_multi_proc: bool,
}

#[derive(Debug, Clone, Copy)]
pub enum CompileTemplate {
    Gcc,
    Gpp17,
    Gpp20,
    Py3Check,
    PyPy3Check,
    Javac,
    GoBuild,
    Rustc,
    Fpc,
    NodeCheck,
    Mcs,
    Kotlinc,
}

#[derive(Debug, Clone, Copy)]
pub enum RunTemplate {
    NativeBinary,
    Python3,
    PyPy3,
    JavaMain,
    Node,
    Mono,
    KotlinJar,
    OutputOnly,
}

const MAX_COMPILE_LOG: usize = 16 * 1024;
const COMPILE_TIMEOUT: Duration = Duration::from_secs(30);

pub const ALL_EXECUTORS: &[ExecutorSpec] = &[
    ExecutorSpec {
        key: "C",
        runtime_name: "gcc",
        probe_bin: "gcc",
        probe_args: &["--version"],
        source_file: "main.c",
        compile_cmd: Some(CompileTemplate::Gcc),
        run_cmd: RunTemplate::NativeBinary,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "CPP17",
        runtime_name: "g++",
        probe_bin: "g++",
        probe_args: &["--version"],
        source_file: "main.cpp",
        compile_cmd: Some(CompileTemplate::Gpp17),
        run_cmd: RunTemplate::NativeBinary,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "CPP20",
        runtime_name: "g++",
        probe_bin: "g++",
        probe_args: &["--version"],
        source_file: "main.cpp",
        compile_cmd: Some(CompileTemplate::Gpp20),
        run_cmd: RunTemplate::NativeBinary,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "PY3",
        runtime_name: "python3",
        probe_bin: "python3",
        probe_args: &["--version"],
        source_file: "main.py",
        compile_cmd: Some(CompileTemplate::Py3Check),
        run_cmd: RunTemplate::Python3,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "JAVA",
        runtime_name: "java",
        probe_bin: "javac",
        probe_args: &["-version"],
        source_file: "Main.java",
        compile_cmd: Some(CompileTemplate::Javac),
        run_cmd: RunTemplate::JavaMain,
        allow_multi_proc: true,
    },
    ExecutorSpec {
        key: "GO",
        runtime_name: "go",
        probe_bin: "go",
        probe_args: &["version"],
        source_file: "main.go",
        compile_cmd: Some(CompileTemplate::GoBuild),
        run_cmd: RunTemplate::NativeBinary,
        allow_multi_proc: true,
    },
    ExecutorSpec {
        key: "RUST",
        runtime_name: "rustc",
        probe_bin: "rustc",
        probe_args: &["--version"],
        source_file: "main.rs",
        compile_cmd: Some(CompileTemplate::Rustc),
        run_cmd: RunTemplate::NativeBinary,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "PAS",
        runtime_name: "fpc",
        probe_bin: "fpc",
        probe_args: &["-iV"],
        source_file: "main.pas",
        compile_cmd: Some(CompileTemplate::Fpc),
        run_cmd: RunTemplate::NativeBinary,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "PYPY3",
        runtime_name: "pypy3",
        probe_bin: "pypy3",
        probe_args: &["--version"],
        source_file: "main.py",
        compile_cmd: Some(CompileTemplate::PyPy3Check),
        run_cmd: RunTemplate::PyPy3,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "NODE",
        runtime_name: "node",
        probe_bin: "node",
        probe_args: &["--version"],
        source_file: "main.js",
        compile_cmd: Some(CompileTemplate::NodeCheck),
        run_cmd: RunTemplate::Node,
        allow_multi_proc: true,
    },
    ExecutorSpec {
        key: "CS",
        runtime_name: "mono",
        probe_bin: "mcs",
        probe_args: &["--version"],
        source_file: "Main.cs",
        compile_cmd: Some(CompileTemplate::Mcs),
        run_cmd: RunTemplate::Mono,
        allow_multi_proc: true,
    },
    ExecutorSpec {
        key: "KT",
        runtime_name: "kotlinc",
        probe_bin: "kotlinc",
        probe_args: &["-version"],
        source_file: "Main.kt",
        compile_cmd: Some(CompileTemplate::Kotlinc),
        run_cmd: RunTemplate::KotlinJar,
        allow_multi_proc: true,
    },
    ExecutorSpec {
        key: "TEXT",
        runtime_name: "text",
        probe_bin: "true",
        probe_args: &[],
        source_file: "output.txt",
        compile_cmd: None,
        run_cmd: RunTemplate::OutputOnly,
        allow_multi_proc: false,
    },
    ExecutorSpec {
        key: "OUTPUT",
        runtime_name: "output",
        probe_bin: "true",
        probe_args: &[],
        source_file: "output.txt",
        compile_cmd: None,
        run_cmd: RunTemplate::OutputOnly,
        allow_multi_proc: false,
    },
];

pub fn find_executor(lang_key: &str) -> Option<&'static ExecutorSpec> {
    ALL_EXECUTORS
        .iter()
        .find(|e| e.key.eq_ignore_ascii_case(lang_key))
}

/// Probes installed compilers and builds the DMOJ `executors` handshake map.
pub fn detect_executors() -> BTreeMap<String, Vec<Value>> {
    let mut map = BTreeMap::new();
    for spec in ALL_EXECUTORS {
        if spec.key == "TEXT" || spec.key == "OUTPUT" {
            map.insert(spec.key.to_string(), vec![json!([spec.runtime_name, [1, 0]])]);
            continue;
        }
        if let Some(raw_ver) = probe_version_cached(spec.probe_bin, spec.probe_args) {
            if (spec.key == "JAVA" || spec.key == "KT")
                && probe_version_cached("java", &["-version"]).is_none()
            {
                continue;
            }
            if spec.key == "CS" && probe_version_cached("mono", &["--version"]).is_none() {
                continue;
            }
            let ver = parse_semver_digits(&raw_ver);
            map.insert(
                spec.key.to_string(),
                vec![json!([spec.runtime_name, ver])],
            );
        }
    }
    map
}

/// Returns the exact compile command flags per language for handshake diagnostics.
pub fn executor_flags_map() -> BTreeMap<String, String> {
    let mut map = BTreeMap::new();
    for spec in ALL_EXECUTORS {
        if let Some((bin, args)) = compile_command_for(spec, &[]) {
            map.insert(spec.key.to_string(), format!("{} {}", bin, args.join(" ")));
        } else {
            map.insert(spec.key.to_string(), "none".to_string());
        }
    }
    map
}

/// Probes a compiler's version string once and caches the result in memory.
pub fn probe_version_cached(bin: &str, args: &[&str]) -> Option<String> {
    static CACHE: OnceLock<Mutex<HashMap<String, Option<String>>>> = OnceLock::new();
    let cache = CACHE.get_or_init(|| Mutex::new(HashMap::new()));
    let key = format!("{} {}", bin, args.join(" "));
    if let Ok(guard) = cache.lock() {
        if let Some(cached) = guard.get(&key) {
            return cached.clone();
        }
    }
    let probed = probe_version_raw(bin, args);
    if let Ok(mut guard) = cache.lock() {
        guard.insert(key, probed.clone());
    }
    probed
}

fn probe_version_raw(bin: &str, args: &[&str]) -> Option<String> {
    let out = Command::new(bin).args(args).output().ok()?;
    if !out.status.success() {
        return None;
    }
    let text = format!(
        "{}\n{}",
        String::from_utf8_lossy(&out.stdout),
        String::from_utf8_lossy(&out.stderr)
    );
    let line = text
        .lines()
        .map(str::trim)
        .find(|l| !l.is_empty())
        .unwrap_or("")
        .to_string();
    Some(line)
}

fn parse_semver_digits(text: &str) -> Vec<u32> {
    for token in text.split(|c: char| !c.is_ascii_digit() && c != '.') {
        let trimmed = token.trim_matches('.');
        if !trimmed.contains('.') {
            continue;
        }
        let nums: Vec<u32> = trimmed
            .split('.')
            .take(3)
            .filter_map(|p| p.parse::<u32>().ok())
            .collect();
        if !nums.is_empty() {
            return nums;
        }
    }
    vec![1, 0]
}

#[derive(Debug)]
pub enum CompileResult {
    Ok { warning: String },
    Error { log: String },
}

/// Returns the canonical compiler binary and argument list for `spec`,
/// appending any extra staged translation units (e.g., IOI custom graders).
pub fn compile_command_for(
    spec: &ExecutorSpec,
    extra_sources: &[String],
) -> Option<(&'static str, Vec<String>)> {
    let tmpl = spec.compile_cmd?;
    let (bin, mut args): (&str, Vec<String>) = match tmpl {
        CompileTemplate::Gcc => (
            "gcc",
            vec!["-O2", "-std=c11", "-I.", "-o", "main", "main.c"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Gpp17 => (
            "g++",
            vec!["-O2", "-std=c++17", "-I.", "-o", "main", "main.cpp"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Gpp20 => (
            "g++",
            vec!["-O2", "-std=c++20", "-I.", "-o", "main", "main.cpp"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Py3Check => (
            "python3",
            vec!["-m", "py_compile", "main.py"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::PyPy3Check => (
            "pypy3",
            vec!["-m", "py_compile", "main.py"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Javac => ("javac", vec!["Main.java".to_string()]),
        CompileTemplate::GoBuild => (
            "go",
            vec!["build", "-o", "main", "main.go"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Rustc => (
            "rustc",
            vec!["-O", "-o", "main", "main.rs"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Fpc => (
            "fpc",
            vec!["-O2", "-omain", "main.pas"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::NodeCheck => (
            "node",
            vec!["--check", "main.js"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Mcs => (
            "mcs",
            vec!["-optimize+", "-out:main.exe", "Main.cs"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
        CompileTemplate::Kotlinc => (
            "kotlinc",
            vec!["Main.kt", "-include-runtime", "-d", "main.jar"]
                .into_iter()
                .map(String::from)
                .collect(),
        ),
    };

    match tmpl {
        CompileTemplate::Gcc => {
            args.extend(extra_sources.iter().cloned());
            args.push("-lm".to_string());
        }
        CompileTemplate::Gpp17 | CompileTemplate::Gpp20 | CompileTemplate::Javac | CompileTemplate::GoBuild | CompileTemplate::Mcs => {
            args.extend(extra_sources.iter().cloned());
        }
        CompileTemplate::Kotlinc => {
            // Keep `-include-runtime -d main.jar` after source list.
            let tail = args.split_off(1);
            args.extend(extra_sources.iter().cloned());
            args.extend(tail);
        }
        _ => {}
    }

    Some((bin, args))
}

/// Discovers extra translation units staged alongside `spec.source_file` in `work_dir`.
pub fn discover_extra_sources(spec: &ExecutorSpec, work_dir: &Path) -> Result<Vec<String>> {
    let Some(tmpl) = spec.compile_cmd else {
        return Ok(Vec::new());
    };
    let exts: &[&str] = match tmpl {
        CompileTemplate::Gcc => &["c"],
        CompileTemplate::Gpp17 | CompileTemplate::Gpp20 => &["cpp", "cc", "cxx"],
        CompileTemplate::Javac => &["java"],
        CompileTemplate::GoBuild => &["go"],
        CompileTemplate::Mcs => &["cs"],
        CompileTemplate::Kotlinc => &["kt"],
        _ => return Ok(Vec::new()),
    };

    let mut extras = Vec::new();
    for entry in fs::read_dir(work_dir).with_context(|| format!("read {}", work_dir.display()))? {
        let entry = entry?;
        let path = entry.path();
        if !path.is_file() {
            continue;
        }
        let Some(name) = path.file_name().and_then(|s| s.to_str()) else {
            continue;
        };
        if name.starts_with('.') || name == spec.source_file {
            continue;
        }
        let ext = path
            .extension()
            .and_then(|s| s.to_str())
            .map(|s| s.to_ascii_lowercase());
        if let Some(ref e) = ext {
            if exts.contains(&e.as_str()) {
                extras.push(name.to_string());
            }
        }
    }
    extras.sort();
    Ok(extras)
}

pub fn compile_submission(
    spec: &ExecutorSpec,
    work_dir: &Path,
    source: &str,
    sandbox_mode: SandboxMode,
    isolate_box_id: u32,
) -> Result<CompileResult> {
    compile_submission_with_cpus(spec, work_dir, source, sandbox_mode, isolate_box_id, None)
}

pub fn compile_submission_with_cpus(
    spec: &ExecutorSpec,
    work_dir: &Path,
    source: &str,
    sandbox_mode: SandboxMode,
    isolate_box_id: u32,
    compile_cpus: Option<&[usize]>,
) -> Result<CompileResult> {
    let src_path = work_dir.join(spec.source_file);
    fs::write(&src_path, source.as_bytes())
        .with_context(|| format!("write {}", src_path.display()))?;

    let extra_sources = discover_extra_sources(spec, work_dir)?;
    let Some((bin, args)) = compile_command_for(spec, &extra_sources) else {
        return Ok(CompileResult::Ok {
            warning: String::new(),
        });
    };

    if resolve_sandbox_mode(sandbox_mode) == SandboxMode::Isolate {
        return compile_in_isolate(
            spec,
            work_dir,
            source,
            bin,
            &args,
            isolate_box_id,
            compile_cpus,
        );
    }

    let mut cmd = Command::new(bin);
    cmd.args(&args)
        .current_dir(work_dir)
        .env("GOCACHE", work_dir.join(".gocache"))
        .env("GOPATH", work_dir.join(".gopath"));
    if let Some(cpus) = compile_cpus {
        pin_command_cpus(&mut cmd, cpus);
    }

    finish_compile(run_cmd_bounded(cmd, COMPILE_TIMEOUT, MAX_COMPILE_LOG)?)
}

struct CompileRun {
    timed_out: bool,
    success: bool,
    exit_code: Option<i32>,
    combined: String,
}

fn finish_compile(run: CompileRun) -> Result<CompileResult> {
    if run.timed_out {
        return Ok(CompileResult::Error {
            log: "Compilation timed out (30s limit).".to_string(),
        });
    }
    let trimmed = truncate_utf8(run.combined.trim(), MAX_COMPILE_LOG);
    if run.success {
        Ok(CompileResult::Ok { warning: trimmed })
    } else {
        let log = if trimmed.is_empty() {
            format!("Compiler exited with status {:?}", run.exit_code)
        } else {
            trimmed
        };
        Ok(CompileResult::Error { log })
    }
}

fn compile_in_isolate(
    spec: &ExecutorSpec,
    work_dir: &Path,
    source: &str,
    bin: &str,
    args: &[String],
    isolate_box_id: u32,
    compile_cpus: Option<&[usize]>,
) -> Result<CompileResult> {
    let box_flag = format!("--box-id={}", isolate_box_id);
    let _ = Command::new("isolate")
        .args([&box_flag, "--cg", "--cleanup"])
        .output();

    let init_out = Command::new("isolate")
        .args([&box_flag, "--cg", "--init"])
        .output()
        .context("run isolate --init for compile")?;
    if !init_out.status.success() {
        bail!(
            "isolate --init failed for compile: {}",
            String::from_utf8_lossy(&init_out.stderr)
        );
    }
    let _box_guard = IsolateBoxGuard(isolate_box_id);

    let box_root = PathBuf::from(String::from_utf8_lossy(&init_out.stdout).trim());
    let box_dir = box_root.join("box");

    fs::write(box_dir.join(spec.source_file), source.as_bytes())
        .context("write source into compile box")?;
    // Stage any custom grader/header files placed alongside source in work_dir.
    for entry in fs::read_dir(work_dir)? {
        let entry = entry?;
        let path = entry.path();
        if path.is_file() {
            if let Some(name) = path.file_name() {
                if name != spec.source_file {
                    fs::copy(&path, box_dir.join(name))
                        .with_context(|| format!("stage {} into compile box", path.display()))?;
                }
            }
        }
    }

    let resolved_bin = find_in_path(bin).unwrap_or_else(|| bin.to_string());
    let mut iso_args = vec![
        box_flag.clone(),
        "--cg".to_string(),
        "--silent".to_string(),
        format!("--time={}", COMPILE_TIMEOUT.as_secs()),
        format!("--wall-time={}", COMPILE_TIMEOUT.as_secs() + 15),
        "--cg-mem=1048576".to_string(),
        "--fsize=131072".to_string(),
        "--processes=64".to_string(),
        "--env=PATH=/usr/local/go/bin:/usr/local/cargo/bin:/usr/local/bin:/usr/bin:/bin"
            .to_string(),
        "--env=HOME=/box".to_string(),
        "--env=TMPDIR=/tmp".to_string(),
        "--env=GOPATH=/box/.gopath".to_string(),
    ];
    if matches!(spec.compile_cmd, Some(CompileTemplate::GoBuild))
        && Path::new("/opt/gocache").is_dir()
    {
        iso_args.push("--dir=/opt/gocache=/opt/gocache:noexec".to_string());
        iso_args.push("--env=GOCACHE=/opt/gocache".to_string());
    } else {
        iso_args.push("--env=GOCACHE=/box/.gocache".to_string());
    }
    if Path::new("/etc/alternatives").is_dir() {
        iso_args.push("--dir=/etc/alternatives".to_string());
    }
    if matches!(
        spec.compile_cmd,
        Some(CompileTemplate::Javac | CompileTemplate::Kotlinc)
    ) {
        if let Ok(entries) = fs::read_dir("/etc") {
            for entry in entries.flatten() {
                let p = entry.path();
                if p.is_dir()
                    && p.file_name()
                        .and_then(|n| n.to_str())
                        .is_some_and(|n| n.starts_with("java-"))
                {
                    iso_args.push(format!("--dir={}", p.display()));
                }
            }
        }
    }
    iso_args.push("--run".to_string());
    iso_args.push("--".to_string());
    iso_args.push(resolved_bin);
    if matches!(spec.compile_cmd, Some(CompileTemplate::Fpc)) {
        for fu in discover_fpc_unit_dirs() {
            iso_args.push(format!("-Fu{}/*", fu.display()));
        }
    }
    iso_args.extend(args.iter().cloned());

    let mut cmd = Command::new("isolate");
    cmd.args(&iso_args);
    if let Some(cpus) = compile_cpus {
        pin_command_cpus(&mut cmd, cpus);
    }

    let run = run_cmd_bounded(cmd, COMPILE_TIMEOUT + Duration::from_secs(5), MAX_COMPILE_LOG)?;
    let result = finish_compile(run)?;
    if matches!(result, CompileResult::Ok { .. }) {
        stage_run_artifacts(spec, &box_dir, work_dir)?;
    }
    Ok(result)
}

fn discover_fpc_unit_dirs() -> Vec<PathBuf> {
    let mut out = Vec::new();
    let Ok(lib_entries) = fs::read_dir("/usr/lib") else {
        return out;
    };
    for lib in lib_entries.flatten() {
        let fpc_dir = lib.path().join("fpc");
        let Ok(vers) = fs::read_dir(&fpc_dir) else {
            continue;
        };
        for ver in vers.flatten() {
            let units = ver.path().join("units");
            let Ok(targets) = fs::read_dir(&units) else {
                continue;
            };
            for target in targets.flatten() {
                if target.path().is_dir() {
                    out.push(target.path());
                }
            }
        }
    }
    out
}

fn drain_bounded<R: Read>(mut reader: R, limit: usize) -> (Vec<u8>, bool) {
    let mut kept = Vec::with_capacity(limit.min(8192));
    let mut truncated = false;
    let mut buf = [0u8; 8192];
    loop {
        match reader.read(&mut buf) {
            Ok(0) | Err(_) => break,
            Ok(n) => {
                if kept.len() < limit {
                    let take = (limit - kept.len()).min(n);
                    kept.extend_from_slice(&buf[..take]);
                    if take < n {
                        truncated = true;
                    }
                } else {
                    truncated = true;
                }
            }
        }
    }
    (kept, truncated)
}

fn run_cmd_bounded(mut cmd: Command, timeout: Duration, limit: usize) -> Result<CompileRun> {
    cmd.stdout(Stdio::piped()).stderr(Stdio::piped());
    let mut child = cmd.spawn().context("spawn compiler")?;
    let stdout_pipe = child.stdout.take();
    let stderr_pipe = child.stderr.take();

    let out_thread = std::thread::spawn(move || {
        stdout_pipe
            .map(|r| drain_bounded(r, limit))
            .unwrap_or_default()
    });
    let err_thread = std::thread::spawn(move || {
        stderr_pipe
            .map(|r| drain_bounded(r, limit))
            .unwrap_or_default()
    });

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
        std::thread::sleep(Duration::from_millis(25));
    };

    let (out_bytes, out_trunc) = out_thread.join().unwrap_or_default();
    let (err_bytes, err_trunc) = err_thread.join().unwrap_or_default();

    let mut combined = String::new();
    combined.push_str(&String::from_utf8_lossy(&out_bytes));
    if !combined.is_empty() && !err_bytes.is_empty() {
        combined.push('\n');
    }
    combined.push_str(&String::from_utf8_lossy(&err_bytes));
    if (out_trunc || err_trunc) && !combined.ends_with("...[truncated]") {
        combined.push_str("\n...[truncated]");
    }

    Ok(CompileRun {
        timed_out,
        success: status.success(),
        exit_code: status.code(),
        combined,
    })
}

fn truncate_utf8(s: &str, max_bytes: usize) -> String {
    if s.len() <= max_bytes {
        return s.to_string();
    }
    let mut end = max_bytes;
    while end > 0 && !s.is_char_boundary(end) {
        end -= 1;
    }
    format!("{}\n...[truncated]", &s[..end])
}

pub(crate) fn is_header_file(path: &Path) -> bool {
    path.extension()
        .and_then(|s| s.to_str())
        .is_some_and(|e| matches!(e.to_ascii_lowercase().as_str(), "h" | "hpp" | "hh" | "hxx"))
}

pub fn stage_grader_files(problem_dir: &Path, grader_rel: &str, work_dir: &Path) -> Result<()> {
    let clean = crate::inityml::sanitize_rel_path(grader_rel)?;
    let src = problem_dir.join(&clean);
    if src.is_dir() {
        for entry in fs::read_dir(&src)? {
            let entry = entry?;
            let p = entry.path();
            if p.is_file() {
                if let Some(name) = p.file_name() {
                    fs::copy(&p, work_dir.join(name))
                        .with_context(|| format!("copy grader file {}", p.display()))?;
                }
            }
        }
    } else if src.is_file() {
        if let Some(name) = src.file_name() {
            fs::copy(&src, work_dir.join(name))
                .with_context(|| format!("copy grader file {}", src.display()))?;
        }
        // Stage sibling header files (e.g. stub.h) alongside the grader source.
        if let Some(parent) = src.parent() {
            if let Ok(entries) = fs::read_dir(parent) {
                for entry in entries.flatten() {
                    let p = entry.path();
                    if p.is_file() && is_header_file(&p) {
                        if let Some(name) = p.file_name() {
                            let dst = work_dir.join(name);
                            if !dst.exists() {
                                fs::copy(&p, &dst)
                                    .with_context(|| format!("copy grader header {}", p.display()))?;
                            }
                        }
                    }
                }
            }
        }
    } else {
        bail!("grader file not found: {}", grader_rel);
    }
    Ok(())
}

pub fn stage_grader_entries(
    problem_dir: &Path,
    entries: &[&str],
    work_dir: &Path,
    submission_source_file: &str,
) -> Result<()> {
    for rel in entries {
        stage_grader_files(problem_dir, rel, work_dir)?;
    }
    if work_dir.join(submission_source_file).exists() {
        bail!(
            "grader file collides with submission source file '{}'",
            submission_source_file
        );
    }
    Ok(())
}

pub fn build_run_command(
    spec: &ExecutorSpec,
    box_dir: &Path,
    memory_limit_kb: usize,
) -> (String, Vec<String>) {
    match spec.run_cmd {
        RunTemplate::NativeBinary => (
            box_dir.join("main").to_string_lossy().to_string(),
            Vec::new(),
        ),
        RunTemplate::Python3 => ("/usr/bin/python3".to_string(), vec!["main.py".to_string()]),
        RunTemplate::PyPy3 => ("/usr/bin/pypy3".to_string(), vec!["main.py".to_string()]),
        RunTemplate::JavaMain => {
            let heap_mb = (memory_limit_kb / 1024).clamp(32, 2048);
            (
                "/usr/bin/java".to_string(),
                vec![format!("-Xmx{}m", heap_mb), "Main".to_string()],
            )
        }
        RunTemplate::Node => ("/usr/bin/node".to_string(), vec!["main.js".to_string()]),
        RunTemplate::Mono => ("/usr/bin/mono".to_string(), vec!["main.exe".to_string()]),
        RunTemplate::KotlinJar => {
            let heap_mb = (memory_limit_kb / 1024).clamp(32, 2048);
            (
                "/usr/bin/java".to_string(),
                vec![format!("-Xmx{}m", heap_mb), "-jar".to_string(), "main.jar".to_string()],
            )
        }
        RunTemplate::OutputOnly => (String::new(), Vec::new()),
    }
}

/// Copies the compiled artifact / script from `compile_dir` into `sandbox_box`.
pub fn stage_run_artifacts(
    spec: &ExecutorSpec,
    compile_dir: &Path,
    sandbox_box: &Path,
) -> Result<()> {
    match spec.run_cmd {
        RunTemplate::NativeBinary => {
            let src = compile_dir.join("main");
            let dst = sandbox_box.join("main");
            fs::copy(&src, &dst).context("copy compiled binary")?;
            #[cfg(unix)]
            {
                use std::os::unix::fs::PermissionsExt;
                let mut perms = fs::metadata(&dst)?.permissions();
                perms.set_mode(0o755);
                fs::set_permissions(&dst, perms)?;
            }
        }
        RunTemplate::Python3 | RunTemplate::PyPy3 => {
            fs::copy(compile_dir.join("main.py"), sandbox_box.join("main.py"))
                .context("copy main.py")?;
            copy_extra_by_ext(compile_dir, sandbox_box, "main.py", &["py"])?;
        }
        RunTemplate::Node => {
            fs::copy(compile_dir.join("main.js"), sandbox_box.join("main.js"))
                .context("copy main.js")?;
            copy_extra_by_ext(compile_dir, sandbox_box, "main.js", &["js", "mjs", "cjs"])?;
        }
        RunTemplate::Mono => {
            fs::copy(compile_dir.join("main.exe"), sandbox_box.join("main.exe"))
                .context("copy main.exe")?;
        }
        RunTemplate::KotlinJar => {
            fs::copy(compile_dir.join("main.jar"), sandbox_box.join("main.jar"))
                .context("copy main.jar")?;
        }
        RunTemplate::JavaMain => {
            for entry in fs::read_dir(compile_dir)? {
                let entry = entry?;
                let path = entry.path();
                if path.extension().and_then(|s| s.to_str()) == Some("class") {
                    if let Some(name) = path.file_name() {
                        fs::copy(&path, sandbox_box.join(name)).context("copy .class file")?;
                    }
                }
            }
        }
        RunTemplate::OutputOnly => {}
    }
    Ok(())
}

fn copy_extra_by_ext(
    compile_dir: &Path,
    sandbox_box: &Path,
    main_file: &str,
    exts: &[&str],
) -> Result<()> {
    for entry in fs::read_dir(compile_dir)? {
        let entry = entry?;
        let path = entry.path();
        if !path.is_file() {
            continue;
        }
        let Some(name) = path.file_name().and_then(|s| s.to_str()) else {
            continue;
        };
        if name.starts_with('.') || name == main_file {
            continue;
        }
        let ext = path
            .extension()
            .and_then(|s| s.to_str())
            .map(|s| s.to_ascii_lowercase());
        if let Some(ref e) = ext {
            if exts.contains(&e.as_str()) {
                fs::copy(&path, sandbox_box.join(name))
                    .with_context(|| format!("copy helper file {}", name))?;
            }
        }
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn compile_command_links_extra_grader_sources() {
        let spec = find_executor("CPP17").unwrap();
        let (_, args) =
            compile_command_for(spec, &["grader.cpp".to_string(), "helper.cpp".to_string()])
                .unwrap();
        assert!(args.contains(&"-I.".to_string()));
        assert!(args.contains(&"main.cpp".to_string()));
        assert!(args.contains(&"grader.cpp".to_string()));
        assert!(args.contains(&"helper.cpp".to_string()));

        let c_spec = find_executor("C").unwrap();
        let (_, c_args) = compile_command_for(c_spec, &["grader.c".to_string()]).unwrap();
        assert_eq!(c_args.last().map(String::as_str), Some("-lm"));
        assert!(c_args.contains(&"grader.c".to_string()));
    }

    #[test]
    fn noisy_output_does_not_deadlock_compile_pipes() {
        let mut cmd = Command::new("python3");
        cmd.args([
            "-c",
            "import sys; sys.stdout.write('A'*131072); sys.stderr.write('B'*131072)",
        ]);
        let run = run_cmd_bounded(cmd, Duration::from_secs(5), MAX_COMPILE_LOG).unwrap();
        assert!(!run.timed_out);
        assert!(run.success);
        let res = finish_compile(run).unwrap();
        match res {
            CompileResult::Ok { warning } => {
                assert!(warning.len() <= MAX_COMPILE_LOG + 32);
                assert!(warning.ends_with("...[truncated]"));
            }
            CompileResult::Error { log } => panic!("unexpected compile error: {log}"),
        }
    }
}
