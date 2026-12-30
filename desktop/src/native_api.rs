use std::collections::HashMap;
use std::ffi::{CStr, CString, c_char, c_void};
use std::path::PathBuf;
use std::sync::{Arc, Mutex, OnceLock};

use chrono::{Duration, Utc};
use libloading::Library;
use serde_json::{Map, Value, json};

use crate::i18n::I18n;

type NativeCallFn = unsafe extern "C" fn(*const c_char) -> *mut c_char;
type NativeFreeFn = unsafe extern "C" fn(*mut c_void);

/// Go `c-shared` libraries cannot be safely unloaded via `dlclose` because the
/// Go runtime spawns background threads (GC/sysmon) for the process lifetime.
/// Keep every opened library pinned for the lifetime of the process and reuse
/// handles when the same path is loaded more than once.
fn pinned_library(path: &std::path::Path) -> Result<&'static Library, String> {
    static LOADED: OnceLock<Mutex<HashMap<PathBuf, &'static Library>>> = OnceLock::new();
    let canonical = std::fs::canonicalize(path).unwrap_or_else(|_| path.to_path_buf());
    let mut cache = LOADED
        .get_or_init(|| Mutex::new(HashMap::new()))
        .lock()
        .map_err(|_| "native library cache lock poisoned".to_string())?;
    if let Some(&lib) = cache.get(&canonical) {
        return Ok(lib);
    }
    let lib = unsafe { Library::new(path) }
        .map_err(|e| format!("failed to load native kernel ({}): {e}", path.display()))?;
    let leaked: &'static Library = Box::leak(Box::new(lib));
    cache.insert(canonical, leaked);
    Ok(leaked)
}

/// Transport abstraction so the desktop UI can talk to either the real Go
/// shared library (`libavora.dylib` / `avora.dll` / `libavora.so`) or an
/// in-memory mock in tests.
pub trait NativeTransport: Send + Sync {
    fn identity(&self) -> Result<Value, String>;
    fn start(&self, payload: &Value) -> Result<Value, String>;
    fn call(&self, payload: &Value) -> Result<Value, String>;
    fn is_real_native(&self) -> bool {
        true
    }
}

/// Ensures every C string returned by the Go kernel is released with `AVORA_Free`.
struct OwnedKernelPtr {
    ptr: *mut c_char,
    free_fn: NativeFreeFn,
}

impl Drop for OwnedKernelPtr {
    fn drop(&mut self) {
        if !self.ptr.is_null() {
            unsafe {
                (self.free_fn)(self.ptr.cast::<c_void>());
            }
        }
    }
}

/// Dynamic FFI transport bound to the compiled Go kernel shared library.
pub struct FfiTransport {
    _lib: &'static Library,
    identity_fn: NativeCallFn,
    start_fn: NativeCallFn,
    call_fn: NativeCallFn,
    free_fn: NativeFreeFn,
    i18n: I18n,
}

// Safety: The Go kernel serializes all internal state behind its own locks
// (`internal/native/native.go`) and its exported C symbols are safe to call
// concurrently from worker threads.
unsafe impl Send for FfiTransport {}
unsafe impl Sync for FfiTransport {}

