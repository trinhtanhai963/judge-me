use crate::config::SandboxMode;
use crate::executors::{build_run_command, stage_run_artifacts, ExecutorSpec, RunTemplate};
use crate::inityml::FileIOConfig;
use crate::pool::pin_command_cpus;
use anyhow::{bail, Context, Result};
use std::fs;
use std::io::{ErrorKind, Read, Write};
use std::path::{Path, PathBuf};
use std::process::{Command, Stdio};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

/// RAII guard that guarantees `isolate --cg --cleanup` runs on return or panic.
pub(crate) struct IsolateBoxGuard(pub(crate) u32);

impl Drop for IsolateBoxGuard {
    fn drop(&mut self) {
        let box_flag = format!("--box-id={}", self.0);
        let _ = Command::new("isolate")
            .args([&box_flag, "--cg", "--cleanup"])
            .output();
    }
}

pub(crate) struct TempDirGuard(pub(crate) PathBuf);

impl Drop for TempDirGuard {
    fn drop(&mut self) {
        #[cfg(unix)]
        {
            use std::os::unix::fs::PermissionsExt;
            if let Ok(meta) = fs::metadata(&self.0) {
                let mut perms = meta.permissions();
                if perms.mode() & 0o700 != 0o700 {
                    perms.set_mode(0o700);
                    let _ = fs::set_permissions(&self.0, perms);
                }
            }
        }
        let _ = fs::remove_dir_all(&self.0);
    }
}

pub(crate) struct TempFileGuard(pub(crate) PathBuf);

impl Drop for TempFileGuard {
    fn drop(&mut self) {
        let _ = fs::remove_file(&self.0);
    }
}

#[cfg(unix)]
fn kill_process_group(pid: u32) {
    unsafe {
        libc::kill(-(pid as libc::pid_t), libc::SIGKILL);
    }
}

#[cfg(not(unix))]
fn kill_process_group(_pid: u32) {}

#[derive(Debug, Clone)]
pub struct RunSpec<'a> {
    pub compile_dir: &'a Path,
    pub spec: &'a ExecutorSpec,
    pub stdin_data: &'a [u8],
    pub file_io: Option<&'a FileIOConfig>,
    pub time_limit_sec: f64,
    pub memory_limit_kb: usize,
    pub output_limit_bytes: usize,
    pub sandbox_mode: SandboxMode,
    pub isolate_box_id: u32,
    pub pinned_cpu: Option<usize>,
    pub abort_flag: Arc<AtomicBool>,
}

#[derive(Debug, Clone, Default)]
pub struct RunOutcome {
    pub exit_code: Option<i32>,
    pub signal: Option<i32>,
    pub time_sec: f64,
    pub memory_kb: f64,
    pub stdout: Vec<u8>,
    pub tle: bool,
    pub mle: bool,
    pub ole: bool,
    pub aborted: bool,
    pub runtime_error: bool,
    pub internal_error: Option<String>,
}

pub fn resolve_sandbox_mode(requested: SandboxMode) -> SandboxMode {
    match requested {
        SandboxMode::Isolate => SandboxMode::Isolate,
        SandboxMode::Direct => SandboxMode::Direct,
        SandboxMode::Auto => {
            if is_isolate_available() {
                SandboxMode::Isolate
            } else {
                SandboxMode::Direct
            }
        }
    }
}

pub fn is_isolate_available() -> bool {
    Command::new("isolate")
        .arg("--version")
        .stdout(Stdio::null())
        .stderr(Stdio::null())
        .status()
        .map(|s| s.success())
        .unwrap_or(false)
}

/// Runs a minimal isolate init -> /bin/true -> meta -> cleanup probe so startup
/// fails fast if cgroups v2, setuid permissions, or isolate config are broken.
pub fn verify_isolate_working(box_id: u32) -> Result<()> {
    if !is_isolate_available() {
        bail!("`isolate` binary was not found or `--version` failed");
    }
    let box_flag = format!("--box-id={}", box_id);
    let _ = Command::new("isolate")
        .args([&box_flag, "--cg", "--cleanup"])
        .output();

    let init_out = Command::new("isolate")
        .args([&box_flag, "--cg", "--init"])
        .output()
        .context("run isolate --init during self-check")?;
    if !init_out.status.success() {
        bail!(
            "isolate --init failed during self-check: {}",
            String::from_utf8_lossy(&init_out.stderr).trim()
        );
    }
    let _box_guard = IsolateBoxGuard(box_id);

    let meta_path = std::env::temp_dir().join(format!(
        "rust-judge-selfcheck-{}-{}.meta",
        std::process::id(),
        box_id
    ));
    let _ = fs::remove_file(&meta_path);
    let _meta_guard = TempFileGuard(meta_path.clone());

    let out = Command::new("isolate")
        .args([
            &box_flag,
            "--cg",
            "--silent",
            "--time=2",
            "--wall-time=5",
            "--cg-mem=65536",
            "--processes=1",
            &format!("--meta={}", meta_path.display()),
            "--run",
            "--",
            "/bin/true",
        ])
        .output()
        .context("run isolate --run /bin/true during self-check")?;
    if !out.status.success() {
        bail!(
            "isolate self-check exited with {:?}: {}",
            out.status.code(),
            String::from_utf8_lossy(&out.stderr).trim()
        );
    }
    let meta = fs::read_to_string(&meta_path).context("read isolate self-check meta")?;
    let parsed = parse_isolate_meta(&meta, 65536);
    if let Some(err) = parsed.internal_error {
        bail!("isolate self-check failed: {}", err);
    }
    Ok(())
}

