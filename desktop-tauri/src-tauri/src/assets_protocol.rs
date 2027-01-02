//! 本地 2.5D 分层纸偶与贴图资产零回环直供协议 (`nisoo-assets://localhost/puppets/...` & `/stickers/...`)。
//! 严格限制路径白名单与后缀白名单，避免目录穿越；供 WebView2 主窗与独立桌宠窗零 TCP 握手直读。

use std::path::{Component, Path, PathBuf};

use tauri::http::{header, Response, StatusCode};
use tauri::{Manager, UriSchemeContext};

fn sanitize_asset_rel_path(raw_path: &str) -> Option<PathBuf> {
    let trimmed = raw_path.trim_start_matches('/');
    if trimmed.is_empty() {
        return None;
    }
    // 仅放行 puppets/ 与 stickers/ 两大 2.5D 资产目录
    if !(trimmed.starts_with("puppets/") || trimmed.starts_with("stickers/")) {
        return None;
    }
    let mut clean = PathBuf::new();
    for comp in Path::new(trimmed).components() {
        match comp {
            Component::Normal(part) => clean.push(part),
            _ => return None,
        }
    }
    let ext = clean
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())?;
    if !matches!(ext.as_str(), "png" | "webp" | "jpg" | "jpeg" | "json") {
        return None;
    }
    Some(clean)
}

fn mime_for_ext(path: &Path) -> &'static str {
    match path
        .extension()
        .and_then(|e| e.to_str())
        .map(|s| s.to_ascii_lowercase())
        .as_deref()
    {
        Some("png") => "image/png",
        Some("webp") => "image/webp",
        Some("jpg") | Some("jpeg") => "image/jpeg",
        Some("json") => "application/json; charset=utf-8",
        _ => "application/octet-stream",
    }
}

fn candidate_asset_roots<R: tauri::Runtime>(ctx: &UriSchemeContext<'_, R>) -> Vec<PathBuf> {
    let mut roots = Vec::new();
    if let Ok(res_dir) = ctx.app_handle().path().resource_dir() {
        roots.push(res_dir.clone());
        roots.push(res_dir.join("dist"));
    }
    if let Ok(exe) = std::env::current_exe() {
        if let Some(dir) = exe.parent() {
            roots.push(dir.to_path_buf());
            roots.push(dir.join("dist"));
        }
    }
    // 开发态兜底：源码树 go/webui/public 与 go/webui/dist
    if let Ok(cwd) = std::env::current_dir() {
        roots.push(cwd.join("go/webui/public"));
        roots.push(cwd.join("go/webui/dist"));
        roots.push(cwd.join("../go/webui/public"));
        roots.push(cwd.join("../../go/webui/public"));
    }
    roots
}

pub fn handle_assets_protocol<R: tauri::Runtime>(
    ctx: UriSchemeContext<'_, R>,
    req: tauri::http::Request<Vec<u8>>,
) -> Response<Vec<u8>> {
    let Some(rel) = sanitize_asset_rel_path(req.uri().path()) else {
        return Response::builder()
            .status(StatusCode::FORBIDDEN)
            .body(b"forbidden asset path".to_vec())
            .unwrap_or_default();
    };
    for root in candidate_asset_roots(&ctx) {
        let joined = root.join(&rel);
        let Ok(canon_root) = root.canonicalize() else {
            continue;
        };
        let Ok(canon_file) = joined.canonicalize() else {
            continue;
        };
        if !canon_file.starts_with(&canon_root) {
            continue;
        }
        if let Ok(bytes) = std::fs::read(&canon_file) {
            return Response::builder()
                .status(StatusCode::OK)
                .header(header::CONTENT_TYPE, mime_for_ext(&canon_file))
                .header(header::CACHE_CONTROL, "public, max-age=3600")
                .header(header::ACCESS_CONTROL_ALLOW_ORIGIN, "*")
                .body(bytes)
                .unwrap_or_default();
        }
    }
    // 兜底直读已打包进桌面可执行文件的 Tauri frontendDist 内存资产，便携版/安装包零磁盘散文件即可零回环直供
    let embedded_key = rel.to_string_lossy().replace('\\', "/");
    if let Some(asset) = ctx.app_handle().asset_resolver().get(embedded_key) {
        return Response::builder()
            .status(StatusCode::OK)
            .header(header::CONTENT_TYPE, mime_for_ext(&rel))
            .header(header::CACHE_CONTROL, "public, max-age=3600")
            .header(header::ACCESS_CONTROL_ALLOW_ORIGIN, "*")
            .body(asset.bytes)
            .unwrap_or_default();
    }
    Response::builder()
        .status(StatusCode::NOT_FOUND)
        .body(b"asset not found".to_vec())
        .unwrap_or_default()
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn sanitize_blocks_traversal_and_non_assets() {
        assert!(sanitize_asset_rel_path("/puppets/hajimi/puppet.json").is_some());
        assert!(sanitize_asset_rel_path("/stickers/hajimi/got_it.png").is_some());
        assert!(sanitize_asset_rel_path("/puppets/../secret.json").is_none());
        assert!(sanitize_asset_rel_path("/etc/passwd").is_none());
        assert!(sanitize_asset_rel_path("/puppets/hajimi/evil.exe").is_none());
    }
}
