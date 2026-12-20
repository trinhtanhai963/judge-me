use crate::config::{strip_comment, unquote};
use crate::zipread::ZipArchive;
use anyhow::{bail, Context, Result};
use std::fs;
use std::path::{Component, Path, PathBuf};

#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct FileIOConfig {
    pub input: String,
    pub output: String,
}

#[derive(Debug, Clone, PartialEq)]
pub struct SingleCase {
    pub input_file: String,
    pub output_file: String,
    pub points: f64,
    pub is_pretest: bool,
    pub checker: Option<String>,
    pub checker_args: Option<Vec<String>>,
    pub output_limit: Option<usize>,
}

#[derive(Debug, Clone, PartialEq)]
pub enum TestItem {
    Single(SingleCase),
    Batch {
        points: f64,
        is_pretest: bool,
        cases: Vec<SingleCase>,
    },
}

#[derive(Debug, Clone, Default)]
pub struct ProblemInit {
    pub archive: Option<String>,
    pub checker: String,
    pub custom_checker: Option<String>,
    pub checker_args: Vec<String>,
    pub interactor: Option<String>,
    pub grader: Option<String>,
    pub grader_files: Vec<String>,
    pub output_only: bool,
    pub output_limit_length: Option<usize>,
    pub file_io: Option<FileIOConfig>,
    pub test_cases: Vec<TestItem>,
}

impl ProblemInit {
    pub fn grader_entries(&self) -> Vec<&str> {
        if !self.grader_files.is_empty() {
            self.grader_files.iter().map(String::as_str).collect()
        } else {
            self.grader.as_deref().into_iter().collect()
        }
    }

