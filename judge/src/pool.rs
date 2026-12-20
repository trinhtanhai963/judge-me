use crate::config::JudgeConfig;
use anyhow::{bail, Result};
use std::collections::HashSet;
use std::process::Command;
use std::sync::{Condvar, Mutex};

/// Counting semaphore implemented with `std::sync::{Mutex, Condvar}` so
/// multi-worker rust-judge stays dependency-free (no Tokio runtime required).
pub struct Semaphore {
    state: Mutex<usize>,
    cvar: Condvar,
}

impl Semaphore {
    pub fn new(permits: usize) -> Self {
        Self {
            state: Mutex::new(permits.max(1)),
            cvar: Condvar::new(),
        }
    }

    pub fn acquire(&self) -> SemaphorePermit<'_> {
        let mut avail = self.state.lock().unwrap_or_else(|e| e.into_inner());
        while *avail == 0 {
            avail = self.cvar.wait(avail).unwrap_or_else(|e| e.into_inner());
        }
        *avail -= 1;
        SemaphorePermit { sem: self }
    }

    pub fn available(&self) -> usize {
        *self.state.lock().unwrap_or_else(|e| e.into_inner())
    }
}

pub struct SemaphorePermit<'a> {
    sem: &'a Semaphore,
}

impl Drop for SemaphorePermit<'_> {
    fn drop(&mut self) {
        let mut avail = self.sem.state.lock().unwrap_or_else(|e| e.into_inner());
        *avail += 1;
        self.sem.cvar.notify_one();
    }
}

/// Process-wide concurrency limits shared across all workers in one container.
pub struct SharedLimits {
    pub compile_sem: Semaphore,
    pub run_sem: Semaphore,
    pub compile_cpus: Option<Vec<usize>>,
}

impl SharedLimits {
    pub fn new(max_compiles: usize, max_runs: usize, compile_cpus: Option<Vec<usize>>) -> Self {
        Self {
            compile_sem: Semaphore::new(max_compiles),
            run_sem: Semaphore::new(max_runs),
            compile_cpus: compile_cpus.filter(|v| !v.is_empty()),
        }
    }

    pub fn acquire_compile(&self) -> SemaphorePermit<'_> {
        self.compile_sem.acquire()
    }

    pub fn acquire_run(&self) -> SemaphorePermit<'_> {
        self.run_sem.acquire()
    }
}

/// Resolved identity, isolate box pair, and optional CPU core for one worker.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct WorkerSlot {
    pub index: usize,
    pub id: String,
    pub key: String,
    pub submission_box: u32,
    pub aux_box: u32,
    pub pinned_cpu: Option<usize>,
}

