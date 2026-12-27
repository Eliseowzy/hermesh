#include <napi/native_api.h>
#include <ace/xcomponent/native_interface_xcomponent.h>
#include <native_window/external_window.h>
#include <multimedia/player_framework/native_avcodec_videodecoder.h>
#include <multimedia/player_framework/native_avcodec_base.h>
#include <multimedia/player_framework/native_avformat.h>
#include <multimedia/player_framework/native_avbuffer.h>
#include <hilog/log.h>

#include <ft2build.h>
#include FT_FREETYPE_H
#include FT_TRUETYPE_TABLES_H

extern "C" {
#include "cmark-gfm.h"
#include "cmark-gfm-core-extensions.h"
#include "office.h"
}

#include <algorithm>
#include <atomic>
#include <chrono>
#include <condition_variable>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <deque>
#include <dirent.h>
#include <dlfcn.h>
#include <fstream>
#include <ifaddrs.h>
#include <linux/netlink.h>
#include <linux/rtnetlink.h>
#include <mutex>
#include <netdb.h>
#include <arpa/inet.h>
#include <pthread.h>
#include <sstream>
#include <string>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/types.h>
#include <sys/un.h>
#include <time.h>
#include <unistd.h>
#include <vector>

static uint64_t nowNs() {
    struct timespec ts;
    clock_gettime(CLOCK_MONOTONIC, &ts);
    return (uint64_t)ts.tv_sec * 1000000000ULL + (uint64_t)ts.tv_nsec;
}

static std::string getStr(napi_env env, napi_value v) {
    size_t len = 0;
    napi_get_value_string_utf8(env, v, nullptr, 0, &len);
    std::string s(len, '\0');
    napi_get_value_string_utf8(env, v, &s[0], len + 1, &len);
    return s;
}

static napi_value makeStr(napi_env env, const std::string &s) {
    napi_value out = nullptr;
    napi_create_string_utf8(env, s.c_str(), s.size(), &out);
    return out;
}

static int readThreadCount() {
    std::ifstream f("/proc/self/status");
    std::string line;
    while (std::getline(f, line)) {
        if (line.rfind("Threads:", 0) == 0) {
            return std::atoi(line.c_str() + 8);
        }
    }
    return -1;
}

static uint64_t readCpuTicks() {
    std::ifstream f("/proc/self/stat");
    std::string s;
    std::getline(f, s);
    auto rp = s.rfind(')');
    if (rp == std::string::npos) return 0;
    std::istringstream iss(s.substr(rp + 2));
    std::string state;
    uint64_t dummy = 0, utime = 0, stime = 0;
    iss >> state;
    for (int i = 0; i < 10; i++) iss >> dummy;
    iss >> utime >> stime;
    return utime + stime;
}

// ==================== 1. Go Core dlopen & FFI ====================
typedef char *(*FnStart)(const char *);
typedef int (*FnSetFileKey)(const void *, int);
typedef void (*FnVoid)(void);
typedef void (*FnSetCellular)(int);
typedef void (*FnFree)(char *);
typedef void (*FnFreeBytes)(void *);
typedef int (*FnUnary)(const char *, const void *, int, int, void **, int *, char **, char **);
typedef long long (*FnStreamOpen)(const char *, const void *, int);
typedef int (*FnStreamNext)(long long, void **, int *, char **, char **);
typedef void (*FnStreamClose)(long long);

struct CoreSyms {
    void *handle = nullptr;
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
} g_core;

static napi_value CoreLoadAndStart(napi_env env, napi_callback_info info) {
    size_t argc = 4;
    napi_value argv[4];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    std::string soDir = getStr(env, argv[0]);
    std::string dataDir = getStr(env, argv[1]);
    void *keyData = nullptr;
    size_t keyLen = 0;
    napi_get_typedarray_info(env, argv[2], nullptr, &keyLen, &keyData, nullptr, nullptr);
    std::string certFile = getStr(env, argv[3]);
    if (!certFile.empty()) {
        setenv("SSL_CERT_FILE", certFile.c_str(), 1);
    }

    uint64_t t0 = nowNs();
    if (!g_core.handle) {
        const char *candidates[] = {
            "libhermeshcore.so",
            "/data/storage/el1/bundle/libs/arm64/libhermeshcore.so",
            nullptr
        };
        std::string lastErr = "dlopen failed";
        for (int i = 0; candidates[i]; i++) {
            g_core.handle = dlopen(candidates[i], RTLD_NOW);
            if (g_core.handle) break;
            const char *de = dlerror();
            if (de) lastErr = de;
        }
        if (!g_core.handle && !soDir.empty()) {
            std::string full = soDir + "/libhermeshcore.so";
            g_core.handle = dlopen(full.c_str(), RTLD_NOW);
            if (!g_core.handle) {
                const char *de = dlerror();
                if (de) lastErr = de;
            }
        }
        if (!g_core.handle) {
            return makeStr(env, std::string("{\"error\":\"dlopen: ") + lastErr + "\"}");
        }
        g_core.start = (FnStart)dlsym(g_core.handle, "HermeshCoreStart");
        g_core.setFileKey = (FnSetFileKey)dlsym(g_core.handle, "HermeshCoreSetFileKey");
        g_core.resume = (FnVoid)dlsym(g_core.handle, "HermeshCoreResume");
        g_core.pause = (FnVoid)dlsym(g_core.handle, "HermeshCorePause");
        g_core.networkChanged = (FnVoid)dlsym(g_core.handle, "HermeshCoreNetworkChanged");
        g_core.pathChanged = (FnVoid)dlsym(g_core.handle, "HermeshCorePathChanged");
        g_core.setCellular = (FnSetCellular)dlsym(g_core.handle, "HermeshCoreSetCellular");
        g_core.freeStr = (FnFree)dlsym(g_core.handle, "HermeshCoreFree");
        g_core.freeBytes = (FnFreeBytes)dlsym(g_core.handle, "HermeshCoreFreeBytes");
        g_core.unary = (FnUnary)dlsym(g_core.handle, "HermeshCoreUnary");
        g_core.streamOpen = (FnStreamOpen)dlsym(g_core.handle, "HermeshCoreStreamOpen");
        g_core.streamNext = (FnStreamNext)dlsym(g_core.handle, "HermeshCoreStreamNext");
        g_core.streamClose = (FnStreamClose)dlsym(g_core.handle, "HermeshCoreStreamClose");
    }
    double loadMs = (nowNs() - t0) / 1e6;

    int keyRc = 0;
    if (keyLen == 32 && g_core.setFileKey) {
        keyRc = g_core.setFileKey(keyData, 32);
    }
    uint64_t t1 = nowNs();
    char *raw = g_core.start(dataDir.c_str());
    double startMs = (nowNs() - t1) / 1e6;
    std::string coreJson = raw ? raw : "{}";
    if (raw) g_core.freeStr(raw);

    std::ostringstream oss;
    oss << "{\"load_ms\":" << loadMs << ",\"start_ms\":" << startMs
        << ",\"file_key_rc\":" << keyRc << ",\"core\":" << coreJson << "}";
    return makeStr(env, oss.str());
}

static napi_value CoreControl(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    std::string op = getStr(env, argv[0]);
    uint64_t t0 = nowNs();
    if (g_core.handle) {
        if (op == "pause") g_core.pause();
        else if (op == "resume") g_core.resume();
        else if (op == "networkChanged") g_core.networkChanged();
        else if (op == "pathChanged") g_core.pathChanged();
        else if (op == "cellular1") g_core.setCellular(1);
        else if (op == "cellular0") g_core.setCellular(0);
    }
    double ms = (nowNs() - t0) / 1e6;
    napi_value res;
    napi_create_double(env, ms, &res);
    return res;
}

