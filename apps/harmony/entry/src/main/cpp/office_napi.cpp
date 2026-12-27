#include "napi_common.h"
#include <mutex>

extern "C" {
#include "office.h"
}

namespace {

static std::mutex g_officeMu;

struct OfficeWork {
    napi_async_work work = nullptr;
    napi_deferred deferred = nullptr;
    std::vector<uint8_t> doc;
    std::vector<uint8_t> req;
    std::string resultJson;
};

static void OfficeExecute(napi_env, void *data) {
    auto *w = static_cast<OfficeWork *>(data);
    std::lock_guard<std::mutex> lk(g_officeMu);
    char *raw = hermesh_office_preview(
        w->doc.empty() ? nullptr : w->doc.data(),
        w->doc.size(),
        w->req.empty() ? nullptr : w->req.data(),
        w->req.size()
    );
    if (raw) {
        w->resultJson = raw;
        hermesh_office_free(raw);
    } else {
        w->resultJson = "{\"ok\":false,\"error\":\"office_preview returned null\"}";
    }
}

static void OfficeComplete(napi_env env, napi_status, void *data) {
    auto *w = static_cast<OfficeWork *>(data);
    napi_value str = NapiMakeString(env, w->resultJson);
    napi_resolve_deferred(env, w->deferred, str);
    napi_delete_async_work(env, w->work);
    delete w;
}

static napi_value OfficePreview(napi_env env, napi_callback_info info) {
    size_t argc = 2;
    napi_value argv[2];
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);

    auto *w = new OfficeWork();
    w->doc = NapiGetBytes(env, argv[0]);
    w->req = NapiGetBytes(env, argv[1]);

    napi_value promise = nullptr;
    napi_create_promise(env, &w->deferred, &promise);
    napi_value name = NapiMakeString(env, "HermeshOfficePreview");
    napi_create_async_work(env, nullptr, name, OfficeExecute, OfficeComplete, w, &w->work);
    napi_queue_async_work(env, w->work);
    return promise;
}

} // namespace

void RegisterOfficeNapi(napi_env env, napi_value exports) {
    NapiExportFn(env, exports, "officePreview", OfficePreview);
}
