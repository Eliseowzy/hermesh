#include "napi_common.h"
#include <atomic>
#include <cstdlib>
#include <dlfcn.h>
#include <mutex>
#include <pthread.h>
#include <unordered_map>

namespace {

using FnStart = char *(*)(const char *);
using FnSetFileKey = int (*)(const void *, int);
using FnVoid = void (*)(void);
using FnSetCellular = void (*)(int);
using FnFree = void (*)(char *);
using FnFreeBytes = void (*)(void *);
using FnUnary = int (*)(const char *, const void *, int, int, void **, int *, char **, char **);
using FnStreamOpen = long long (*)(const char *, const void *, int);
using FnStreamNext = int (*)(long long, void **, int *, char **, char **);
using FnStreamClose = void (*)(long long);

struct CoreSyms {
    std::mutex mu;
    void *handle = nullptr;
    std::vector<uint8_t> pendingKey;
    FnStart start = nullptr;
    FnSetFileKey setFileKey = nullptr;
    FnVoid resume = nullptr;
    FnVoid pause = nullptr;
    FnVoid networkChanged = nullptr;
    FnVoid pathChanged = nullptr;
    FnSetCellular setCellular = nullptr;
    FnFree freeStr = nullptr;
    FnFreeBytes freeBytes = nullptr;
    FnUnary unary = nullptr;
    FnStreamOpen streamOpen = nullptr;
    FnStreamNext streamNext = nullptr;
    FnStreamClose streamClose = nullptr;