pub fn run_test_case(run: &RunSpec<'_>) -> Result<RunOutcome> {
    match resolve_sandbox_mode(run.sandbox_mode) {
        SandboxMode::Isolate => run_with_isolate(run),
        SandboxMode::Direct | SandboxMode::Auto => run_direct(run),
    }
}

fn run_with_isolate(run: &RunSpec<'_>) -> Result<RunOutcome> {
    let box_flag = format!("--box-id={}", run.isolate_box_id);
    let _ = Command::new("isolate")
        .args([&box_flag, "--cg", "--cleanup"])
        .output();

    let init_out = Command::new("isolate")
        .args([&box_flag, "--cg", "--init"])
        .output()
        .context("run isolate --init")?;
    if !init_out.status.success() {
        bail!(
            "isolate --init failed: {}",
            String::from_utf8_lossy(&init_out.stderr)
        );
    }
    let _box_guard = IsolateBoxGuard(run.isolate_box_id);

    let box_root = PathBuf::from(String::from_utf8_lossy(&init_out.stdout).trim());
    let box_dir = box_root.join("box");
    let meta_path = run.compile_dir.join(format!("meta_{}.txt", run.isolate_box_id));
    let _meta_guard = TempFileGuard(meta_path.clone());

    let res = (|| -> Result<RunOutcome> {
        stage_run_artifacts(run.spec, run.compile_dir, &box_dir)?;

        if let Some(fio) = run.file_io {
            fs::write(box_dir.join(&fio.input), run.stdin_data).context("write file_io input")?;
        } else {
            fs::write(box_dir.join("_stdin.txt"), run.stdin_data).context("write _stdin.txt")?;
        }

        let (cmd_bin, cmd_args) =
            build_run_command(run.spec, Path::new("/box"), run.memory_limit_kb);
        let wall_limit = (run.time_limit_sec * 2.5 + 1.0).max(run.time_limit_sec + 1.0);
        let fsize_kb = (run.output_limit_bytes / 1024).max(1024);

        let mut args: Vec<String> = vec![
            box_flag.clone(),
            "--cg".to_string(),
            format!("--time={:.3}", run.time_limit_sec),
            format!("--wall-time={:.3}", wall_limit),
            "--extra-time=0.2".to_string(),
            format!("--cg-mem={}", run.memory_limit_kb),
            format!("--fsize={}", fsize_kb),
            format!("--meta={}", meta_path.display()),
            "--stdout=_stdout.txt".to_string(),
            "--stderr=_stderr.txt".to_string(),
            "--env=PATH=/usr/local/bin:/usr/bin:/bin".to_string(),
        ];

        if run.file_io.is_none() {
            args.push("--stdin=_stdin.txt".to_string());
        }
        if run.spec.allow_multi_proc {
            args.push("--processes=64".to_string());
        } else {
            args.push("--processes=1".to_string());
        }

        let resolved_bin = match run.spec.run_cmd {
            RunTemplate::NativeBinary => "./main".to_string(),
            RunTemplate::Python3 => find_in_path("python3").unwrap_or(cmd_bin),
            RunTemplate::PyPy3 => find_in_path("pypy3").unwrap_or(cmd_bin),
            RunTemplate::JavaMain | RunTemplate::KotlinJar => {
                find_in_path("java").unwrap_or(cmd_bin)
            }
            RunTemplate::Node => find_in_path("node").unwrap_or(cmd_bin),
            RunTemplate::Mono => find_in_path("mono").unwrap_or(cmd_bin),
            RunTemplate::OutputOnly => bail!("output-only cannot run in sandbox"),
        };

        if matches!(
            run.spec.run_cmd,
            RunTemplate::JavaMain | RunTemplate::KotlinJar
        ) {
            push_java_isolate_dirs(&mut args);
        }

        args.push("--run".to_string());
        args.push("--".to_string());
        args.push(resolved_bin);
        args.extend(cmd_args);

        let mut cmd = Command::new("isolate");
        cmd.args(&args)
            .stdout(Stdio::null())
            .stderr(Stdio::null());
        if let Some(cpu) = run.pinned_cpu {
            pin_command_cpus(&mut cmd, &[cpu]);
        }
        let mut child = cmd.spawn().context("spawn isolate --run")?;

        let mut aborted = false;
        loop {
            if run.abort_flag.load(Ordering::Relaxed) {
                aborted = true;
                let _ = child.kill();
                let _ = child.wait();
                break;
            }
            if child.try_wait()?.is_some() {
                break;
            }
            std::thread::sleep(Duration::from_millis(15));
        }

        if aborted {
            return Ok(RunOutcome {
                aborted: true,
                ..Default::default()
            });
        }

        let meta = fs::read_to_string(&meta_path).unwrap_or_default();
        let mut outcome = parse_isolate_meta(&meta, run.memory_limit_kb);
        if outcome.internal_error.is_some() {
            return Ok(outcome);
        }

        let raw_out = if let Some(fio) = run.file_io {
            fs::read(box_dir.join(&fio.output)).unwrap_or_default()
        } else {
            fs::read(box_dir.join("_stdout.txt")).unwrap_or_default()
        };

        if raw_out.len() > run.output_limit_bytes {
            outcome.ole = true;
            outcome.stdout = raw_out[..run.output_limit_bytes].to_vec();
        } else {
            outcome.stdout = raw_out;
        }
        Ok(outcome)
    })();

    res
}