/// Validates multi-worker configuration and assigns non-overlapping isolate box
/// pairs (`base + i * 2`, `base + i * 2 + 1`), worker IDs, keys, and CPUs.
pub fn build_worker_slots(cfg: &JudgeConfig) -> Result<Vec<WorkerSlot>> {
    if cfg.workers == 0 {
        bail!("JUDGE_WORKERS must be at least 1");
    }

    let total_boxes = (cfg.workers as u32)
        .checked_mul(2)
        .ok_or_else(|| anyhow::anyhow!("JUDGE_WORKERS box count overflow"))?;
    let needed_end = cfg
        .box_id_base
        .checked_add(total_boxes)
        .ok_or_else(|| anyhow::anyhow!("box_id_base + workers * 2 overflow"))?;
    if needed_end > cfg.max_boxes {
        bail!(
            "isolate box range [{}..{}) exceeds JUDGE_MAX_BOXES={}",
            cfg.box_id_base,
            needed_end,
            cfg.max_boxes
        );
    }

    if !cfg.worker_ids.is_empty() && cfg.worker_ids.len() != cfg.workers {
        bail!(
            "JUDGE_WORKER_IDS length ({}) must equal JUDGE_WORKERS ({})",
            cfg.worker_ids.len(),
            cfg.workers
        );
    }
    if cfg.worker_keys.len() > 1 && cfg.worker_keys.len() != cfg.workers {
        bail!(
            "JUDGE_WORKER_KEYS length ({}) must be 1 or equal JUDGE_WORKERS ({})",
            cfg.worker_keys.len(),
            cfg.workers
        );
    }

    let pin_workers = cfg.cpu_pinning && !cfg.worker_cpus.is_empty();
    if pin_workers {
        if cfg.worker_cpus.len() < cfg.workers {
            bail!(
                "JUDGE_WORKER_CPUS length ({}) must be >= JUDGE_WORKERS ({})",
                cfg.worker_cpus.len(),
                cfg.workers
            );
        }
        let mut seen_cpus = HashSet::new();
        for &cpu in &cfg.worker_cpus[..cfg.workers] {
            if !seen_cpus.insert(cpu) {
                bail!("duplicate CPU id {} in JUDGE_WORKER_CPUS", cpu);
            }
        }
    }

    let mut seen_ids = HashSet::new();
    let mut slots = Vec::with_capacity(cfg.workers);
    for i in 0..cfg.workers {
        let id = if !cfg.worker_ids.is_empty() {
            cfg.worker_ids[i].clone()
        } else if cfg.workers == 1 {
            cfg.id.clone()
        } else {
            format!("{}-{}", cfg.id, i + 1)
        };
        if id.trim().is_empty() {
            bail!("worker {} has empty id", i);
        }
        if !seen_ids.insert(id.clone()) {
            bail!("duplicate worker id '{}'", id);
        }

        let key = if cfg.worker_keys.is_empty() {
            cfg.key.clone()
        } else if cfg.worker_keys.len() == 1 {
            cfg.worker_keys[0].clone()
        } else {
            cfg.worker_keys[i].clone()
        };

        let submission_box = cfg.box_id_base + (i as u32) * 2;
        let aux_box = submission_box + 1;
        let pinned_cpu = if pin_workers {
            Some(cfg.worker_cpus[i])
        } else {
            None
        };

        slots.push(WorkerSlot {
            index: i,
            id,
            key,
            submission_box,
            aux_box,
            pinned_cpu,
        });
    }

    Ok(slots)
}

/// Pins a child process command to the requested Linux CPU set via `pre_exec`.
/// Failures (e.g. restricted container cpusets) are ignored so execution still runs.
#[cfg(target_os = "linux")]
pub fn pin_command_cpus(cmd: &mut Command, cpus: &[usize]) {
    if cpus.is_empty() {
        return;
    }
    use std::os::unix::process::CommandExt;
    let cpus_vec: Vec<usize> = cpus
        .iter()
        .copied()
        .filter(|&c| c < libc::CPU_SETSIZE as usize)
        .collect();
    if cpus_vec.is_empty() {
        return;
    }
    unsafe {
        cmd.pre_exec(move || {
            let mut set: libc::cpu_set_t = std::mem::zeroed();
            libc::CPU_ZERO(&mut set);
            for &cpu in &cpus_vec {
                libc::CPU_SET(cpu, &mut set);
            }
            let _ = libc::sched_setaffinity(0, std::mem::size_of::<libc::cpu_set_t>(), &set);
            Ok(())
        });
    }
}

