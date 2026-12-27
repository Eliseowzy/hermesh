#include "napi_common.h"

EXTERN_C_START
static napi_value InitHermeshNapi(napi_env env, napi_value exports) {
    RegisterCoreNapi(env, exports);
    RegisterMarkdownNapi(env, exports);
    RegisterMathNapi(env, exports);
    RegisterOfficeNapi(env, exports);
    RegisterScreenNapi(env, exports);
    return exports;
}
EXTERN_C_END

static napi_module g_hermeshModule = {
    .nm_version = 1,
    .nm_flags = 0,
    .nm_filename = nullptr,
    .nm_register_func = InitHermeshNapi,
    .nm_modname = "hermesh_napi",
    .nm_priv = nullptr,
    .reserved = {0},
};

extern "C" __attribute__((constructor)) void RegisterHermeshNapiModule(void) {
    napi_module_register(&g_hermeshModule);
}