static napi_value CoreUnary(napi_env env, napi_callback_info info) {
    size_t argc = 3;
    napi_value argv[3];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    std::string method = getStr(env, argv[0]);
    void *reqData = nullptr;
    size_t reqLen = 0;
    napi_get_typedarray_info(env, argv[1], nullptr, &reqLen, &reqData, nullptr, nullptr);
    int32_t timeoutMs = 5000;
    napi_get_value_int32(env, argv[2], &timeoutMs);

    void *out = nullptr;
    int outLen = 0;
    char *code = nullptr, *msg = nullptr;
    int rc = g_core.unary(method.c_str(), reqData, (int)reqLen, timeoutMs, &out, &outLen, &code, &msg);
    if (rc != 0) {
        std::string err = std::string(code ? code : "err") + ": " + (msg ? msg : "");
        if (code) g_core.freeStr(code);
        if (msg) g_core.freeStr(msg);
        if (out) g_core.freeBytes(out);
        napi_throw_error(env, nullptr, err.c_str());
        return nullptr;
    }
    void *abData = nullptr;
    napi_value ab = nullptr;
    napi_create_arraybuffer(env, (size_t)outLen, &abData, &ab);
    if (outLen > 0 && out) memcpy(abData, out, (size_t)outLen);
    if (out) g_core.freeBytes(out);
    return ab;
}

static napi_value CoreUnaryBench(napi_env env, napi_callback_info info) {
    size_t argc = 2;
    napi_value argv[2];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    std::string method = getStr(env, argv[0]);
    int32_t n = 100;
    napi_get_value_int32(env, argv[1], &n);
    std::vector<uint64_t> dur;
    dur.reserve(n);
    int lastBytes = 0;
    for (int i = 0; i < n; i++) {
        void *out = nullptr;
        int outLen = 0;
        char *code = nullptr, *msg = nullptr;
        uint64_t t0 = nowNs();
        int rc = g_core.unary(method.c_str(), nullptr, 0, 5000, &out, &outLen, &code, &msg);
        dur.push_back(nowNs() - t0);
        if (rc == 0) lastBytes = outLen;
        if (out) g_core.freeBytes(out);
        if (code) g_core.freeStr(code);
        if (msg) g_core.freeStr(msg);
    }
    std::sort(dur.begin(), dur.end());
    std::ostringstream oss;
    oss << "{\"method\":\"" << method << "\",\"n\":" << n << ",\"bytes\":" << lastBytes
        << ",\"c_p50_us\":" << (dur[n / 2] / 1000.0)
        << ",\"c_p95_us\":" << (dur[(int)(n * 0.95)] / 1000.0) << "}";
    return makeStr(env, oss.str());
}

// ==================== 2. C pthread + napi_threadsafe_function Stream Benchmarks ====================
struct FramePacket {
    uint8_t *data;
    size_t len;
    uint64_t sendNs;
};

struct WatchBenchCtx {
    int n;
    int holdMs;
    napi_deferred deferred;
    napi_threadsafe_function frameTsfn;
    napi_threadsafe_function doneTsfn;
    std::atomic<int> frames{0};
    std::string resultJson;
};

static void WatchFrameJsCb(napi_env env, napi_value js_cb, void *context, void *data) {
    auto *pkt = (FramePacket *)data;
    auto *ctx = (WatchBenchCtx *)context;
    if (env && js_cb && pkt) {
        void *abData = nullptr;
        napi_value ab = nullptr;
        napi_create_arraybuffer(env, pkt->len, &abData, &ab);
        if (pkt->len > 0 && pkt->data) memcpy(abData, pkt->data, pkt->len);
        napi_value undef;
        napi_get_undefined(env, &undef);
        napi_call_function(env, undef, js_cb, 1, &ab, nullptr);
        ctx->frames.fetch_add(1);
    }
    if (pkt) {
        free(pkt->data);
        delete pkt;
    }
}

static void WatchDoneJsCb(napi_env env, napi_value js_cb, void *context, void *data) {
    auto *ctx = (WatchBenchCtx *)context;
    if (env && ctx) {
        napi_value res = makeStr(env, ctx->resultJson);
        napi_resolve_deferred(env, ctx->deferred, res);
        napi_release_threadsafe_function(ctx->frameTsfn, napi_tsfn_release);
        napi_release_threadsafe_function(ctx->doneTsfn, napi_tsfn_release);
        delete ctx;
    }
}

struct SingleWatchArg {
    long long sid;
    WatchBenchCtx *ctx;
};

static void *WatchReaderThread(void *arg) {
    auto *a = (SingleWatchArg *)arg;
    while (true) {
        void *out = nullptr;
        int outLen = 0;
        char *code = nullptr, *msg = nullptr;
        int rc = g_core.streamNext(a->sid, &out, &outLen, &code, &msg);
        if (code) g_core.freeStr(code);
        if (msg) g_core.freeStr(msg);
        if (rc <= 0) {
            if (out) g_core.freeBytes(out);
            break;
        }
        auto *pkt = new FramePacket();
        pkt->len = (size_t)outLen;
        pkt->data = (uint8_t *)malloc(pkt->len ? pkt->len : 1);
        if (outLen > 0 && out) memcpy(pkt->data, out, pkt->len);
        if (out) g_core.freeBytes(out);
        if (napi_call_threadsafe_function(a->ctx->frameTsfn, pkt, napi_tsfn_nonblocking) != napi_ok) {
            free(pkt->data);
            delete pkt;
        }
    }
    delete a;
    return nullptr;
}

static void *WatchCoordThread(void *arg) {
    auto *ctx = (WatchBenchCtx *)arg;
    int before = readThreadCount();
    std::vector<long long> sids(ctx->n);
    std::vector<pthread_t> tids(ctx->n);
    for (int i = 0; i < ctx->n; i++) {
        sids[i] = g_core.streamOpen("Watch", nullptr, 0);
        auto *wa = new SingleWatchArg{sids[i], ctx};
        pthread_create(&tids[i], nullptr, WatchReaderThread, wa);
    }
    usleep(ctx->holdMs * 1000);
    int during = readThreadCount();
    uint64_t t0 = nowNs();
    for (int i = 0; i < ctx->n; i++) g_core.streamClose(sids[i]);
    for (int i = 0; i < ctx->n; i++) pthread_join(tids[i], nullptr);
    double closeMs = (nowNs() - t0) / 1e6;
    usleep(200 * 1000);
    int after = readThreadCount();
    std::ostringstream oss;
    oss << "{\"n\":" << ctx->n << ",\"frames\":" << ctx->frames.load()
        << ",\"threads_before\":" << before << ",\"threads_during\":" << during
        << ",\"threads_after\":" << after << ",\"close_ms\":" << closeMs << "}";
    ctx->resultJson = oss.str();
    napi_call_threadsafe_function(ctx->doneTsfn, nullptr, napi_tsfn_blocking);
    return nullptr;
}

static napi_value CoreWatchStreamsBench(napi_env env, napi_callback_info info) {
    size_t argc = 3;
    napi_value argv[3];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    auto *ctx = new WatchBenchCtx();
    napi_get_value_int32(env, argv[0], &ctx->n);
    napi_get_value_int32(env, argv[1], &ctx->holdMs);

    napi_value promise;
    napi_create_promise(env, &ctx->deferred, &promise);
    napi_value name1 = makeStr(env, "watchFrame");
    napi_value name2 = makeStr(env, "watchDone");
    napi_create_threadsafe_function(env, argv[2], nullptr, name1, 4096, 1, ctx, nullptr, ctx, WatchFrameJsCb, &ctx->frameTsfn);
    napi_create_threadsafe_function(env, argv[2], nullptr, name2, 4, 1, ctx, nullptr, ctx, WatchDoneJsCb, &ctx->doneTsfn);

    pthread_t coord;
    pthread_create(&coord, nullptr, WatchCoordThread, ctx);
    pthread_detach(coord);
    return promise;
}

