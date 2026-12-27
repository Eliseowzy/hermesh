// Computer Control transport & hardware H.264 decoder for HarmonyOS:
//   - Connects to the core's abstract Unix socket (@hermesh-screen-*) and verifies SO_PEERCRED
//     (peer PID == getpid() && peer UID == getuid()) BEFORE sending the secret Bearer token.
//   - Upgrades to hermesh-screen bidirectional binary framing ('v', 'e', 'p' in; 'i', 'm', 'k' out).
//   - Binds OH_VideoDecoder ("video/avc") directly to XComponent's OHNativeWindow* with low-latency mode
//     and automatic standard-mode fallback.
#include "napi_common.h"
#include <ace/xcomponent/native_interface_xcomponent.h>
#include <native_window/external_window.h>
#include <multimedia/player_framework/native_avcodec_videodecoder.h>
#include <multimedia/player_framework/native_avcodec_base.h>
#include <multimedia/player_framework/native_avformat.h>
#include <multimedia/player_framework/native_avbuffer.h>

#include <atomic>
#include <condition_variable>
#include <cstdio>
#include <cstring>
#include <deque>
#include <mutex>
#include <pthread.h>
#include <sstream>
#include <sys/socket.h>
#include <sys/un.h>
#include <unistd.h>
#include <unordered_map>

namespace {

static std::mutex g_surfaceMu;
static OHNativeWindow *g_surfaceWindow = nullptr;

static void OnSurfaceCreatedCB(OH_NativeXComponent *, void *window) {
    std::lock_guard<std::mutex> lk(g_surfaceMu);
    g_surfaceWindow = static_cast<OHNativeWindow *>(window);
}

static void OnSurfaceChangedCB(OH_NativeXComponent *, void *window) {
    std::lock_guard<std::mutex> lk(g_surfaceMu);
    g_surfaceWindow = static_cast<OHNativeWindow *>(window);
}

static void OnSurfaceDestroyedCB(OH_NativeXComponent *, void *) {
    std::lock_guard<std::mutex> lk(g_surfaceMu);
    g_surfaceWindow = nullptr;
}

static void DispatchTouchEventCB(OH_NativeXComponent *, void *) {}

static OH_NativeXComponent_Callback g_xcCallback = {
    .OnSurfaceCreated = OnSurfaceCreatedCB,
    .OnSurfaceChanged = OnSurfaceChangedCB,
    .OnSurfaceDestroyed = OnSurfaceDestroyedCB,
    .DispatchTouchEvent = DispatchTouchEventCB,
};

struct AvcDecoder {
    OH_AVCodec *dec = nullptr;
    std::mutex qMu;
    std::condition_variable qCv;
    std::deque<uint32_t> freeIn;
    std::deque<OH_AVBuffer *> freeBuf;
    bool running = false;

    static void OnError(OH_AVCodec *, int32_t, void *) {}
    static void OnStreamChanged(OH_AVCodec *, OH_AVFormat *, void *) {}
    static void OnNeedInputBuffer(OH_AVCodec *, uint32_t index, OH_AVBuffer *buffer, void *userData) {
        auto *self = static_cast<AvcDecoder *>(userData);
        std::lock_guard<std::mutex> lk(self->qMu);
        self->freeIn.push_back(index);
        self->freeBuf.push_back(buffer);
        self->qCv.notify_one();
    }
    static void OnNewOutputBuffer(OH_AVCodec *codec, uint32_t index, OH_AVBuffer *, void *) {
        OH_VideoDecoder_RenderOutputBuffer(codec, index);
    }