impl FfiTransport {
    /// Resolves the shared library path (`AVORA_NATIVE_LIB` in debug/dev,
    /// otherwise packaged beside the executable or inside `Contents/Frameworks`).
    pub fn resolve_library_path() -> PathBuf {
        if let Ok(override_path) = std::env::var("AVORA_NATIVE_LIB") {
            let trimmed = override_path.trim();
            if !trimmed.is_empty() {
                return PathBuf::from(trimmed);
            }
        }

        let lib_name = native_library_filename();
        if let Ok(exe) = std::env::current_exe()
            && let Some(dir) = exe.parent()
        {
            #[cfg(target_os = "macos")]
            {
                let frameworks = dir.join("..").join("Frameworks").join(lib_name);
                if frameworks.exists() {
                    return frameworks;
                }
            }
            let beside = dir.join(lib_name);
            if beside.exists() {
                return beside;
            }
        }

        if cfg!(debug_assertions) {
            for candidate in [
                PathBuf::from("build/kernel/debug").join(lib_name),
                PathBuf::from("../build/kernel/debug").join(lib_name),
                PathBuf::from("build/kernel/release").join(lib_name),
                PathBuf::from("../build/kernel/release").join(lib_name),
                PathBuf::from("build/kernel").join(lib_name),
                PathBuf::from("../build/kernel").join(lib_name),
            ] {
                if candidate.exists() {
                    return candidate;
                }
            }
        }

        if let Ok(exe) = std::env::current_exe()
            && let Some(dir) = exe.parent()
        {
            #[cfg(target_os = "macos")]
            return dir.join("..").join("Frameworks").join(lib_name);
            #[cfg(not(target_os = "macos"))]
            return dir.join(lib_name);
        }
        PathBuf::from(lib_name)
    }

    /// Loads the Go kernel shared library from the resolved path.
    pub fn load_default(i18n: I18n) -> Result<Self, String> {
        let path = Self::resolve_library_path();
        Self::load_from(&path, i18n)
    }

    /// Loads the Go kernel shared library from an explicit path.
    pub fn load_from(path: &std::path::Path, i18n: I18n) -> Result<Self, String> {
        let lib = pinned_library(path)?;
        unsafe {
            let identity_fn: NativeCallFn = *lib
                .get::<NativeCallFn>(b"AVORA_Identity\0")
                .map_err(|e| format!("missing AVORA_Identity symbol: {e}"))?;
            let start_fn: NativeCallFn = *lib
                .get::<NativeCallFn>(b"AVORA_Start\0")
                .map_err(|e| format!("missing AVORA_Start symbol: {e}"))?;
            let call_fn: NativeCallFn = *lib
                .get::<NativeCallFn>(b"AVORA_Call\0")
                .map_err(|e| format!("missing AVORA_Call symbol: {e}"))?;
            let free_fn: NativeFreeFn = *lib
                .get::<NativeFreeFn>(b"AVORA_Free\0")
                .map_err(|e| format!("missing AVORA_Free symbol: {e}"))?;
            Ok(Self {
                _lib: lib,
                identity_fn,
                start_fn,
                call_fn,
                free_fn,
                i18n,
            })
        }
    }

    fn invoke(&self, func: NativeCallFn, payload: &Value) -> Result<Value, String> {
        let encoded = serde_json::to_string(payload).map_err(|e| e.to_string())?;
        let c_in = CString::new(encoded).map_err(|e| e.to_string())?;
        let raw_ptr = unsafe { func(c_in.as_ptr()) };
        if raw_ptr.is_null() {
            return Err(self.i18n.t("kernelNoResult"));
        }
        let guard = OwnedKernelPtr {
            ptr: raw_ptr,
            free_fn: self.free_fn,
        };
        let raw_str = unsafe { CStr::from_ptr(guard.ptr) }
            .to_str()
            .map_err(|e| format!("invalid UTF-8 from kernel: {e}"))?;
        let response: Value =
            serde_json::from_str(raw_str).map_err(|e| format!("invalid JSON from kernel: {e}"))?;
        if response.get("ok").and_then(Value::as_bool) != Some(true) {
            let msg = response
                .get("error")
                .and_then(Value::as_str)
                .map(ToString::to_string)
                .unwrap_or_else(|| self.i18n.t("localApiFailed"));
            return Err(msg);
        }
        Ok(response.get("data").cloned().unwrap_or(Value::Null))
    }
}

impl NativeTransport for FfiTransport {
    fn identity(&self) -> Result<Value, String> {
        self.invoke(self.identity_fn, &json!({}))
    }

    fn start(&self, payload: &Value) -> Result<Value, String> {
        self.invoke(self.start_fn, payload)
    }

    fn call(&self, payload: &Value) -> Result<Value, String> {
        self.invoke(self.call_fn, payload)
    }
}