// Synthetic N7 high-rate stream benchmark (20 streams x 30fps / 200fps -> C pthread -> TSFN -> ArkTS)
struct SynthBenchCtx {
    int streams;
    int fps;
    int secs;
    napi_deferred deferred;
    napi_threadsafe_function frameTsfn;
    napi_threadsafe_function doneTsfn;
    std::mutex latMu;
    std::vector<uint64_t> latenciesNs;
    std::atomic<bool> stop{false};
    std::string resultJson;
};

static void SynthFrameJsCb(napi_env env, napi_value js_cb, void *context, void *data) {
    auto *pkt = (FramePacket *)data;
    auto *ctx = (SynthBenchCtx *)context;
    uint64_t recvNs = nowNs();
    if (env && js_cb && pkt) {
        void *abData = nullptr;
        napi_value ab = nullptr;
        napi_create_arraybuffer(env, pkt->len, &abData, &ab);
        memcpy(abData, pkt->data, pkt->len);
        napi_value undef;
        napi_get_undefined(env, &undef);
        napi_call_function(env, undef, js_cb, 1, &ab, nullptr);
        uint64_t d = recvNs > pkt->sendNs ? (recvNs - pkt->sendNs) : 0;
        std::lock_guard<std::mutex> lk(ctx->latMu);
        ctx->latenciesNs.push_back(d);
    }
    if (pkt) {
        free(pkt->data);
        delete pkt;
    }
}

static void SynthDoneJsCb(napi_env env, napi_value js_cb, void *context, void *data) {
    auto *ctx = (SynthBenchCtx *)context;
    napi_value res = makeStr(env, ctx->resultJson);
    napi_resolve_deferred(env, ctx->deferred, res);
    napi_release_threadsafe_function(ctx->frameTsfn, napi_tsfn_release);
    napi_release_threadsafe_function(ctx->doneTsfn, napi_tsfn_release);
    delete ctx;
}

static void *SynthStreamThread(void *arg) {
    auto *ctx = (SynthBenchCtx *)arg;
    uint64_t intervalUs = 1000000ULL / (uint64_t)ctx->fps;
    while (!ctx->stop.load()) {
        auto *pkt = new FramePacket();
        pkt->len = 128;
        pkt->data = (uint8_t *)malloc(128);
        memset(pkt->data, 0x42, 128);
        pkt->sendNs = nowNs();
        if (napi_call_threadsafe_function(ctx->frameTsfn, pkt, napi_tsfn_nonblocking) != napi_ok) {
            free(pkt->data);
            delete pkt;
        }
        usleep((useconds_t)intervalUs);
    }
    return nullptr;
}

static void *SynthCoordThread(void *arg) {
    auto *ctx = (SynthBenchCtx *)arg;
    int tBefore = readThreadCount();
    uint64_t cpu0 = readCpuTicks();
    uint64_t t0 = nowNs();
    std::vector<pthread_t> tids(ctx->streams);
    for (int i = 0; i < ctx->streams; i++) {
        pthread_create(&tids[i], nullptr, SynthStreamThread, ctx);
    }
    usleep(ctx->secs * 1000000);
    int tDuring = readThreadCount();
    ctx->stop.store(true);
    for (int i = 0; i < ctx->streams; i++) pthread_join(tids[i], nullptr);
    uint64_t cpu1 = readCpuTicks();
    double wallSec = (nowNs() - t0) / 1e9;
    long hz = sysconf(_SC_CLK_TCK);
    double cpuMsPerSec = hz > 0 ? ((cpu1 - cpu0) * 1000.0 / hz) / wallSec : -1;
    usleep(100 * 1000);
    int tAfter = readThreadCount();

    std::vector<uint64_t> lats;
    {
        std::lock_guard<std::mutex> lk(ctx->latMu);
        lats = ctx->latenciesNs;
    }
    std::sort(lats.begin(), lats.end());
    double p50Us = lats.empty() ? -1 : lats[lats.size() / 2] / 1000.0;
    double p95Us = lats.empty() ? -1 : lats[(size_t)(lats.size() * 0.95)] / 1000.0;

    std::ostringstream oss;
    oss << "{\"streams\":" << ctx->streams << ",\"fps\":" << ctx->fps
        << ",\"frames\":" << lats.size() << ",\"p50_us\":" << p50Us << ",\"p95_us\":" << p95Us
        << ",\"cpu_ms_per_sec\":" << cpuMsPerSec
        << ",\"threads_before\":" << tBefore << ",\"threads_during\":" << tDuring << ",\"threads_after\":" << tAfter << "}";
    ctx->resultJson = oss.str();
    napi_call_threadsafe_function(ctx->doneTsfn, nullptr, napi_tsfn_blocking);
    return nullptr;
}

static napi_value SynthStreamsBench(napi_env env, napi_callback_info info) {
    size_t argc = 4;
    napi_value argv[4];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    auto *ctx = new SynthBenchCtx();
    napi_get_value_int32(env, argv[0], &ctx->streams);
    napi_get_value_int32(env, argv[1], &ctx->fps);
    napi_get_value_int32(env, argv[2], &ctx->secs);

    napi_value promise;
    napi_create_promise(env, &ctx->deferred, &promise);
    napi_value n1 = makeStr(env, "synthFrame");
    napi_value n2 = makeStr(env, "synthDone");
    napi_create_threadsafe_function(env, argv[3], nullptr, n1, 8192, 1, ctx, nullptr, ctx, SynthFrameJsCb, &ctx->frameTsfn);
    napi_create_threadsafe_function(env, argv[3], nullptr, n2, 4, 1, ctx, nullptr, ctx, SynthDoneJsCb, &ctx->doneTsfn);

    pthread_t coord;
    pthread_create(&coord, nullptr, SynthCoordThread, ctx);
    pthread_detach(coord);
    return promise;
}

// ==================== 3. Sandbox Probe (N1, N2, TLS CAs, K4 Unix SO_PEERCRED) ====================
static int probeNetlink(std::string &errOut) {
    int fd = socket(AF_NETLINK, SOCK_RAW, NETLINK_ROUTE);
    if (fd < 0) {
        errOut = std::string("socket: ") + strerror(errno);
        return -1;
    }
    struct sockaddr_nl local = {};
    local.nl_family = AF_NETLINK;
    if (bind(fd, (struct sockaddr *)&local, sizeof(local)) < 0) {
        errOut = std::string("bind: ") + strerror(errno);
        close(fd);
        return -2;
    }
    struct {
        struct nlmsghdr nlh;
        struct rtgenmsg rtg;
    } req = {};
    req.nlh.nlmsg_len = NLMSG_LENGTH(sizeof(struct rtgenmsg));
    req.nlh.nlmsg_type = RTM_GETLINK;
    req.nlh.nlmsg_flags = NLM_F_REQUEST | NLM_F_DUMP;
    req.nlh.nlmsg_seq = 1;
    req.rtg.rtgen_family = AF_UNSPEC;
    if (send(fd, &req, req.nlh.nlmsg_len, 0) < 0) {
        errOut = std::string("send: ") + strerror(errno);
        close(fd);
        return -3;
    }
    char buf[4096];
    ssize_t n = recv(fd, buf, sizeof(buf), 0);
    if (n < 0) {
        errOut = std::string("recv: ") + strerror(errno);
        close(fd);
        return -4;
    }
    close(fd);
    return (int)n;
}

