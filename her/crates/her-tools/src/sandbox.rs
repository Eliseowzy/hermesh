//! OS-level workspace sandboxing for `auto` mode (`sandbox-exec` on macOS, `bwrap` on Linux).

use std::collections::BTreeSet;
use std::path::{Path, PathBuf};
use std::sync::OnceLock;

use crate::env::{ExecSandbox, normalize_lexically};

/// Whether the host kernel can enforce [`ExecSandbox`] around child shell processes.
pub fn is_supported() -> bool {
    static SUPPORTED: OnceLock<bool> = OnceLock::new();
    *SUPPORTED.get_or_init(probe_support)
}

#[cfg(target_os = "macos")]
fn probe_support() -> bool {
    std::process::Command::new("/usr/bin/sandbox-exec")
        .args(["-p", "(version 1)(allow default)", "/usr/bin/true"])
        .stdin(std::process::Stdio::null())
        .stdout(std::process::Stdio::null())
        .stderr(std::process::Stdio::null())
        .status()
        .is_ok_and(|s| s.success())
}

#[cfg(target_os = "linux")]
fn probe_support() -> bool {
    for truth in ["/bin/true", "/usr/bin/true"] {
        if Path::new(truth).is_file() {
            return std::process::Command::new("bwrap")
                .args(["--ro-bind", "/", "/", truth])
                .stdin(std::process::Stdio::null())
                .stdout(std::process::Stdio::null())
                .stderr(std::process::Stdio::null())
                .status()
                .is_ok_and(|s| s.success());
        }
    }
    false
}

#[cfg(not(any(target_os = "macos", target_os = "linux")))]
fn probe_support() -> bool {
    false
}

/// Wraps `(shell, shell_args)` inside the OS sandbox when `sandbox` is set and supported.
pub fn wrap(shell: &str, shell_args: Vec<String>, sandbox: Option<&ExecSandbox>) -> (String, Vec<String>) {
    let Some(sandbox) = sandbox else {
        return (shell.to_string(), shell_args);
    };
    if crate::local_env::is_powershell(shell) || !is_supported() {
        return (shell.to_string(), shell_args);
    }
    #[cfg(target_os = "macos")]
    {
        let mut args = Vec::with_capacity(shell_args.len() + 3);
        args.push("-p".to_string());
        args.push(seatbelt_profile(sandbox));
        args.push(shell.to_string());
        args.extend(shell_args);
        ("/usr/bin/sandbox-exec".to_string(), args)
    }
    #[cfg(target_os = "linux")]
    {
        ("bwrap".to_string(), bwrap_args(sandbox, shell, shell_args))
    }
    #[cfg(not(any(target_os = "macos", target_os = "linux")))]
    {
        let _ = sandbox;
        (shell.to_string(), shell_args)
    }
}

fn expand_forms(paths: &[PathBuf]) -> Vec<PathBuf> {
    let mut seen = BTreeSet::new();
    let mut out = Vec::new();
    for path in paths {
        for candidate in [normalize_lexically(path), canonical_or_normalized(path)] {
            if seen.insert(candidate.clone()) {
                out.push(candidate);
            }
        }
    }
    out
}

fn canonical_or_normalized(path: &Path) -> PathBuf {
    dunce::canonicalize(path).unwrap_or_else(|_| normalize_lexically(path))
}

fn trim_root_str(path: &Path) -> String {
    let s = path.to_string_lossy();
    if s.len() > 1 {
        s.trim_end_matches('/').to_string()
    } else {
        s.into_owned()
    }
}

fn sbpl_literal(text: &str) -> String {
    let mut out = String::with_capacity(text.len());
    for ch in text.chars() {
        match ch {
            '\\' => out.push_str("\\\\"),
            '"' => out.push_str("\\\""),
            other => out.push(other),
        }
    }
    out
}