pub struct InteractiveSpec<'a> {
    pub compile_dir: &'a Path,
    pub spec: &'a ExecutorSpec,
    pub interactor_bin: &'a Path,
    pub stdin_data: &'a [u8],
    pub expected_data: &'a [u8],
    pub time_limit_sec: f64,
    pub memory_limit_kb: usize,
    pub output_limit_bytes: usize,
    pub sandbox_mode: SandboxMode,
    pub isolate_box_id: u32,
    pub aux_box_id: u32,
    pub pinned_cpu: Option<usize>,
    pub abort_flag: Arc<AtomicBool>,
}

#[derive(Debug, Clone, Default)]
pub struct InteractiveOutcome {
    pub user: RunOutcome,
    pub interactor_exit: Option<i32>,
    pub interactor_feedback: String,
    pub internal_error: Option<String>,
}

/// Runs a user submission and an interactor connected via two OS pipes using
/// bounded relay threads so deadlocks or oversized messages cannot hang the worker.
pub fn run_interactive_case(spec: &InteractiveSpec<'_>) -> Result<InteractiveOutcome> {
    let is_py_int = spec
        .interactor_bin
        .extension()
        .and_then(|s| s.to_str())
        .is_some_and(|e| e.eq_ignore_ascii_case("py"));
    let relay_cap = spec.output_limit_bytes.max(1024 * 1024);

    match resolve_sandbox_mode(spec.sandbox_mode) {
        SandboxMode::Isolate => run_interactive_isolate(spec, is_py_int, relay_cap),
        SandboxMode::Direct | SandboxMode::Auto => run_interactive_direct(spec, is_py_int, relay_cap),
    }
}

fn relay_pipe(mut src: impl Read, mut dst: impl Write, cap: usize, hit_cap: Arc<AtomicBool>) {
    let mut buf = [0u8; 4096];
    let mut total = 0usize;
    loop {
        match src.read(&mut buf) {
            Ok(0) => break,
            Err(e) if e.kind() == ErrorKind::Interrupted => continue,
            Err(_) => break,
            Ok(n) => {
                total = total.saturating_add(n);
                if total > cap {
                    hit_cap.store(true, Ordering::Relaxed);
                    break;
                }
                if dst.write_all(&buf[..n]).is_err() || dst.flush().is_err() {
                    break;
                }
            }
        }
    }
}