static int probeUnixSocket(const std::string &path, bool abstractNs, int &peerPid, int &peerUid, std::string &errOut) {
    int srv = socket(AF_UNIX, SOCK_STREAM, 0);
    if (srv < 0) { errOut = strerror(errno); return -1; }
    struct sockaddr_un addr = {};
    addr.sun_family = AF_UNIX;
    socklen_t slen = sizeof(addr);
    if (abstractNs) {
        addr.sun_path[0] = 0;
        strncpy(addr.sun_path + 1, path.c_str(), sizeof(addr.sun_path) - 2);
        slen = (socklen_t)(offsetof(struct sockaddr_un, sun_path) + 1 + path.size());
    } else {
        unlink(path.c_str());
        strncpy(addr.sun_path, path.c_str(), sizeof(addr.sun_path) - 1);
    }
    if (bind(srv, (struct sockaddr *)&addr, slen) != 0) {
        errOut = std::string("bind: ") + strerror(errno);
        close(srv);
        return -2;
    }
    if (listen(srv, 1) != 0) {
        errOut = std::string("listen: ") + strerror(errno);
        close(srv);
        return -3;
    }
    int cli = socket(AF_UNIX, SOCK_STREAM, 0);
    if (connect(cli, (struct sockaddr *)&addr, slen) != 0) {
        errOut = std::string("connect: ") + strerror(errno);
        close(cli);
        close(srv);
        return -4;
    }
    int acc = accept(srv, nullptr, nullptr);
    struct ucred cred = {};
    socklen_t clen = sizeof(cred);
    int rc = getsockopt(acc, SOL_SOCKET, SO_PEERCRED, &cred, &clen);
    if (rc != 0) errOut = std::string("SO_PEERCRED: ") + strerror(errno);
    peerPid = (int)cred.pid;
    peerUid = (int)cred.uid;
    close(acc);
    close(cli);
    close(srv);
    if (!abstractNs) unlink(path.c_str());
    return rc == 0 ? 0 : -5;
}

static napi_value SandboxProbe(napi_env env, napi_callback_info info) {
    size_t argc = 2;
    napi_value argv[2];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    std::string tempDir = getStr(env, argv[0]);
    std::string dnsHost = getStr(env, argv[1]);

    // N1-a: AF_NETLINK RTM_GETLINK
    std::string nlErr;
    uint64_t tNl = nowNs();
    int nlBytes = probeNetlink(nlErr);
    double nlUs = (nowNs() - tNl) / 1000.0;

    // N1-b: getifaddrs()
    std::string ifaList;
    std::vector<uint64_t> ifaDur;
    for (int r = 0; r < 15; r++) {
        uint64_t t0 = nowNs();
        struct ifaddrs *ifa = nullptr;
        if (getifaddrs(&ifa) == 0) {
            if (r == 0) {
                for (auto *p = ifa; p; p = p->ifa_next) {
                    if (!p->ifa_addr) continue;
                    int f = p->ifa_addr->sa_family;
                    if (f == AF_INET || f == AF_INET6) {
                        char h[INET6_ADDRSTRLEN] = {};
                        void *a = f == AF_INET ? (void *)&((struct sockaddr_in *)p->ifa_addr)->sin_addr
                                               : (void *)&((struct sockaddr_in6 *)p->ifa_addr)->sin6_addr;
                        inet_ntop(f, a, h, sizeof(h));
                        if (!ifaList.empty()) ifaList += ",";
                        ifaList += std::string(p->ifa_name) + "=" + h;
                    }
                }
            }
            freeifaddrs(ifa);
        }
        ifaDur.push_back(nowNs() - t0);
    }
    std::sort(ifaDur.begin(), ifaDur.end());

    // N1-c: UDP connect source IP
    std::string udpSrc;
    uint64_t tUdp = nowNs();
    int ufd = socket(AF_INET, SOCK_DGRAM, 0);
    if (ufd >= 0) {
        struct sockaddr_in dst = {};
        dst.sin_family = AF_INET;
        dst.sin_port = htons(53);
        inet_pton(AF_INET, "10.0.2.2", &dst.sin_addr);
        if (connect(ufd, (struct sockaddr *)&dst, sizeof(dst)) == 0) {
            struct sockaddr_in loc = {};
            socklen_t llen = sizeof(loc);
            getsockname(ufd, (struct sockaddr *)&loc, &llen);
            char h[INET_ADDRSTRLEN] = {};
            inet_ntop(AF_INET, &loc.sin_addr, h, sizeof(h));
            udpSrc = h;
        }
        close(ufd);
    }
    double udpUs = (nowNs() - tUdp) / 1000.0;

    // N2: /etc/resolv.conf & getaddrinfo
    std::ifstream rf("/etc/resolv.conf");
    std::string resolvConf;
    if (rf.good()) {
        std::string l;
        while (std::getline(rf, l)) {
            if (!l.empty() && l[0] != '#') resolvConf += l + ";";
        }
    } else {
        resolvConf = "NOT_FOUND";
    }
    std::string dnsRes;
    double dnsMs = -1;
    if (!dnsHost.empty()) {
        struct addrinfo hints = {}, *res = nullptr;
        hints.ai_socktype = SOCK_STREAM;
        uint64_t t0 = nowNs();
        int grc = getaddrinfo(dnsHost.c_str(), "443", &hints, &res);
        dnsMs = (nowNs() - t0) / 1e6;
        if (grc == 0 && res) {
            for (auto *p = res; p; p = p->ai_next) {
                char h[INET6_ADDRSTRLEN] = {};
                void *a = p->ai_family == AF_INET ? (void *)&((struct sockaddr_in *)p->ai_addr)->sin_addr
                                                  : (void *)&((struct sockaddr_in6 *)p->ai_addr)->sin6_addr;
                inet_ntop(p->ai_family, a, h, sizeof(h));
                if (!dnsRes.empty()) dnsRes += ",";
                dnsRes += h;
            }
            freeaddrinfo(res);
        } else {
            dnsRes = std::string("err:") + gai_strerror(grc);
        }
    }

    // TLS CA certificate paths inside sandbox
    const char *caCandidates[] = {
        "/etc/ssl/certs/cacert.pem",
        "/etc/ssl/certs",
        "/etc/security/certificates",
        "/system/etc/security/certificates",
        "/system/etc/ssl/certs/cacert.pem"
    };
    std::ostringstream caJson;
    caJson << "{";
    for (size_t i = 0; i < 5; i++) {
        if (i > 0) caJson << ",";
        struct stat st = {};
        caJson << "\"" << caCandidates[i] << "\":\"";
        if (stat(caCandidates[i], &st) == 0) {
            if (S_ISDIR(st.st_mode)) {
                int cnt = 0;
                DIR *d = opendir(caCandidates[i]);
                if (d) {
                    while (readdir(d)) cnt++;
                    closedir(d);
                }
                caJson << "dir(" << cnt << ")";
            } else {
                caJson << "file(" << st.st_size << ")";
            }
        } else {
            caJson << "missing(" << strerror(errno) << ")";
        }
        caJson << "\"";
    }
    caJson << "}";

    // K4: Filesystem Unix socket vs Abstract Unix socket + SO_PEERCRED
    int fsPid = -1, fsUid = -1, absPid = -1, absUid = -1;
    std::string fsErr, absErr;
    int fsRc = probeUnixSocket(tempDir + "/screen-probe.sock", false, fsPid, fsUid, fsErr);
    int absRc = probeUnixSocket("hermesh-probe-sock", true, absPid, absUid, absErr);

    std::ostringstream oss;
    oss << "{\"my_pid\":" << getpid() << ",\"my_uid\":" << getuid()
        << ",\"netlink_bytes\":" << nlBytes << ",\"netlink_us\":" << nlUs << ",\"netlink_err\":\"" << nlErr << "\""
        << ",\"getifaddrs\":\"" << ifaList << "\",\"getifaddrs_p50_us\":" << (ifaDur[7] / 1000.0)
        << ",\"udp_src\":\"" << udpSrc << "\",\"udp_us\":" << udpUs
        << ",\"resolv_conf\":\"" << resolvConf << "\",\"getaddrinfo\":\"" << dnsRes << "\",\"getaddrinfo_ms\":" << dnsMs
        << ",\"ca_paths\":" << caJson.str()
        << ",\"unix_fs_rc\":" << fsRc << ",\"unix_fs_pid\":" << fsPid << ",\"unix_fs_uid\":" << fsUid << ",\"unix_fs_err\":\"" << fsErr << "\""
        << ",\"unix_abs_rc\":" << absRc << ",\"unix_abs_pid\":" << absPid << ",\"unix_abs_uid\":" << absUid << ",\"unix_abs_err\":\"" << absErr << "\"}";
    return makeStr(env, oss.str());
}

