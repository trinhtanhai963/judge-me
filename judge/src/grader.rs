use crate::checker::{
    check_output, interpret_checker_exit, run_custom_checker_with_args,
    stage_compiled_checker_to_work_dir,
};
use crate::config::{find_problem_dir, JudgeConfig};
use crate::executors::{
    compile_submission_with_cpus, find_executor, stage_grader_entries, CompileResult, RunTemplate,
};
use crate::inityml::{
    open_problem_archive, read_test_file_with_zip, ProblemInit, SingleCase, TestItem,
};
use crate::pool::SharedLimits;
use crate::protocol::{
    packet_batch_begin, packet_batch_end, packet_compile_error, packet_compile_message,
    packet_grading_begin, packet_grading_end, packet_internal_error,
    packet_submission_acknowledged, packet_submission_terminated, packet_test_case_status,
    PacketSink, FLAG_MLE, FLAG_OLE, FLAG_RTE, FLAG_SC, FLAG_TLE, FLAG_WA,
};
use crate::sandbox::{run_interactive_case, run_test_case, InteractiveSpec, RunSpec};
use crate::zipread::ZipArchive;
use anyhow::{Context, Result};
use serde_json::Value;
use std::fs;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::Arc;
use std::time::{SystemTime, UNIX_EPOCH};

const DEFAULT_OUTPUT_LIMIT: usize = 16 * 1024 * 1024;
const PREVIEW_OUTPUT_LIMIT: usize = 256;

pub fn grade_submission(
    cfg: &JudgeConfig,
    sink: &dyn PacketSink,
    packet: &Value,
    abort_flag: Arc<AtomicBool>,
) {
    grade_submission_with_limits(cfg, sink, packet, abort_flag, None);
}

pub fn grade_submission_with_limits(
    cfg: &JudgeConfig,
    sink: &dyn PacketSink,
    packet: &Value,
    abort_flag: Arc<AtomicBool>,
    limits: Option<&SharedLimits>,
) {
    let submission_id = packet["submission-id"].as_i64().unwrap_or(0);
    if submission_id <= 0 {
        return;
    }

    if let Err(err) = sink.send(&packet_submission_acknowledged(submission_id)) {
        eprintln!("[judge] failed to send submission-acknowledged: {err}");
        return;
    }

    if let Err(err) = grade_inner(cfg, sink, packet, submission_id, abort_flag, limits) {
        let _ = sink.send(&packet_internal_error(submission_id, &format!("{err:#}")));
    }
}

fn grade_inner(
    cfg: &JudgeConfig,
    sink: &dyn PacketSink,
    packet: &Value,
    submission_id: i64,
    abort_flag: Arc<AtomicBool>,
    limits: Option<&SharedLimits>,
) -> Result<()> {
    let problem_code = packet["problem-id"]
        .as_str()
        .context("missing problem-id")?;
    let language = packet["language"].as_str().context("missing language")?;
    let source = packet["source"].as_str().unwrap_or("");
    let time_limit = packet["time-limit"].as_f64().unwrap_or(1.0).max(0.05);
    let memory_limit_kb = packet["memory-limit"]
        .as_f64()
        .unwrap_or(262144.0)
        .max(16384.0) as usize;
    let short_circuit = packet["short-circuit"].as_bool().unwrap_or(false);
    let pretests_only = packet["meta"]["pretests-only"].as_bool().unwrap_or(false);

    let problem_dir = find_problem_dir(&cfg.problem_roots, problem_code)
        .with_context(|| format!("problem '{}' not found on judge", problem_code))?;
    let init_raw = fs::read_to_string(problem_dir.join("init.yml"))
        .with_context(|| format!("read {}/init.yml", problem_code))?;
    let init = ProblemInit::parse(&init_raw)?;

    let exec_spec = find_executor(language)
        .with_context(|| format!("unsupported language '{}'", language))?;
    let is_output_only = init.output_only || matches!(exec_spec.run_cmd, RunTemplate::OutputOnly);

    let work_dir = make_temp_work_dir(submission_id)?;
    let _cleanup = TempDirGuard(work_dir.clone());

    let archive = open_problem_archive(&problem_dir, init.archive.as_deref())?;
    let custom_checker_bin = if let Some(ref chk_rel) = init.custom_checker {
        Some(stage_compiled_checker_to_work_dir(
            &problem_dir,
            chk_rel,
            &work_dir,
            "checker",
            cfg.sandbox,
            cfg.aux_box_id,
            cfg.checker_cache_dir.as_deref(),
            cfg.checker_cache_max_bytes,
            cfg.checker_cache_max_entries,
            limits,
        )?)
    } else {
        None
    };
    let interactor_bin = if let Some(ref int_rel) = init.interactor {
        Some(stage_compiled_checker_to_work_dir(
            &problem_dir,
            int_rel,
            &work_dir,
            "interactor",
            cfg.sandbox,
            cfg.aux_box_id,
            cfg.checker_cache_dir.as_deref(),
            cfg.checker_cache_max_bytes,
            cfg.checker_cache_max_entries,
            limits,
        )?)
    } else {
        None
    };

    if !is_output_only {
        let grader_entries = init.grader_entries();
        if !grader_entries.is_empty() {
            stage_grader_entries(&problem_dir, &grader_entries, &work_dir, exec_spec.source_file)?;
        }
        let _compile_permit = limits.map(|l| l.acquire_compile());
        let compile_cpus = limits.and_then(|l| l.compile_cpus.as_deref());
        let compile_result = compile_submission_with_cpus(
            exec_spec,
            &work_dir,
            source,
            cfg.sandbox,
            cfg.isolate_box_id,
            compile_cpus,
        )?;
        drop(_compile_permit);
        match compile_result {
            CompileResult::Error { log } => {
                sink.send(&packet_compile_error(submission_id, &log))?;
                return Ok(());
            }
            CompileResult::Ok { warning } => {
                if !warning.is_empty() {
                    sink.send(&packet_compile_message(submission_id, &warning))?;
                }
            }
        }
    }

    if abort_flag.load(Ordering::Relaxed) {
        sink.send(&packet_submission_terminated(submission_id))?;
        return Ok(());
    }

    let has_pretests = has_any_pretest(&init.test_cases);
    let pretested = pretests_only && has_pretests;
    sink.send(&packet_grading_begin(submission_id, pretested))?;

    let mut position = 0usize;
    let mut terminated = false;
    let mut global_sc = false;

    for item in &init.test_cases {
        if abort_flag.load(Ordering::Relaxed) {
            terminated = true;
            break;
        }

        match item {
            TestItem::Single(case) => {
                if pretested && !case.is_pretest {
                    continue;
                }
                position += 1;
                if global_sc {
                    sink.send(&packet_test_case_status(
                        submission_id,
                        position,
                        FLAG_SC,
                        0.0,
                        0.0,
                        0.0,
                        case.points,
                        "",
                        "",
                        "",
                    ))?;
                    continue;
                }
                let passed = run_single_case(
                    cfg,
                    sink,
                    &problem_dir,
                    &init,
                    archive.as_ref(),
                    custom_checker_bin.as_deref(),
                    interactor_bin.as_deref(),
                    is_output_only,
                    source,
                    exec_spec,
                    &work_dir,
                    submission_id,
                    position,
                    case,
                    case.points,
                    time_limit,
                    memory_limit_kb,
                    &abort_flag,
                    limits,
                )?;
                if abort_flag.load(Ordering::Relaxed) {
                    terminated = true;
                    break;
                }
                if !passed && short_circuit {
                    global_sc = true;
                }
            }
            TestItem::Batch {
                points,
                is_pretest,
                cases,
            } => {
                if pretested && !*is_pretest {
                    continue;
                }
                sink.send(&packet_batch_begin(submission_id))?;
                let mut batch_failed = global_sc;
                for case in cases {
                    if abort_flag.load(Ordering::Relaxed) {
                        terminated = true;
                        break;
                    }
                    position += 1;
                    if batch_failed {
                        sink.send(&packet_test_case_status(
                            submission_id,
                            position,
                            FLAG_SC,
                            0.0,
                            0.0,
                            0.0,
                            *points,
                            "",
                            "",
                            "",
                        ))?;
                        continue;
                    }
                    let passed = run_single_case(
                        cfg,
                        sink,
                        &problem_dir,
                        &init,
                        archive.as_ref(),
                        custom_checker_bin.as_deref(),
                        interactor_bin.as_deref(),
                        is_output_only,
                        source,
                        exec_spec,
                        &work_dir,
                        submission_id,
                        position,
                        case,
                        *points,
                        time_limit,
                        memory_limit_kb,
                        &abort_flag,
                        limits,
                    )?;
                    if abort_flag.load(Ordering::Relaxed) {
                        terminated = true;
                        break;
                    }
                    if !passed {
                        batch_failed = true;
                    }
                }
                sink.send(&packet_batch_end(submission_id))?;
                if terminated {
                    break;
                }
                if batch_failed && short_circuit {
                    global_sc = true;
                }
            }
        }
    }

    if terminated {
        sink.send(&packet_submission_terminated(submission_id))?;
    } else {
        sink.send(&packet_grading_end(submission_id))?;
    }
    Ok(())
}