fn native_library_filename() -> &'static str {
    #[cfg(target_os = "windows")]
    {
        "avora.dll"
    }
    #[cfg(target_os = "macos")]
    {
        "libavora.dylib"
    }
    #[cfg(all(not(target_os = "windows"), not(target_os = "macos")))]
    {
        "libavora.so"
    }
}

/// High-level client over the Go native kernel JSON-FFI protocol.
#[derive(Clone)]
pub struct NativeApi {
    transport: Arc<dyn NativeTransport>,
    i18n: I18n,
}

impl NativeApi {
    pub fn new(transport: Arc<dyn NativeTransport>, i18n: I18n) -> Self {
        Self { transport, i18n }
    }

    pub fn load_native(i18n: I18n) -> Result<Self, String> {
        let transport = FfiTransport::load_default(i18n)?;
        Ok(Self::new(Arc::new(transport), i18n))
    }

    pub fn is_real_native(&self) -> bool {
        self.transport.is_real_native()
    }

    pub fn build_identity(&self) -> Result<Value, String> {
        self.transport.identity()
    }

    pub fn start(&self, data_dir: Option<&str>) -> Result<Value, String> {
        let mut body = Map::new();
        if let Some(dir) = data_dir {
            body.insert("data_dir".to_string(), Value::String(dir.to_string()));
        }
        self.transport.start(&Value::Object(body))
    }

    pub fn status(&self) -> Result<Value, String> {
        self.transport.call(&json!({ "action": "status" }))
    }

    pub fn live_tasks(
        &self,
        after_seq: u64,
        wait_ms: u64,
        offsets: &HashMap<String, usize>,
        thought_offsets: &HashMap<String, usize>,
        raw_offsets: &HashMap<String, usize>,
    ) -> Result<Value, String> {
        let mut body = Map::new();
        body.insert("action".to_string(), json!("live_tasks"));
        body.insert("locale".to_string(), json!(self.i18n.language_code()));
        if after_seq > 0 {
            body.insert("after_seq".to_string(), json!(after_seq));
        }
        if wait_ms > 0 {
            body.insert("wait_ms".to_string(), json!(wait_ms));
        }
        if !offsets.is_empty() {
            body.insert("offsets".to_string(), json!(offsets));
        }
        if !thought_offsets.is_empty() {
            body.insert("thought_offsets".to_string(), json!(thought_offsets));
        }
        if !raw_offsets.is_empty() {
            body.insert("raw_offsets".to_string(), json!(raw_offsets));
        }
        self.transport.call(&Value::Object(body))
    }

    pub fn pair_prepare(&self, url_or_link: &str) -> Result<Value, String> {
        let trimmed = url_or_link.trim();
        let payload = if trimmed.to_ascii_lowercase().starts_with("lmbp://") {
            json!({ "action": "pair_prepare", "link": trimmed })
        } else {
            json!({ "action": "pair_prepare", "remote_url": trimmed })
        };
        self.transport.call(&payload)
    }

    pub fn pair_approve(
        &self,
        pair_id: Option<&str>,
        allow: &[String],
        max_concurrency: i64,
    ) -> Result<Value, String> {
        let mut body = Map::new();
        body.insert("action".to_string(), json!("pair_approve"));
        if let Some(pid) = pair_id {
            body.insert("pair_id".to_string(), json!(pid));
        }
        body.insert("allow".to_string(), json!(allow));
        if max_concurrency > 0 {
            body.insert("max_concurrency".to_string(), json!(max_concurrency));
        }
        self.transport.call(&Value::Object(body))
    }

    pub fn pair_deny(&self, pair_id: Option<&str>) -> Result<(), String> {
        let mut body = Map::new();
        body.insert("action".to_string(), json!("pair_deny"));
        if let Some(pid) = pair_id {
            body.insert("pair_id".to_string(), json!(pid));
        }
        self.transport.call(&Value::Object(body))?;
        Ok(())
    }

    pub fn pair_status(&self, pair_id: Option<&str>) -> Result<Value, String> {
        let mut body = Map::new();
        body.insert("action".to_string(), json!("pair_status"));
        if let Some(pid) = pair_id {
            body.insert("pair_id".to_string(), json!(pid));
        }
        self.transport.call(&Value::Object(body))
    }