fn run_interactive_direct(
    spec: &InteractiveSpec<'_>,
    is_py_int: bool,
    relay_cap: usize,
) -> Result<InteractiveOutcome> {
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    static INT_DIR_SEQ: AtomicU64 = AtomicU64::new(0);
    let seq = INT_DIR_SEQ.fetch_add(1, Ordering::Relaxed);
    let dir = std::env::temp_dir().join(format!(
        "rust-judge-int-{}-{}-{}",
        std::process::id(),
        nanos,
        seq
    ));
    let user_dir = dir.join("user");
    let int_dir = dir.join("interactor");
    fs::create_dir_all(&user_dir)?;
    fs::create_dir_all(&int_dir)?;
    let _dir_guard = TempDirGuard(dir.clone());

    stage_run_artifacts(spec.spec, spec.compile_dir, &user_dir)?;
    fs::write(int_dir.join("in.txt"), spec.stdin_data)?;
    fs::write(int_dir.join("ans.txt"), spec.expected_data)?;

    let (u_bin, u_args) = build_run_command(spec.spec, &user_dir, spec.memory_limit_kb);
    let mut u_cmd = Command::new(&u_bin);
    u_cmd
        .args(&u_args)
        .current_dir(&user_dir)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        u_cmd.process_group(0);
    }
    if let Some(cpu) = spec.pinned_cpu {
        pin_command_cpus(&mut u_cmd, &[cpu]);
    }

    let mut i_cmd = if is_py_int {
        let mut c = Command::new("python3");
        c.arg(spec.interactor_bin);
        c
    } else {
        Command::new(spec.interactor_bin)
    };
    i_cmd
        .args(["in.txt", "out.txt", "ans.txt"])
        .current_dir(&int_dir)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::piped());
    #[cfg(unix)]
    {
        use std::os::unix::process::CommandExt;
        i_cmd.process_group(0);
    }

    let start = Instant::now();
    let wall_cap = Duration::from_secs_f64((spec.time_limit_sec * 2.5 + 1.0).max(spec.time_limit_sec + 1.0));
    let mut u_child = spawn_retry_busy(&mut u_cmd).context("spawn interactive user")?;
    let mut i_child = spawn_retry_busy(&mut i_cmd).context("spawn interactor")?;
    let u_pid = u_child.id();
    let i_pid = i_child.id();

    let u_out = u_child.stdout.take().unwrap();
    let u_in = u_child.stdin.take().unwrap();
    let i_out = i_child.stdout.take().unwrap();
    let i_in = i_child.stdin.take().unwrap();
    let i_err = i_child.stderr.take().unwrap();

    let u_hit_cap = Arc::new(AtomicBool::new(false));
    let i_hit_cap = Arc::new(AtomicBool::new(false));
    let u_cap_flag = Arc::clone(&u_hit_cap);
    let i_cap_flag = Arc::clone(&i_hit_cap);
    let t1 = std::thread::spawn(move || relay_pipe(u_out, i_in, relay_cap, u_cap_flag));
    let t2 = std::thread::spawn(move || relay_pipe(i_out, u_in, relay_cap, i_cap_flag));
    let t_err = std::thread::spawn(move || {
        let mut buf = Vec::new();
        let _ = i_err.take(16 * 1024).read_to_end(&mut buf);
        String::from_utf8_lossy(&buf).trim().to_string()
    });

    let mut tle = false;
    let mut aborted = false;
    let mut u_status = None;
    let mut i_status = None;
    while u_status.is_none() || i_status.is_none() {
        if u_status.is_none() {
            u_status = u_child.try_wait()?;
        }
        if i_status.is_none() {
            i_status = i_child.try_wait()?;
        }
        if spec.abort_flag.load(Ordering::Relaxed) {
            aborted = true;
            kill_process_group(u_pid);
            kill_process_group(i_pid);
            let _ = u_child.kill();
            let _ = i_child.kill();
            break;
        }
        if start.elapsed() >= wall_cap {
            tle = true;
            kill_process_group(u_pid);
            kill_process_group(i_pid);
            let _ = u_child.kill();
            let _ = i_child.kill();
            break;
        }
        if u_status.is_none() || i_status.is_none() {
            std::thread::sleep(Duration::from_millis(10));
        }
    }
    let u_final = match u_status {
        Some(s) => s,
        None => u_child.wait()?,
    };
    let i_final = match i_status {
        Some(s) => s,
        None => i_child.wait()?,
    };
    let _ = t1.join();
    let _ = t2.join();
    let feedback = t_err.join().unwrap_or_default();

    let ole = u_hit_cap.load(Ordering::Relaxed) || i_hit_cap.load(Ordering::Relaxed);
    let elapsed = start.elapsed().as_secs_f64();
    let u_code = u_final.code();
    Ok(InteractiveOutcome {
        user: RunOutcome {
            exit_code: u_code,
            time_sec: elapsed,
            tle,
            ole,
            aborted,
            runtime_error: !tle && !ole && !aborted && u_code.is_some_and(|c| c != 0),
            ..Default::default()
        },
        interactor_exit: i_final.code(),
        interactor_feedback: feedback.lines().next().unwrap_or("").trim().to_string(),
        internal_error: None,
    })
}