#[allow(clippy::too_many_arguments)]
fn run_single_case(
    cfg: &JudgeConfig,
    sink: &dyn PacketSink,
    problem_dir: &Path,
    init: &ProblemInit,
    archive: Option<&ZipArchive>,
    custom_checker_bin: Option<&Path>,
    interactor_bin: Option<&Path>,
    is_output_only: bool,
    source: &str,
    exec_spec: &crate::executors::ExecutorSpec,
    work_dir: &Path,
    submission_id: i64,
    position: usize,
    case: &SingleCase,
    total_points: f64,
    time_limit: f64,
    memory_limit_kb: usize,
    abort_flag: &Arc<AtomicBool>,
    limits: Option<&SharedLimits>,
) -> Result<bool> {
    let stdin_data = read_test_file_with_zip(
        problem_dir,
        archive,
        init.archive.as_deref(),
        &case.input_file,
    )?;

    let out_limit = case
        .output_limit
        .or(init.output_limit_length)
        .unwrap_or(DEFAULT_OUTPUT_LIMIT);

    let mut status = 0i32;
    let mut points = 0.0f64;
    let mut feedback = String::new();
    let time_sec: f64;
    let memory_kb: f64;
    let preview_bytes: Vec<u8>;

    if is_output_only {
        time_sec = 0.0;
        memory_kb = 0.0;
        let actual = source.as_bytes();
        let expected_data = read_test_file_with_zip(
            problem_dir,
            archive,
            init.archive.as_deref(),
            &case.output_file,
        )?;
        if let Some(chk_bin) = custom_checker_bin {
            let chk_args = case.checker_args.as_deref().unwrap_or(&init.checker_args);
            let _chk_permit = limits.map(|l| l.acquire_run());
            let chk = run_custom_checker_with_args(
                chk_bin,
                &stdin_data,
                actual,
                &expected_data,
                chk_args,
                cfg.sandbox,
                cfg.aux_box_id,
            )?;
            drop(_chk_permit);
            if let Some(err) = chk.internal_error {
                anyhow::bail!("{}", err);
            }
            if let Some(ratio) = chk.partial_ratio {
                points = total_points * ratio;
                if !chk.passed {
                    status |= FLAG_WA;
                }
            } else if chk.passed {
                points = total_points;
            } else {
                status |= FLAG_WA;
            }
            feedback = chk.feedback;
        } else {
            let checker = case.checker.as_deref().unwrap_or(&init.checker);
            let check = check_output(checker, &expected_data, actual);
            if check.passed {
                points = total_points;
            } else {
                status |= FLAG_WA;
                feedback = check.feedback;
            }
        }
        let end = actual.len().min(PREVIEW_OUTPUT_LIMIT);
        preview_bytes = actual[..end].to_vec();
    } else if let Some(int_bin) = interactor_bin {
        let expected_data = read_test_file_with_zip(
            problem_dir,
            archive,
            init.archive.as_deref(),
            &case.output_file,
        )?;
        let _run_permit = limits.map(|l| l.acquire_run());
        let res = run_interactive_case(&InteractiveSpec {
            compile_dir: work_dir,
            spec: exec_spec,
            interactor_bin: int_bin,
            stdin_data: &stdin_data,
            expected_data: &expected_data,
            time_limit_sec: time_limit,
            memory_limit_kb,
            output_limit_bytes: out_limit,
            sandbox_mode: cfg.sandbox,
            isolate_box_id: cfg.isolate_box_id,
            aux_box_id: cfg.aux_box_id,
            pinned_cpu: cfg.pinned_cpu,
            abort_flag: Arc::clone(abort_flag),
        })?;
        drop(_run_permit);
        if res.user.aborted {
            return Ok(false);
        }
        if let Some(msg) = res.internal_error {
            anyhow::bail!("{}", msg);
        }
        time_sec = res.user.time_sec;
        memory_kb = res.user.memory_kb;
        preview_bytes = Vec::new();
        if res.user.tle {
            status |= FLAG_TLE;
        } else if res.user.mle {
            status |= FLAG_MLE;
        } else if res.user.ole {
            status |= FLAG_OLE;
        } else {
            let chk = interpret_checker_exit(res.interactor_exit, &res.interactor_feedback);
            if let Some(err) = chk.internal_error {
                anyhow::bail!("{}", err);
            }
            if let Some(ratio) = chk.partial_ratio {
                points = total_points * ratio;
                if !chk.passed {
                    status |= FLAG_WA;
                }
            } else if chk.passed && !res.user.runtime_error {
                points = total_points;
            } else if res.user.runtime_error && res.interactor_exit == Some(0) {
                status |= FLAG_RTE;
            } else {
                status |= FLAG_WA;
            }
            feedback = chk.feedback;
        }
    } else {
        let _run_permit = limits.map(|l| l.acquire_run());
        let outcome = run_test_case(&RunSpec {
            compile_dir: work_dir,
            spec: exec_spec,
            stdin_data: &stdin_data,
            file_io: init.file_io.as_ref(),
            time_limit_sec: time_limit,
            memory_limit_kb,
            output_limit_bytes: out_limit,
            sandbox_mode: cfg.sandbox,
            isolate_box_id: cfg.isolate_box_id,
            pinned_cpu: cfg.pinned_cpu,
            abort_flag: Arc::clone(abort_flag),
        })?;
        drop(_run_permit);

        if outcome.aborted {
            return Ok(false);
        }
        if let Some(msg) = outcome.internal_error {
            anyhow::bail!("{}", msg);
        }

        time_sec = outcome.time_sec;
        memory_kb = outcome.memory_kb;
        let preview_end = outcome.stdout.len().min(PREVIEW_OUTPUT_LIMIT);
        preview_bytes = outcome.stdout[..preview_end].to_vec();

        if outcome.tle {
            status |= FLAG_TLE;
        } else if outcome.mle {
            status |= FLAG_MLE;
        } else if outcome.ole {
            status |= FLAG_OLE;
        } else if outcome.runtime_error {
            status |= FLAG_RTE;
            if let Some(sig) = outcome.signal {
                feedback = format!("signal {}", sig);
            } else if let Some(code) = outcome.exit_code {
                feedback = format!("exit code {}", code);
            }
        } else {
            let expected_data = read_test_file_with_zip(
                problem_dir,
                archive,
                init.archive.as_deref(),
                &case.output_file,
            )?;
            if let Some(chk_bin) = custom_checker_bin {
                let chk_args = case.checker_args.as_deref().unwrap_or(&init.checker_args);
                let _chk_permit = limits.map(|l| l.acquire_run());
                let chk = run_custom_checker_with_args(
                    chk_bin,
                    &stdin_data,
                    &outcome.stdout,
                    &expected_data,
                    chk_args,
                    cfg.sandbox,
                    cfg.aux_box_id,
                )?;
                drop(_chk_permit);
                if let Some(err) = chk.internal_error {
                    anyhow::bail!("{}", err);
                }
                if let Some(ratio) = chk.partial_ratio {
                    points = total_points * ratio;
                    if !chk.passed {
                        status |= FLAG_WA;
                    }
                } else if chk.passed {
                    points = total_points;
                } else {
                    status |= FLAG_WA;
                }
                feedback = chk.feedback;
            } else {
                let checker = case.checker.as_deref().unwrap_or(&init.checker);
                let check = check_output(checker, &expected_data, &outcome.stdout);
                if check.passed {
                    points = total_points;
                } else {
                    status |= FLAG_WA;
                    feedback = check.feedback;
                }
            }
        }
    }

    let output_preview = String::from_utf8_lossy(&preview_bytes).to_string();

    sink.send(&packet_test_case_status(
        submission_id,
        position,
        status,
        time_sec,
        memory_kb,
        points,
        total_points,
        &feedback,
        "",
        &output_preview,
    ))?;

    Ok(status == 0)
}

