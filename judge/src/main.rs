use anyhow::{bail, Context, Result};
use rust_judge::config::{
    load_config, read_system_load_avg, scan_problems, JudgeConfig, SandboxMode,
};
use rust_judge::executors::{detect_executors, executor_flags_map};
use rust_judge::grader::grade_submission_with_limits;
use rust_judge::pool::{build_worker_slots, SharedLimits, WorkerSlot};
use rust_judge::protocol::{
    packet_handshake_with_flags, packet_ping_response, packet_supported_problems, split_stream,
    PacketWriter,
};
use rust_judge::sandbox::{resolve_sandbox_mode, verify_isolate_working};
use serde_json::Value;
use std::collections::BTreeMap;
use std::net::TcpStream;
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

static SHUTDOWN: AtomicBool = AtomicBool::new(false);

#[cfg(unix)]
extern "C" fn handle_shutdown_signal(_sig: libc::c_int) {
    SHUTDOWN.store(true, Ordering::Relaxed);
}

#[cfg(unix)]
fn install_signal_handlers() {
    unsafe {
        libc::signal(libc::SIGINT, handle_shutdown_signal as *const () as usize);
        libc::signal(libc::SIGTERM, handle_shutdown_signal as *const () as usize);
    }
}

#[cfg(not(unix))]
fn install_signal_handlers() {}

fn sleep_with_shutdown(total: Duration) {
    let deadline = Instant::now() + total;
    while !SHUTDOWN.load(Ordering::Relaxed) {
        let now = Instant::now();
        if now >= deadline {
            break;
        }
        std::thread::sleep((deadline - now).min(Duration::from_millis(100)));
    }
}

fn main() {
    install_signal_handlers();

    let args: Vec<String> = std::env::args().skip(1).collect();
    let cfg = match load_config(&args) {
        Ok(c) => c,
        Err(err) => {
            eprintln!("[rust-judge] config error: {err}");
            std::process::exit(1);
        }
    };

    let slots = match build_worker_slots(&cfg) {
        Ok(s) => s,
        Err(err) => {
            eprintln!("[rust-judge] invalid worker configuration: {err}");
            std::process::exit(1);
        }
    };

    if cfg.key.is_empty() && cfg.worker_keys.is_empty() {
        eprintln!("[rust-judge] warning: auth key is empty (set key in judge.yml or JUDGE_KEY)");
    }

    let executors = Arc::new(detect_executors());
    let sandbox_actual = resolve_sandbox_mode(cfg.sandbox);
    if sandbox_actual == SandboxMode::Isolate {
        for slot in &slots {
            for box_id in [slot.submission_box, slot.aux_box] {
                if let Err(err) = verify_isolate_working(box_id) {
                    eprintln!(
                        "[rust-judge] error: isolate sandbox verification failed for worker '{}' box {}: {err}. Install/configure ioi/isolate (or run via Docker rust-judge image), or pass `--sandbox direct` / `JUDGE_SANDBOX=direct` explicitly for local non-isolated dev testing.",
                        slot.id, box_id
                    );
                    std::process::exit(1);
                }
            }
        }
    }
    if sandbox_actual == SandboxMode::Direct {
        eprintln!(
            "[rust-judge] WARNING: running in unsafe Direct mode without filesystem/network/syscall isolation"
        );
    }

    let max_compiles = cfg.effective_max_compiles();
    let max_runs = cfg.effective_max_runs();
    let compile_cpus = if cfg.cpu_pinning && !cfg.compile_cpus.is_empty() {
        Some(cfg.compile_cpus.clone())
    } else {
        None
    };
    let limits = Arc::new(SharedLimits::new(max_compiles, max_runs, compile_cpus));

    eprintln!(
        "[rust-judge] starting {} worker(s) bridge={}:{} sandbox={:?} max_compiles={} max_runs={} boxes=[{}..{}) executors={:?}",
        slots.len(),
        cfg.bridge_host,
        cfg.bridge_port,
        sandbox_actual,
        max_compiles,
        max_runs,
        cfg.box_id_base,
        cfg.box_id_base + (slots.len() as u32) * 2,
        executors.keys().collect::<Vec<_>>()
    );

    let mut handles = Vec::with_capacity(slots.len());
    for slot in slots {
        let worker_cfg = cfg.for_worker_slot(&slot);
        let executors = Arc::clone(&executors);
        let limits = Arc::clone(&limits);
        let handle = std::thread::spawn(move || {
            run_worker_loop(worker_cfg, slot, executors, limits);
        });
        handles.push(handle);
    }

    for h in handles {
        let _ = h.join();
    }
    eprintln!("[rust-judge] all workers stopped cleanly");
}