// ==================== 4. swift-cmark 0.9.0 Node-API (R2) ====================
enum {
    K_DOCUMENT, K_BLOCK_QUOTE, K_LIST, K_ITEM, K_CODE_BLOCK, K_HTML_BLOCK, K_PARAGRAPH, K_HEADING, K_THEMATIC_BREAK,
    K_TEXT, K_SOFTBREAK, K_LINEBREAK, K_CODE, K_HTML_INLINE, K_EMPH, K_STRONG, K_LINK, K_IMAGE,
    K_TABLE, K_TABLE_HEADER, K_TABLE_ROW, K_TABLE_CELL, K_STRIKETHROUGH, K_OTHER,
};

static int mdKind(cmark_node *n) {
    switch (cmark_node_get_type(n)) {
    case CMARK_NODE_DOCUMENT: return K_DOCUMENT;
    case CMARK_NODE_BLOCK_QUOTE: return K_BLOCK_QUOTE;
    case CMARK_NODE_LIST: return K_LIST;
    case CMARK_NODE_ITEM: return K_ITEM;
    case CMARK_NODE_CODE_BLOCK: return K_CODE_BLOCK;
    case CMARK_NODE_HTML_BLOCK: return K_HTML_BLOCK;
    case CMARK_NODE_PARAGRAPH: return K_PARAGRAPH;
    case CMARK_NODE_HEADING: return K_HEADING;
    case CMARK_NODE_THEMATIC_BREAK: return K_THEMATIC_BREAK;
    case CMARK_NODE_TEXT: return K_TEXT;
    case CMARK_NODE_SOFTBREAK: return K_SOFTBREAK;
    case CMARK_NODE_LINEBREAK: return K_LINEBREAK;
    case CMARK_NODE_CODE: return K_CODE;
    case CMARK_NODE_HTML_INLINE: return K_HTML_INLINE;
    case CMARK_NODE_EMPH: return K_EMPH;
    case CMARK_NODE_STRONG: return K_STRONG;
    case CMARK_NODE_LINK: return K_LINK;
    case CMARK_NODE_IMAGE: return K_IMAGE;
    default: break;
    }
    const char *t = cmark_node_get_type_string(n);
    if (!t) return K_OTHER;
    if (!strcmp(t, "table")) return K_TABLE;
    if (!strcmp(t, "table_header")) return K_TABLE_HEADER;
    if (!strcmp(t, "table_row")) return K_TABLE_ROW;
    if (!strcmp(t, "table_cell")) return K_TABLE_CELL;
    if (!strcmp(t, "strikethrough")) return K_STRIKETHROUGH;
    return K_OTHER;
}

static cmark_node *parseCmarkDoc(const char *p, size_t n) {
    cmark_gfm_core_extensions_ensure_registered();
    cmark_parser *ps = cmark_parser_new(CMARK_OPT_TABLE_SPANS | CMARK_OPT_SMART);
    const char *exts[] = {"table", "strikethrough", "tasklist"};
    for (int i = 0; i < 3; i++) cmark_parser_attach_syntax_extension(ps, cmark_find_syntax_extension(exts[i]));
    cmark_parser_feed(ps, p, n);
    cmark_node *doc = cmark_parser_finish(ps);
    cmark_parser_free(ps);
    return doc;
}

static int countNodes(cmark_node *n) {
    int c = 1;
    for (cmark_node *x = cmark_node_first_child(n); x; x = cmark_node_next(x)) c += countNodes(x);
    return c;
}

struct MdBuf {
    std::vector<uint8_t> b;
    void put32(int32_t v) {
        const uint8_t *p = (const uint8_t *)&v;
        b.insert(b.end(), p, p + 4);
    }
    void putStr(const char *s, int len) {
        if (!s) { put32(-1); return; }
        int n = len >= 0 ? len : (int)strlen(s);
        put32(n);
        if (n > 0) b.insert(b.end(), (const uint8_t *)s, (const uint8_t *)s + n);
    }
};

static void serNode(MdBuf &b, cmark_node *n) {
    int k = mdKind(n), a = 0, c = 0;
    const char *lit = cmark_node_get_literal(n), *extra = nullptr;
    int extraLen = -1;
    switch (k) {
    case K_HEADING: a = cmark_node_get_heading_level(n); break;
    case K_LIST:
        a = cmark_node_get_list_type(n) == CMARK_ORDERED_LIST;
        c = cmark_node_get_list_start(n);
        break;
    case K_ITEM:
        a = strcmp(cmark_node_get_type_string(n), "tasklist") ? -1 : cmark_gfm_extensions_get_tasklist_item_checked(n) ? 1 : 0;
        break;
    case K_CODE_BLOCK: extra = cmark_node_get_fence_info(n); break;
    case K_LINK: case K_IMAGE: extra = cmark_node_get_url(n); break;
    case K_TABLE:
        a = cmark_gfm_extensions_get_table_columns(n);
        extra = (const char *)cmark_gfm_extensions_get_table_alignments(n);
        extraLen = extra ? a : -1;
        break;
    default: break;
    }
    b.put32(k); b.put32(a); b.put32(c);
    b.putStr(lit, -1);
    b.putStr(extra, extraLen);
    int kids = 0;
    for (cmark_node *x = cmark_node_first_child(n); x; x = cmark_node_next(x)) kids++;
    b.put32(kids);
    for (cmark_node *x = cmark_node_first_child(n); x; x = cmark_node_next(x)) serNode(b, x);
}

static napi_value MdParseOnly(napi_env env, napi_callback_info info) {
    size_t argc = 2;
    napi_value argv[2];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    void *data = nullptr;
    size_t len = 0;
    napi_get_typedarray_info(env, argv[0], nullptr, &len, &data, nullptr, nullptr);
    int32_t iters = 1;
    if (argc >= 2) napi_get_value_int32(env, argv[1], &iters);
    if (iters <= 1) {
        cmark_node *doc = parseCmarkDoc((const char *)data, len);
        int cnt = doc ? countNodes(doc) : 0;
        if (doc) cmark_node_free(doc);
        napi_value res;
        napi_create_int32(env, cnt, &res);
        return res;
    }
    std::vector<uint64_t> cOnly, cBuf;
    int nodes = 0;
    size_t bufBytes = 0;
    for (int i = 0; i < iters; i++) {
        uint64_t t0 = nowNs();
        cmark_node *doc = parseCmarkDoc((const char *)data, len);
        if (i == 0 && doc) nodes = countNodes(doc);
        if (doc) cmark_node_free(doc);
        cOnly.push_back(nowNs() - t0);

        uint64_t t1 = nowNs();
        cmark_node *doc2 = parseCmarkDoc((const char *)data, len);
        MdBuf b;
        b.b.reserve(len * 2 + 256);
        if (doc2) {
            serNode(b, doc2);
            cmark_node_free(doc2);
        }
        cBuf.push_back(nowNs() - t1);
        bufBytes = b.b.size();
    }
    std::sort(cOnly.begin(), cOnly.end());
    std::sort(cBuf.begin(), cBuf.end());
    std::ostringstream oss;
    oss << "{\"bytes\":" << len << ",\"nodes\":" << nodes << ",\"buf_bytes\":" << bufBytes
        << ",\"c_parse_p50_us\":" << (cOnly[iters / 2] / 1000.0)
        << ",\"c_parse_p95_us\":" << (cOnly[(int)(iters * 0.95)] / 1000.0)
        << ",\"c_ser_p50_us\":" << (cBuf[iters / 2] / 1000.0)
        << ",\"c_ser_p95_us\":" << (cBuf[(int)(iters * 0.95)] / 1000.0) << "}";
    return makeStr(env, oss.str());
}

