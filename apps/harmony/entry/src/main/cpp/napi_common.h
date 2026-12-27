#pragma once

#include <napi/native_api.h>
#include <cstdint>
#include <cstring>
#include <string>
#include <vector>

inline std::string NapiGetString(napi_env env, napi_value v) {
    size_t len = 0;
    napi_get_value_string_utf8(env, v, nullptr, 0, &len);
    std::string s(len, '\0');
    if (len > 0) {
        napi_get_value_string_utf8(env, v, &s[0], len + 1, &len);
    }
    return s;
}

inline napi_value NapiMakeString(napi_env env, const std::string &s) {
    napi_value out = nullptr;
    napi_create_string_utf8(env, s.c_str(), s.size(), &out);
    return out;
}

inline std::vector<uint8_t> NapiGetBytes(napi_env env, napi_value v) {
    bool isTyped = false;
    napi_is_typedarray(env, v, &isTyped);
    if (isTyped) {
        void *data = nullptr;
        size_t len = 0;
        napi_get_typedarray_info(env, v, nullptr, &len, &data, nullptr, nullptr);
        if (data && len > 0) {
            const auto *p = static_cast<const uint8_t *>(data);
            return std::vector<uint8_t>(p, p + len);
        }
        return {};
    }
    bool isAb = false;
    napi_is_arraybuffer(env, v, &isAb);
    if (isAb) {
        void *data = nullptr;
        size_t len = 0;
        napi_get_arraybuffer_info(env, v, &data, &len);
        if (data && len > 0) {
            const auto *p = static_cast<const uint8_t *>(data);
            return std::vector<uint8_t>(p, p + len);
        }
    }
    return {};
}

inline void NapiExportFn(napi_env env, napi_value exports, const char *name, napi_callback cb) {
    napi_property_descriptor desc = {name, nullptr, cb, nullptr, nullptr, nullptr, napi_default, nullptr};
    napi_define_properties(env, exports, 1, &desc);
}

void RegisterCoreNapi(napi_env env, napi_value exports);
void RegisterMarkdownNapi(napi_env env, napi_value exports);
void RegisterMathNapi(napi_env env, napi_value exports);
void RegisterOfficeNapi(napi_env env, napi_value exports);
void RegisterScreenNapi(napi_env env, napi_value exports);
