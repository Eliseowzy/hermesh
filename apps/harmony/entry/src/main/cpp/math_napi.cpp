#include "math_engine.h"

#include <cstdint>
#include <cstring>
#include <string>

#include <napi/native_api.h>

namespace {

napi_value MathInitFontNapi(napi_env env, napi_callback_info info) {
    size_t argc = 1;
    napi_value argv[1] = {nullptr};
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);

    bool ok = false;
    if (argc >= 1 && argv[0] != nullptr) {
        bool isTypedArray = false;
        napi_is_typedarray(env, argv[0], &isTypedArray);
        if (isTypedArray) {
            napi_typedarray_type taType = napi_uint8_array;
            size_t elemCount = 0;
            void *data = nullptr;
            napi_value ab = nullptr;
            size_t byteOffset = 0;
            if (napi_get_typedarray_info(env, argv[0], &taType, &elemCount, &data, &ab, &byteOffset) == napi_ok &&
                data != nullptr && elemCount > 0) {
                size_t totalByteLen = 0;
                void *abBase = nullptr;
                size_t byteLen = elemCount;
                if (ab != nullptr && napi_get_arraybuffer_info(env, ab, &abBase, &totalByteLen) == napi_ok &&
                    byteOffset <= totalByteLen) {
                    if (taType == napi_uint8_array || taType == napi_int8_array || taType == napi_uint8_clamped_array) {
                        byteLen = elemCount;
                    } else {
                        byteLen = totalByteLen - byteOffset;
                    }
                }
                ok = hermesh_math::InitMathFont(static_cast<const uint8_t *>(data), byteLen);
            }
        } else {
            bool isArrayBuffer = false;
            napi_is_arraybuffer(env, argv[0], &isArrayBuffer);
            if (isArrayBuffer) {
                void *data = nullptr;
                size_t byteLen = 0;
                if (napi_get_arraybuffer_info(env, argv[0], &data, &byteLen) == napi_ok &&
                    data != nullptr && byteLen > 0) {
                    ok = hermesh_math::InitMathFont(static_cast<const uint8_t *>(data), byteLen);
                }
            }
        }
    }

    napi_value ret = nullptr;
    napi_get_boolean(env, ok, &ret);
    return ret;
}

napi_value MathRenderNapi(napi_env env, napi_callback_info info) {
    size_t argc = 4;
    napi_value argv[4] = {nullptr, nullptr, nullptr, nullptr};
    napi_get_cb_info(env, info, &argc, argv, nullptr, nullptr);

    std::string latex;
    float fontSizePx = 0.0f;
    bool displayMode = false;
    uint32_t argbColor = 0xFF000000u;

    if (argc >= 1 && argv[0] != nullptr) {
        size_t strLen = 0;
        if (napi_get_value_string_utf8(env, argv[0], nullptr, 0, &strLen) == napi_ok && strLen > 0) {
            latex.resize(strLen);
            size_t copied = 0;
            napi_get_value_string_utf8(env, argv[0], &latex[0], strLen + 1, &copied);
        }
    }

    if (argc >= 2 && argv[1] != nullptr) {
        double sizeD = 0.0;
        if (napi_get_value_double(env, argv[1], &sizeD) == napi_ok) {
            fontSizePx = static_cast<float>(sizeD);
        }
    }

    if (argc >= 3 && argv[2] != nullptr) {
        napi_get_value_bool(env, argv[2], &displayMode);
    }

    if (argc >= 4 && argv[3] != nullptr) {
        if (napi_get_value_uint32(env, argv[3], &argbColor) != napi_ok) {
            double colD = 0.0;
            if (napi_get_value_double(env, argv[3], &colD) == napi_ok) {
                argbColor = static_cast<uint32_t>(static_cast<int64_t>(colD));
            }
        }
    }

    hermesh_math::MathBitmap bmp = hermesh_math::RenderLatex(latex, fontSizePx, displayMode, argbColor);

    napi_value obj = nullptr;
    napi_create_object(env, &obj);

    napi_value vOk = nullptr;
    napi_get_boolean(env, bmp.ok, &vOk);
    napi_set_named_property(env, obj, "ok", vOk);

    napi_value vWidth = nullptr;
    napi_create_int32(env, bmp.width, &vWidth);
    napi_set_named_property(env, obj, "width", vWidth);

    napi_value vHeight = nullptr;
    napi_create_int32(env, bmp.height, &vHeight);
    napi_set_named_property(env, obj, "height", vHeight);

    napi_value vAscent = nullptr;
    napi_create_double(env, static_cast<double>(bmp.ascent), &vAscent);
    napi_set_named_property(env, obj, "ascent", vAscent);

    napi_value vDescent = nullptr;
    napi_create_double(env, static_cast<double>(bmp.descent), &vDescent);
    napi_set_named_property(env, obj, "descent", vDescent);

    napi_value vError = nullptr;
    napi_create_string_utf8(env, bmp.error.c_str(), bmp.error.size(), &vError);
    napi_set_named_property(env, obj, "error", vError);

    if (bmp.ok && !bmp.rgba.empty()) {
        void *abData = nullptr;
        napi_value vAb = nullptr;
        if (napi_create_arraybuffer(env, bmp.rgba.size(), &abData, &vAb) == napi_ok && abData != nullptr) {
            std::memcpy(abData, bmp.rgba.data(), bmp.rgba.size());
            napi_set_named_property(env, obj, "rgba", vAb);
        }
    }

    return obj;
}

} // namespace

void RegisterMathNapi(napi_env env, napi_value exports) {
    napi_property_descriptor desc[] = {
        {"mathInitFont", nullptr, MathInitFontNapi, nullptr, nullptr, nullptr, napi_default, nullptr},
        {"mathRender", nullptr, MathRenderNapi, nullptr, nullptr, nullptr, napi_default, nullptr},
    };
    napi_define_properties(env, exports, sizeof(desc) / sizeof(desc[0]), desc);
}