    bool start() {
        OHNativeWindow *win = nullptr;
        {
            std::lock_guard<std::mutex> lk(g_surfaceMu);
            win = g_surfaceWindow;
        }
        dec = OH_VideoDecoder_CreateByMime(OH_AVCODEC_MIMETYPE_VIDEO_AVC);
        if (!dec) return false;

        OH_AVCodecCallback cb = {OnError, OnStreamChanged, OnNeedInputBuffer, OnNewOutputBuffer};
        OH_VideoDecoder_RegisterCallback(dec, cb, this);

        auto configure = [&](bool lowLatency) -> bool {
            OH_AVFormat *fmt = OH_AVFormat_Create();
            OH_AVFormat_SetIntValue(fmt, OH_MD_KEY_WIDTH, 1920);
            OH_AVFormat_SetIntValue(fmt, OH_MD_KEY_HEIGHT, 1080);
            OH_AVFormat_SetIntValue(fmt, OH_MD_KEY_PIXEL_FORMAT, AV_PIXEL_FORMAT_NV12);
            if (lowLatency) {
                OH_AVFormat_SetIntValue(fmt, OH_MD_KEY_VIDEO_ENABLE_LOW_LATENCY, 1);
            }
            int32_t rc = OH_VideoDecoder_Configure(dec, fmt);
            OH_AVFormat_Destroy(fmt);
            return rc == AV_ERR_OK;
        };

        if (!configure(true) && !configure(false)) {
            OH_VideoDecoder_Destroy(dec);
            dec = nullptr;
            return false;
        }
        if (win) {
            OH_VideoDecoder_SetSurface(dec, win);
        }
        if (OH_VideoDecoder_Prepare(dec) != AV_ERR_OK || OH_VideoDecoder_Start(dec) != AV_ERR_OK) {
            OH_VideoDecoder_Destroy(dec);
            dec = nullptr;
            return false;
        }
        running = true;
        return true;
    }

    void feed(const uint8_t *annexB, size_t len, bool isKey) {
        if (!running || !dec || len == 0) return;
        uint32_t idx = 0;
        OH_AVBuffer *buf = nullptr;
        {
            std::unique_lock<std::mutex> lk(qMu);
            if (!qCv.wait_for(lk, std::chrono::milliseconds(150), [&]() { return !freeIn.empty() || !running; })) {
                return;
            }
            if (!running || freeIn.empty()) return;
            idx = freeIn.front();
            buf = freeBuf.front();
            freeIn.pop_front();
            freeBuf.pop_front();
        }
        uint8_t *dst = OH_AVBuffer_GetAddr(buf);
        int32_t cap = OH_AVBuffer_GetCapacity(buf);
        if (!dst || cap < static_cast<int32_t>(len)) return;
        memcpy(dst, annexB, len);
        OH_AVCodecBufferAttr attr = {};
        attr.pts = 0;
        attr.size = static_cast<int32_t>(len);
        attr.offset = 0;
        attr.flags = isKey ? AVCODEC_BUFFER_FLAGS_SYNC_FRAME : AVCODEC_BUFFER_FLAGS_NONE;
        OH_AVBuffer_SetBufferAttr(buf, &attr);
        OH_VideoDecoder_PushInputBuffer(dec, idx);
    }