fn run_interactive_isolate(
    spec: &InteractiveSpec<'_>,
    is_py_int: bool,
    relay_cap: usize,
) -> Result<InteractiveOutcome> {
    let u_box = spec.isolate_box_id;
    let i_box = spec.aux_box_id;
    let u_flag = format!("--box-id={}", u_box);
    let i_flag = format!("--box-id={}", i_box);

    let _ = Command::new("isolate").args([&u_flag, "--cg", "--cleanup"]).output();
    let _ = Command::new("isolate").args([&i_flag, "--cg", "--cleanup"]).output();

    let u_init = Command::new("isolate").args([&u_flag, "--cg", "--init"]).output()?;
    let _u_guard = IsolateBoxGuard(u_box);
    let i_init = Command::new("isolate").args([&i_flag, "--cg", "--init"]).output()?;
    let _i_guard = IsolateBoxGuard(i_box);
    if !u_init.status.success() || !i_init.status.success() {
        return Ok(InteractiveOutcome {
            internal_error: Some("isolate --init failed for interactive boxes".to_string()),
            ..Default::default()
        });
    }

    let u_dir = PathBuf::from(String::from_utf8_lossy(&u_init.stdout).trim()).join("box");
    let i_dir = PathBuf::from(String::from_utf8_lossy(&i_init.stdout).trim()).join("box");
    let u_meta = spec.compile_dir.join(format!("meta_u_{}.txt", u_box));
    let i_meta = spec.compile_dir.join(format!("meta_i_{}.txt", i_box));
    let _u_meta_guard = TempFileGuard(u_meta.clone());
    let _i_meta_guard = TempFileGuard(i_meta.clone());

    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .unwrap_or_default()
        .as_nanos();
    let data_dir = std::env::temp_dir().join(format!(
        "rust-judge-intdata-{}-{}-{}",
        std::process::id(),
        i_box,
        nanos
    ));
    fs::create_dir_all(&data_dir).context("create interactive data dir")?;
    let _data_guard = TempDirGuard(data_dir.clone());

    stage_run_artifacts(spec.spec, spec.compile_dir, &u_dir)?;
    let chk_name = if is_py_int { "_interactor.py" } else { "_interactor" };
    let dst_int = i_dir.join(chk_name);
    fs::copy(spec.interactor_bin, &dst_int)?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let mut perms = fs::metadata(&dst_int)?.permissions();
        perms.set_mode(if is_py_int { 0o444 } else { 0o555 });
        fs::set_permissions(&dst_int, perms)?;
    }
    for (name, bytes) in [("in.txt", spec.stdin_data), ("ans.txt", spec.expected_data)] {
        let p = data_dir.join(name);
        fs::write(&p, bytes)?;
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

    let (u_cmd_bin, u_cmd_args) = build_run_command(spec.spec, Path::new("/box"), spec.memory_limit_kb);
    let u_bin = match spec.spec.run_cmd {
        RunTemplate::NativeBinary => "./main".to_string(),
        RunTemplate::Python3 => find_in_path("python3").unwrap_or(u_cmd_bin),
        RunTemplate::PyPy3 => find_in_path("pypy3").unwrap_or(u_cmd_bin),
        RunTemplate::JavaMain | RunTemplate::KotlinJar => find_in_path("java").unwrap_or(u_cmd_bin),
        RunTemplate::Node => find_in_path("node").unwrap_or(u_cmd_bin),
        RunTemplate::Mono => find_in_path("mono").unwrap_or(u_cmd_bin),
        RunTemplate::OutputOnly => bail!("output-only cannot run interactively"),
    };

    let wall_limit = (spec.time_limit_sec * 2.5 + 1.0).max(spec.time_limit_sec + 1.0);
    let mut u_args = vec![
        u_flag.clone(), "--cg".into(), "--silent".into(),
        format!("--time={:.3}", spec.time_limit_sec),
        format!("--wall-time={:.3}", wall_limit),
        format!("--cg-mem={}", spec.memory_limit_kb),
        format!("--processes={}", if spec.spec.allow_multi_proc { 64 } else { 1 }),
        format!("--meta={}", u_meta.display()),
        "--env=PATH=/usr/local/bin:/usr/bin:/bin".into(),
    ];
    if matches!(
        spec.spec.run_cmd,
        RunTemplate::JavaMain | RunTemplate::KotlinJar
    ) {
        push_java_isolate_dirs(&mut u_args);
    }
    u_args.extend(["--run".into(), "--".into(), u_bin]);
    u_args.extend(u_cmd_args);

    let mut i_args = vec![
        i_flag.clone(), "--cg".into(), "--silent".into(),
        format!("--time={:.3}", spec.time_limit_sec + 5.0),
        format!("--wall-time={:.3}", wall_limit + 5.0),
        "--cg-mem=524288".into(),
        "--fsize=65536".into(),
        "--processes=1".into(),
        format!("--dir=/intdata={}:noexec", data_dir.display()),
        format!("--meta={}", i_meta.display()),
        "--env=PATH=/usr/local/bin:/usr/bin:/bin".into(),
        "--run".into(), "--".into(),
    ];
    if is_py_int {
        i_args.push(find_in_path("python3").unwrap_or_else(|| "/usr/bin/python3".into()));
        i_args.push(chk_name.into());
    } else {
        i_args.push(format!("./{}", chk_name));
    }
    i_args.extend(["/intdata/in.txt".into(), "out.txt".into(), "/intdata/ans.txt".into()]);

    let start = Instant::now();
    let hard_wall = Duration::from_secs_f64(wall_limit + 7.0);
    let mut u_cmd = Command::new("isolate");
    u_cmd
        .args(&u_args)
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::null());
    if let Some(cpu) = spec.pinned_cpu {
        pin_command_cpus(&mut u_cmd, &[cpu]);
    }
    let mut u_child = u_cmd.spawn()?;
    let mut i_child = Command::new("isolate").args(&i_args)
        .stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::piped()).spawn()?;

    let u_out = u_child.stdout.take().unwrap();
    let u_in = u_child.stdin.take().unwrap();
    let i_out = i_child.stdout.take().unwrap();
    let i_in = i_child.stdin.take().unwrap();
    let i_err = i_child.stderr.take().unwrap();

    let u_hit_cap = Arc::new(AtomicBool::new(false));
    let i_hit_cap = Arc::new(AtomicBool::new(false));
    let u_cap_flag = Arc::clone(&u_hit_cap);
    let i_cap_flag = Arc::clone(&i_hit_cap);
    let t1 = std::thread::spawn(move || relay_pipe(u_out, i_in, relay_cap, u_cap_flag));
    let t2 = std::thread::spawn(move || relay_pipe(i_out, u_in, relay_cap, i_cap_flag));
    let t_err = std::thread::spawn(move || {
        let mut buf = Vec::new();
        let _ = i_err.take(16 * 1024).read_to_end(&mut buf);
        String::from_utf8_lossy(&buf).trim().to_string()
    });

    let mut aborted = false;
    let mut hard_tle = false;
    loop {
        let u_done = u_child.try_wait()?.is_some();
        let i_done = i_child.try_wait()?.is_some();
        if u_done && i_done {
            break;
        }
        if spec.abort_flag.load(Ordering::Relaxed) {
            aborted = true;
            let _ = u_child.kill();
            let _ = i_child.kill();
            break;
        }
        if start.elapsed() >= hard_wall {
            hard_tle = true;
            let _ = u_child.kill();
            let _ = i_child.kill();
            break;
        }
        std::thread::sleep(Duration::from_millis(15));
    }
    let _ = u_child.wait();
    let _ = i_child.wait();
    let _ = t1.join();
    let _ = t2.join();
    let feedback = t_err.join().unwrap_or_default();

    let mut u_parsed = parse_isolate_meta(&fs::read_to_string(&u_meta).unwrap_or_default(), spec.memory_limit_kb);
    let i_parsed = parse_isolate_meta(&fs::read_to_string(&i_meta).unwrap_or_default(), 524288);
    u_parsed.aborted = aborted;
    if hard_tle {
        u_parsed.tle = true;
        u_parsed.internal_error = None;
    }
    if u_hit_cap.load(Ordering::Relaxed) || i_hit_cap.load(Ordering::Relaxed) {
        u_parsed.ole = true;
    }

    let internal_error = if aborted || u_parsed.tle || u_parsed.ole {
        None
    } else {
        u_parsed
            .internal_error
            .clone()
            .or_else(|| i_parsed.internal_error.clone())
    };
    Ok(InteractiveOutcome {
        user: u_parsed,
        interactor_exit: i_parsed.exit_code,
        interactor_feedback: feedback.lines().next().unwrap_or("").trim().to_string(),
        internal_error,
    })
}