    bool ensureLoaded(const std::string &bundleLibDir, std::string &errOut) {
        std::lock_guard<std::mutex> lk(mu);
        if (handle) return true;
        std::vector<std::string> candidates = {
            "libhermeshcore.so",
            "/data/storage/el1/bundle/libs/arm64/libhermeshcore.so",
        };
        if (!bundleLibDir.empty()) {
            candidates.push_back(bundleLibDir + "/libhermeshcore.so");
        }
        std::string lastErr = "dlopen failed";
        for (const auto &c : candidates) {
            handle = dlopen(c.c_str(), RTLD_NOW);
            if (handle) break;
            const char *de = dlerror();
            if (de) lastErr = de;
        }
        if (!handle) {
            errOut = lastErr;
            return false;
        }
        start = reinterpret_cast<FnStart>(dlsym(handle, "HermeshCoreStart"));
        setFileKey = reinterpret_cast<FnSetFileKey>(dlsym(handle, "HermeshCoreSetFileKey"));
        resume = reinterpret_cast<FnVoid>(dlsym(handle, "HermeshCoreResume"));
        pause = reinterpret_cast<FnVoid>(dlsym(handle, "HermeshCorePause"));
        networkChanged = reinterpret_cast<FnVoid>(dlsym(handle, "HermeshCoreNetworkChanged"));
        pathChanged = reinterpret_cast<FnVoid>(dlsym(handle, "HermeshCorePathChanged"));
        setCellular = reinterpret_cast<FnSetCellular>(dlsym(handle, "HermeshCoreSetCellular"));
        freeStr = reinterpret_cast<FnFree>(dlsym(handle, "HermeshCoreFree"));
        freeBytes = reinterpret_cast<FnFreeBytes>(dlsym(handle, "HermeshCoreFreeBytes"));
        unary = reinterpret_cast<FnUnary>(dlsym(handle, "HermeshCoreUnary"));
        streamOpen = reinterpret_cast<FnStreamOpen>(dlsym(handle, "HermeshCoreStreamOpen"));
        streamNext = reinterpret_cast<FnStreamNext>(dlsym(handle, "HermeshCoreStreamNext"));
        streamClose = reinterpret_cast<FnStreamClose>(dlsym(handle, "HermeshCoreStreamClose"));

        if (!pendingKey.empty() && setFileKey) {
            setFileKey(pendingKey.data(), static_cast<int>(pendingKey.size()));
            std::fill(pendingKey.begin(), pendingKey.end(), 0);
            pendingKey.clear();
        }
        return start != nullptr && unary != nullptr;
    }
} g_core;

static napi_value CoreSetFileKey(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    auto key = NapiGetBytes(env, argv[0]);
    int rc = -1;
    if (key.size() == 32) {
        std::lock_guard<std::mutex> lk(g_core.mu);
        if (g_core.handle && g_core.setFileKey) {
            rc = g_core.setFileKey(key.data(), 32);
        } else {
            g_core.pendingKey = key;
            rc = 0;
        }
        std::fill(key.begin(), key.end(), 0);
    }
    napi_value out = nullptr;
    napi_create_int32(env, rc, &out);
    return out;
}

static napi_value CoreStart(napi_env env, napi_callback_info info) {
    size_t argc = 2;
    napi_value argv[2];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    std::string libDir = argc > 0 ? NapiGetString(env, argv[0]) : "";
    std::string dataDir = argc > 1 ? NapiGetString(env, argv[1]) : "";
    std::string err;
    if (!g_core.ensureLoaded(libDir, err)) {
        return NapiMakeString(env, std::string("{\"error\":\"") + err + "\"}");
    }
    char *raw = g_core.start(dataDir.c_str());
    std::string json = raw ? raw : "{\"error\":\"null start response\"}";
    if (raw) g_core.freeStr(raw);
    return NapiMakeString(env, json);
}

static napi_value CorePause(napi_env env, napi_callback_info) {
    if (g_core.pause) g_core.pause();
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

static napi_value CoreResume(napi_env env, napi_callback_info) {
    if (g_core.resume) g_core.resume();
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

static napi_value CoreNetworkChanged(napi_env env, napi_callback_info) {
    if (g_core.networkChanged) g_core.networkChanged();
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

static napi_value CorePathChanged(napi_env env, napi_callback_info) {
    if (g_core.pathChanged) g_core.pathChanged();
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

static napi_value CoreSetCellular(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    bool cellular = false;
    napi_get_value_bool(env, argv[0], &cellular);
    if (g_core.setCellular) g_core.setCellular(cellular ? 1 : 0);
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

struct UnaryWork {
    napi_async_work work = nullptr;
    napi_deferred deferred = nullptr;
    std::string method;
    std::vector<uint8_t> req;
    int32_t timeoutMs = 10000;
    int rc = -1;
    std::vector<uint8_t> resp;
    std::string errText;
};

static void UnaryExecute(napi_env, void *data) {
    auto *w = static_cast<UnaryWork *>(data);
    if (!g_core.unary) {
        w->rc = -1;
        w->errText = "unavailable: Hermesh core is not loaded";
        return;
    }
    void *out = nullptr;
    int outLen = 0;
    char *code = nullptr;
    char *msg = nullptr;
    const void *reqPtr = w->req.empty() ? nullptr : w->req.data();
    w->rc = g_core.unary(w->method.c_str(), reqPtr, static_cast<int>(w->req.size()), w->timeoutMs, &out, &outLen, &code, &msg);
    if (w->rc == 0) {
        if (out && outLen > 0) {
            const auto *p = static_cast<const uint8_t *>(out);
            w->resp.assign(p, p + outLen);
        }
    } else {
        w->errText = std::string(code ? code : "internal") + ": " + (msg ? msg : "unary call failed");
    }
    if (out) g_core.freeBytes(out);
    if (code) g_core.freeStr(code);
    if (msg) g_core.freeStr(msg);
}

static void UnaryComplete(napi_env env, napi_status, void *data) {
    auto *w = static_cast<UnaryWork *>(data);
    if (w->rc == 0) {
        void *abData = nullptr;
        napi_value ab = nullptr;
        napi_create_arraybuffer(env, w->resp.size(), &abData, &ab);
        if (!w->resp.empty() && abData) {
            memcpy(abData, w->resp.data(), w->resp.size());
        }
        napi_resolve_deferred(env, w->deferred, ab);
    } else {
        napi_value msg = NapiMakeString(env, w->errText);
        napi_value errObj = nullptr;
        napi_create_error(env, nullptr, msg, &errObj);
        napi_reject_deferred(env, w->deferred, errObj);
    }
    napi_delete_async_work(env, w->work);
    delete w;
}

static napi_value CoreUnary(napi_env env, napi_callback_info info) {
    size_t argc = 3;
    napi_value argv[3];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);

    auto *w = new UnaryWork();
    w->method = NapiGetString(env, argv[0]);
    w->req = NapiGetBytes(env, argv[1]);
    if (argc >= 3) {
        napi_get_value_int32(env, argv[2], &w->timeoutMs);
    }

    napi_value promise = nullptr;
    napi_create_promise(env, &w->deferred, &promise);
    napi_value resName = NapiMakeString(env, "HermeshCoreUnary");
    napi_create_async_work(env, nullptr, resName, UnaryExecute, UnaryComplete, w, &w->work);
    napi_queue_async_work(env, w->work);
    return promise;
}

static napi_value CoreUnarySync(napi_env env, napi_callback_info info) {
    size_t argc = 3;
    napi_value argv[3];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    if (!g_core.unary) {
        napi_throw_error(env, "unavailable", "Hermesh core is not loaded");
        return nullptr;
    }
    std::string method = NapiGetString(env, argv[0]);
    auto req = NapiGetBytes(env, argv[1]);
    int32_t timeoutMs = 10000;
    if (argc >= 3) napi_get_value_int32(env, argv[2], &timeoutMs);

    void *out = nullptr;
    int outLen = 0;
    char *code = nullptr;
    char *msg = nullptr;
    int rc = g_core.unary(method.c_str(), req.empty() ? nullptr : req.data(), static_cast<int>(req.size()), timeoutMs, &out, &outLen, &code, &msg);
    if (rc != 0) {
        std::string err = std::string(code ? code : "internal") + ": " + (msg ? msg : "unary failed");
        if (out) g_core.freeBytes(out);
        if (code) g_core.freeStr(code);
        if (msg) g_core.freeStr(msg);
        napi_throw_error(env, nullptr, err.c_str());
        return nullptr;
    }
    void *abData = nullptr;
    napi_value ab = nullptr;
    napi_create_arraybuffer(env, static_cast<size_t>(outLen), &abData, &ab);
    if (out && outLen > 0 && abData) {
        memcpy(abData, out, static_cast<size_t>(outLen));
    }
    if (out) g_core.freeBytes(out);
    if (code) g_core.freeStr(code);
    if (msg) g_core.freeStr(msg);
    return ab;
}

// Dedicated 256 KB pthread + napi_threadsafe_function per stream so libuv's 4-thread pool is never starved.
struct StreamFrame {
    std::vector<uint8_t> bytes;
};

struct StreamEnd {
    std::string err;
};

struct StreamHandle {
    long long sid = 0;
    std::atomic<bool> closed{false};
    napi_threadsafe_function frameTsfn = nullptr;
    napi_threadsafe_function endTsfn = nullptr;
};

static void StreamFrameJsCb(napi_env env, napi_value jsCb, void *, void *data) {
    auto *f = static_cast<StreamFrame *>(data);
    if (env && jsCb && f) {
        void *abData = nullptr;
        napi_value ab = nullptr;
        napi_create_arraybuffer(env, f->bytes.size(), &abData, &ab);
        if (!f->bytes.empty() && abData) {
            memcpy(abData, f->bytes.data(), f->bytes.size());
        }
        napi_value undef = nullptr;
        napi_get_undefined(env, &undef);
        napi_call_function(env, undef, jsCb, 1, &ab, nullptr);
    }
    delete f;
}

static void StreamEndJsCb(napi_env env, napi_value jsCb, void *context, void *data) {
    auto *e = static_cast<StreamEnd *>(data);
    auto *h = static_cast<StreamHandle *>(context);
    if (env && jsCb && e) {
        napi_value arg = NapiMakeString(env, e->err);
        napi_value undef = nullptr;
        napi_get_undefined(env, &undef);
        napi_call_function(env, undef, jsCb, 1, &arg, nullptr);
    }
    delete e;
    if (h) {
        if (h->frameTsfn) napi_release_threadsafe_function(h->frameTsfn, napi_tsfn_release);
        if (h->endTsfn) napi_release_threadsafe_function(h->endTsfn, napi_tsfn_release);
        delete h;
    }
}

static void *StreamReaderThread(void *arg) {
    auto *h = static_cast<StreamHandle *>(arg);
    std::string endErr;
    while (!h->closed.load()) {
        void *out = nullptr;
        int outLen = 0;
        char *code = nullptr;
        char *msg = nullptr;
        int rc = g_core.streamNext(h->sid, &out, &outLen, &code, &msg);
        if (rc > 0) {
            auto *frame = new StreamFrame();
            if (out && outLen > 0) {
                const auto *p = static_cast<const uint8_t *>(out);
                frame->bytes.assign(p, p + outLen);
            }
            if (out) g_core.freeBytes(out);
            if (code) g_core.freeStr(code);
            if (msg) g_core.freeStr(msg);
            if (napi_call_threadsafe_function(h->frameTsfn, frame, napi_tsfn_blocking) != napi_ok) {
                delete frame;
                break;
            }
        } else {
            if (rc < 0 && !h->closed.load()) {
                endErr = std::string(code ? code : "stream_error") + ": " + (msg ? msg : "");
            }
            if (out) g_core.freeBytes(out);
            if (code) g_core.freeStr(code);
            if (msg) g_core.freeStr(msg);
            break;
        }
    }
    auto *end = new StreamEnd{endErr};
    napi_call_threadsafe_function(h->endTsfn, end, napi_tsfn_blocking);
    return nullptr;
}

static std::mutex g_streamsMu;
static std::unordered_map<long long, StreamHandle *> g_streams;

static napi_value CoreStreamOpen(napi_env env, napi_callback_info info) {
    size_t argc = 4;
    napi_value argv[4];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    if (!g_core.streamOpen) {
        napi_value zero;
        napi_create_int64(env, 0, &zero);
        return zero;
    }
    std::string method = NapiGetString(env, argv[0]);
    auto req = NapiGetBytes(env, argv[1]);
    long long sid = g_core.streamOpen(method.c_str(), req.empty() ? nullptr : req.data(), static_cast<int>(req.size()));
    if (sid <= 0) {
        napi_value zero;
        napi_create_int64(env, 0, &zero);
        return zero;
    }

    auto *h = new StreamHandle();
    h->sid = sid;
    napi_value n1 = NapiMakeString(env, "HermeshStreamFrame");
    napi_value n2 = NapiMakeString(env, "HermeshStreamEnd");
    napi_create_threadsafe_function(env, argv[2], nullptr, n1, 1024, 1, h, nullptr, h, StreamFrameJsCb, &h->frameTsfn);
    napi_create_threadsafe_function(env, argv[3], nullptr, n2, 4, 1, h, nullptr, h, StreamEndJsCb, &h->endTsfn);

    {
        std::lock_guard<std::mutex> lk(g_streamsMu);
        g_streams[sid] = h;
    }

    pthread_attr_t attr;
    pthread_attr_init(&attr);
    pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
    pthread_attr_setstacksize(&attr, 256 * 1024);
    pthread_t tid;
    pthread_create(&tid, &attr, StreamReaderThread, h);
    pthread_attr_destroy(&attr);

    napi_value out = nullptr;
    napi_create_int64(env, sid, &out);
    return out;
}

static napi_value CoreStreamClose(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    int64_t sid = 0;
    napi_get_value_int64(env, argv[0], &sid);
    if (sid > 0) {
        {
            std::lock_guard<std::mutex> lk(g_streamsMu);
            auto it = g_streams.find(sid);
            if (it != g_streams.end()) {
                it->second->closed.store(true);
                g_streams.erase(it);
            }
        }
        if (g_core.streamClose) {
            g_core.streamClose(sid);
        }
    }
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

} // namespace

void RegisterCoreNapi(napi_env env, napi_value exports) {
    NapiExportFn(env, exports, "coreSetFileKey", CoreSetFileKey);
    NapiExportFn(env, exports, "coreStart", CoreStart);
    NapiExportFn(env, exports, "corePause", CorePause);
    NapiExportFn(env, exports, "coreResume", CoreResume);
    NapiExportFn(env, exports, "coreNetworkChanged", CoreNetworkChanged);
    NapiExportFn(env, exports, "corePathChanged", CorePathChanged);
    NapiExportFn(env, exports, "coreSetCellular", CoreSetCellular);
    NapiExportFn(env, exports, "coreUnary", CoreUnary);
    NapiExportFn(env, exports, "coreUnarySync", CoreUnarySync);
    NapiExportFn(env, exports, "coreStreamOpen", CoreStreamOpen);
    NapiExportFn(env, exports, "coreStreamClose", CoreStreamClose);
}