    void stop() {
        {
            std::lock_guard<std::mutex> lk(qMu);
            running = false;
            qCv.notify_all();
        }
        if (dec) {
            OH_VideoDecoder_Stop(dec);
            OH_VideoDecoder_Destroy(dec);
            dec = nullptr;
        }
    }
};

static std::string urlEncode(const std::string &s) {
    std::ostringstream oss;
    static const char hex[] = "0123456789ABCDEF";
    for (unsigned char c : s) {
        if ((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' || c == '~') {
            oss << static_cast<char>(c);
        } else {
            oss << '%' << hex[c >> 4] << hex[c & 15];
        }
    }
    return oss.str();
}

struct StatusMsg { std::string json; };
struct EventMsg { std::vector<uint8_t> proto; };

struct ScreenSessionHandle {
    int id = 0;
    std::string socketName;
    std::string token;
    std::string machineId;
    std::string deviceName;
    bool pointer = false;

    int fd = -1;
    std::mutex writeMu;
    std::atomic<bool> closed{false};
    napi_threadsafe_function statusTsfn = nullptr;
    napi_threadsafe_function eventTsfn = nullptr;

    void emitStatus(const std::string &j) {
        if (statusTsfn) {
            auto *m = new StatusMsg{j};
            if (napi_call_threadsafe_function(statusTsfn, m, napi_tsfn_nonblocking) != napi_ok) {
                delete m;
            }
        }
    }

    void emitEvent(const uint8_t *p, size_t n) {
        if (eventTsfn) {
            auto *m = new EventMsg{std::vector<uint8_t>(p, p + n)};
            if (napi_call_threadsafe_function(eventTsfn, m, napi_tsfn_nonblocking) != napi_ok) {
                delete m;
            }
        }
    }

    void sendFrame(uint8_t kind, const uint8_t *payload, size_t len) {
        if (closed.load()) return;
        uint32_t total = static_cast<uint32_t>(len + 1);
        std::vector<uint8_t> frame(5 + len);
        frame[0] = static_cast<uint8_t>((total >> 24) & 0xFF);
        frame[1] = static_cast<uint8_t>((total >> 16) & 0xFF);
        frame[2] = static_cast<uint8_t>((total >> 8) & 0xFF);
        frame[3] = static_cast<uint8_t>(total & 0xFF);
        frame[4] = kind;
        if (len > 0 && payload) {
            memcpy(frame.data() + 5, payload, len);
        }
        std::lock_guard<std::mutex> lk(writeMu);
        if (fd >= 0 && !closed.load()) {
            size_t off = 0;
            while (off < frame.size()) {
                ssize_t w = ::send(fd, frame.data() + off, frame.size() - off, MSG_NOSIGNAL);
                if (w <= 0) break;
                off += static_cast<size_t>(w);
            }
        }
    }

    void closeSocket() {
        closed.store(true);
        std::lock_guard<std::mutex> lk(writeMu);
        if (fd >= 0) {
            ::shutdown(fd, SHUT_RDWR);
            ::close(fd);
            fd = -1;
        }
    }
};

static void StatusJsCb(napi_env env, napi_value jsCb, void *, void *data) {
    auto *m = static_cast<StatusMsg *>(data);
    if (env && jsCb && m) {
        napi_value arg = NapiMakeString(env, m->json);
        napi_value undef;
        napi_get_undefined(env, &undef);
        napi_call_function(env, undef, jsCb, 1, &arg, nullptr);
    }
    delete m;
}

static void EventJsCb(napi_env env, napi_value jsCb, void *, void *data) {
    auto *m = static_cast<EventMsg *>(data);
    if (env && jsCb && m) {
        void *abData = nullptr;
        napi_value ab = nullptr;
        napi_create_arraybuffer(env, m->proto.size(), &abData, &ab);
        if (!m->proto.empty() && abData) {
            memcpy(abData, m->proto.data(), m->proto.size());
        }
        napi_value undef;
        napi_get_undefined(env, &undef);
        napi_call_function(env, undef, jsCb, 1, &ab, nullptr);
    }
    delete m;
}

static int dialVerifiedScreenSocket(const std::string &name, std::string &errOut) {
    int s = ::socket(AF_UNIX, SOCK_STREAM, 0);
    if (s < 0) {
        errOut = "socket failed";
        return -1;
    }
    struct sockaddr_un addr = {};
    addr.sun_family = AF_UNIX;
    socklen_t slen = sizeof(addr);
    if (!name.empty() && name[0] == '/') {
        strncpy(addr.sun_path, name.c_str(), sizeof(addr.sun_path) - 1);
    } else {
        // Linux / HarmonyOS abstract namespace socket (@hermesh-screen-*).
        addr.sun_path[0] = '\0';
        size_t copyLen = std::min(name.size(), sizeof(addr.sun_path) - 2);
        memcpy(addr.sun_path + 1, name.data(), copyLen);
        slen = static_cast<socklen_t>(offsetof(struct sockaddr_un, sun_path) + 1 + copyLen);
    }
    if (::connect(s, reinterpret_cast<struct sockaddr *>(&addr), slen) != 0) {
        ::close(s);
        errOut = "The Hermesh core is not running";
        return -1;
    }
    // Mandatory peer credential verification before writing the secret Bearer token.
    struct ucred cred = {};
    socklen_t clen = sizeof(cred);
    if (::getsockopt(s, SOL_SOCKET, SO_PEERCRED, &cred, &clen) != 0 ||
        cred.pid != ::getpid() || cred.uid != ::getuid()) {
        ::close(s);
        errOut = "Screen socket peer credential mismatch";
        return -1;
    }
    return s;
}

static std::mutex g_sessMu;
static std::atomic<int> g_nextSessId{1};
static std::unordered_map<int, ScreenSessionHandle *> g_sessions;

static void *ScreenWorkerThread(void *arg) {
    auto *s = static_cast<ScreenSessionHandle *>(arg);
    std::string dialErr;
    int sock = dialVerifiedScreenSocket(s->socketName, dialErr);
    if (sock < 0) {
        if (!s->closed.load()) {
            s->emitStatus(std::string("{\"phase\":\"failed\",\"error\":\"") + dialErr + "\"}");
        }
        napi_release_threadsafe_function(s->statusTsfn, napi_tsfn_release);
        napi_release_threadsafe_function(s->eventTsfn, napi_tsfn_release);
        std::lock_guard<std::mutex> lk(g_sessMu);
        g_sessions.erase(s->id);
        delete s;
        return nullptr;
    }
    {
        std::lock_guard<std::mutex> lk(s->writeMu);
        if (s->closed.load()) {
            ::close(sock);
            sock = -1;
        } else {
            s->fd = sock;
        }
    }

    std::string req = "GET /screen/" + urlEncode(s->machineId) +
                      "?name=" + urlEncode(s->deviceName) +
                      "&pointer=" + (s->pointer ? "1" : "0") +
                      " HTTP/1.1\r\nHost: hermesh\r\nAuthorization: Bearer " + s->token +
                      "\r\nConnection: Upgrade\r\nUpgrade: hermesh-screen\r\n\r\n";
    if (sock >= 0) {
        std::lock_guard<std::mutex> lk(s->writeMu);
        (void)::send(sock, req.data(), req.size(), MSG_NOSIGNAL);
    }

    std::vector<uint8_t> buf;
    buf.reserve(512 * 1024);
    uint8_t chunk[65536];
    bool upgraded = false;
    std::string failReason;
    AvcDecoder decoder;
    bool decoderStarted = false;

    while (!s->closed.load()) {
        ssize_t n = ::recv(sock, chunk, sizeof(chunk), 0);
        if (n <= 0) break;
        buf.insert(buf.end(), chunk, chunk + n);

        if (!upgraded) {
            for (size_t i = 0; i + 3 < buf.size(); i++) {
                if (buf[i] == '\r' && buf[i + 1] == '\n' && buf[i + 2] == '\r' && buf[i + 3] == '\n') {
                    std::string head(reinterpret_cast<const char *>(buf.data()), i);
                    if (head.rfind("HTTP/1.1 101", 0) != 0) {
                        failReason = "The Hermesh core refused the session";
                        s->closed.store(true);
                        break;
                    }
                    buf.erase(buf.begin(), buf.begin() + static_cast<std::ptrdiff_t>(i + 4));
                    upgraded = true;
                    decoderStarted = decoder.start();
                    break;
                }
            }
        }

        if (upgraded) {
            size_t pos = 0;
            while (buf.size() - pos >= 5) {
                uint32_t mlen = (static_cast<uint32_t>(buf[pos]) << 24) |
                                (static_cast<uint32_t>(buf[pos + 1]) << 16) |
                                (static_cast<uint32_t>(buf[pos + 2]) << 8) |
                                static_cast<uint32_t>(buf[pos + 3]);
                if (mlen < 1 || buf.size() - pos < 4 + mlen) break;
                uint8_t kind = buf[pos + 4];
                const uint8_t *payload = buf.data() + pos + 5;
                size_t plen = mlen - 1;

                if (kind == 0x76) { // 'v': [1B flags + 8B ts + Annex-B H.264]
                    if (plen > 9) {
                        if (!decoderStarted) decoderStarted = decoder.start();
                        bool isKey = (payload[0] & 1) != 0;
                        decoder.feed(payload + 9, plen - 9, isKey);
                    }
                } else if (kind == 0x65) { // 'e': Screen.ScreenEvent protobuf
                    s->emitEvent(payload, plen);
                } else if (kind == 0x70) { // 'p': ScreenLink status JSON
                    std::string j(reinterpret_cast<const char *>(payload), plen);
                    s->emitStatus(j);
                }
                pos += 4 + mlen;
            }
            if (pos > 0) {
                buf.erase(buf.begin(), buf.begin() + static_cast<std::ptrdiff_t>(pos));
            }
        }
    }

    decoder.stop();
    if (!s->closed.load() && !failReason.empty()) {
        s->emitStatus(std::string("{\"phase\":\"failed\",\"error\":\"") + failReason + "\"}");
    }
    s->closeSocket();
    napi_release_threadsafe_function(s->statusTsfn, napi_tsfn_release);
    napi_release_threadsafe_function(s->eventTsfn, napi_tsfn_release);
    {
        std::lock_guard<std::mutex> lk(g_sessMu);
        g_sessions.erase(s->id);
    }
    delete s;
    return nullptr;
}

static napi_value ScreenOpen(napi_env env, napi_callback_info info) {
    size_t argc = 7;
    napi_value argv[7];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);

    auto *s = new ScreenSessionHandle();
    s->id = g_nextSessId.fetch_add(1);
    s->socketName = NapiGetString(env, argv[0]);
    s->token = NapiGetString(env, argv[1]);
    s->machineId = NapiGetString(env, argv[2]);
    s->deviceName = NapiGetString(env, argv[3]);
    napi_get_value_bool(env, argv[4], &s->pointer);

    napi_value n1 = NapiMakeString(env, "HermeshScreenStatus");
    napi_value n2 = NapiMakeString(env, "HermeshScreenEvent");
    napi_create_threadsafe_function(env, argv[5], nullptr, n1, 64, 1, s, nullptr, s, StatusJsCb, &s->statusTsfn);
    napi_create_threadsafe_function(env, argv[6], nullptr, n2, 64, 1, s, nullptr, s, EventJsCb, &s->eventTsfn);

    {
        std::lock_guard<std::mutex> lk(g_sessMu);
        g_sessions[s->id] = s;
    }

    pthread_attr_t attr;
    pthread_attr_init(&attr);
    pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
    pthread_t tid;
    pthread_create(&tid, &attr, ScreenWorkerThread, s);
    pthread_attr_destroy(&attr);

    napi_value out = nullptr;
    napi_create_int32(env, s->id, &out);
    return out;
}

static napi_value ScreenSendInput(napi_env env, napi_callback_info info) {
    size_t argc = 3;
    napi_value argv[3];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    int32_t id = 0;
    int32_t kind = 0x69;
    napi_get_value_int32(env, argv[0], &id);
    napi_get_value_int32(env, argv[1], &kind);
    auto bytes = NapiGetBytes(env, argv[2]);

    std::lock_guard<std::mutex> lk(g_sessMu);
    auto it = g_sessions.find(id);
    if (it != g_sessions.end()) {
        it->second->sendFrame(static_cast<uint8_t>(kind & 0xFF), bytes.empty() ? nullptr : bytes.data(), bytes.size());
    }
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

static napi_value ScreenRequestKeyframe(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    int32_t id = 0;
    napi_get_value_int32(env, argv[0], &id);

    std::lock_guard<std::mutex> lk(g_sessMu);
    auto it = g_sessions.find(id);
    if (it != g_sessions.end()) {
        it->second->sendFrame(0x6B, nullptr, 0);
    }
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

static napi_value ScreenClose(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);
    int32_t id = 0;
    napi_get_value_int32(env, argv[0], &id);

    std::lock_guard<std::mutex> lk(g_sessMu);
    auto it = g_sessions.find(id);
    if (it != g_sessions.end()) {
        it->second->closeSocket();
    }
    napi_value undef;
    napi_get_undefined(env, &undef);
    return undef;
}

} // namespace

void RegisterScreenNapi(napi_env env, napi_value exports) {
    napi_value exportInst = nullptr;
    if (napi_get_named_property(env, exports, OH_NATIVE_XCOMPONENT_OBJ, &exportInst) == napi_ok && exportInst != nullptr) {
        OH_NativeXComponent *nativeXComp = nullptr;
        if (napi_unwrap(env, exportInst, reinterpret_cast<void **>(&nativeXComp)) == napi_ok && nativeXComp != nullptr) {
            OH_NativeXComponent_RegisterCallback(nativeXComp, &g_xcCallback);
        }
    }
    NapiExportFn(env, exports, "screenOpen", ScreenOpen);
    NapiExportFn(env, exports, "screenSendInput", ScreenSendInput);
    NapiExportFn(env, exports, "screenRequestKeyframe", ScreenRequestKeyframe);
    NapiExportFn(env, exports, "screenClose", ScreenClose);
}