fn sbpl_regex_literal(text: &str) -> String {
    let mut out = String::with_capacity(text.len() + 8);
    for ch in text.chars() {
        match ch {
            '"' => out.push_str("\\\""),
            '.' | '+' | '*' | '?' | '^' | '$' | '(' | ')' | '[' | ']' | '{' | '}' | '|' | '\\' => {
                out.push('\\');
                out.push(ch);
            }
            other => out.push(other),
        }
    }
    out
}

/// Case-insensitive POSIX ERE fragment for Seatbelt `#"..."` regexes, preventing `.GIT` / `.Her`
/// case-folding bypasses on default case-insensitive APFS volumes.
fn sbpl_ci_name(name: &str) -> String {
    let mut out = String::with_capacity(name.len() * 4);
    for ch in name.chars() {
        if ch.is_ascii_alphabetic() {
            out.push('[');
            out.push(ch.to_ascii_lowercase());
            out.push(ch.to_ascii_uppercase());
            out.push(']');
        } else {
            match ch {
                '"' => out.push_str("\\\""),
                '.' | '+' | '*' | '?' | '^' | '$' | '(' | ')' | '[' | ']' | '{' | '}' | '|' | '\\' => {
                    out.push('\\');
                    out.push(ch);
                }
                other => out.push(other),
            }
        }
    }
    out
}

/// TinyScheme inside macOS `libsandbox` caps individual string/regex tokens at 1024 bytes
/// (`STRBUFFSIZE`). Split protected-name alternations into compact `< 700`-byte regex clauses.
fn append_chunked_regex_denies(
    profile: &mut String,
    re_root: &str,
    alts: &[String],
    suffix: &str,
) {
    const MAX_REGEX_BYTES: usize = 700;
    let fixed = re_root.len() + suffix.len() + 16; // `^` + `/(.*/)?(` + `)` + suffix
    let mut chunk: Vec<&str> = Vec::new();
    let mut chunk_len = 0usize;
    for alt in alts {
        let add = alt.len() + usize::from(!chunk.is_empty());
        if !chunk.is_empty() && fixed + chunk_len + add > MAX_REGEX_BYTES {
            profile.push_str(&format!(
                "(deny file-write* (regex #\"^{re_root}/(.*/)?({}){suffix}\"))\n",
                chunk.join("|")
            ));
            chunk.clear();
            chunk_len = 0;
        }
        chunk.push(alt);
        chunk_len += alt.len() + usize::from(chunk.len() > 1);
    }
    if !chunk.is_empty() {
        profile.push_str(&format!(
            "(deny file-write* (regex #\"^{re_root}/(.*/)?({}){suffix}\"))\n",
            chunk.join("|")
        ));
    }
}