    pub fn parse(yaml: &str) -> Result<Self> {
        let mut init = ProblemInit {
            checker: "standard".to_string(),
            ..Default::default()
        };

        let mut in_file_io = false;
        let mut in_test_cases = false;
        let mut in_checker_args = false;
        let mut in_grader_list = false;
        let mut current_case: Option<SingleCase> = None;
        let mut current_batch: Option<(f64, bool, Vec<SingleCase>)> = None;
        let mut in_batched_list = false;
        let mut batch_top_indent = usize::MAX;
        let mut batched_item_indent: Option<usize> = None;
        let mut last_dash_indent = 0usize;

        let flush_case = |cur: &mut Option<SingleCase>,
                          batch: &mut Option<(f64, bool, Vec<SingleCase>)>,
                          out: &mut Vec<TestItem>,
                          in_batched: bool| {
            if let Some(c) = cur.take() {
                if in_batched {
                    if let Some((_, _, ref mut vec)) = batch {
                        vec.push(c);
                        return;
                    }
                }
                out.push(TestItem::Single(c));
            }
        };

        let flush_batch = |batch: &mut Option<(f64, bool, Vec<SingleCase>)>,
                           out: &mut Vec<TestItem>,
                           in_batched: &mut bool| {
            if let Some((points, is_pretest, cases)) = batch.take() {
                if !cases.is_empty() {
                    out.push(TestItem::Batch {
                        points,
                        is_pretest,
                        cases,
                    });
                }
            }
            *in_batched = false;
        };

        for raw in yaml.lines() {
            let line = strip_comment(raw).trim_end();
            let trimmed = line.trim();
            if trimmed.is_empty() {
                continue;
            }
            let indent = line.len() - line.trim_start().len();

            if indent == 0 && !trimmed.starts_with('-') {
                flush_case(
                    &mut current_case,
                    &mut current_batch,
                    &mut init.test_cases,
                    in_batched_list,
                );
                flush_batch(&mut current_batch, &mut init.test_cases, &mut in_batched_list);
                in_file_io = false;
                in_test_cases = false;
                in_checker_args = false;
                in_grader_list = false;

                if let Some((k, v)) = trimmed.split_once(':') {
                    let key = k.trim();
                    let raw_v = v.trim();
                    let val = unquote(raw_v);
                    match key {
                        "archive" if !val.is_empty() => init.archive = Some(val),
                        "checker" if !val.is_empty() => {
                            if is_custom_source_path(&val) {
                                init.custom_checker = Some(val.clone());
                            }
                            init.checker = val;
                        }
                        "custom_checker" if !val.is_empty() => {
                            init.custom_checker = Some(val);
                        }
                        "checker_args" => {
                            if raw_v.is_empty() {
                                in_checker_args = true;
                            } else {
                                init.checker_args = parse_args_value(raw_v);
                            }
                        }
                        "interactor" if !val.is_empty() => init.interactor = Some(val),
                        "grader" => {
                            if raw_v.is_empty() {
                                in_grader_list = true;
                            } else if raw_v.starts_with('[') && raw_v.ends_with(']') {
                                let files = parse_flow_list(raw_v);
                                if let Some(first) = files.first() {
                                    init.grader = Some(first.clone());
                                }
                                init.grader_files = files;
                            } else if !val.is_empty() {
                                init.grader = Some(val);
                            }
                        }
                        "output_only" => init.output_only = parse_bool(&val),
                        "output_limit_length" => {
                            if let Ok(n) = val.parse::<usize>() {
                                init.output_limit_length = Some(n);
                            }
                        }
                        "file_io" => {
                            in_file_io = true;
                            init.file_io.get_or_insert_with(FileIOConfig::default);
                        }
                        "test_cases" => {
                            in_test_cases = true;
                        }
                        _ => {}
                    }
                }
                continue;
            }

            if in_checker_args {
                if let Some(after_dash) = trimmed.strip_prefix('-') {
                    let item = unquote(after_dash.trim());
                    if !item.is_empty() {
                        init.checker_args.push(item);
                    }
                }
                continue;
            }

            if in_grader_list {
                if let Some(after_dash) = trimmed.strip_prefix('-') {
                    let item = unquote(after_dash.trim());
                    if !item.is_empty() {
                        if init.grader.is_none() {
                            init.grader = Some(item.clone());
                        }
                        init.grader_files.push(item);
                    }
                }
                continue;
            }

            if in_file_io {
                if let Some((k, v)) = trimmed.split_once(':') {
                    let fio = init.file_io.get_or_insert_with(FileIOConfig::default);
                    match k.trim() {
                        "input" => fio.input = unquote(v.trim()),
                        "output" => fio.output = unquote(v.trim()),
                        _ => {}
                    }
                }
                continue;
            }

            if !in_test_cases {
                continue;
            }

            // Detect exit from batched sub-cases back to top-level `- ...`.
            if in_batched_list && trimmed.starts_with('-') {
                let exit_batch = match batched_item_indent {
                    Some(bi) => indent < bi,
                    None => indent <= batch_top_indent,
                };
                if exit_batch {
                    flush_case(
                        &mut current_case,
                        &mut current_batch,
                        &mut init.test_cases,
                        true,
                    );
                    flush_batch(&mut current_batch, &mut init.test_cases, &mut in_batched_list);
                    batch_top_indent = usize::MAX;
                    batched_item_indent = None;
                }
            }

            if let Some(after_dash) = trimmed.strip_prefix('-') {
                let rest = after_dash.trim();
                last_dash_indent = indent;

                if in_batched_list {
                    if batched_item_indent.is_none() {
                        batched_item_indent = Some(indent);
                    }
                    flush_case(
                        &mut current_case,
                        &mut current_batch,
                        &mut init.test_cases,
                        true,
                    );
                } else {
                    flush_case(
                        &mut current_case,
                        &mut current_batch,
                        &mut init.test_cases,
                        false,
                    );
                    flush_batch(&mut current_batch, &mut init.test_cases, &mut in_batched_list);
                }

                // Inline flow map: `- {in: 1.INP, out: 1.OUT, point: 10}`
                if rest.starts_with('{') && rest.ends_with('}') {
                    let c = parse_flow_case(&rest[1..rest.len() - 1]);
                    if in_batched_list {
                        if let Some((_, _, ref mut vec)) = current_batch {
                            vec.push(c);
                        }
                    } else {
                        init.test_cases.push(TestItem::Single(c));
                    }
                    continue;
                }

                let mut c = SingleCase {
                    input_file: String::new(),
                    output_file: String::new(),
                    points: if in_batched_list { 0.0 } else { 10.0 },
                    is_pretest: false,
                    checker: None,
                    checker_args: None,
                    output_limit: None,
                };
                if let Some((k, v)) = rest.split_once(':') {
                    apply_case_kv(&mut c, k.trim(), v.trim());
                }
                current_case = Some(c);
                continue;
            }

            if let Some((k, v)) = trimmed.split_once(':') {
                let key = k.trim();
                let val_raw = v.trim();
                if key == "batched" {
                    let pts = current_case.as_ref().map(|c| c.points).unwrap_or(0.0);
                    let pre = current_case.as_ref().map(|c| c.is_pretest).unwrap_or(false);
                    current_case = None;
                    current_batch = Some((pts, pre, Vec::new()));
                    in_batched_list = true;
                    batch_top_indent = last_dash_indent;
                    batched_item_indent = None;
                    continue;
                }
                if let Some(ref mut c) = current_case {
                    apply_case_kv(c, key, val_raw);
                } else if in_batched_list {
                    if let Some((ref mut pts, ref mut pre, _)) = current_batch {
                        match key {
                            "points" | "point" => {
                                if let Ok(p) = unquote(val_raw).parse::<f64>() {
                                    *pts = p;
                                }
                            }
                            "is_pretest" => {
                                *pre = parse_bool(&unquote(val_raw));
                            }
                            _ => {}
                        }
                    }
                }
            }
        }

        flush_case(
            &mut current_case,
            &mut current_batch,
            &mut init.test_cases,
            in_batched_list,
        );
        flush_batch(&mut current_batch, &mut init.test_cases, &mut in_batched_list);

        if init.test_cases.is_empty() {
            bail!("init.yml contains no test_cases");
        }
        Ok(init)
    }
}