fn has_any_pretest(items: &[TestItem]) -> bool {
    items.iter().any(|item| match item {
        TestItem::Single(c) => c.is_pretest,
        TestItem::Batch { is_pretest, .. } => *is_pretest,
    })
}

fn make_temp_work_dir(submission_id: i64) -> Result<PathBuf> {
    static WORK_DIR_SEQ: AtomicU64 = AtomicU64::new(0);
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let seq = WORK_DIR_SEQ.fetch_add(1, Ordering::Relaxed);
    let base = std::env::temp_dir();
    let abs_base = if base.is_absolute() {
        base
    } else {
        std::env::current_dir()
            .context("resolve current dir for temp work dir")?
            .join(base)
    };
    let dir = abs_base.join(format!(
        "rust-judge-{}-{}-{}-{}",
        submission_id,
        std::process::id(),
        nanos,
        seq
    ));
    fs::create_dir_all(&dir).context("create temp work dir")?;
    Ok(fs::canonicalize(&dir).unwrap_or(dir))
}

struct TempDirGuard(PathBuf);
impl Drop for TempDirGuard {
    fn drop(&mut self) {
        let _ = fs::remove_dir_all(&self.0);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::config::SandboxMode;
    use serde_json::json;
    use std::sync::Mutex;

    struct VecSink(Mutex<Vec<Value>>);
    impl PacketSink for VecSink {
        fn send(&self, packet: &Value) -> Result<()> {
            self.0.lock().unwrap().push(packet.clone());
            Ok(())
        }
    }

    #[test]
    fn grade_python_ac_and_wa_end_to_end() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-test-{}", nanos));
        let prob = root.join("aplusb");
        fs::create_dir_all(&prob).unwrap();
        fs::write(prob.join("1.in"), "2 3\n").unwrap();
        fs::write(prob.join("1.out"), "5\n").unwrap();
        fs::write(prob.join("2.in"), "10 20\n").unwrap();
        fs::write(prob.join("2.out"), "30\n").unwrap();
        fs::write(
            prob.join("init.yml"),
            "test_cases:\n- {in: 1.in, out: 1.out, point: 10}\n- {in: 2.in, out: 2.out, point: 10}\n",
        )
        .unwrap();

        let cfg = JudgeConfig {
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            ..Default::default()
        };

        // AC submission in Python 3
        let ac_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &ac_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 101,
                "problem-id": "aplusb",
                "language": "PY3",
                "source": "a, b = map(int, input().split())\nprint(a + b)\n",
                "time-limit": 2.0,
                "memory-limit": 262144,
                "short-circuit": false,
                "meta": {"pretests-only": false}
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let pkts = ac_sink.0.lock().unwrap();
        assert_eq!(pkts[0]["name"], "submission-acknowledged");
        assert_eq!(pkts[1]["name"], "grading-begin");
        assert_eq!(pkts[2]["name"], "test-case-status");
        assert_eq!(pkts[2]["cases"][0]["status"], 0);
        assert_eq!(pkts[2]["cases"][0]["points"], 10.0);
        assert_eq!(pkts[3]["cases"][0]["status"], 0);
        assert_eq!(pkts[4]["name"], "grading-end");

        // WA submission in Python 3
        let wa_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &wa_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 102,
                "problem-id": "aplusb",
                "language": "PY3",
                "source": "print(999)\n",
                "time-limit": 2.0,
                "memory-limit": 262144,
                "short-circuit": false,
                "meta": {"pretests-only": false}
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let wa_pkts = wa_sink.0.lock().unwrap();
        assert_eq!(wa_pkts[2]["cases"][0]["status"], FLAG_WA);
        assert_eq!(wa_pkts[2]["cases"][0]["points"], 0.0);

        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn grade_output_only_ac_and_wa() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-outonly-{}", nanos));
        let prob = root.join("outp");
        fs::create_dir_all(&prob).unwrap();
        fs::write(prob.join("1.in"), "").unwrap();
        fs::write(prob.join("1.out"), "42\n").unwrap();
        fs::write(
            prob.join("init.yml"),
            "output_only: true\ntest_cases:\n- {in: 1.in, out: 1.out, points: 100}\n",
        )
        .unwrap();

        let cfg = JudgeConfig {
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            ..Default::default()
        };

        let ac_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &ac_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 201,
                "problem-id": "outp",
                "language": "OUTPUT",
                "source": "42\n",
                "time-limit": 1.0,
                "memory-limit": 65536
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let pkts = ac_sink.0.lock().unwrap();
        assert_eq!(pkts[2]["name"], "test-case-status");
        assert_eq!(pkts[2]["cases"][0]["status"], 0);
        assert_eq!(pkts[2]["cases"][0]["points"], 100.0);

        let wa_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &wa_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 202,
                "problem-id": "outp",
                "language": "TEXT",
                "source": "41\n",
                "time-limit": 1.0,
                "memory-limit": 65536
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let wa_pkts = wa_sink.0.lock().unwrap();
        assert_eq!(wa_pkts[2]["cases"][0]["status"], FLAG_WA);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn grade_interactive_guess_number_ac_and_wa() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-inttest-{}", nanos));
        let prob = root.join("guess");
        fs::create_dir_all(&prob).unwrap();
        fs::write(prob.join("1.in"), "7\n").unwrap();
        fs::write(prob.join("1.out"), "7\n").unwrap();
        fs::write(
            prob.join("interactor.py"),
            "import sys\nsecret=int(open(sys.argv[1]).read().strip())\nprint('START', flush=True)\nguess=int(sys.stdin.readline().strip())\nif guess==secret:\n    print('OK', flush=True)\n    sys.exit(0)\nsys.stderr.write(f'wrong guess {guess}\\n')\nsys.exit(1)\n",
        )
        .unwrap();
        fs::write(
            prob.join("init.yml"),
            "interactor: interactor.py\ntest_cases:\n- {in: 1.in, out: 1.out, points: 100}\n",
        )
        .unwrap();

        let cfg = JudgeConfig {
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            ..Default::default()
        };

        let ac_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &ac_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 301,
                "problem-id": "guess",
                "language": "PY3",
                "source": "import sys\n_=sys.stdin.readline()\nprint(7, flush=True)\n",
                "time-limit": 2.0,
                "memory-limit": 131072
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let pkts = ac_sink.0.lock().unwrap();
        assert_eq!(pkts[2]["name"], "test-case-status");
        assert_eq!(pkts[2]["cases"][0]["status"], 0);
        assert_eq!(pkts[2]["cases"][0]["points"], 100.0);

        let wa_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &wa_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 302,
                "problem-id": "guess",
                "language": "PY3",
                "source": "import sys\n_=sys.stdin.readline()\nprint(99, flush=True)\n",
                "time-limit": 2.0,
                "memory-limit": 131072
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let wa_pkts = wa_sink.0.lock().unwrap();
        assert_eq!(wa_pkts[2]["cases"][0]["status"], FLAG_WA);
        let _ = fs::remove_dir_all(&root);
    }

