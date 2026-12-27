#pragma once

#include <cstddef>
#include <cstdint>
#include <string>
#include <vector>

namespace hermesh_math {

struct MathBitmap {
    bool ok = false;
    int width = 0;
    int height = 0;
    float ascent = 0.0f;   // pixels above baseline
    float descent = 0.0f;  // pixels below baseline (positive)
    std::string error;
    std::vector<uint8_t> rgba; // RGBA_8888 premultiplied pixels [R, G, B, A] (width * height * 4)
};

bool InitMathFont(const uint8_t *otfData, size_t otfLen);
MathBitmap RenderLatex(const std::string &latex, float fontSizePx, bool displayMode, uint32_t argbColor);

} // namespace hermesh_math

#if __has_include(<napi/native_api.h>)
#include <napi/native_api.h>
void RegisterMathNapi(napi_env env, napi_value exports);
#endif