pub fn parse_isolate_meta(meta: &str, memory_limit_kb: usize) -> RunOutcome {
    let mut out = RunOutcome::default();
    if meta.trim().is_empty() {
        out.internal_error = Some("isolate produced empty meta file".to_string());
        return out;
    }
    let mut status = String::new();

    for line in meta.lines() {
        let Some((k, v)) = line.split_once(':') else {
            continue;
        };
        match k.trim() {
            "time" => out.time_sec = v.trim().parse().unwrap_or(0.0),
            "cg-mem" => {
                let m = v.trim().parse().unwrap_or(0.0);
                if m > out.memory_kb {
                    out.memory_kb = m;
                }
            }
            "max-rss" => {
                let m = v.trim().parse().unwrap_or(0.0);
                if m > out.memory_kb {
                    out.memory_kb = m;
                }
            }
            "exitcode" => out.exit_code = v.trim().parse().ok(),
            "exitsig" => out.signal = v.trim().parse().ok(),
            "status" => status = v.trim().to_string(),
            _ => {}
        }
    }

    match status.as_str() {
        "TO" => out.tle = true,
        "SG" | "RE" => out.runtime_error = true,
        "XX" => out.internal_error = Some("isolate internal error (XX)".to_string()),
        _ => {}
    }
    if out.memory_kb as usize > memory_limit_kb {
        out.mle = true;
    }
    out
}