#[cfg(not(target_os = "linux"))]
pub fn pin_command_cpus(_cmd: &mut Command, _cpus: &[usize]) {}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::{AtomicUsize, Ordering};
    use std::sync::Arc;
    use std::time::Duration;

    #[test]
    fn single_worker_keeps_configured_id_and_pair() {
        let cfg = JudgeConfig {
            id: "main".into(),
            key: "k".into(),
            workers: 1,
            box_id_base: 4,
            ..Default::default()
        };
        let slots = build_worker_slots(&cfg).unwrap();
        assert_eq!(slots.len(), 1);
        assert_eq!(slots[0].id, "main");
        assert_eq!(slots[0].key, "k");
        assert_eq!(slots[0].submission_box, 4);
        assert_eq!(slots[0].aux_box, 5);
        assert_eq!(slots[0].pinned_cpu, None);
    }

    #[test]
    fn multi_worker_auto_suffix_and_disjoint_boxes() {
        let cfg = JudgeConfig {
            id: "hgoj".into(),
            key: "shared".into(),
            workers: 3,
            box_id_base: 0,
            cpu_pinning: true,
            worker_cpus: vec![1, 2, 3],
            ..Default::default()
        };
        let slots = build_worker_slots(&cfg).unwrap();
        assert_eq!(slots.len(), 3);
        assert_eq!(
            slots.iter().map(|s| s.id.as_str()).collect::<Vec<_>>(),
            vec!["hgoj-1", "hgoj-2", "hgoj-3"]
        );
        assert_eq!(
            slots
                .iter()
                .map(|s| (s.submission_box, s.aux_box))
                .collect::<Vec<_>>(),
            vec![(0, 1), (2, 3), (4, 5)]
        );
        assert_eq!(
            slots.iter().map(|s| s.pinned_cpu).collect::<Vec<_>>(),
            vec![Some(1), Some(2), Some(3)]
        );
    }

    #[test]
    fn explicit_worker_ids_and_keys() {
        let cfg = JudgeConfig {
            workers: 2,
            worker_ids: vec!["w-a".into(), "w-b".into()],
            worker_keys: vec!["k-a".into(), "k-b".into()],
            ..Default::default()
        };
        let slots = build_worker_slots(&cfg).unwrap();
        assert_eq!(slots[0].id, "w-a");
        assert_eq!(slots[0].key, "k-a");
        assert_eq!(slots[1].id, "w-b");
        assert_eq!(slots[1].key, "k-b");
    }

    #[test]
    fn rejects_invalid_box_range_duplicate_id_and_duplicate_cpu() {
        let over_boxes = JudgeConfig {
            workers: 4,
            box_id_base: 995,
            max_boxes: 1000,
            ..Default::default()
        };
        assert!(build_worker_slots(&over_boxes).is_err());

        let dup_id = JudgeConfig {
            workers: 2,
            worker_ids: vec!["same".into(), "same".into()],
            ..Default::default()
        };
        assert!(build_worker_slots(&dup_id).is_err());

        let dup_cpu = JudgeConfig {
            workers: 2,
            cpu_pinning: true,
            worker_cpus: vec![2, 2],
            ..Default::default()
        };
        assert!(build_worker_slots(&dup_cpu).is_err());
    }

    #[test]
    fn semaphore_caps_concurrent_holders() {
        let sem = Arc::new(Semaphore::new(2));
        let active = Arc::new(AtomicUsize::new(0));
        let peak = Arc::new(AtomicUsize::new(0));

        let mut handles = Vec::new();
        for _ in 0..6 {
            let sem = Arc::clone(&sem);
            let active = Arc::clone(&active);
            let peak = Arc::clone(&peak);
            handles.push(std::thread::spawn(move || {
                let _permit = sem.acquire();
                let cur = active.fetch_add(1, Ordering::SeqCst) + 1;
                peak.fetch_max(cur, Ordering::SeqCst);
                std::thread::sleep(Duration::from_millis(25));
                active.fetch_sub(1, Ordering::SeqCst);
            }));
        }
        for h in handles {
            h.join().unwrap();
        }
        assert!(peak.load(Ordering::SeqCst) <= 2);
        assert_eq!(sem.available(), 2);
    }

    #[test]
    #[cfg(target_os = "linux")]
    fn pin_command_cpus_smoke() {
        let mut cmd = Command::new("/bin/true");
        pin_command_cpus(&mut cmd, &[0]);
        assert!(cmd.status().unwrap().success());
    }
}