fn run_worker_loop(
    cfg: JudgeConfig,
    slot: WorkerSlot,
    executors: Arc<BTreeMap<String, Vec<Value>>>,
    limits: Arc<SharedLimits>,
) {
    let mut backoff = Duration::from_secs(1);
    while !SHUTDOWN.load(Ordering::Relaxed) {
        match run_session(&cfg, &slot, &executors, &limits) {
            Ok(()) => {
                if !SHUTDOWN.load(Ordering::Relaxed) {
                    eprintln!("[rust-judge:{}] session ended cleanly", slot.id);
                }
                backoff = Duration::from_secs(1);
            }
            Err(err) => {
                if SHUTDOWN.load(Ordering::Relaxed) {
                    break;
                }
                eprintln!(
                    "[rust-judge:{}] connection error: {err}; reconnecting in {:?}",
                    slot.id, backoff
                );
            }
        }
        if SHUTDOWN.load(Ordering::Relaxed) {
            break;
        }
        sleep_with_shutdown(backoff);
        backoff = (backoff * 2).min(Duration::from_secs(15));
    }
}

fn run_session(
    cfg: &JudgeConfig,
    slot: &WorkerSlot,
    executors: &BTreeMap<String, Vec<Value>>,
    limits: &Arc<SharedLimits>,
) -> Result<()> {
    let addr = format!("{}:{}", cfg.bridge_host, cfg.bridge_port);
    let stream = TcpStream::connect(&addr).with_context(|| format!("connect to {}", addr))?;
    run_session_stream(stream, cfg, slot, executors, limits)
}