    #[test]
    fn grade_cpp_ioi_custom_grader_ac_wa_and_batch_short_circuit() {
        if crate::sandbox::find_in_path("g++").is_none() {
            eprintln!("skipping C++ IOI grader test: g++ missing");
            return;
        }
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-ioi-{}", nanos));
        let prob = root.join("ioisum");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(prob.join("1.in"), "2 3\n").unwrap();
        fs::write(prob.join("1.out"), "5\n").unwrap();
        fs::write(prob.join("2.in"), "10 20\n").unwrap();
        fs::write(prob.join("2.out"), "30\n").unwrap();
        fs::write(prob.join("3.in"), "-4 9\n").unwrap();
        fs::write(prob.join("3.out"), "5\n").unwrap();

        fs::write(prob.join("stub.h"), "#pragma once\nint solve(int a, int b);\n").unwrap();
        fs::write(
            prob.join("grader.cpp"),
            r#"
#include "stub.h"
#include <iostream>
int main() {
    int a, b;
    if (!(std::cin >> a >> b)) return 0;
    std::cout << solve(a, b) << "\n";
    return 0;
}
"#,
        )
        .unwrap();
        fs::write(
            prob.join("init.yml"),
            r#"
grader: grader.cpp
test_cases:
- points: 40
  batched:
  - in: 1.in
    out: 1.out
  - in: 2.in
    out: 2.out
- in: 3.in
  out: 3.out
  points: 60
"#,
        )
        .unwrap();

        let cfg = JudgeConfig {
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            ..Default::default()
        };

        // AC contestant defines only solve(int, int) without main().
        let ac_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &ac_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 401,
                "problem-id": "ioisum",
                "language": "CPP17",
                "source": "#include \"stub.h\"\nint solve(int a, int b) { return a + b; }\n",
                "time-limit": 2.0,
                "memory-limit": 262144,
                "short-circuit": true
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let ac_pkts = ac_sink.0.lock().unwrap();
        let ac_cases: Vec<&Value> = ac_pkts
            .iter()
            .filter(|p| p["name"] == "test-case-status")
            .collect();
        assert_eq!(ac_cases.len(), 3, "unexpected packets: {:?}", *ac_pkts);
        assert!(ac_cases.iter().all(|c| c["cases"][0]["status"] == 0));
        assert_eq!(ac_cases[2]["cases"][0]["points"], 60.0);

        // WA contestant fails case 1 -> case 2 and single case 3 are short-circuited (FLAG_SC).
        let wa_sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &wa_sink,
            &json!({
                "name": "submission-request",
                "submission-id": 402,
                "problem-id": "ioisum",
                "language": "CPP17",
                "source": "#include \"stub.h\"\nint solve(int a, int b) { return a - b; }\n",
                "time-limit": 2.0,
                "memory-limit": 262144,
                "short-circuit": true
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let wa_pkts = wa_sink.0.lock().unwrap();
        let wa_cases: Vec<&Value> = wa_pkts
            .iter()
            .filter(|p| p["name"] == "test-case-status")
            .collect();
        assert_eq!(wa_cases.len(), 3);
        assert_eq!(wa_cases[0]["cases"][0]["status"], FLAG_WA);
        assert_eq!(wa_cases[1]["cases"][0]["status"], FLAG_SC);
        assert_eq!(wa_cases[2]["cases"][0]["status"], FLAG_SC);
    }

    #[test]
    fn grade_interactive_deadlock_terminates_cleanly() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-deadlock-{}", nanos));
        let prob = root.join("deadlock");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(prob.join("1.in"), "0\n").unwrap();
        fs::write(prob.join("1.out"), "0\n").unwrap();
        fs::write(
            prob.join("interactor.py"),
            "import sys\n_ = sys.stdin.readline()\nsys.exit(0)\n",
        )
        .unwrap();
        fs::write(
            prob.join("init.yml"),
            "interactor: interactor.py\ntest_cases:\n- {in: 1.in, out: 1.out, points: 100}\n",
        )
        .unwrap();

        let cfg = JudgeConfig {
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            ..Default::default()
        };

        let start = std::time::Instant::now();
        let sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &sink,
            &json!({
                "name": "submission-request",
                "submission-id": 501,
                "problem-id": "deadlock",
                "language": "PY3",
                "source": "import sys\n_ = sys.stdin.readline()\nprint('done', flush=True)\n",
                "time-limit": 0.25,
                "memory-limit": 131072
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let elapsed = start.elapsed();
        assert!(elapsed.as_secs_f64() < 5.0, "deadlock hung for {:?}", elapsed);

        let pkts = sink.0.lock().unwrap();
        let case_pkt = pkts
            .iter()
            .find(|p| p["name"] == "test-case-status")
            .unwrap_or_else(|| panic!("expected test-case-status, got {:?}", *pkts));
        assert_eq!(case_pkt["cases"][0]["status"], FLAG_TLE);
    }

    #[test]
    fn grade_output_only_with_custom_checker_and_args() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-outchk-{}", nanos));
        let prob = root.join("outchk");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(prob.join("1.in"), "").unwrap();
        fs::write(prob.join("1.out"), "42\n").unwrap();
        fs::write(
            prob.join("chk.py"),
            "import sys\nratio = sys.argv[4] if len(sys.argv) > 4 else '0.0'\n\
             sys.stderr.write(f'points {ratio} partial\\n')\nsys.exit(7)\n",
        )
        .unwrap();
        fs::write(
            prob.join("init.yml"),
            "output_only: true\ncustom_checker: chk.py\nchecker_args: [\"0.5\"]\ntest_cases:\n- {in: 1.in, out: 1.out, points: 100}\n",
        )
        .unwrap();

        let cfg = JudgeConfig {
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            ..Default::default()
        };

        let sink = VecSink(Mutex::new(Vec::new()));
        grade_submission(
            &cfg,
            &sink,
            &json!({
                "name": "submission-request",
                "submission-id": 601,
                "problem-id": "outchk",
                "language": "OUTPUT",
                "source": "42\n",
                "time-limit": 1.0,
                "memory-limit": 65536
            }),
            Arc::new(AtomicBool::new(false)),
        );
        let pkts = sink.0.lock().unwrap();
        let case_pkt = pkts
            .iter()
            .find(|p| p["name"] == "test-case-status")
            .unwrap();
        assert_eq!(case_pkt["cases"][0]["points"], 50.0);
        assert_eq!(case_pkt["cases"][0]["status"], FLAG_WA);
    }

    #[test]
    #[ignore]
    fn isolate_smoke_enabled_languages() {
        if !crate::sandbox::is_isolate_available() {
            eprintln!("skipping isolate language smoke: isolate missing");
            return;
        }
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-isolang-{}", nanos));
        let prob = root.join("aplusb");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(prob.join("1.in"), "2 3\n").unwrap();
        fs::write(prob.join("1.out"), "5\n").unwrap();
        fs::write(
            prob.join("init.yml"),
            "test_cases:\n- {in: 1.in, out: 1.out, points: 100}\n",
        )
        .unwrap();

        let cfg = JudgeConfig {
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Isolate,
            isolate_box_id: 20,
            ..Default::default()
        };

        let samples: &[(&str, &str)] = &[
            ("C", "#include <stdio.h>\nint main(){int a,b;scanf(\"%d%d\",&a,&b);printf(\"%d\\n\",a+b);return 0;}\n"),
            ("CPP17", "#include <iostream>\nint main(){int a,b;std::cin>>a>>b;std::cout<<a+b<<\"\\n\";}\n"),
            ("CPP20", "#include <iostream>\nint main(){int a,b;std::cin>>a>>b;std::cout<<a+b<<\"\\n\";}\n"),
            ("PY3", "a,b=map(int,input().split());print(a+b)\n"),
            ("PYPY3", "a,b=map(int,input().split());print(a+b)\n"),
            ("JAVA", "import java.util.*; public class Main { public static void main(String[] a){ Scanner s=new Scanner(System.in); System.out.println(s.nextInt()+s.nextInt()); } }\n"),
            ("GO", "package main\nimport \"fmt\"\nfunc main(){var a,b int; fmt.Scan(&a,&b); fmt.Println(a+b)}\n"),
            ("RUST", "use std::io::*; fn main(){ let mut s=String::new(); stdin().read_to_string(&mut s).unwrap(); let mut it=s.split_whitespace().map(|x|x.parse::<i64>().unwrap()); println!(\"{}\", it.next().unwrap()+it.next().unwrap()); }\n"),
            ("PAS", "program p; var a,b:longint; begin read(a,b); writeln(a+b); end.\n"),
            ("NODE", "const fs=require('fs'); const [a,b]=fs.readFileSync(0,'utf8').trim().split(/\\s+/).map(Number); console.log(a+b);\n"),
            ("CS", "using System; class MainClass { static void Main(){ var p=Console.ReadLine().Split(); Console.WriteLine(int.Parse(p[0])+int.Parse(p[1])); } }\n"),
            ("KT", "import java.util.Scanner\nfun main(){ val s=Scanner(System.`in`); println(s.nextInt()+s.nextInt()) }\n"),
        ];

        let detected = crate::executors::detect_executors();
        for (lang, src) in samples {
            if !detected.contains_key(*lang) {
                continue;
            }
            let sink = VecSink(Mutex::new(Vec::new()));
            grade_submission(
                &cfg,
                &sink,
                &json!({
                    "name": "submission-request",
                    "submission-id": 700,
                    "problem-id": "aplusb",
                    "language": lang,
                    "source": src,
                    "time-limit": 3.0,
                    "memory-limit": 524288
                }),
                Arc::new(AtomicBool::new(false)),
            );
            let pkts = sink.0.lock().unwrap();
            let case_pkt = pkts
                .iter()
                .find(|p| p["name"] == "test-case-status")
                .unwrap_or_else(|| panic!("lang {} failed: {:?}", lang, *pkts));
            assert_eq!(case_pkt["cases"][0]["status"], 0, "lang {} did not AC: {:?}", lang, case_pkt);
        }
    }

    #[test]
    fn multi_worker_concurrent_grading_and_independent_abort() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-multiworker-{}", nanos));
        let prob = root.join("aplusb");
        fs::create_dir_all(&prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(prob.join("1.in"), "2 3\n").unwrap();
        fs::write(prob.join("1.out"), "5\n").unwrap();
        fs::write(
            prob.join("init.yml"),
            "test_cases:\n- {in: 1.in, out: 1.out, points: 100}\n",
        )
        .unwrap();

        let base_cfg = JudgeConfig {
            id: "node".into(),
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            workers: 4,
            box_id_base: 0,
            max_concurrent_compiles: 1,
            max_concurrent_runs: 4,
            ..Default::default()
        };
        let slots = crate::pool::build_worker_slots(&base_cfg).unwrap();
        let limits = Arc::new(SharedLimits::new(
            base_cfg.effective_max_compiles(),
            base_cfg.effective_max_runs(),
            None,
        ));

        let mut handles = Vec::new();
        for (i, slot) in slots.iter().enumerate() {
            let wcfg = base_cfg.for_worker_slot(slot);
            let limits = Arc::clone(&limits);
            let (lang, src) = if i % 2 == 0 {
                (
                    "CPP17",
                    "#include <iostream>\nint main(){int a,b;std::cin>>a>>b;std::cout<<a+b<<\"\\n\";}\n",
                )
            } else {
                ("PY3", "a,b=map(int,input().split());print(a+b)\n")
            };
            handles.push(std::thread::spawn(move || {
                let sink = VecSink(Mutex::new(Vec::new()));
                grade_submission_with_limits(
                    &wcfg,
                    &sink,
                    &json!({
                        "name": "submission-request",
                        "submission-id": 9000 + i,
                        "problem-id": "aplusb",
                        "language": lang,
                        "source": src,
                        "time-limit": 3.0,
                        "memory-limit": 262144
                    }),
                    Arc::new(AtomicBool::new(false)),
                    Some(&limits),
                );
                let pkts = sink.0.lock().unwrap();
                let case_pkt = pkts
                    .iter()
                    .find(|p| p["name"] == "test-case-status")
                    .unwrap_or_else(|| panic!("worker {} missing status: {:?}", i, *pkts));
                assert_eq!(case_pkt["cases"][0]["status"], 0, "worker {} did not AC", i);
                assert_eq!(pkts.last().unwrap()["name"], "grading-end");
            }));
        }
        for h in handles {
            h.join().unwrap();
        }

        // Independent abort: worker 0 aborted mid-sleep, worker 1 finishes AC.
        let abort0 = Arc::new(AtomicBool::new(false));
        let abort0_trigger = Arc::clone(&abort0);
        let cfg0 = base_cfg.for_worker_slot(&slots[0]);
        let cfg1 = base_cfg.for_worker_slot(&slots[1]);
        let limits0 = Arc::clone(&limits);
        let limits1 = Arc::clone(&limits);

        let h0 = std::thread::spawn(move || {
            let sink = VecSink(Mutex::new(Vec::new()));
            grade_submission_with_limits(
                &cfg0,
                &sink,
                &json!({
                    "name": "submission-request",
                    "submission-id": 9100,
                    "problem-id": "aplusb",
                    "language": "PY3",
                    "source": "import time\ntime.sleep(5)\nprint(5)\n",
                    "time-limit": 10.0,
                    "memory-limit": 262144
                }),
                abort0,
                Some(&limits0),
            );
            let out = sink.0.lock().unwrap().clone();
            out
        });

        let h1 = std::thread::spawn(move || {
            let sink = VecSink(Mutex::new(Vec::new()));
            grade_submission_with_limits(
                &cfg1,
                &sink,
                &json!({
                    "name": "submission-request",
                    "submission-id": 9101,
                    "problem-id": "aplusb",
                    "language": "PY3",
                    "source": "a,b=map(int,input().split());print(a+b)\n",
                    "time-limit": 3.0,
                    "memory-limit": 262144
                }),
                Arc::new(AtomicBool::new(false)),
                Some(&limits1),
            );
            let out = sink.0.lock().unwrap().clone();
            out
        });

        std::thread::sleep(std::time::Duration::from_millis(120));
        abort0_trigger.store(true, Ordering::Relaxed);

        let pkts0 = h0.join().unwrap();
        let pkts1 = h1.join().unwrap();
        assert_eq!(pkts0.last().unwrap()["name"], "submission-terminated");
        let case1 = pkts1
            .iter()
            .find(|p| p["name"] == "test-case-status")
            .unwrap();
        assert_eq!(case1["cases"][0]["status"], 0);
        assert_eq!(pkts1.last().unwrap()["name"], "grading-end");
    }

    #[test]
    fn alternating_jobs_with_single_entry_checker_cache_produce_no_ie() {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!("rust-judge-altcache-{}", nanos));
        let cache_dir = root.join("cache");
        let _guard = TempDirGuard(root.clone());

        let write_chk_prob = |code: &str, expected: &str, marker: &str| {
            let p = root.join(code);
            fs::create_dir_all(&p).unwrap();
            let mut yml = String::from("custom_checker: chk.py\ntest_cases:\n");
            for idx in 1..=5 {
                let in_name = format!("{idx}.in");
                let out_name = format!("{idx}.out");
                fs::write(p.join(&in_name), if idx == 1 { "first\n" } else { "next\n" }).unwrap();
                fs::write(p.join(&out_name), format!("{expected}\n")).unwrap();
                yml.push_str(&format!("- {{in: {in_name}, out: {out_name}, points: 20}}\n"));
            }
            fs::write(p.join("init.yml"), yml).unwrap();
            fs::write(
                p.join("chk.py"),
                format!(
                    "# {marker}\nimport sys\nout=open(sys.argv[2]).read().strip()\nans=open(sys.argv[3]).read().strip()\nsys.exit(0 if out==ans else 1)\n"
                ),
            )
            .unwrap();
        };

        let write_int_prob = |code: &str, secret: &str, marker: &str| {
            let p = root.join(code);
            fs::create_dir_all(&p).unwrap();
            let mut yml = String::from("interactor: interactor.py\ntest_cases:\n");
            for idx in 1..=3 {
                let in_name = format!("{idx}.in");
                let out_name = format!("{idx}.out");
                fs::write(p.join(&in_name), format!("{secret}\n")).unwrap();
                fs::write(p.join(&out_name), format!("{secret}\n")).unwrap();
                yml.push_str(&format!("- {{in: {in_name}, out: {out_name}, points: 25}}\n"));
            }
            fs::write(p.join("init.yml"), yml).unwrap();
            fs::write(
                p.join("interactor.py"),
                format!(
                    "# {marker}\nimport sys\nsecret=open(sys.argv[1]).read().strip()\nprint(secret, flush=True)\ng=sys.stdin.readline().strip()\nsys.exit(0 if g==secret else 1)\n"
                ),
            )
            .unwrap();
        };

        write_chk_prob("prob_a", "alpha", "checker_a");
        write_chk_prob("prob_b", "beta", "checker_b");
        write_int_prob("int_a", "11", "interactor_a");
        write_int_prob("int_b", "22", "interactor_b");

        let has_gpp = crate::sandbox::find_in_path("g++").is_some();
        if has_gpp {
            for (code, exp) in [("cpp_a", "ca"), ("cpp_b", "cb")] {
                let p = root.join(code);
                fs::create_dir_all(&p).unwrap();
                let mut yml = String::from("custom_checker: chk.cpp\ntest_cases:\n");
                for idx in 1..=5 {
                    fs::write(p.join(format!("{idx}.in")), format!("{idx}\n")).unwrap();
                    fs::write(p.join(format!("{idx}.out")), format!("{exp}\n")).unwrap();
                    yml.push_str(&format!("- {{in: {idx}.in, out: {idx}.out, points: 20}}\n"));
                }
                fs::write(p.join("init.yml"), yml).unwrap();
                fs::write(
                    p.join("chk.cpp"),
                    format!(
                        "// {code}\n#include <fstream>\n#include <string>\nint main(int c,char** v){{if(c<4)return 3;std::ifstream o(v[2]),a(v[3]);std::string os,as;o>>os;a>>as;return os==as?0:1;}}\n"
                    ),
                )
                .unwrap();
            }
        }

        let base_cfg = JudgeConfig {
            id: "alt".into(),
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            workers: 4,
            checker_cache_dir: Some(cache_dir.clone()),
            checker_cache_max_entries: Some(1),
            ..Default::default()
        };
        let slots = crate::pool::build_worker_slots(&base_cfg).unwrap();
        let limits = Arc::new(SharedLimits::new(2, 4, None));

        // Part A: deterministic mid-run eviction overlap for custom checker & interactive.
        let a_case1_started = root.join("a_case1_started");
        let b_evicted_a = root.join("b_evicted_a");
        let cfg_a = base_cfg.for_worker_slot(&slots[0]);
        let cfg_b = base_cfg.for_worker_slot(&slots[1]);
        let lim_a = Arc::clone(&limits);
        let lim_b = Arc::clone(&limits);

        let src_a = format!(
            "import os, sys, time\nline = sys.stdin.readline().strip()\nif line == 'first':\n    open({:?}, 'w').write('1')\n    deadline = time.time() + 5.0\n    while not os.path.exists({:?}) and time.time() < deadline:\n        time.sleep(0.01)\nprint('alpha')\n",
            a_case1_started.to_string_lossy(),
            b_evicted_a.to_string_lossy(),
        );
        let ha = std::thread::spawn(move || {
            let sink = VecSink(Mutex::new(Vec::new()));
            grade_submission_with_limits(
                &cfg_a,
                &sink,
                &json!({
                    "name": "submission-request",
                    "submission-id": 8001,
                    "problem-id": "prob_a",
                    "language": "PY3",
                    "source": src_a,
                    "time-limit": 5.0,
                    "memory-limit": 262144
                }),
                Arc::new(AtomicBool::new(false)),
                Some(&lim_a),
            );
            let out = sink.0.lock().unwrap().clone();
            out
        });

        let deadline = std::time::Instant::now() + std::time::Duration::from_secs(5);
        while !a_case1_started.exists() && std::time::Instant::now() < deadline {
            std::thread::sleep(std::time::Duration::from_millis(10));
        }
        assert!(a_case1_started.exists(), "job A did not enter case 1 in time");

        let sink_b = VecSink(Mutex::new(Vec::new()));
        grade_submission_with_limits(
            &cfg_b,
            &sink_b,
            &json!({
                "name": "submission-request",
                "submission-id": 8002,
                "problem-id": "prob_b",
                "language": "PY3",
                "source": "print('beta')\n",
                "time-limit": 3.0,
                "memory-limit": 262144
            }),
            Arc::new(AtomicBool::new(false)),
            Some(&lim_b),
        );
        fs::write(&b_evicted_a, "1").unwrap();

        let pkts_a = ha.join().unwrap();
        let pkts_b = sink_b.0.lock().unwrap().clone();
        for (label, pkts) in [("overlap_a", &pkts_a), ("overlap_b", &pkts_b)] {
            assert!(
                !pkts.iter().any(|p| p["name"] == "internal-error"),
                "{label} emitted IE: {pkts:?}"
            );
            assert_eq!(pkts.last().unwrap()["name"], "grading-end", "{label}: {pkts:?}");
            let cases: Vec<&Value> = pkts.iter().filter(|p| p["name"] == "test-case-status").collect();
            assert_eq!(cases.len(), 5, "{label} case count: {pkts:?}");
            assert!(cases.iter().all(|c| c["cases"][0]["status"] == 0));
        }

        // Part B: 4-worker stress alternating problems across 16+ submissions.
        let mut handles = Vec::new();
        for (w_idx, slot) in slots.iter().enumerate() {
            let wcfg = base_cfg.for_worker_slot(slot);
            let wlim = Arc::clone(&limits);
            handles.push(std::thread::spawn(move || {
                for round in 0..4usize {
                    let sub_id = (8100 + w_idx * 10 + round) as i64;
                    let kind = (w_idx + round) % if has_gpp { 6 } else { 4 };
                    let (prob, src) = match kind {
                        0 => ("prob_a", "print('alpha')\n"),
                        1 => ("prob_b", "print('beta')\n"),
                        2 => ("int_a", "import sys\nprint(sys.stdin.readline().strip(), flush=True)\n"),
                        3 => ("int_b", "import sys\nprint(sys.stdin.readline().strip(), flush=True)\n"),
                        4 => ("cpp_a", "print('ca')\n"),
                        _ => ("cpp_b", "print('cb')\n"),
                    };
                    let sink = VecSink(Mutex::new(Vec::new()));
                    grade_submission_with_limits(
                        &wcfg,
                        &sink,
                        &json!({
                            "name": "submission-request",
                            "submission-id": sub_id,
                            "problem-id": prob,
                            "language": "PY3",
                            "source": src,
                            "time-limit": 3.0,
                            "memory-limit": 262144
                        }),
                        Arc::new(AtomicBool::new(false)),
                        Some(&wlim),
                    );
                    let pkts = sink.0.lock().unwrap();
                    assert!(
                        !pkts.iter().any(|p| p["name"] == "internal-error"),
                        "sub {sub_id} ({prob}) emitted IE: {pkts:?}"
                    );
                    assert_eq!(pkts.last().unwrap()["name"], "grading-end", "sub {sub_id}: {pkts:?}");
                    let cases: Vec<&Value> =
                        pkts.iter().filter(|p| p["name"] == "test-case-status").collect();
                    let expected_cases = if prob.starts_with("int_") { 3 } else { 5 };
                    assert_eq!(cases.len(), expected_cases);
                    assert!(cases.iter().all(|c| c["cases"][0]["status"] == 0));
                }
            }));
        }
        for h in handles {
            h.join().unwrap();
        }

        let cache_entries = fs::read_dir(&cache_dir)
            .unwrap()
            .flatten()
            .filter(|e| {
                e.path().is_file()
                    && e.file_name()
                        .to_str()
                        .is_some_and(|n| !n.starts_with('.'))
            })
            .count();
        assert!(
            cache_entries <= 1,
            "expected <= 1 cache entry with max_entries=1, found {cache_entries}"
        );
    }

    fn run_flock_concurrency_case(max_concurrent_runs: usize) {
        let nanos = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root = std::env::temp_dir().join(format!(
            "rust-judge-flock-cap-{}-{}",
            max_concurrent_runs, nanos
        ));
        let state_dir = root.join("state");
        let cache_dir = root.join("cache");
        let norm_prob = root.join("norm_prob");
        let out_prob = root.join("out_prob");
        fs::create_dir_all(&state_dir).unwrap();
        fs::create_dir_all(&norm_prob).unwrap();
        fs::create_dir_all(&out_prob).unwrap();
        let _guard = TempDirGuard(root.clone());

        fs::write(state_dir.join("lock"), "").unwrap();
        fs::write(state_dir.join("cur"), "0").unwrap();
        fs::write(state_dir.join("peak"), "0").unwrap();
        fs::write(state_dir.join("entries"), "0").unwrap();

        let chk_py = r#"import fcntl, os, sys, time
state_dir = open(sys.argv[1]).read().strip()
lock_path = os.path.join(state_dir, "lock")
cur_path = os.path.join(state_dir, "cur")
peak_path = os.path.join(state_dir, "peak")
entries_path = os.path.join(state_dir, "entries")
with open(lock_path, "a+") as lf:
    fcntl.flock(lf.fileno(), fcntl.LOCK_EX)
    try:
        cur = int(open(cur_path).read().strip() or "0") + 1
        open(cur_path, "w").write(str(cur))
        peak = int(open(peak_path).read().strip() or "0")
        if cur > peak:
            open(peak_path, "w").write(str(cur))
        entries = int(open(entries_path).read().strip() or "0") + 1
        open(entries_path, "w").write(str(entries))
    finally:
        fcntl.flock(lf.fileno(), fcntl.LOCK_UN)
time.sleep(0.06)
with open(lock_path, "a+") as lf:
    fcntl.flock(lf.fileno(), fcntl.LOCK_EX)
    try:
        cur = max(0, int(open(cur_path).read().strip() or "0") - 1)
        open(cur_path, "w").write(str(cur))
    finally:
        fcntl.flock(lf.fileno(), fcntl.LOCK_UN)
out = open(sys.argv[2]).read().strip()
ans = open(sys.argv[3]).read().strip()
sys.exit(0 if out == ans else 1)
"#;

        for (prob_dir, output_only) in [(&norm_prob, false), (&out_prob, true)] {
            fs::write(prob_dir.join("chk.py"), chk_py).unwrap();
            let mut yml = String::new();
            if output_only {
                yml.push_str("output_only: true\n");
            }
            yml.push_str("custom_checker: chk.py\ntest_cases:\n");
            for idx in 1..=2 {
                fs::write(
                    prob_dir.join(format!("{idx}.in")),
                    format!("{}\n", state_dir.display()),
                )
                .unwrap();
                fs::write(prob_dir.join(format!("{idx}.out")), "42\n").unwrap();
                yml.push_str(&format!("- {{in: {idx}.in, out: {idx}.out, points: 50}}\n"));
            }
            fs::write(prob_dir.join("init.yml"), yml).unwrap();
        }

        let user_py = r#"import fcntl, os, sys, time
state_dir = sys.stdin.readline().strip()
lock_path = os.path.join(state_dir, "lock")
cur_path = os.path.join(state_dir, "cur")
peak_path = os.path.join(state_dir, "peak")
entries_path = os.path.join(state_dir, "entries")
with open(lock_path, "a+") as lf:
    fcntl.flock(lf.fileno(), fcntl.LOCK_EX)
    try:
        cur = int(open(cur_path).read().strip() or "0") + 1
        open(cur_path, "w").write(str(cur))
        peak = int(open(peak_path).read().strip() or "0")
        if cur > peak:
            open(peak_path, "w").write(str(cur))
        entries = int(open(entries_path).read().strip() or "0") + 1
        open(entries_path, "w").write(str(entries))
    finally:
        fcntl.flock(lf.fileno(), fcntl.LOCK_UN)
time.sleep(0.06)
with open(lock_path, "a+") as lf:
    fcntl.flock(lf.fileno(), fcntl.LOCK_EX)
    try:
        cur = max(0, int(open(cur_path).read().strip() or "0") - 1)
        open(cur_path, "w").write(str(cur))
    finally:
        fcntl.flock(lf.fileno(), fcntl.LOCK_UN)
print(42)
"#;

        let base_cfg = JudgeConfig {
            id: "conc".into(),
            problem_roots: vec![root.clone()],
            sandbox: SandboxMode::Direct,
            workers: 4,
            max_concurrent_compiles: 2,
            max_concurrent_runs,
            checker_cache_dir: Some(cache_dir),
            ..Default::default()
        };
        let slots = crate::pool::build_worker_slots(&base_cfg).unwrap();
        let limits = Arc::new(SharedLimits::new(
            base_cfg.effective_max_compiles(),
            base_cfg.effective_max_runs(),
            None,
        ));
        let barrier = Arc::new(std::sync::Barrier::new(4));

        let mut handles = Vec::new();
        for (i, slot) in slots.iter().enumerate() {
            let wcfg = base_cfg.for_worker_slot(slot);
            let wlim = Arc::clone(&limits);
            let wbar = Arc::clone(&barrier);
            let is_out = i >= 2;
            let (prob, lang, src) = if is_out {
                ("out_prob", "OUTPUT", "42\n")
            } else {
                ("norm_prob", "PY3", user_py)
            };
            handles.push(std::thread::spawn(move || {
                let sink = VecSink(Mutex::new(Vec::new()));
                wbar.wait();
                grade_submission_with_limits(
                    &wcfg,
                    &sink,
                    &json!({
                        "name": "submission-request",
                        "submission-id": 9200 + i,
                        "problem-id": prob,
                        "language": lang,
                        "source": src,
                        "time-limit": 5.0,
                        "memory-limit": 262144
                    }),
                    Arc::new(AtomicBool::new(false)),
                    Some(&wlim),
                );
                let out = sink.0.lock().unwrap().clone();
                out
            }));
        }

        for (i, h) in handles.into_iter().enumerate() {
            let pkts = h.join().unwrap();
            assert!(
                !pkts.iter().any(|p| p["name"] == "internal-error"),
                "worker {i} emitted IE: {pkts:?}"
            );
            assert_eq!(pkts.last().unwrap()["name"], "grading-end", "worker {i}: {pkts:?}");
            let cases: Vec<&Value> = pkts.iter().filter(|p| p["name"] == "test-case-status").collect();
            assert_eq!(cases.len(), 2, "worker {i}: {pkts:?}");
            assert!(cases.iter().all(|c| c["cases"][0]["status"] == 0));
        }

        let peak: usize = fs::read_to_string(state_dir.join("peak")).unwrap().trim().parse().unwrap();
        let cur: usize = fs::read_to_string(state_dir.join("cur")).unwrap().trim().parse().unwrap();
        let entries: usize = fs::read_to_string(state_dir.join("entries")).unwrap().trim().parse().unwrap();
        assert_eq!(entries, 12, "expected 12 tracked child runs (2*2*2 + 2*2*1)");
        assert_eq!(cur, 0, "all tracked processes must exit");
        assert!(
            peak >= 1 && peak <= max_concurrent_runs,
            "peak concurrent runs {peak} exceeded max_concurrent_runs={max_concurrent_runs}"
        );
    }

    #[test]
    fn max_concurrent_runs_caps_user_and_checker_without_double_counting() {
        run_flock_concurrency_case(1);
        run_flock_concurrency_case(2);
    }
}