pub fn seatbelt_profile(sandbox: &ExecSandbox) -> String {
    let mut profile = String::from(
        "(version 1)\n\
         (allow default)\n\
         (deny file-write*)\n\
         (allow file-write*\n\
           (literal \"/dev/null\")\n\
           (literal \"/dev/zero\")\n\
           (literal \"/dev/dtracehelper\")\n\
           (literal \"/dev/ptmx\")\n\
           (regex #\"^/dev/ttys[0-9]+$\")\n\
           (subpath \"/private/tmp\")\n\
           (subpath \"/tmp\")\n\
           (subpath \"/private/var/tmp\")\n\
           (subpath \"/var/tmp\")\n\
           (subpath \"/private/var/folders\")",
    );

    let env_tmp = std::env::temp_dir();
    for tmp in expand_forms(&[env_tmp]) {
        let s = trim_root_str(&tmp);
        if !s.is_empty() && s != "/" {
            profile.push_str(&format!("\n  (subpath \"{}\")", sbpl_literal(&s)));
        }
    }

    let roots = expand_forms(&sandbox.writable_roots);
    for root in &roots {
        let s = trim_root_str(root);
        if !s.is_empty() && s != "/" {
            profile.push_str(&format!("\n  (subpath \"{}\")", sbpl_literal(&s)));
        }
    }
    profile.push_str(")\n");

    for root in &roots {
        let s = trim_root_str(root);
        if !s.is_empty() && s != "/" {
            profile.push_str(&format!(
                "(deny file-write-unlink (require-all (vnode-type DIRECTORY) (literal \"{}\")))\n",
                sbpl_literal(&s)
            ));
        }
    }

    for ro in expand_forms(&sandbox.read_only_paths) {
        let s = trim_root_str(&ro);
        if !s.is_empty() {
            profile.push_str(&format!("(deny file-write* (subpath \"{}\"))\n", sbpl_literal(&s)));
        }
    }

    let dir_alts: Vec<String> = sandbox.protected_dirs.iter().map(|d| sbpl_ci_name(d)).collect();
    let file_alts: Vec<String> = sandbox.protected_files.iter().map(|f| sbpl_ci_name(f)).collect();
    for root in &roots {
        let s = trim_root_str(root);
        if s.is_empty() || s == "/" {
            continue;
        }
        let re_root = sbpl_regex_literal(&s);
        append_chunked_regex_denies(&mut profile, &re_root, &dir_alts, "(/|$)");
        append_chunked_regex_denies(&mut profile, &re_root, &file_alts, "$");
    }

    if !sandbox.allow_network {
        profile.push_str(
            "(deny network-outbound)\n\
             (allow network-outbound\n\
               (remote ip \"localhost:*\")\n\
               (remote unix-socket))\n",
        );
    }
    profile
}

#[cfg(any(target_os = "linux", all(unix, test)))]
fn bwrap_args(sandbox: &ExecSandbox, shell: &str, shell_args: Vec<String>) -> Vec<String> {
    let mut args = vec![
        "--die-with-parent".into(),
        "--ro-bind".into(),
        "/".into(),
        "/".into(),
        "--dev".into(),
        "/dev".into(),
        "--proc".into(),
        "/proc".into(),
    ];
    let mut temp_dirs = vec![PathBuf::from("/tmp")];
    let env_tmp = std::env::temp_dir();
    if env_tmp != Path::new("/tmp") {
        temp_dirs.push(env_tmp);
    }
    for tmp in expand_forms(&temp_dirs) {
        if tmp.exists() {
            let s = tmp.to_string_lossy().into_owned();
            args.extend(["--bind".into(), s.clone(), s]);
        }
    }
    let roots = expand_forms(&sandbox.writable_roots);
    for root in &roots {
        if root.exists() && root != Path::new("/") {
            let s = root.to_string_lossy().into_owned();
            args.extend(["--bind".into(), s.clone(), s]);
        }
    }
    for ro in expand_forms(&sandbox.read_only_paths) {
        if ro.exists() {
            let s = ro.to_string_lossy().into_owned();
            args.extend(["--ro-bind".into(), s.clone(), s]);
        }
    }
    for root in &roots {
        for name in sandbox.protected_dirs.iter().chain(&sandbox.protected_files) {
            let candidate = root.join(name);
            if candidate.exists() {
                let s = candidate.to_string_lossy().into_owned();
                args.extend(["--ro-bind".into(), s.clone(), s]);
            }
        }
    }
    if !sandbox.allow_network {
        args.push("--unshare-net".into());
    }
    args.push("--".into());
    args.push(shell.to_string());
    args.extend(shell_args);
    args
}

#[cfg(all(unix, test))]
mod tests {
    use super::*;