    pub fn pair_cancel(&self, pair_id: Option<&str>) -> Result<(), String> {
        let mut body = Map::new();
        body.insert("action".to_string(), json!("pair_cancel"));
        if let Some(pid) = pair_id {
            body.insert("pair_id".to_string(), json!(pid));
        }
        self.transport.call(&Value::Object(body))?;
        Ok(())
    }

    pub fn connection_action(&self, action: &str, id: &str) -> Result<Value, String> {
        self.transport
            .call(&json!({ "action": action, "connection_id": id }))
    }

    /// Partial policy update: omitted fields remain untouched on the kernel side.
    pub fn policy_request(
        id: &str,
        allow: Option<&[String]>,
        max_concurrency: Option<i64>,
    ) -> Value {
        let mut policy = Map::new();
        if let Some(a) = allow {
            policy.insert("allow".to_string(), json!(a));
        }
        if let Some(mc) = max_concurrency {
            policy.insert("max_concurrency".to_string(), json!(mc));
        }
        json!({
            "action": "connection_policy_set",
            "connection_id": id,
            "policy": Value::Object(policy),
        })
    }

    pub fn set_connection_policy(
        &self,
        id: &str,
        allow: Option<&[String]>,
        max_concurrency: Option<i64>,
    ) -> Result<Value, String> {
        self.transport
            .call(&Self::policy_request(id, allow, max_concurrency))
    }

    pub fn usage_stats(&self, group_by: &[&str], days: i64) -> Result<Vec<Value>, String> {
        let since = (Utc::now() - Duration::days(days)).to_rfc3339();
        let data = self.transport.call(&json!({
            "action": "usage_stats",
            "group_by": group_by,
            "filter": { "since": since },
            "local_time": true,
        }))?;
        Ok(data
            .get("buckets")
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default())
    }

    pub fn list_adapters(&self) -> Result<Vec<Value>, String> {
        let data = self.transport.call(&json!({ "action": "list_adapters" }))?;
        Ok(data
            .get("adapters")
            .and_then(Value::as_array)
            .cloned()
            .unwrap_or_default())
    }

    pub fn create_adapter(&self, adapter: Value) -> Result<Value, String> {
        self.transport
            .call(&json!({ "action": "create_adapter", "adapter": adapter }))
    }

    pub fn update_adapter(&self, adapter: Value) -> Result<Value, String> {
        self.transport
            .call(&json!({ "action": "update_adapter", "adapter": adapter }))
    }

    pub fn ack_adapter_recovery(&self) -> Result<(), String> {
        self.transport
            .call(&json!({ "action": "adapter_recovery_ack" }))?;
        Ok(())
    }

    pub fn delete_adapter(&self, id: &str) -> Result<(), String> {
        self.transport
            .call(&json!({ "action": "delete_adapter", "id": id }))?;
        Ok(())
    }

    pub fn test_adapter(&self, adapter: Value) -> Result<Value, String> {
        self.transport
            .call(&json!({ "action": "test_adapter", "adapter": adapter }))
    }

    pub fn provider_models(&self, adapter: Value) -> Result<Vec<String>, String> {
        let data = self
            .transport
            .call(&json!({ "action": "provider_models", "adapter": adapter }))?;
        Ok(data
            .as_array()
            .map(|arr| {
                arr.iter()
                    .filter_map(Value::as_str)
                    .map(ToString::to_string)
                    .collect()
            })
            .unwrap_or_default())
    }

    pub fn provider_catalog(&self, adapter: Value) -> Result<Vec<Value>, String> {
        let data = self
            .transport
            .call(&json!({ "action": "provider_catalog", "adapter": adapter }))?;
        Ok(data.as_array().cloned().unwrap_or_default())
    }

    pub fn backends(&self) -> Result<Vec<Value>, String> {
        let data = self.transport.call(&json!({
            "action": "backends",
            "locale": self.i18n.language_code(),
        }))?;
        Ok(data.as_array().cloned().unwrap_or_default())
    }