static napi_value MdParseBuffer(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    void *data = nullptr;
    size_t len = 0;
    napi_get_typedarray_info(env, argv[0], nullptr, &len, &data, nullptr, nullptr);
    cmark_node *doc = parseCmarkDoc((const char *)data, len);
    MdBuf buf;
    buf.b.reserve(len * 2 + 256);
    if (doc) {
        serNode(buf, doc);
        cmark_node_free(doc);
    }
    void *abData = nullptr;
    napi_value ab = nullptr;
    napi_create_arraybuffer(env, buf.b.size(), &abData, &ab);
    if (!buf.b.empty()) memcpy(abData, buf.b.data(), buf.b.size());
    return ab;
}

// ==================== 5. Rust her-office-mobile (O1) ====================
static std::string runOfficeCall(const void *doc, size_t docLen, const std::string &reqJson) {
    char *res = hermesh_office_preview((const uint8_t *)doc, docLen, (const uint8_t *)reqJson.data(), reqJson.size());
    if (!res) return "{\"error\":\"null\"}";
    std::string out(res);
    hermesh_office_free(res);
    return out;
}

static napi_value OfficeBench(napi_env env, napi_callback_info info) {
    size_t argc = 3;
    napi_value argv[3];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    void *docx = nullptr, *pptx = nullptr, *xlsx = nullptr;
    size_t docxLen = 0, pptxLen = 0, xlsxLen = 0;
    napi_get_typedarray_info(env, argv[0], nullptr, &docxLen, &docx, nullptr, nullptr);
    napi_get_typedarray_info(env, argv[1], nullptr, &pptxLen, &pptx, nullptr, nullptr);
    napi_get_typedarray_info(env, argv[2], nullptr, &xlsxLen, &xlsx, nullptr, nullptr);

    // DOCX: open_document -> extract state -> render page 1
    uint64_t t0 = nowNs();
    std::string docxOpen = runOfficeCall(docx, docxLen, "{\"format\":\"open_document\",\"docx\":true}");
    auto pos = docxOpen.find("\"state\":\"");
    std::string docxState;
    if (pos != std::string::npos) {
        size_t s = pos + 9;
        size_t e = docxOpen.find('"', s);
        docxState = docxOpen.substr(s, e - s);
    }
    std::string docxPage = runOfficeCall(docx, docxLen, "{\"format\":\"docx\",\"page\":1,\"state\":\"" + docxState + "\"}");
    double docxMs = (nowNs() - t0) / 1e6;

    // PPTX: open_document -> render slide 1
    uint64_t t1 = nowNs();
    std::string pptxOpen = runOfficeCall(pptx, pptxLen, "{\"format\":\"open_document\",\"docx\":false}");
    pos = pptxOpen.find("\"state\":\"");
    std::string pptxState;
    if (pos != std::string::npos) {
        size_t s = pos + 9;
        size_t e = pptxOpen.find('"', s);
        pptxState = pptxOpen.substr(s, e - s);
    }
    std::string pptxPage = runOfficeCall(pptx, pptxLen, "{\"format\":\"pptx\",\"page\":1,\"state\":\"" + pptxState + "\"}");
    double pptxMs = (nowNs() - t1) / 1e6;

    // XLSX: tile Model A1:F10
    uint64_t t2 = nowNs();
    std::string xlsxTile = runOfficeCall(xlsx, xlsxLen, "{\"format\":\"xlsx\",\"sheet\":\"Model\",\"range\":\"A1:F10\",\"edits\":[]}");
    double xlsxMs = (nowNs() - t2) / 1e6;

    std::ostringstream oss;
    oss << "{\"docx_ms\":" << docxMs << ",\"docx_bytes\":" << docxPage.size()
        << ",\"docx_ok\":" << (docxPage.find("\"error\"") == std::string::npos ? "true" : "false")
        << ",\"pptx_ms\":" << pptxMs << ",\"pptx_bytes\":" << pptxPage.size()
        << ",\"pptx_ok\":" << (pptxPage.find("\"error\"") == std::string::npos ? "true" : "false")
        << ",\"xlsx_ms\":" << xlsxMs << ",\"xlsx_bytes\":" << xlsxTile.size()
        << ",\"xlsx_ok\":" << (xlsxTile.find("\"error\"") == std::string::npos ? "true" : "false") << "}";
    return makeStr(env, oss.str());
}

// ==================== 6. FreeType + Latin Modern Math (R3) ====================
static napi_value FreetypeBench(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    void *otf = nullptr;
    size_t otfLen = 0;
    napi_get_typedarray_info(env, argv[0], nullptr, &otfLen, &otf, nullptr, nullptr);

    FT_Library lib = nullptr;
    FT_Face face = nullptr;
    if (FT_Init_FreeType(&lib) != 0) return makeStr(env, "{\"error\":\"FT_Init_FreeType\"}");
    if (FT_New_Memory_Face(lib, (const FT_Byte *)otf, (FT_Long)otfLen, 0, &face) != 0) {
        FT_Done_FreeType(lib);
        return makeStr(env, "{\"error\":\"FT_New_Memory_Face\"}");
    }
    FT_Set_Pixel_Sizes(face, 0, 54);
    FT_ULong mathLen = 0;
    bool hasMathTable = (FT_Load_Sfnt_Table(face, FT_MAKE_TAG('M', 'A', 'T', 'H'), 0, nullptr, &mathLen) == 0 && mathLen > 0);

    // Benchmark 85 math symbol sequences (avg ~24 math codepoints including integrals, Greek, operators, radicals)
    const uint32_t cps[] = {
        0x222B, 'f', '(', 'x', ')', 'd', 'x', '=', 0x03B1, 'x', '2', '+', 0x03B2, 0x221A, 'y', '+',
        0x2211, 'n', '=', '1', 0x221E, '1', '/', 'k'
    };
    std::vector<uint64_t> dur;
    int renderedGlyphs = 0;
    for (int f = 0; f < 85; f++) {
        uint64_t t0 = nowNs();
        for (size_t i = 0; i < 24; i++) {
            FT_UInt gidx = FT_Get_Char_Index(face, cps[(i + f) % 24]);
            if (gidx && FT_Load_Glyph(face, gidx, FT_LOAD_RENDER) == 0) {
                renderedGlyphs++;
            }
        }
        dur.push_back(nowNs() - t0);
    }
    std::sort(dur.begin(), dur.end());
    std::string family = face->family_name ? face->family_name : "";
    long numGlyphs = face->num_glyphs;
    FT_Done_Face(face);
    FT_Done_FreeType(lib);

    std::ostringstream oss;
    oss << "{\"family\":\"" << family << "\",\"num_glyphs\":" << numGlyphs
        << ",\"math_table_bytes\":" << mathLen << ",\"has_math_table\":" << (hasMathTable ? "true" : "false")
        << ",\"rendered_glyphs\":" << renderedGlyphs
        << ",\"per_formula_p50_us\":" << (dur[42] / 1000.0)
        << ",\"per_formula_p95_us\":" << (dur[80] / 1000.0) << "}";
    return makeStr(env, oss.str());
}

// ==================== 7. XComponent + AVCodec H.264 Hardware/System Decoder (R8) ====================
static std::mutex g_winMu;
static OHNativeWindow *g_nativeWindow = nullptr;