fn run_session_stream(
    stream: TcpStream,
    cfg: &JudgeConfig,
    slot: &WorkerSlot,
    executors: &BTreeMap<String, Vec<Value>>,
    limits: &Arc<SharedLimits>,
) -> Result<()> {
    let (mut reader, writer) = split_stream(stream)?;
    reader
        .set_read_timeout(Some(Duration::from_millis(500)))
        .context("set socket read timeout")?;

    let initial_problems = scan_problems(&cfg.problem_roots);
    let executor_flags = executor_flags_map();
    writer.send(&packet_handshake_with_flags(
        &cfg.id,
        &cfg.key,
        &initial_problems,
        executors,
        &executor_flags,
    ))?;

    let ack = reader.recv().context("await handshake-success")?;
    if ack["name"].as_str() != Some("handshake-success") {
        bail!("unexpected handshake reply: {}", ack);
    }
    eprintln!(
        "[rust-judge:{}] authenticated ({} problems, boxes={}/{}, cpu={:?})",
        slot.id,
        initial_problems.len(),
        slot.submission_box,
        slot.aux_box,
        slot.pinned_cpu
    );

    let stop_watcher = Arc::new(AtomicBool::new(false));
    let watcher = spawn_problem_watcher(
        cfg.clone(),
        writer.clone(),
        initial_problems,
        Arc::clone(&stop_watcher),
    );

    let active_abort: Arc<Mutex<Option<Arc<AtomicBool>>>> = Arc::new(Mutex::new(None));
    let mut active_handle: Option<std::thread::JoinHandle<()>> = None;

    let session_res = loop {
        if SHUTDOWN.load(Ordering::Relaxed) {
            break Ok(());
        }

        if let Some(ref handle) = active_handle {
            if handle.is_finished() {
                if let Some(h) = active_handle.take() {
                    let _ = h.join();
                }
            }
        }

        let pkt = match reader.recv_or_timeout() {
            Ok(Some(p)) => p,
            Ok(None) => continue,
            Err(err) => break Err(err),
        };

        let name = pkt["name"].as_str().unwrap_or("");
        match name {
            "ping" => {
                let when = pkt["when"].as_f64().unwrap_or(0.0);
                let load = read_system_load_avg();
                if let Err(err) = writer.send(&packet_ping_response(when, load)) {
                    break Err(err);
                }
            }
            "submission-request" => {
                if let Some(h) = active_handle.take() {
                    let _ = h.join();
                }
                let abort_flag = Arc::new(AtomicBool::new(false));
                if let Ok(mut guard) = active_abort.lock() {
                    *guard = Some(Arc::clone(&abort_flag));
                }
                let cfg_clone = cfg.clone();
                let writer_clone = writer.clone();
                let abort_slot = Arc::clone(&active_abort);
                let limits_clone = Arc::clone(limits);
                active_handle = Some(std::thread::spawn(move || {
                    grade_submission_with_limits(
                        &cfg_clone,
                        &writer_clone,
                        &pkt,
                        abort_flag,
                        Some(&limits_clone),
                    );
                    if let Ok(mut guard) = abort_slot.lock() {
                        *guard = None;
                    }
                }));
            }
            "terminate-submission" => {
                if let Ok(guard) = active_abort.lock() {
                    if let Some(ref flag) = *guard {
                        flag.store(true, Ordering::Relaxed);
                    }
                }
            }
            "disconnect" => {
                break Ok(());
            }
            other => {
                eprintln!("[rust-judge:{}] ignoring packet '{}'", slot.id, other);
            }
        }
    };

    stop_watcher.store(true, Ordering::Relaxed);

    // Wait gracefully for any in-flight submission on this worker to finish,
    // aborting if shutdown_timeout_sec expires.
    if let Some(handle) = active_handle {
        let timeout = Duration::from_secs(cfg.shutdown_timeout_sec);
        let deadline = Instant::now() + timeout;
        let mut aborted_for_timeout = false;
        while !handle.is_finished() {
            if !aborted_for_timeout && Instant::now() >= deadline {
                if let Ok(guard) = active_abort.lock() {
                    if let Some(ref flag) = *guard {
                        flag.store(true, Ordering::Relaxed);
                    }
                }
                aborted_for_timeout = true;
            }
            std::thread::sleep(Duration::from_millis(50));
        }
        let _ = handle.join();
    }
    let _ = watcher;

    session_res
}

fn spawn_problem_watcher(
    cfg: JudgeConfig,
    writer: PacketWriter,
    mut last: Vec<(String, f64)>,
    stop: Arc<AtomicBool>,
) -> std::thread::JoinHandle<()> {
    std::thread::spawn(move || {
        while !stop.load(Ordering::Relaxed) && !SHUTDOWN.load(Ordering::Relaxed) {
            for _ in 0..20 {
                if stop.load(Ordering::Relaxed) || SHUTDOWN.load(Ordering::Relaxed) {
                    return;
                }
                std::thread::sleep(Duration::from_millis(500));
            }
            let current = scan_problems(&cfg.problem_roots);
            if current != last {
                if writer.send(&packet_supported_problems(&current)).is_err() {
                    break;
                }
                last = current;
            }
        }
    })
}

#[cfg(test)]
mod tests {
    use super::*;
    use rust_judge::pool::build_worker_slots;
    use serde_json::json;
    use std::fs;
    use std::net::{Shutdown, TcpListener};
    use std::time::{SystemTime, UNIX_EPOCH};

    #[test]
    fn ping_send_error_waits_for_active_grade_before_session_exit() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-ping-cleanup-{}", nanos));
        let prob = root.join("slow_ping");
        fs::create_dir_all(&prob).unwrap();
        let done1_marker = root.join("grade1_done.txt");
        let start2_marker = root.join("grade2_saw_done1.txt");

        fs::write(prob.join("1.in"), "1\n").unwrap();
        fs::write(prob.join("1.out"), "ok\n").unwrap();
        fs::write(
            prob.join("init.yml"),
            "test_cases:\n- {in: 1.in, out: 1.out, points: 100}\n",
        )
        .unwrap();

        let cfg = JudgeConfig {
            id: "w-ping".into(),
            key: "k-ping".into(),
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            workers: 1,
            shutdown_timeout_sec: 10,
            ..Default::default()
        };
        let slot = build_worker_slots(&cfg).unwrap().into_iter().next().unwrap();
        let executors = Arc::new(detect_executors());
        let limits = Arc::new(SharedLimits::new(1, 1, None));