fn parse_flow_case(inner: &str) -> SingleCase {
    let mut c = SingleCase {
        input_file: String::new(),
        output_file: String::new(),
        points: 10.0,
        is_pretest: false,
        checker: None,
        checker_args: None,
        output_limit: None,
    };
    for pair in inner.split(',') {
        if let Some((k, v)) = pair.split_once(':') {
            apply_case_kv(&mut c, k.trim(), v.trim());
        }
    }
    c
}

fn apply_case_kv(c: &mut SingleCase, key: &str, raw_val: &str) {
    let val = unquote(raw_val);
    match key {
        "in" => c.input_file = val,
        "out" => c.output_file = val,
        "points" | "point" => {
            if let Ok(p) = val.parse::<f64>() {
                c.points = p;
            }
        }
        "is_pretest" => c.is_pretest = parse_bool(&val),
        "checker" if !val.is_empty() => c.checker = Some(val),
        "checker_args" => c.checker_args = Some(parse_args_value(raw_val)),
        "output_limit_length" => {
            if let Ok(n) = val.parse::<usize>() {
                c.output_limit = Some(n);
            }
        }
        _ => {}
    }
}

fn parse_flow_list(raw: &str) -> Vec<String> {
    let inner = raw
        .trim()
        .strip_prefix('[')
        .and_then(|s| s.strip_suffix(']'))
        .unwrap_or(raw);
    let mut out = Vec::new();
    let mut cur = String::new();
    let mut quote: Option<char> = None;
    for ch in inner.chars() {
        match (quote, ch) {
            (Some(q), c) if c == q => {
                quote = None;
                cur.push(c);
            }
            (Some(_), c) => cur.push(c),
            (None, '"' | '\'') => {
                quote = Some(ch);
                cur.push(ch);
            }
            (None, ',') => {
                let item = unquote(cur.trim());
                if !item.is_empty() {
                    out.push(item);
                }
                cur.clear();
            }
            (None, c) => cur.push(c),
        }
    }
    let tail = unquote(cur.trim());
    if !tail.is_empty() {
        out.push(tail);
    }
    out
}