static void OnSurfaceCreatedCB(OH_NativeXComponent *comp, void *window) {
    std::lock_guard<std::mutex> lk(g_winMu);
    g_nativeWindow = (OHNativeWindow *)window;
}
static void OnSurfaceChangedCB(OH_NativeXComponent *comp, void *window) {}
static void OnSurfaceDestroyedCB(OH_NativeXComponent *comp, void *window) {
    std::lock_guard<std::mutex> lk(g_winMu);
    if (g_nativeWindow == window) g_nativeWindow = nullptr;
}
static void DispatchTouchEventCB(OH_NativeXComponent *comp, void *window) {}

static OH_NativeXComponent_Callback g_xcCb = {
    OnSurfaceCreatedCB,
    OnSurfaceChangedCB,
    OnSurfaceDestroyedCB,
    DispatchTouchEventCB,
};

struct AccessUnit {
    const uint8_t *ptr;
    size_t len;
    bool isKey;
};

static std::vector<AccessUnit> splitH264AccessUnits(const uint8_t *buf, size_t len) {
    std::vector<size_t> starts;
    for (size_t i = 0; i + 4 <= len; i++) {
        if (buf[i] == 0 && buf[i + 1] == 0 && buf[i + 2] == 0 && buf[i + 3] == 1) {
            starts.push_back(i);
            i += 3;
        } else if (buf[i] == 0 && buf[i + 1] == 0 && buf[i + 2] == 1) {
            starts.push_back(i);
            i += 2;
        }
    }
    std::vector<AccessUnit> units;
    size_t groupStart = 0;
    bool hasPre = false;
    for (size_t k = 0; k < starts.size(); k++) {
        size_t s = starts[k];
        size_t e = (k + 1 < starts.size()) ? starts[k + 1] : len;
        size_t hdr = (buf[s + 2] == 1) ? (s + 3) : (s + 4);
        if (hdr >= e) continue;
        int nalType = buf[hdr] & 0x1F;
        if (nalType == 7 || nalType == 8 || nalType == 6 || nalType == 9) {
            if (!hasPre) {
                groupStart = s;
                hasPre = true;
            }
        } else if (nalType == 5 || nalType == 1) {
            size_t auStart = hasPre ? groupStart : s;
            units.push_back({buf + auStart, e - auStart, nalType == 5});
            hasPre = false;
        }
    }
    return units;
}

struct VideoBenchCtx {
    std::vector<uint8_t> raw;
    std::vector<AccessUnit> units;
    bool lowLatency;
    bool useSurface;
    napi_deferred deferred;
    napi_threadsafe_function doneTsfn;

    std::mutex mu;
    std::condition_variable cv;
    std::deque<std::pair<uint32_t, OH_AVBuffer *>> inQ;
    std::vector<uint64_t> queuedNs;
    std::vector<uint64_t> outNs;
    int outWidth = 0;
    int outHeight = 0;
    int decodedCount = 0;
    int errCode = 0;
    bool eosReached = false;
    std::string resultJson;
};

static void VdecOnError(OH_AVCodec *c, int32_t err, void *ud) {
    auto *ctx = (VideoBenchCtx *)ud;
    std::lock_guard<std::mutex> lk(ctx->mu);
    ctx->errCode = err;
    ctx->cv.notify_all();
}
static void VdecOnStreamChanged(OH_AVCodec *c, OH_AVFormat *fmt, void *ud) {
    auto *ctx = (VideoBenchCtx *)ud;
    std::lock_guard<std::mutex> lk(ctx->mu);
    OH_AVFormat_GetIntValue(fmt, OH_MD_KEY_WIDTH, &ctx->outWidth);
    OH_AVFormat_GetIntValue(fmt, OH_MD_KEY_HEIGHT, &ctx->outHeight);
}
static void VdecOnNeedInput(OH_AVCodec *c, uint32_t idx, OH_AVBuffer *buf, void *ud) {
    auto *ctx = (VideoBenchCtx *)ud;
    std::lock_guard<std::mutex> lk(ctx->mu);
    ctx->inQ.emplace_back(idx, buf);
    ctx->cv.notify_all();
}
static void VdecOnNewOutput(OH_AVCodec *c, uint32_t idx, OH_AVBuffer *buf, void *ud) {
    auto *ctx = (VideoBenchCtx *)ud;
    OH_AVCodecBufferAttr attr = {};
    OH_AVBuffer_GetBufferAttr(buf, &attr);
    uint64_t t = nowNs();
    bool render = false;
    {
        std::lock_guard<std::mutex> lk(ctx->mu);
        if (attr.flags & AVCODEC_BUFFER_FLAGS_EOS) {
            ctx->eosReached = true;
            ctx->cv.notify_all();
        } else {
            int fidx = (int)attr.pts;
            if (fidx >= 0 && fidx < (int)ctx->outNs.size()) ctx->outNs[fidx] = t;
            ctx->decodedCount++;
            render = ctx->useSurface;
            if (ctx->decodedCount >= (int)ctx->units.size()) ctx->cv.notify_all();
        }
    }
    if (render) OH_VideoDecoder_RenderOutputBuffer(c, idx);
    else OH_VideoDecoder_FreeOutputBuffer(c, idx);
}

static void VideoDoneJsCb(napi_env env, napi_value js_cb, void *context, void *data) {
    auto *ctx = (VideoBenchCtx *)context;
    napi_value res = makeStr(env, ctx->resultJson);
    napi_resolve_deferred(env, ctx->deferred, res);
    napi_release_threadsafe_function(ctx->doneTsfn, napi_tsfn_release);
    delete ctx;
}