        let listener = TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = listener.local_addr().unwrap();

        // Session 1: fail ping send mid-grade via Shutdown::Write.
        let client1 = TcpStream::connect(addr).unwrap();
        let client1_shutdown = client1.try_clone().unwrap();
        let (server1, _) = listener.accept().unwrap();

        let cfg1 = cfg.clone();
        let slot1 = slot.clone();
        let exec1 = Arc::clone(&executors);
        let lim1 = Arc::clone(&limits);
        let handle1 = std::thread::spawn(move || {
            run_session_stream(client1, &cfg1, &slot1, &exec1, &lim1)
        });

        let (mut srv_reader1, srv_writer1) = split_stream(server1).unwrap();
        let hs = srv_reader1.recv().unwrap();
        assert_eq!(hs["name"], "handshake");
        srv_writer1.send(&json!({"name": "handshake-success"})).unwrap();

        let src1 = format!(
            "import time\ntime.sleep(0.35)\nopen({:?}, 'w').write('done')\nprint('ok')\n",
            done1_marker.to_string_lossy()
        );
        srv_writer1
            .send(&json!({
                "name": "submission-request",
                "submission-id": 1001,
                "problem-id": "slow_ping",
                "language": "PY3",
                "source": src1,
                "time-limit": 3.0,
                "memory-limit": 262144
            }))
            .unwrap();

        // Wait until grading-begin arrives (meaning grade_inner is actively running test 1).
        loop {
            let pkt = srv_reader1.recv().unwrap();
            if pkt["name"] == "grading-begin" {
                break;
            }
        }
        assert!(
            !done1_marker.exists(),
            "submission 1 should still be mid-grade when grading-begin arrives"
        );

        // Break client's write half, then send ping so writer.send(ping-response) fails.
        client1_shutdown.shutdown(Shutdown::Write).unwrap();
        srv_writer1.send(&json!({"name": "ping", "when": 1.0})).unwrap();

        let res1 = handle1.join().unwrap();
        assert!(res1.is_err(), "ping send failure must return Err");
        assert!(
            done1_marker.exists(),
            "run_session_stream must join active grading thread before returning on ping send error"
        );

        // Session 2 on the exact same WorkerSlot must start strictly after session 1 finished.
        let client2 = TcpStream::connect(addr).unwrap();
        let (server2, _) = listener.accept().unwrap();
        let cfg2 = cfg.clone();
        let slot2 = slot.clone();
        let exec2 = Arc::clone(&executors);
        let lim2 = Arc::clone(&limits);
        let handle2 = std::thread::spawn(move || {
            run_session_stream(client2, &cfg2, &slot2, &exec2, &lim2)
        });

        let (mut srv_reader2, srv_writer2) = split_stream(server2).unwrap();
        let hs2 = srv_reader2.recv().unwrap();
        assert_eq!(hs2["name"], "handshake");
        srv_writer2.send(&json!({"name": "handshake-success"})).unwrap();

        let src2 = format!(
            "import os\nseen = os.path.exists({:?})\nopen({:?}, 'w').write('1' if seen else '0')\nprint('ok')\n",
            done1_marker.to_string_lossy(),
            start2_marker.to_string_lossy()
        );
        srv_writer2
            .send(&json!({
                "name": "submission-request",
                "submission-id": 1002,
                "problem-id": "slow_ping",
                "language": "PY3",
                "source": src2,
                "time-limit": 3.0,
                "memory-limit": 262144
            }))
            .unwrap();

        let mut saw_ac = false;
        loop {
            let pkt = srv_reader2.recv().unwrap();
            if pkt["name"] == "test-case-status" {
                assert_eq!(pkt["cases"][0]["status"], 0);
                saw_ac = true;
            } else if pkt["name"] == "grading-end" {
                break;
            }
        }
        assert!(saw_ac);
        srv_writer2.send(&json!({"name": "disconnect"})).unwrap();
        handle2.join().unwrap().unwrap();

        assert_eq!(fs::read_to_string(&start2_marker).unwrap(), "1");
        let _ = fs::remove_dir_all(&root);
    }
}