    pub fn start_codex_login(&self, path: &str) -> Result<String, String> {
        let data = self
            .transport
            .call(&json!({ "action": "codex_login_start", "path": path }))?;
        data.get("auth_url")
            .and_then(Value::as_str)
            .map(ToString::to_string)
            .ok_or_else(|| self.i18n.t("localApiFailed"))
    }

    pub fn check_codex_login(&self) -> Result<Value, String> {
        self.transport
            .call(&json!({ "action": "codex_login_check" }))
    }

    pub fn cancel_codex_login(&self) -> Result<(), String> {
        self.transport
            .call(&json!({ "action": "codex_login_cancel" }))?;
        Ok(())
    }

    pub fn logout_codex(&self, path: &str) -> Result<(), String> {
        self.transport
            .call(&json!({ "action": "codex_logout", "path": path }))?;
        Ok(())
    }

    pub fn update_kernel(&self, action: &str, transaction: &str) -> Result<Value, String> {
        if action == "status" {
            return self.status();
        }
        self.transport
            .call(&json!({ "action": action, "transaction": transaction }))
    }

    pub fn stop(&self) -> Result<(), String> {
        self.transport.call(&json!({ "action": "stop" }))?;
        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::i18n::Locale;
    use std::sync::Mutex;

    struct RecordingTransport {
        last_payload: Mutex<Option<Value>>,
    }

    impl NativeTransport for RecordingTransport {
        fn identity(&self) -> Result<Value, String> {
            Ok(json!({ "product": "kernel" }))
        }
        fn start(&self, payload: &Value) -> Result<Value, String> {
            *self.last_payload.lock().unwrap() = Some(payload.clone());
            Ok(json!({ "paired": false, "connections": [] }))
        }
        fn call(&self, payload: &Value) -> Result<Value, String> {
            *self.last_payload.lock().unwrap() = Some(payload.clone());
            Ok(json!({}))
        }
        fn is_real_native(&self) -> bool {
            false
        }
    }

    #[test]
    fn policy_request_sends_only_specified_fields() {
        let allow = vec!["openai/gpt-4o".to_string()];
        let req = NativeApi::policy_request("b_1", Some(&allow), None);
        let policy = req.get("policy").unwrap().as_object().unwrap();
        assert!(policy.contains_key("allow"));
        assert!(!policy.contains_key("max_concurrency"));
    }

    #[test]
    fn live_tasks_and_backends_forward_active_locale() {
        for locale in [Locale::Zh, Locale::En] {
            let transport = Arc::new(RecordingTransport {
                last_payload: Mutex::new(None),
            });
            let api = NativeApi::new(transport.clone(), I18n::new(locale));
            let _ = api.live_tasks(0, 0, &HashMap::new(), &HashMap::new(), &HashMap::new());
            let seen = transport.last_payload.lock().unwrap().clone().unwrap();
            assert_eq!(
                seen.get("locale").and_then(Value::as_str),
                Some(locale.code())
            );

            let _ = api.backends();
            let seen = transport.last_payload.lock().unwrap().clone().unwrap();
            assert_eq!(
                seen.get("locale").and_then(Value::as_str),
                Some(locale.code())
            );
        }
    }

    #[test]
    fn pair_prepare_distinguishes_deep_link_from_origin() {
        let transport = Arc::new(RecordingTransport {
            last_payload: Mutex::new(None),
        });
        let api = NativeApi::new(transport.clone(), I18n::new(Locale::En));

        let _ = api.pair_prepare("  lmbp://pair?v=2&origin=https://gw.example  ");
        let seen = transport.last_payload.lock().unwrap().clone().unwrap();
        assert!(seen.get("link").is_some());
        assert!(seen.get("remote_url").is_none());

        let _ = api.pair_prepare("https://gw.example");
        let seen = transport.last_payload.lock().unwrap().clone().unwrap();
        assert!(seen.get("remote_url").is_some());
        assert!(seen.get("link").is_none());
    }
}