pub(crate) fn spawn_retry_busy(cmd: &mut Command) -> std::io::Result<std::process::Child> {
    // In multi-worker mode a sibling thread may momentarily fork() while a
    // freshly copied native binary's write fd is closing, causing transient
    // ETXTBSY (errno 26) on Linux.
    for attempt in 0..10 {
        match cmd.spawn() {
            Ok(child) => return Ok(child),
            Err(err)
                if err.raw_os_error() == Some(libc::ETXTBSY) && attempt < 9 =>
            {
                std::thread::sleep(Duration::from_millis(5 * (attempt as u64 + 1)));
            }
            Err(err) => return Err(err),
        }
    }
    cmd.spawn()
}

fn push_java_isolate_dirs(args: &mut Vec<String>) {
    if Path::new("/etc/alternatives").is_dir() {
        args.push("--dir=/etc/alternatives".to_string());
    }
    if let Ok(entries) = fs::read_dir("/etc") {
        for entry in entries.flatten() {
            let p = entry.path();
            if p.is_dir()
                && p.file_name()
                    .and_then(|n| n.to_str())
                    .is_some_and(|n| n.starts_with("java-"))
            {
                args.push(format!("--dir={}", p.display()));
            }
        }
    }
}

pub fn find_in_path(bin: &str) -> Option<String> {
    let path_var = std::env::var_os("PATH")?;
    for dir in std::env::split_paths(&path_var) {
        let candidate = dir.join(bin);
        if candidate.is_file() {
            return Some(candidate.to_string_lossy().to_string());
        }
    }
    None
}

fn run_direct(run: &RunSpec<'_>) -> Result<RunOutcome> {
    let run_dir = run.compile_dir.join("run_box");
    let _ = fs::remove_dir_all(&run_dir);
    fs::create_dir_all(&run_dir).context("create direct run_box")?;

    let res = (|| -> Result<RunOutcome> {
        stage_run_artifacts(run.spec, run.compile_dir, &run_dir)?;

        if let Some(fio) = run.file_io {
            fs::write(run_dir.join(&fio.input), run.stdin_data).context("write file_io input")?;
        } else {
            fs::write(run_dir.join("_stdin.txt"), run.stdin_data).context("write _stdin.txt")?;
        }

        let (cmd_bin, cmd_args) =
            build_run_command(run.spec, &run_dir, run.memory_limit_kb);
        let actual_bin = match run.spec.run_cmd {
            RunTemplate::NativeBinary => cmd_bin,
            RunTemplate::Python3 => "python3".to_string(),
            RunTemplate::PyPy3 => "pypy3".to_string(),
            RunTemplate::JavaMain | RunTemplate::KotlinJar => "java".to_string(),
            RunTemplate::Node => "node".to_string(),
            RunTemplate::Mono => "mono".to_string(),
            RunTemplate::OutputOnly => bail!("output-only cannot run directly"),
        };

        let stdin_cfg = if run.file_io.is_some() {
            Stdio::null()
        } else {
            Stdio::from(fs::File::open(run_dir.join("_stdin.txt")).context("open _stdin.txt")?)
        };

        let mut cmd = Command::new(&actual_bin);
        cmd.args(&cmd_args)
            .current_dir(&run_dir)
            .stdin(stdin_cfg)
            .stdout(Stdio::piped())
            .stderr(Stdio::null());
        if let Some(cpu) = run.pinned_cpu {
            pin_command_cpus(&mut cmd, &[cpu]);
        }

        let start = Instant::now();
        let mut child = spawn_retry_busy(&mut cmd)
            .with_context(|| format!("spawn {}", actual_bin))?;

        let stdout_pipe = child.stdout.take();
        let limit_bytes = run.output_limit_bytes;
        let out_handle = std::thread::spawn(move || -> (Vec<u8>, bool) {
            let mut buf = Vec::new();
            let mut truncated = false;
            if let Some(mut r) = stdout_pipe {
                let mut chunk = [0u8; 8192];
                while let Ok(n) = r.read(&mut chunk) {
                    if n == 0 {
                        break;
                    }
                    if buf.len() + n <= limit_bytes {
                        buf.extend_from_slice(&chunk[..n]);
                    } else {
                        let rem = limit_bytes.saturating_sub(buf.len());
                        buf.extend_from_slice(&chunk[..rem]);
                        truncated = true;
                        break;
                    }
                }
            }
            (buf, truncated)
        });

        let wall_cap = Duration::from_secs_f64((run.time_limit_sec * 1.5 + 0.25).max(0.5));
        let cpu_cap = Duration::from_secs_f64(run.time_limit_sec);

        let wait_res = wait_pid_with_limits(child.id() as libc::pid_t, wall_cap, &run.abort_flag)?;
        let wall_elapsed = start.elapsed().as_secs_f64();

        if wait_res.killed_for_abort {
            let _ = out_handle.join();
            return Ok(RunOutcome {
                aborted: true,
                ..Default::default()
            });
        }

        let (pipe_stdout, pipe_ole) = out_handle.join().unwrap_or((Vec::new(), false));
        let (stdout, ole) = if let Some(fio) = run.file_io {
            let data = fs::read(run_dir.join(&fio.output)).unwrap_or_default();
            if data.len() > run.output_limit_bytes {
                (data[..run.output_limit_bytes].to_vec(), true)
            } else {
                (data, false)
            }
        } else {
            (pipe_stdout, pipe_ole)
        };

        let cpu_sec = if wait_res.cpu_sec > 0.0 {
            wait_res.cpu_sec
        } else {
            wall_elapsed
        };
        let tle = wait_res.killed_for_tle || cpu_sec > cpu_cap.as_secs_f64();
        let mle = wait_res.memory_kb > run.memory_limit_kb as f64;
        let runtime_error = !tle
            && !mle
            && !ole
            && (wait_res.signal.is_some() || matches!(wait_res.exit_code, Some(c) if c != 0));

        Ok(RunOutcome {
            exit_code: wait_res.exit_code,
            signal: wait_res.signal,
            time_sec: cpu_sec.min(wall_elapsed),
            memory_kb: wait_res.memory_kb,
            stdout,
            tle,
            mle,
            ole,
            aborted: false,
            runtime_error,
            internal_error: None,
        })
    })();

    let _ = fs::remove_dir_all(&run_dir);
    res
}

