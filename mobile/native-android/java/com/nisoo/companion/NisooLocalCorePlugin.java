package com.nisoo.companion;

import android.util.Log;
import com.getcapacitor.JSObject;
import com.getcapacitor.Plugin;
import com.getcapacitor.PluginCall;
import com.getcapacitor.PluginMethod;
import com.getcapacitor.annotation.CapacitorPlugin;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileReader;
import java.io.InputStreamReader;
import java.net.HttpURLConnection;
import java.net.URL;
import java.util.Map;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * NisooLocalCorePlugin runs the embedded pure-Go ARM64 Nisoo Brain Core
 * (libnisoo_core.so inside nativeLibraryDir) locally inside Android so the
 * mobile app operates 100% standalone offline/online with its own SQLite brain
 * and seamlessly syncs with Cloud / PC nodes via /api/v1/brain-sync/*.
 */
@CapacitorPlugin(name = "NisooLocalCore")
public class NisooLocalCorePlugin extends Plugin {
    private static final String TAG = "NisooLocalCore";
    private static final String READY_PREFIX = "NISOO_DESKTOP_READY:";
    private static final String LEGACY_READY_PREFIX = "ERDAI_DESKTOP_READY:";

    private final ExecutorService executor = Executors.newSingleThreadExecutor();
    private final Object lock = new Object();

    private Process coreProcess;
    private String adminUrl = "";
    private String adminToken = "";
    private String version = "";
    private String dataDirPath = "";

    @PluginMethod
    public void getLocalCoreStatus(PluginCall call) {
        synchronized (lock) {
            JSObject ret = new JSObject();
            boolean alive = coreProcess != null && coreProcess.isAlive() && !adminUrl.isEmpty();
            ret.put("ready", alive);
            ret.put("serverUrl", alive ? adminUrl : "");
            ret.put("token", alive ? adminToken : "");
            ret.put("version", version);
            ret.put("dataDir", dataDirPath);
            call.resolve(ret);
        }
    }

    @PluginMethod
    public void startLocalCore(PluginCall call) {
        executor.execute(() -> {
            try {
                JSObject started = ensureStartedLocked();
                call.resolve(started);
            } catch (Exception ex) {
                Log.e(TAG, "Failed to start embedded Nisoo local core", ex);
                JSObject ret = new JSObject();
                ret.put("ready", false);
                ret.put("error", ex.getMessage() != null ? ex.getMessage() : "start failed");
                call.resolve(ret);
            }
        });
    }

    @PluginMethod
    public void stopLocalCore(PluginCall call) {
        stopInternal();
        JSObject ret = new JSObject();
        ret.put("ok", true);
        call.resolve(ret);
    }

    @Override
    protected void handleOnResume() {
        super.handleOnResume();
        // Trigger seamless background brain sync whenever the user unlocks/reopens Nisoo on mobile
        executor.execute(() -> {
            String url;
            String tok;
            synchronized (lock) {
                url = adminUrl;
                tok = adminToken;
            }
            if (url == null || url.isEmpty() || tok == null || tok.isEmpty()) {
                return;
            }
            try {
                HttpURLConnection conn = (HttpURLConnection) new URL(url + "/api/v1/brain-sync/sync-now").openConnection();
                conn.setRequestMethod("POST");
                conn.setConnectTimeout(4000);
                conn.setReadTimeout(8000);
                conn.setRequestProperty("X-Nisoo-Admin-Token", tok);
                conn.setRequestProperty("Content-Type", "application/json");
                conn.setDoOutput(true);
                conn.getOutputStream().write("{}".getBytes());
                conn.getResponseCode();
                conn.disconnect();
            } catch (Exception ignored) {
                // Offline standalone mode — silent defer until next connection
            }
        });
    }

    @Override
    protected void handleOnDestroy() {
        stopInternal();
        executor.shutdownNow();
        super.handleOnDestroy();
    }

    private void stopInternal() {
        synchronized (lock) {
            if (coreProcess != null) {
                try {
                    coreProcess.destroy();
                } catch (Exception ignored) {
                }
                coreProcess = null;
            }
            adminUrl = "";
        }
    }