    #[test]
    fn seatbelt_profile_escapes_special_chars_and_case_folds_protected_names() {
        let sb = ExecSandbox {
            writable_roots: vec![PathBuf::from("/tmp/my.ws (1)")],
            read_only_paths: vec![PathBuf::from("/tmp/ext \"git\"")],
            protected_dirs: vec![".git".into(), ".her".into()],
            protected_files: vec![".bashrc".into()],
            allow_network: false,
        };
        let p = seatbelt_profile(&sb);
        assert!(p.contains("(subpath \"/tmp/my.ws (1)\")"), "{p}");
        assert!(p.contains("(subpath \"/tmp/ext \\\"git\\\"\")"), "{p}");
        assert!(p.contains("\\.[gG][iI][tT]|\\.[hH][eE][rR]"), "{p}");
        assert!(p.contains("\\.[bB][aA][sS][hH][rR][cC]"), "{p}");
        assert!(p.contains("(deny network-outbound)"), "{p}");
        let bwrap = bwrap_args(&sb, "/bin/bash", vec!["-c".into(), "echo hi".into()]);
        assert!(bwrap.contains(&"--unshare-net".to_string()));
    }

    #[cfg(target_os = "macos")]
    #[tokio::test]
    async fn macos_seatbelt_enforces_workspace_protected_and_network_boundaries() {
        use crate::env::{CaptureConfig, Environment, ExecRequest};
        use crate::local_env::LocalEnvironment;
        use std::sync::Arc;
        use std::time::Duration;
        use tokio_util::sync::CancellationToken;

        assert!(is_supported());
        let base = tempfile::tempdir().unwrap();
        let ws = base.path().join("my.ws (1)");
        let home_caches = std::env::home_dir()
            .map(|h| {
                let c = h.join("Library/Caches");
                if c.is_dir() { c } else { h }
            })
            .unwrap();
        let outside_dir = tempfile::Builder::new()
            .prefix(".her-sb-outside-")
            .tempdir_in(home_caches)
            .unwrap();
        let outside = outside_dir.path();
        std::fs::create_dir_all(ws.join(".git/hooks")).unwrap();
        std::fs::create_dir_all(ws.join("src")).unwrap();

        let mut protected_files = vec![".bashrc".into(), ".zshrc".into(), ".mcp.json".into()];
        for i in 0..40 {
            protected_files.push(format!(".protected-config-file-number-{i}.yaml"));
        }
        let sb = Arc::new(ExecSandbox {
            writable_roots: vec![ws.clone()],
            read_only_paths: Vec::new(),
            protected_dirs: vec![".git".into(), ".her".into(), ".claude".into(), ".agents".into()],
            protected_files,
            allow_network: false,
        });
        let env = LocalEnvironment::new(ws.clone());
        let run = |cmd: String| {
            let env = &env;
            let ws = ws.clone();
            let sb = sb.clone();
            async move {
                env.exec(ExecRequest {
                    command: cmd,
                    cwd: ws,
                    env: Default::default(),
                    timeout: Duration::from_secs(10),
                    capture: CaptureConfig::default(),
                    progress: None,
                    cancel: CancellationToken::new(),
                    sandbox: Some(sb),
                })
                .await
                .unwrap()
            }
        };

        // 1. Workspace writes succeed.
        let ok = run("echo hello > src/ok.txt && cat src/ok.txt".into()).await;
        assert_eq!(ok.exit_code, Some(0), "{}", ok.output.head);
        assert_eq!(ok.output.head.trim(), "hello");

        // 2. Outside-workspace writes fail.
        let out_write = run(format!("echo bad > '{}'", outside.join("pwn.txt").display())).await;
        assert_ne!(out_write.exit_code, Some(0));
        assert!(!outside.join("pwn.txt").exists());

        // 3. Protected dirs & case-folded `.GIT` / `.Her` / nested `.bashrc` fail.
        for blocked_cmd in [
            "echo x > .git/hooks/pre-commit",
            "echo x > .GIT/hooks/pre-commit",
            "mkdir .her",
            "mkdir .Her",
            "echo x > src/.bashrc",
        ] {
            let res = run(blocked_cmd.into()).await;
            assert_ne!(res.exit_code, Some(0), "{blocked_cmd} unexpectedly succeeded");
        }

        // 4. Deleting the workspace root directory itself fails.
        let rm_ws = run(format!("rm -rf '{}'", ws.display())).await;
        assert_ne!(rm_ws.exit_code, Some(0));
        assert!(ws.exists());
    }
}