static void *VideoBenchThread(void *arg) {
    auto *ctx = (VideoBenchCtx *)arg;
    ctx->units = splitH264AccessUnits(ctx->raw.data(), ctx->raw.size());
    size_t n = ctx->units.size();
    ctx->queuedNs.assign(n, 0);
    ctx->outNs.assign(n, 0);

    OH_AVCodec *dec = OH_VideoDecoder_CreateByMime(OH_AVCODEC_MIMETYPE_VIDEO_AVC);
    if (!dec) {
        ctx->resultJson = "{\"error\":\"OH_VideoDecoder_CreateByMime returned null\"}";
        napi_call_threadsafe_function(ctx->doneTsfn, nullptr, napi_tsfn_blocking);
        return nullptr;
    }

    OH_AVCodecCallback cb = {VdecOnError, VdecOnStreamChanged, VdecOnNeedInput, VdecOnNewOutput};
    OH_VideoDecoder_RegisterCallback(dec, cb, ctx);

    OH_AVFormat *fmt = OH_AVFormat_CreateVideoFormat(OH_AVCODEC_MIMETYPE_VIDEO_AVC, 1280, 720);
    OH_AVFormat_SetIntValue(fmt, OH_MD_KEY_PIXEL_FORMAT, AV_PIXEL_FORMAT_NV12);
    if (ctx->lowLatency) {
        OH_AVFormat_SetIntValue(fmt, OH_MD_KEY_VIDEO_ENABLE_LOW_LATENCY, 1);
    }
    OH_AVErrCode cfgErr = OH_VideoDecoder_Configure(dec, fmt);
    OH_AVFormat_Destroy(fmt);

    OHNativeWindow *win = nullptr;
    {
        std::lock_guard<std::mutex> lk(g_winMu);
        win = g_nativeWindow;
    }
    if (win) {
        if (OH_VideoDecoder_SetSurface(dec, win) == AV_ERR_OK) {
            ctx->useSurface = true;
        }
    }

    OH_AVErrCode prepErr = OH_VideoDecoder_Prepare(dec);
    OH_AVErrCode startErr = OH_VideoDecoder_Start(dec);
    if (cfgErr != AV_ERR_OK || prepErr != AV_ERR_OK || startErr != AV_ERR_OK) {
        std::ostringstream e;
        e << "{\"error\":\"avcodec init failed\",\"cfg\":" << cfgErr << ",\"prep\":" << prepErr << ",\"start\":" << startErr << "}";
        ctx->resultJson = e.str();
        OH_VideoDecoder_Destroy(dec);
        napi_call_threadsafe_function(ctx->doneTsfn, nullptr, napi_tsfn_blocking);
        return nullptr;
    }

    // Feed frames at 60fps pace (16.6ms) to measure true frame latency without input queue saturation
    for (size_t i = 0; i <= n; i++) {
        uint32_t idx = 0;
        OH_AVBuffer *buf = nullptr;
        {
            std::unique_lock<std::mutex> lk(ctx->mu);
            if (!ctx->cv.wait_for(lk, std::chrono::seconds(3), [&] { return !ctx->inQ.empty() || ctx->errCode != 0; })) {
                break;
            }
            if (ctx->errCode != 0) break;
            idx = ctx->inQ.front().first;
            buf = ctx->inQ.front().second;
            ctx->inQ.pop_front();
        }
        OH_AVCodecBufferAttr attr = {};
        if (i < n) {
            uint8_t *dst = OH_AVBuffer_GetAddr(buf);
            memcpy(dst, ctx->units[i].ptr, ctx->units[i].len);
            attr.size = (int32_t)ctx->units[i].len;
            attr.offset = 0;
            attr.pts = (int64_t)i;
            attr.flags = ctx->units[i].isKey ? AVCODEC_BUFFER_FLAGS_SYNC_FRAME : AVCODEC_BUFFER_FLAGS_NONE;
            if (i == 0) attr.flags |= AVCODEC_BUFFER_FLAGS_CODEC_DATA;
            ctx->queuedNs[i] = nowNs();
        } else {
            attr.size = 0;
            attr.offset = 0;
            attr.pts = 0;
            attr.flags = AVCODEC_BUFFER_FLAGS_EOS;
        }
        OH_AVBuffer_SetBufferAttr(buf, &attr);
        OH_VideoDecoder_PushInputBuffer(dec, idx);
        if (i < n) usleep(8000);
    }

    {
        std::unique_lock<std::mutex> lk(ctx->mu);
        ctx->cv.wait_for(lk, std::chrono::seconds(5), [&] {
            return ctx->eosReached || ctx->decodedCount >= (int)n || ctx->errCode != 0;
        });
    }

    std::vector<double> dMs;
    for (size_t i = 0; i < n; i++) {
        if (ctx->outNs[i] > ctx->queuedNs[i] && ctx->queuedNs[i] > 0) {
            dMs.push_back((ctx->outNs[i] - ctx->queuedNs[i]) / 1e6);
        }
    }
    std::sort(dMs.begin(), dMs.end());
    double p50 = dMs.empty() ? -1 : dMs[dMs.size() / 2];
    double p95 = dMs.empty() ? -1 : dMs[(size_t)(dMs.size() * 0.95)];
    double mx = dMs.empty() ? -1 : dMs.back();

    OH_VideoDecoder_Stop(dec);
    OH_VideoDecoder_Destroy(dec);

    std::ostringstream oss;
    oss << "{\"surface\":" << (ctx->useSurface ? "true" : "false")
        << ",\"low_latency\":" << (ctx->lowLatency ? "true" : "false")
        << ",\"frames_total\":" << n << ",\"frames_decoded\":" << ctx->decodedCount
        << ",\"width\":" << ctx->outWidth << ",\"height\":" << ctx->outHeight
        << ",\"err\":" << ctx->errCode
        << ",\"p50_ms\":" << p50 << ",\"p95_ms\":" << p95 << ",\"max_ms\":" << mx << "}";
    ctx->resultJson = oss.str();
    napi_call_threadsafe_function(ctx->doneTsfn, nullptr, napi_tsfn_blocking);
    return nullptr;
}

static napi_value VideoDecodeBench(napi_env env, napi_callback_info info) {
    size_t argc = 2;
    napi_value argv[2];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    void *data = nullptr;
    size_t len = 0;
    napi_get_typedarray_info(env, argv[0], nullptr, &len, &data, nullptr, nullptr);
    bool lowLat = false;
    napi_get_value_bool(env, argv[1], &lowLat);

    auto *ctx = new VideoBenchCtx();
    ctx->raw.assign((const uint8_t *)data, (const uint8_t *)data + len);
    ctx->lowLatency = lowLat;
    ctx->useSurface = false;

    napi_value promise;
    napi_create_promise(env, &ctx->deferred, &promise);
    napi_value fnDummy;
    napi_create_function(env, "noop", NAPI_AUTO_LENGTH, [](napi_env e, napi_callback_info i) -> napi_value { return nullptr; }, nullptr, &fnDummy);
    napi_value name = makeStr(env, "videoDone");
    napi_create_threadsafe_function(env, fnDummy, nullptr, name, 2, 1, ctx, nullptr, ctx, VideoDoneJsCb, &ctx->doneTsfn);

    pthread_t tid;
    pthread_create(&tid, nullptr, VideoBenchThread, ctx);
    pthread_detach(tid);
    return promise;
}

// ==================== 8. Process Memory & Thread Stats ====================
static napi_value ProcStats(napi_env env, napi_callback_info info) {
    int threads = readThreadCount();
    long vmRssKb = -1, pssKb = -1;
    {
        std::ifstream f("/proc/self/status");
        std::string l;
        while (std::getline(f, l)) {
            if (l.rfind("VmRSS:", 0) == 0) vmRssKb = std::atol(l.c_str() + 6);
        }
    }
    {
        std::ifstream f("/proc/self/smaps_rollup");
        std::string l;
        while (std::getline(f, l)) {
            if (l.rfind("Pss:", 0) == 0) pssKb = std::atol(l.c_str() + 4);
        }
    }
    std::ostringstream oss;
    oss << "{\"threads\":" << threads << ",\"rss_kb\":" << vmRssKb << ",\"pss_kb\":" << pssKb << "}";
    return makeStr(env, oss.str());
}

EXTERN_C_START
static napi_value Init(napi_env env, napi_value exports) {
    napi_property_descriptor desc[] = {
        {"coreLoadAndStart", nullptr, CoreLoadAndStart, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"coreControl", nullptr, CoreControl, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"coreUnary", nullptr, CoreUnary, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"coreUnaryBench", nullptr, CoreUnaryBench, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"coreWatchStreamsBench", nullptr, CoreWatchStreamsBench, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"synthStreamsBench", nullptr, SynthStreamsBench, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"sandboxProbe", nullptr, SandboxProbe, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"mdParseOnly", nullptr, MdParseOnly, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"mdParseBuffer", nullptr, MdParseBuffer, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"officeBench", nullptr, OfficeBench, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"freetypeBench", nullptr, FreetypeBench, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"videoDecodeBench", nullptr, VideoDecodeBench, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"procStats", nullptr, ProcStats, nullptr, nullptr, nullptr, napi_default, nullptr},
    };
    napi_define_properties(env, exports, sizeof(desc) / sizeof(desc[0]), desc);

    napi_value exportInstance = nullptr;
    if (napi_get_named_property(env, exports, OH_NATIVE_XCOMPONENT_OBJ, &exportInstance) == napi_ok) {
        OH_NativeXComponent *nativeXComponent = nullptr;
        if (napi_unwrap(env, exportInstance, reinterpret_cast<void **>(&nativeXComponent)) == napi_ok && nativeXComponent) {
            OH_NativeXComponent_RegisterCallback(nativeXComponent, &g_xcCb);
        }
    }
    return exports;
}
EXTERN_C_END

static napi_module demoModule = {
    .nm_version = 1,
    .nm_flags = 0,
    .nm_filename = nullptr,
    .nm_register_func = Init,
    .nm_modname = "harmonylab",
    .nm_priv = ((void *)0),
    .reserved = {0},
};

extern "C" __attribute__((constructor)) void RegisterHarmonylabModule(void) {
    napi_module_register(&demoModule);
}