    private JSObject ensureStartedLocked() throws Exception {
        synchronized (lock) {
            if (coreProcess != null && coreProcess.isAlive() && !adminUrl.isEmpty() && !adminToken.isEmpty()) {
                JSObject ret = new JSObject();
                ret.put("ready", true);
                ret.put("serverUrl", adminUrl);
                ret.put("token", adminToken);
                ret.put("version", version);
                ret.put("dataDir", dataDirPath);
                return ret;
            }

            File nativeLibDir = new File(getContext().getApplicationInfo().nativeLibraryDir);
            File coreBin = new File(nativeLibDir, "libnisoo_core.so");
            if (!coreBin.exists() || !coreBin.canExecute()) {
                JSObject missing = new JSObject();
                missing.put("ready", false);
                missing.put("error", "embedded core binary not bundled (" + coreBin.getAbsolutePath() + ")");
                return missing;
            }

            File dataDir = new File(getContext().getFilesDir(), "nisoo");
            if (!dataDir.exists() && !dataDir.mkdirs()) {
                throw new IllegalStateException("unable to create data dir: " + dataDir.getAbsolutePath());
            }
            dataDirPath = dataDir.getAbsolutePath();

            ProcessBuilder pb = new ProcessBuilder(
                    coreBin.getAbsolutePath(),
                    "--desktop",
                    "--lite",
                    "--android",
                    "--port", "0",
                    "--data-dir", dataDirPath
            );
            Map<String, String> env = pb.environment();
            env.put("NISOO_ANDROID_MODE", "1");
            env.put("NISOO_DATA_DIR", dataDirPath);
            env.put("HOME", dataDirPath);
            env.put("TMPDIR", getContext().getCacheDir().getAbsolutePath());
            pb.redirectErrorStream(false);

            coreProcess = pb.start();
            // Drain stderr asynchronously so child buffer never blocks
            Process procRef = coreProcess;
            new Thread(() -> {
                try (BufferedReader errReader = new BufferedReader(new InputStreamReader(procRef.getErrorStream()))) {
                    String line;
                    while ((line = errReader.readLine()) != null) {
                        Log.d(TAG, "[core] " + line);
                    }
                } catch (Exception ignored) {
                }
            }, "nisoo-core-stderr").start();

            String readyJson = "";
            long deadline = System.currentTimeMillis() + 15000L;
            BufferedReader outReader = new BufferedReader(new InputStreamReader(coreProcess.getInputStream()));
            while (System.currentTimeMillis() < deadline && coreProcess.isAlive()) {
                if (outReader.ready()) {
                    String line = outReader.readLine();
                    if (line == null) break;
                    if (line.startsWith(READY_PREFIX)) {
                        readyJson = line.substring(READY_PREFIX.length()).trim();
                        break;
                    }
                    if (line.startsWith(LEGACY_READY_PREFIX)) {
                        readyJson = line.substring(LEGACY_READY_PREFIX.length()).trim();
                        break;
                    }
                } else {
                    Thread.sleep(50);
                }
            }

            // Continue draining stdout in background
            new Thread(() -> {
                try {
                    while (outReader.readLine() != null) {
                        // discard routine log lines
                    }
                } catch (Exception ignored) {
                }
            }, "nisoo-core-stdout").start();

            if (readyJson.isEmpty()) {
                stopInternal();
                throw new IllegalStateException("local core timed out before emitting ready banner");
            }

            JSObject banner = new JSObject(readyJson);
            adminUrl = banner.getString("adminUrl", "").replaceAll("/+$", "");
            version = banner.getString("version", "");
            adminToken = readAdminToken(new File(dataDir, "lite-secrets.env"));
            if (adminUrl.isEmpty() || adminToken.isEmpty()) {
                stopInternal();
                throw new IllegalStateException("local core missing adminUrl or lite-secrets token");
            }

            JSObject ret = new JSObject();
            ret.put("ready", true);
            ret.put("serverUrl", adminUrl);
            ret.put("token", adminToken);
            ret.put("version", version);
            ret.put("dataDir", dataDirPath);
            return ret;
        }
    }

    private static String readAdminToken(File secretsFile) {
        if (!secretsFile.exists()) return "";
        try (BufferedReader br = new BufferedReader(new FileReader(secretsFile))) {
            String line;
            String fallback = "";
            while ((line = br.readLine()) != null) {
                String trimmed = line.trim();
                if (trimmed.startsWith("NISOO_ADMIN_TOKEN=")) {
                    return unquote(trimmed.substring("NISOO_ADMIN_TOKEN=".length()));
                }
                if (trimmed.startsWith("ERDAI_ADMIN_TOKEN=")) {
                    fallback = unquote(trimmed.substring("ERDAI_ADMIN_TOKEN=".length()));
                }
            }
            return fallback;
        } catch (Exception ex) {
            return "";
        }
    }

    private static String unquote(String v) {
        String s = v.trim();
        if ((s.startsWith("\"") && s.endsWith("\"")) || (s.startsWith("'") && s.endsWith("'"))) {
            return s.substring(1, s.length() - 1).trim();
        }
        return s;
    }
}