struct WaitOutcome {
    exit_code: Option<i32>,
    signal: Option<i32>,
    cpu_sec: f64,
    memory_kb: f64,
    killed_for_tle: bool,
    killed_for_abort: bool,
}

#[cfg(unix)]
fn wait_pid_with_limits(
    pid: libc::pid_t,
    wall_cap: Duration,
    abort_flag: &AtomicBool,
) -> Result<WaitOutcome> {
    let start = Instant::now();
    let mut killed_for_tle = false;
    let mut killed_for_abort = false;

    loop {
        let mut status: libc::c_int = 0;
        let mut rusage: libc::rusage = unsafe { std::mem::zeroed() };
        let rc = unsafe { libc::wait4(pid, &mut status, libc::WNOHANG, &mut rusage) };
        if rc == pid {
            let user_sec =
                rusage.ru_utime.tv_sec as f64 + (rusage.ru_utime.tv_usec as f64) / 1_000_000.0;
            let sys_sec =
                rusage.ru_stime.tv_sec as f64 + (rusage.ru_stime.tv_usec as f64) / 1_000_000.0;

            let exit_code = if libc::WIFEXITED(status) {
                Some(libc::WEXITSTATUS(status))
            } else {
                None
            };
            let signal = if libc::WIFSIGNALED(status) {
                Some(libc::WTERMSIG(status))
            } else {
                None
            };

            return Ok(WaitOutcome {
                exit_code,
                signal,
                cpu_sec: user_sec + sys_sec,
                memory_kb: rusage.ru_maxrss as f64,
                killed_for_tle,
                killed_for_abort,
            });
        }
        if rc < 0 {
            return Err(std::io::Error::last_os_error()).context("wait4");
        }

        if abort_flag.load(Ordering::Relaxed) {
            killed_for_abort = true;
            unsafe { libc::kill(pid, libc::SIGKILL) };
        } else if start.elapsed() >= wall_cap && !killed_for_tle {
            killed_for_tle = true;
            unsafe { libc::kill(pid, libc::SIGKILL) };
        }

        std::thread::sleep(Duration::from_millis(5));
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parse_meta_treats_xx_and_empty_as_internal_error() {
        let empty = parse_isolate_meta("", 262144);
        assert!(empty.internal_error.is_some());
        assert!(!empty.runtime_error);

        let xx = parse_isolate_meta("status:XX\nmessage:cgroup error\n", 262144);
        assert!(xx.internal_error.is_some());
        assert!(!xx.runtime_error);

        let re = parse_isolate_meta("status:RE\nexitcode:1\ntime:0.01\ncg-mem:1024\n", 262144);
        assert!(re.internal_error.is_none());
        assert!(re.runtime_error);
        assert_eq!(re.exit_code, Some(1));
    }
}