fn parse_args_value(raw: &str) -> Vec<String> {
    let trimmed = raw.trim();
    if trimmed.starts_with('[') && trimmed.ends_with(']') {
        return parse_flow_list(trimmed);
    }
    let s = unquote(trimmed);
    let mut out = Vec::new();
    let mut cur = String::new();
    let mut quote: Option<char> = None;
    for ch in s.chars() {
        match (quote, ch) {
            (Some(q), c) if c == q => quote = None,
            (Some(_), c) => cur.push(c),
            (None, '"' | '\'') => quote = Some(ch),
            (None, c) if c.is_whitespace() => {
                if !cur.is_empty() {
                    out.push(std::mem::take(&mut cur));
                }
            }
            (None, c) => cur.push(c),
        }
    }
    if !cur.is_empty() {
        out.push(cur);
    }
    out
}

fn parse_bool(val: &str) -> bool {
    matches!(val.trim().to_ascii_lowercase().as_str(), "true" | "yes" | "1")
}

fn is_custom_source_path(val: &str) -> bool {
    let lower = val.to_ascii_lowercase();
    lower.ends_with(".cpp")
        || lower.ends_with(".cc")
        || lower.ends_with(".cxx")
        || lower.ends_with(".c")
        || lower.ends_with(".py")
        || lower.ends_with(".rs")
}

/// Opens the archive referenced by `init.archive` once per submission.
pub fn open_problem_archive(problem_dir: &Path, archive: Option<&str>) -> Result<Option<ZipArchive>> {
    let Some(arc_name) = archive else {
        return Ok(None);
    };
    let arc_clean = sanitize_rel_path(arc_name)?;
    let arc_path = problem_dir.join(&arc_clean);
    if !arc_path.is_file() {
        return Ok(None);
    }
    Ok(Some(ZipArchive::open(&arc_path)?))
}

/// Reads a test data file from disk, or extracts it in-process from an indexed `ZipArchive`.
pub fn read_test_file_with_zip(
    problem_dir: &Path,
    archive: Option<&ZipArchive>,
    archive_name: Option<&str>,
    rel_path: &str,
) -> Result<Vec<u8>> {
    if rel_path.is_empty() {
        return Ok(Vec::new());
    }
    let clean_rel = sanitize_rel_path(rel_path)?;
    let direct_path = problem_dir.join(&clean_rel);
    if direct_path.is_file() {
        return fs::read(&direct_path)
            .with_context(|| format!("read test file {}", direct_path.display()));
    }

    if let Some(arc) = archive {
        if let Ok(data) = arc.read_entry(rel_path) {
            return Ok(data);
        }
    } else if let Some(arc_name) = archive_name {
        if let Some(arc) = open_problem_archive(problem_dir, Some(arc_name))? {
            if let Ok(data) = arc.read_entry(rel_path) {
                return Ok(data);
            }
        }
    }

    bail!("test file not found: {}", rel_path)
}

/// Reads a test data file from disk, or from `archive` (opens archive on demand).
pub fn read_test_file(
    problem_dir: &Path,
    archive: Option<&str>,
    rel_path: &str,
) -> Result<Vec<u8>> {
    read_test_file_with_zip(problem_dir, None, archive, rel_path)
}

pub fn sanitize_rel_path(rel: &str) -> Result<PathBuf> {
    let mut clean = PathBuf::new();
    for comp in Path::new(&rel.replace('\\', "/")).components() {
        match comp {
            Component::Normal(p) => clean.push(p),
            Component::CurDir => {}
            _ => bail!("unsafe relative path: {}", rel),
        }
    }
    Ok(clean)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn parses_flow_style_aplusb() {
        let yaml = "test_cases:\n- {in: 1.INP, out: 1.OUT, point:10}\n- {in: 2.INP, out: 2.OUT, point:20}\n";
        let init = ProblemInit::parse(yaml).expect("parse flow");
        assert_eq!(init.test_cases.len(), 2);
        match &init.test_cases[0] {
            TestItem::Single(c) => {
                assert_eq!(c.input_file, "1.INP");
                assert_eq!(c.output_file, "1.OUT");
                assert_eq!(c.points, 10.0);
            }
            _ => panic!("expected single"),
        }
    }

    #[test]
    fn parses_file_io_archive_and_batches() {
        let yaml = r#"
archive: data.zip
checker: floats
output_limit_length: 4096
file_io:
  input: GIAIMA.INP
  output: GIAIMA.OUT
test_cases:
- in: 001/GIAIMA.INP
  out: 001/GIAIMA.OUT
  points: 10
  is_pretest: true
- points: 30
  batched:
  - in: batch/1.inp
    out: batch/1.out
  - in: batch/2.inp
    out: batch/2.out
- in: last.in
  out: last.out
  points: 60
"#;
        let init = ProblemInit::parse(yaml).expect("parse batched");
        assert_eq!(init.archive.as_deref(), Some("data.zip"));
        assert_eq!(init.checker, "floats");
        assert_eq!(init.output_limit_length, Some(4096));
        let fio = init.file_io.expect("file_io");
        assert_eq!(fio.input, "GIAIMA.INP");
        assert_eq!(fio.output, "GIAIMA.OUT");
        assert_eq!(init.test_cases.len(), 3);

        match &init.test_cases[0] {
            TestItem::Single(c) => assert!(c.is_pretest),
            _ => panic!("expected single"),
        }
        match &init.test_cases[1] {
            TestItem::Batch { points, cases, .. } => {
                assert_eq!(*points, 30.0);
                assert_eq!(cases.len(), 2);
                assert_eq!(cases[0].input_file, "batch/1.inp");
                assert_eq!(cases[1].output_file, "batch/2.out");
            }
            _ => panic!("expected batch"),
        }
        match &init.test_cases[2] {
            TestItem::Single(c) => assert_eq!(c.points, 60.0),
            _ => panic!("expected trailing single"),
        }
    }

    #[test]
    fn parses_custom_checker_interactor_grader_and_output_only() {
        let yaml = r#"
custom_checker: checkers/chk.cpp
interactor: interactor.py
grader: grader.cpp
output_only: true
test_cases:
- {in: 1.in, out: 1.out, points: 50}
"#;
        let init = ProblemInit::parse(yaml).expect("parse extended");
        assert_eq!(init.custom_checker.as_deref(), Some("checkers/chk.cpp"));
        assert_eq!(init.interactor.as_deref(), Some("interactor.py"));
        assert_eq!(init.grader.as_deref(), Some("grader.cpp"));
        assert!(init.output_only);

        let yaml2 = "checker: custom.py\ntest_cases:\n- {in: 1.in, out: 1.out, points: 10}\n";
        let init2 = ProblemInit::parse(yaml2).expect("parse inferred custom checker");
        assert_eq!(init2.custom_checker.as_deref(), Some("custom.py"));
    }

    #[test]
    fn parses_checker_args_and_grader_lists() {
        let yaml = r#"
checker: chk.cpp
checker_args:
  - --eps
  - "1e-6"
grader:
  - grader.cpp
  - stub.h
test_cases:
- {in: 1.in, out: 1.out, points: 10}
"#;
        let init = ProblemInit::parse(yaml).expect("parse block lists");
        assert_eq!(init.checker_args, vec!["--eps", "1e-6"]);
        assert_eq!(init.grader.as_deref(), Some("grader.cpp"));
        assert_eq!(init.grader_entries(), vec!["grader.cpp", "stub.h"]);

        let yaml2 = r#"
checker: chk.cpp
checker_args: ["--mode", "ncmp"]
grader: [grader.cpp, helper.cpp, stub.h]
test_cases:
- {in: 1.in, out: 1.out, points: 10}
"#;
        let init2 = ProblemInit::parse(yaml2).expect("parse flow lists");
        assert_eq!(init2.checker_args, vec!["--mode", "ncmp"]);
        assert_eq!(
            init2.grader_entries(),
            vec!["grader.cpp", "helper.cpp", "stub.h"]
        );
    }
}
