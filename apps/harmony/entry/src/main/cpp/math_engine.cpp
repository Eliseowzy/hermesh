#include "math_engine.h"

#include <algorithm>
#include <cctype>
#include <cmath>
#include <cstring>
#include <memory>
#include <mutex>
#include <optional>
#include <stdexcept>
#include <string>
#include <unordered_map>
#include <unordered_set>
#include <utility>
#include <vector>

#include <ft2build.h>
#include FT_FREETYPE_H
#include FT_TRUETYPE_TAGS_H
#include FT_TRUETYPE_TABLES_H

namespace {

// ============================================================================
// Exceptions & UTF-8 / UTF-32 Utilities
// ============================================================================

struct MathEngineException : public std::runtime_error {
    explicit MathEngineException(const std::string &msg) : std::runtime_error(msg) {}
};

std::u32string utf8ToU32(const std::string &s) {
    std::u32string out;
    out.reserve(s.size());
    size_t i = 0;
    const size_t n = s.size();
    while (i < n) {
        uint8_t b0 = static_cast<uint8_t>(s[i]);
        if (b0 < 0x80) {
            out.push_back(static_cast<char32_t>(b0));
            i += 1;
        } else if ((b0 & 0xE0) == 0xC0 && i + 1 < n) {
            char32_t cp = (static_cast<char32_t>(b0 & 0x1F) << 6) |
                          static_cast<char32_t>(static_cast<uint8_t>(s[i + 1]) & 0x3F);
            out.push_back(cp);
            i += 2;
        } else if ((b0 & 0xF0) == 0xE0 && i + 2 < n) {
            char32_t cp = (static_cast<char32_t>(b0 & 0x0F) << 12) |
                          (static_cast<char32_t>(static_cast<uint8_t>(s[i + 1]) & 0x3F) << 6) |
                          static_cast<char32_t>(static_cast<uint8_t>(s[i + 2]) & 0x3F);
            out.push_back(cp);
            i += 3;
        } else if ((b0 & 0xF8) == 0xF0 && i + 3 < n) {
            char32_t cp = (static_cast<char32_t>(b0 & 0x07) << 18) |
                          (static_cast<char32_t>(static_cast<uint8_t>(s[i + 1]) & 0x3F) << 12) |
                          (static_cast<char32_t>(static_cast<uint8_t>(s[i + 2]) & 0x3F) << 6) |
                          static_cast<char32_t>(static_cast<uint8_t>(s[i + 3]) & 0x3F);
            out.push_back(cp);
            i += 4;
        } else {
            out.push_back(0xFFFD);
            i += 1;
        }
    }
    return out;
}

void appendCpUtf8(std::string &out, char32_t cp) {
    if (cp <= 0x7F) {
        out.push_back(static_cast<char>(cp));
    } else if (cp <= 0x7FF) {
        out.push_back(static_cast<char>(0xC0 | ((cp >> 6) & 0x1F)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else if (cp <= 0xFFFF) {
        out.push_back(static_cast<char>(0xE0 | ((cp >> 12) & 0x0F)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    } else {
        out.push_back(static_cast<char>(0xF0 | ((cp >> 18) & 0x07)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 12) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | ((cp >> 6) & 0x3F)));
        out.push_back(static_cast<char>(0x80 | (cp & 0x3F)));
    }
}

std::string cpToUtf8(char32_t cp) {
    std::string out;
    appendCpUtf8(out, cp);
    return out;
}

int numberOfGlyphs(const std::string &s) {
    return static_cast<int>(utf8ToU32(s).size());
}

char32_t firstCodepoint(const std::string &s) {
    auto u32 = utf8ToU32(s);
    return u32.empty() ? 0 : u32.front();
}

char32_t lastCodepoint(const std::string &s) {
    auto u32 = utf8ToU32(s);
    return u32.empty() ? 0 : u32.back();
}

// ============================================================================
// OpenType MATH Table Parser (1:1 port of MTFreeTypeMathTable.kt)
// ============================================================================

struct MathConstants {
    int16_t scriptPercentScaleDown = 70;
    int16_t scriptScriptPercentScaleDown = 50;
    uint16_t delimitedSubFormulaMinHeight = 0;
    uint16_t displayOperatorMinHeight = 0;
    int16_t mathLeading = 0;
    int16_t axisHeight = 0;
    int16_t accentBaseHeight = 0;
    int16_t flattenedAccentBaseHeight = 0;
    int16_t subscriptShiftDown = 0;
    int16_t subscriptTopMax = 0;
    int16_t subscriptBaselineDropMin = 0;
    int16_t superscriptShiftUp = 0;
    int16_t superscriptShiftUpCramped = 0;
    int16_t superscriptBottomMin = 0;
    int16_t superscriptBaselineDropMax = 0;
    int16_t subSuperscriptGapMin = 0;
    int16_t superscriptBottomMaxWithSubscript = 0;
    int16_t spaceAfterScript = 0;
    int16_t upperLimitGapMin = 0;
    int16_t upperLimitBaselineRiseMin = 0;
    int16_t lowerLimitGapMin = 0;
    int16_t lowerLimitBaselineDropMin = 0;
    int16_t stackTopShiftUp = 0;
    int16_t stackTopDisplayStyleShiftUp = 0;
    int16_t stackBottomShiftDown = 0;
    int16_t stackBottomDisplayStyleShiftDown = 0;
    int16_t stackGapMin = 0;
    int16_t stackDisplayStyleGapMin = 0;
    int16_t stretchStackTopShiftUp = 0;
    int16_t stretchStackBottomShiftDown = 0;
    int16_t stretchStackGapAboveMin = 0;
    int16_t stretchStackGapBelowMin = 0;
    int16_t fractionNumeratorShiftUp = 0;
    int16_t fractionNumeratorDisplayStyleShiftUp = 0;
    int16_t fractionDenominatorShiftDown = 0;
    int16_t fractionDenominatorDisplayStyleShiftDown = 0;
    int16_t fractionNumeratorGapMin = 0;
    int16_t fractionNumDisplayStyleGapMin = 0;
    int16_t fractionRuleThickness = 0;
    int16_t fractionDenominatorGapMin = 0;
    int16_t fractionDenomDisplayStyleGapMin = 0;
    int16_t skewedFractionHorizontalGap = 0;
    int16_t skewedFractionVerticalGap = 0;
    int16_t overbarVerticalGap = 0;
    int16_t overbarRuleThickness = 0;
    int16_t overbarExtraAscender = 0;
    int16_t underbarVerticalGap = 0;
    int16_t underbarRuleThickness = 0;
    int16_t underbarExtraDescender = 0;
    int16_t radicalVerticalGap = 0;
    int16_t radicalDisplayStyleVerticalGap = 0;
    int16_t radicalRuleThickness = 0;
    int16_t radicalExtraAscender = 0;
    int16_t radicalKernBeforeDegree = 0;
    int16_t radicalKernAfterDegree = 0;
    uint16_t radicalDegreeBottomRaisePercent = 60;
};

struct GlyphPartRecord {
    uint16_t glyph = 0;
    uint16_t startConnectorLength = 0;
    uint16_t endConnectorLength = 0;
    uint16_t fullAdvance = 0;
    uint16_t partFlags = 0;
};

struct MathGlyphVariantRecord {
    uint16_t variantGlyph = 0;
    uint16_t advanceMeasurement = 0;
};

struct MathGlyphConstruction {
    bool hasAssembly = false;
    int16_t assemblyItalicsCorrection = 0;
    std::vector<GlyphPartRecord> assemblyParts;
    std::vector<MathGlyphVariantRecord> variants;
};

struct OTMathTable {
    MathConstants constants;
    uint16_t minConnectorOverlap = 0;
    std::unordered_map<uint16_t, int16_t> italicsCorrectionInfo;
    std::unordered_map<uint16_t, int16_t> topAccentAttachment;
    std::unordered_set<uint16_t> extendedShapes;
    std::unordered_map<uint16_t, MathGlyphConstruction> vertGlyphConstruction;
    std::unordered_map<uint16_t, MathGlyphConstruction> horizGlyphConstruction;

    static uint16_t readU16(const uint8_t *buf, size_t len, size_t &pos) {
        if (pos + 2 > len) throw MathEngineException("MATH table truncated (u16)");
        uint16_t v = static_cast<uint16_t>((static_cast<uint16_t>(buf[pos]) << 8) | buf[pos + 1]);
        pos += 2;
        return v;
    }

    static int16_t readS16(const uint8_t *buf, size_t len, size_t &pos) {
        return static_cast<int16_t>(readU16(buf, len, pos));
    }

    static uint32_t readU32(const uint8_t *buf, size_t len, size_t &pos) {
        if (pos + 4 > len) throw MathEngineException("MATH table truncated (u32)");
        uint32_t v = (static_cast<uint32_t>(buf[pos]) << 24) |
                     (static_cast<uint32_t>(buf[pos + 1]) << 16) |
                     (static_cast<uint32_t>(buf[pos + 2]) << 8) |
                     static_cast<uint32_t>(buf[pos + 3]);
        pos += 4;
        return v;
    }

    static int16_t readMathValueRecord(const uint8_t *buf, size_t len, size_t &pos) {
        int16_t val = readS16(buf, len, pos);
        (void)readU16(buf, len, pos); // deviceTableOffset
        return val;
    }

    static std::vector<uint16_t> readCoverageTable(const uint8_t *buf, size_t len, size_t offset) {
        size_t pos = offset;
        uint16_t format = readU16(buf, len, pos);
        std::vector<uint16_t> result;
        if (format == 1) {
            uint16_t glyphCount = readU16(buf, len, pos);
            result.resize(glyphCount);
            for (uint16_t i = 0; i < glyphCount; ++i) {
                result[i] = readU16(buf, len, pos);
            }
        } else if (format == 2) {
            uint16_t rangeCount = readU16(buf, len, pos);
            for (uint16_t i = 0; i < rangeCount; ++i) {
                uint16_t startGlyphID = readU16(buf, len, pos);
                uint16_t endGlyphID = readU16(buf, len, pos);
                uint16_t startCoverageIndex = readU16(buf, len, pos);
                if (endGlyphID >= startGlyphID) {
                    size_t needed = static_cast<size_t>(startCoverageIndex) +
                                    static_cast<size_t>(endGlyphID - startGlyphID) + 1;
                    if (result.size() < needed) {
                        result.resize(needed, 0);
                    }
                    uint16_t covIdx = startCoverageIndex;
                    for (uint32_t g = startGlyphID; g <= endGlyphID; ++g) {
                        result[covIdx++] = static_cast<uint16_t>(g);
                    }
                }
            }
        } else {
            throw MathEngineException("Invalid OpenType Coverage format");
        }
        return result;
    }

    void readMatchedTable(const uint8_t *buf, size_t len, size_t offset,
                          std::unordered_map<uint16_t, int16_t> &outMap) {
        size_t pos = offset;
        uint16_t coverageOffset = readU16(buf, len, pos);
        uint16_t count = readU16(buf, len, pos);
        if (coverageOffset == 0) return;
        auto coverage = readCoverageTable(buf, len, offset + coverageOffset);
        uint16_t n = static_cast<uint16_t>(std::min<size_t>(count, coverage.size()));
        for (uint16_t i = 0; i < n; ++i) {
            outMap[coverage[i]] = readMathValueRecord(buf, len, pos);
        }
    }

    void readConstants(const uint8_t *buf, size_t len, size_t offset) {
        size_t pos = offset;
        constants.scriptPercentScaleDown = readS16(buf, len, pos);
        constants.scriptScriptPercentScaleDown = readS16(buf, len, pos);
        constants.delimitedSubFormulaMinHeight = readU16(buf, len, pos);
        constants.displayOperatorMinHeight = readU16(buf, len, pos);
        constants.mathLeading = readMathValueRecord(buf, len, pos);
        constants.axisHeight = readMathValueRecord(buf, len, pos);
        constants.accentBaseHeight = readMathValueRecord(buf, len, pos);
        constants.flattenedAccentBaseHeight = readMathValueRecord(buf, len, pos);
        constants.subscriptShiftDown = readMathValueRecord(buf, len, pos);
        constants.subscriptTopMax = readMathValueRecord(buf, len, pos);
        constants.subscriptBaselineDropMin = readMathValueRecord(buf, len, pos);
        constants.superscriptShiftUp = readMathValueRecord(buf, len, pos);
        constants.superscriptShiftUpCramped = readMathValueRecord(buf, len, pos);
        constants.superscriptBottomMin = readMathValueRecord(buf, len, pos);
        constants.superscriptBaselineDropMax = readMathValueRecord(buf, len, pos);
        constants.subSuperscriptGapMin = readMathValueRecord(buf, len, pos);
        constants.superscriptBottomMaxWithSubscript = readMathValueRecord(buf, len, pos);
        constants.spaceAfterScript = readMathValueRecord(buf, len, pos);
        constants.upperLimitGapMin = readMathValueRecord(buf, len, pos);
        constants.upperLimitBaselineRiseMin = readMathValueRecord(buf, len, pos);
        constants.lowerLimitGapMin = readMathValueRecord(buf, len, pos);
        constants.lowerLimitBaselineDropMin = readMathValueRecord(buf, len, pos);
        constants.stackTopShiftUp = readMathValueRecord(buf, len, pos);
        constants.stackTopDisplayStyleShiftUp = readMathValueRecord(buf, len, pos);
        constants.stackBottomShiftDown = readMathValueRecord(buf, len, pos);
        constants.stackBottomDisplayStyleShiftDown = readMathValueRecord(buf, len, pos);
        constants.stackGapMin = readMathValueRecord(buf, len, pos);
        constants.stackDisplayStyleGapMin = readMathValueRecord(buf, len, pos);
        constants.stretchStackTopShiftUp = readMathValueRecord(buf, len, pos);
        constants.stretchStackBottomShiftDown = readMathValueRecord(buf, len, pos);
        constants.stretchStackGapAboveMin = readMathValueRecord(buf, len, pos);
        constants.stretchStackGapBelowMin = readMathValueRecord(buf, len, pos);
        constants.fractionNumeratorShiftUp = readMathValueRecord(buf, len, pos);
        constants.fractionNumeratorDisplayStyleShiftUp = readMathValueRecord(buf, len, pos);
        constants.fractionDenominatorShiftDown = readMathValueRecord(buf, len, pos);
        constants.fractionDenominatorDisplayStyleShiftDown = readMathValueRecord(buf, len, pos);
        constants.fractionNumeratorGapMin = readMathValueRecord(buf, len, pos);
        constants.fractionNumDisplayStyleGapMin = readMathValueRecord(buf, len, pos);
        constants.fractionRuleThickness = readMathValueRecord(buf, len, pos);
        constants.fractionDenominatorGapMin = readMathValueRecord(buf, len, pos);
        constants.fractionDenomDisplayStyleGapMin = readMathValueRecord(buf, len, pos);
        constants.skewedFractionHorizontalGap = readMathValueRecord(buf, len, pos);
        constants.skewedFractionVerticalGap = readMathValueRecord(buf, len, pos);
        constants.overbarVerticalGap = readMathValueRecord(buf, len, pos);
        constants.overbarRuleThickness = readMathValueRecord(buf, len, pos);
        constants.overbarExtraAscender = readMathValueRecord(buf, len, pos);
        constants.underbarVerticalGap = readMathValueRecord(buf, len, pos);
        constants.underbarRuleThickness = readMathValueRecord(buf, len, pos);
        constants.underbarExtraDescender = readMathValueRecord(buf, len, pos);
        constants.radicalVerticalGap = readMathValueRecord(buf, len, pos);
        constants.radicalDisplayStyleVerticalGap = readMathValueRecord(buf, len, pos);
        constants.radicalRuleThickness = readMathValueRecord(buf, len, pos);
        constants.radicalExtraAscender = readMathValueRecord(buf, len, pos);
        constants.radicalKernBeforeDegree = readMathValueRecord(buf, len, pos);
        constants.radicalKernAfterDegree = readMathValueRecord(buf, len, pos);
        constants.radicalDegreeBottomRaisePercent = readU16(buf, len, pos);
    }

    static MathGlyphConstruction readConstruction(const uint8_t *buf, size_t len, size_t offset) {
        MathGlyphConstruction c;
        size_t pos = offset;
        uint16_t assemblyOff = readU16(buf, len, pos);
        uint16_t variantCount = readU16(buf, len, pos);
        c.variants.resize(variantCount);
        for (uint16_t i = 0; i < variantCount; ++i) {
            c.variants[i].variantGlyph = readU16(buf, len, pos);
            c.variants[i].advanceMeasurement = readU16(buf, len, pos);
        }
        if (assemblyOff != 0) {
            size_t apos = offset + assemblyOff;
            c.hasAssembly = true;
            c.assemblyItalicsCorrection = readMathValueRecord(buf, len, apos);
            uint16_t partCount = readU16(buf, len, apos);
            c.assemblyParts.resize(partCount);
            for (uint16_t p = 0; p < partCount; ++p) {
                c.assemblyParts[p].glyph = readU16(buf, len, apos);
                c.assemblyParts[p].startConnectorLength = readU16(buf, len, apos);
                c.assemblyParts[p].endConnectorLength = readU16(buf, len, apos);
                c.assemblyParts[p].fullAdvance = readU16(buf, len, apos);
                c.assemblyParts[p].partFlags = readU16(buf, len, apos);
            }
        }
        return c;
    }

    void readVariants(const uint8_t *buf, size_t len, size_t offset) {
        size_t pos = offset;
        minConnectorOverlap = readU16(buf, len, pos);
        uint16_t vertCovOff = readU16(buf, len, pos);
        uint16_t horizCovOff = readU16(buf, len, pos);
        uint16_t vertCount = readU16(buf, len, pos);
        uint16_t horizCount = readU16(buf, len, pos);

        std::vector<uint16_t> vertCov;
        if (vertCovOff != 0) {
            vertCov = readCoverageTable(buf, len, offset + vertCovOff);
        }
        std::vector<uint16_t> horizCov;
        if (horizCovOff != 0) {
            horizCov = readCoverageTable(buf, len, offset + horizCovOff);
        }

        for (uint16_t g = 0; g < vertCount; ++g) {
            uint16_t cOff = readU16(buf, len, pos);
            if (cOff != 0 && g < vertCov.size()) {
                vertGlyphConstruction[vertCov[g]] = readConstruction(buf, len, offset + cOff);
            }
        }
        for (uint16_t g = 0; g < horizCount; ++g) {
            uint16_t cOff = readU16(buf, len, pos);
            if (cOff != 0 && g < horizCov.size()) {
                horizGlyphConstruction[horizCov[g]] = readConstruction(buf, len, offset + cOff);
            }
        }
    }

    bool parse(const uint8_t *buf, size_t len) {
        try {
            size_t pos = 0;
            uint32_t version = readU32(buf, len, pos);
            if (version != 0x00010000u) return false;
            uint16_t mathConstantsOff = readU16(buf, len, pos);
            uint16_t mathGlyphInfoOff = readU16(buf, len, pos);
            uint16_t mathVariantsOff = readU16(buf, len, pos);

            if (mathConstantsOff != 0) {
                readConstants(buf, len, mathConstantsOff);
            }
            if (mathGlyphInfoOff != 0) {
                size_t gpos = mathGlyphInfoOff;
                uint16_t italicsOff = readU16(buf, len, gpos);
                uint16_t topAccentOff = readU16(buf, len, gpos);
                uint16_t extShapeOff = readU16(buf, len, gpos);
                (void)readU16(buf, len, gpos); // mathKernInfoOff
                if (italicsOff != 0) {
                    readMatchedTable(buf, len, mathGlyphInfoOff + italicsOff, italicsCorrectionInfo);
                }
                if (topAccentOff != 0) {
                    readMatchedTable(buf, len, mathGlyphInfoOff + topAccentOff, topAccentAttachment);
                }
                if (extShapeOff != 0) {
                    auto extCov = readCoverageTable(buf, len, mathGlyphInfoOff + extShapeOff);
                    extendedShapes.insert(extCov.begin(), extCov.end());
                }
            }
            if (mathVariantsOff != 0) {
                readVariants(buf, len, mathVariantsOff);
            }
            return true;
        } catch (...) {
            return false;
        }
    }

    int16_t getItalicCorrection(uint32_t gid) const {
        auto it = italicsCorrectionInfo.find(static_cast<uint16_t>(gid));
        return (it != italicsCorrectionInfo.end()) ? it->second : 0;
    }

    std::optional<int16_t> getTopAccentAttachment(uint32_t gid) const {
        auto it = topAccentAttachment.find(static_cast<uint16_t>(gid));
        if (it != topAccentAttachment.end()) return it->second;
        return std::nullopt;
    }

    std::vector<uint32_t> getVerticalVariants(uint32_t gid) const {
        auto it = vertGlyphConstruction.find(static_cast<uint16_t>(gid));
        if (it == vertGlyphConstruction.end() || it->second.variants.empty()) {
            return {gid};
        }
        std::vector<uint32_t> out;
        out.reserve(it->second.variants.size());
        for (const auto &v : it->second.variants) {
            out.push_back(v.variantGlyph);
        }
        return out;
    }

    std::vector<uint32_t> getHorizontalVariants(uint32_t gid) const {
        auto it = horizGlyphConstruction.find(static_cast<uint16_t>(gid));
        if (it == horizGlyphConstruction.end() || it->second.variants.empty()) {
            return {gid};
        }
        std::vector<uint32_t> out;
        out.reserve(it->second.variants.size());
        for (const auto &v : it->second.variants) {
            out.push_back(v.variantGlyph);
        }
        return out;
    }

    const std::vector<GlyphPartRecord> *getVerticalGlyphAssembly(uint32_t gid) const {
        auto it = vertGlyphConstruction.find(static_cast<uint16_t>(gid));
        if (it == vertGlyphConstruction.end() || !it->second.hasAssembly) {
            return nullptr;
        }
        return &it->second.assemblyParts;
    }
};

// ============================================================================
// MTFont & MTFontMathTable (1:1 port of MTFont.kt + MTFontMathTable.kt)
// ============================================================================

struct CGGlyph {
    uint32_t gid = 0;
    float glyphAscent = 0.0f;
    float glyphDescent = 0.0f;
    float glyphWidth = 0.0f;
    bool isValid() const { return gid != 0; }
};

struct BoundingBox {
    float lowerLeftX = 0.0f;
    float lowerLeftY = 0.0f;
    float upperRightX = 0.0f;
    float upperRightY = 0.0f;
};

struct MTGlyphPart {
    uint32_t glyph = 0;
    float fullAdvance = 0.0f;
    float startConnectorLength = 0.0f;
    float endConnectorLength = 0.0f;
    bool isExtender = false;
};

struct MTFont {
    FT_Face face = nullptr;
    const OTMathTable *ot = nullptr;
    int unitsPerEm = 1000;
    float fontSize = 20.0f;

    MTFont copyFontWithSize(float size) const {
        MTFont c = *this;
        c.fontSize = size;
        return c;
    }

    float fontUnitsToPt(long units) const {
        return static_cast<float>(units) * fontSize / static_cast<float>(unitsPerEm);
    }

    float muUnit() const {
        return fontSize / 18.0f;
    }

    uint32_t getGlyphForCodepoint(char32_t cp) const {
        return FT_Get_Char_Index(face, static_cast<FT_ULong>(cp));
    }

    CGGlyph findGlyphForCodepoint(char32_t cp) const {
        CGGlyph g;
        g.gid = getGlyphForCodepoint(cp);
        return g;
    }

    std::vector<uint32_t> getGidListForString(const std::string &str) const {
        auto u32 = utf8ToU32(str);
        std::vector<uint32_t> out;
        out.reserve(u32.size());
        for (char32_t cp : u32) {
            out.push_back(getGlyphForCodepoint(cp));
        }
        return out;
    }

    std::string getGlyphName(uint32_t gid) const {
        if (!FT_HAS_GLYPH_NAMES(face)) return {};
        char buf[128] = {0};
        if (FT_Get_Glyph_Name(face, gid, buf, sizeof(buf)) == 0) {
            return std::string(buf);
        }
        return {};
    }

    uint32_t getGlyphWithName(const std::string &name) const {
        if (name.empty()) return 0;
        return FT_Get_Name_Index(face, const_cast<FT_String *>(name.c_str()));
    }

    void getAdvancesForGlyphs(const std::vector<uint32_t> &glyphs, std::vector<float> &advances) const {
        advances.assign(glyphs.size(), 0.0f);
        for (size_t i = 0; i < glyphs.size(); ++i) {
            if (FT_Load_Glyph(face, glyphs[i], FT_LOAD_NO_SCALE) == 0) {
                advances[i] = fontUnitsToPt(face->glyph->advance.x);
            }
        }
    }

    BoundingBox getBoundingRectsForGlyphs(const std::vector<uint32_t> &glyphs,
                                          std::vector<BoundingBox> *rects) const {
        BoundingBox enclosing;
        if (rects) rects->assign(glyphs.size(), BoundingBox{});
        for (size_t i = 0; i < glyphs.size(); ++i) {
            if (FT_Load_Glyph(face, glyphs[i], FT_LOAD_NO_SCALE) == 0) {
                const FT_Glyph_Metrics &m = face->glyph->metrics;
                float w = fontUnitsToPt(m.width);
                float h = fontUnitsToPt(m.height);
                float bx = fontUnitsToPt(m.horiBearingX);
                float by = fontUnitsToPt(m.horiBearingY);
                BoundingBox nb;
                nb.lowerLeftX = bx;
                nb.lowerLeftY = by - h;
                nb.upperRightX = bx + w;
                nb.upperRightY = by;
                enclosing.lowerLeftX = std::min(enclosing.lowerLeftX, nb.lowerLeftX);
                enclosing.lowerLeftY = std::min(enclosing.lowerLeftY, nb.lowerLeftY);
                enclosing.upperRightX = std::max(enclosing.upperRightX, nb.upperRightX);
                enclosing.upperRightY = std::max(enclosing.upperRightY, nb.upperRightY);
                if (rects) (*rects)[i] = nb;
            }
        }
        return enclosing;
    }

    uint32_t getLargerGlyph(uint32_t gid) const {
        std::string gname = getGlyphName(gid);
        auto variants = ot->getVerticalVariants(gid);
        for (uint32_t vgid : variants) {
            if (!gname.empty()) {
                std::string vname = getGlyphName(vgid);
                if (!vname.empty() && vname != gname) {
                    uint32_t byName = getGlyphWithName(vname);
                    return byName != 0 ? byName : vgid;
                }
            } else if (vgid != gid) {
                return vgid;
            }
        }
        return gid;
    }

    float getItalicCorrection(uint32_t gid) const {
        return fontUnitsToPt(ot->getItalicCorrection(gid));
    }

    float getTopAccentAdjustment(uint32_t gid) const {
        auto att = ot->getTopAccentAttachment(gid);
        if (att.has_value()) {
            return fontUnitsToPt(*att);
        }
        std::vector<float> adv;
        getAdvancesForGlyphs({gid}, adv);
        return adv[0] * 0.5f;
    }

    std::optional<std::vector<MTGlyphPart>> getVerticalGlyphAssemblyForGlyph(uint32_t gid) const {
        const auto *records = ot->getVerticalGlyphAssembly(gid);
        if (!records) return std::nullopt;
        std::vector<MTGlyphPart> out;
        out.reserve(records->size());
        for (const auto &r : *records) {
            MTGlyphPart p;
            p.glyph = r.glyph;
            p.fullAdvance = fontUnitsToPt(r.fullAdvance);
            p.startConnectorLength = fontUnitsToPt(r.startConnectorLength);
            p.endConnectorLength = fontUnitsToPt(r.endConnectorLength);
            p.isExtender = (r.partFlags & 0x0001u) != 0;
            out.push_back(p);
        }
        return out;
    }

    // Scaled MATH constants
    float scriptScaleDown() const { return ot->constants.scriptPercentScaleDown / 100.0f; }
    float scriptScriptScaleDown() const { return ot->constants.scriptScriptPercentScaleDown / 100.0f; }
    float axisHeight() const { return fontUnitsToPt(ot->constants.axisHeight); }
    float accentBaseHeight() const { return fontUnitsToPt(ot->constants.accentBaseHeight); }
    float fractionNumeratorDisplayStyleShiftUp() const { return fontUnitsToPt(ot->constants.fractionNumeratorDisplayStyleShiftUp); }
    float fractionNumeratorShiftUp() const { return fontUnitsToPt(ot->constants.fractionNumeratorShiftUp); }
    float fractionDenominatorDisplayStyleShiftDown() const { return fontUnitsToPt(ot->constants.fractionDenominatorDisplayStyleShiftDown); }
    float fractionDenominatorShiftDown() const { return fontUnitsToPt(ot->constants.fractionDenominatorShiftDown); }
    float fractionNumeratorDisplayStyleGapMin() const { return fontUnitsToPt(ot->constants.fractionNumDisplayStyleGapMin); }
    float fractionNumeratorGapMin() const { return fontUnitsToPt(ot->constants.fractionNumeratorGapMin); }
    float fractionDenominatorDisplayStyleGapMin() const { return fontUnitsToPt(ot->constants.fractionDenomDisplayStyleGapMin); }
    float fractionDenominatorGapMin() const { return fontUnitsToPt(ot->constants.fractionDenominatorGapMin); }
    float fractionRuleThickness() const { return fontUnitsToPt(ot->constants.fractionRuleThickness); }
    float fractionDelimiterSize() const { return 1.01f * fontSize; }
    float fractionDelimiterDisplayStyleSize() const { return 2.39f * fontSize; }
    float stackTopDisplayStyleShiftUp() const { return fontUnitsToPt(ot->constants.stackTopDisplayStyleShiftUp); }
    float stackTopShiftUp() const { return fontUnitsToPt(ot->constants.stackTopShiftUp); }
    float stackBottomDisplayStyleShiftDown() const { return fontUnitsToPt(ot->constants.stackBottomDisplayStyleShiftDown); }
    float stackBottomShiftDown() const { return fontUnitsToPt(ot->constants.stackBottomShiftDown); }
    float stackDisplayStyleGapMin() const { return fontUnitsToPt(ot->constants.stackDisplayStyleGapMin); }
    float stackGapMin() const { return fontUnitsToPt(ot->constants.stackGapMin); }
    float superscriptShiftUp() const { return fontUnitsToPt(ot->constants.superscriptShiftUp); }
    float superscriptShiftUpCramped() const { return fontUnitsToPt(ot->constants.superscriptShiftUpCramped); }
    float subscriptShiftDown() const { return fontUnitsToPt(ot->constants.subscriptShiftDown); }
    float superscriptBaselineDropMax() const { return fontUnitsToPt(ot->constants.superscriptBaselineDropMax); }
    float subscriptBaselineDropMin() const { return fontUnitsToPt(ot->constants.subscriptBaselineDropMin); }
    float superscriptBottomMin() const { return fontUnitsToPt(ot->constants.superscriptBottomMin); }
    float subscriptTopMax() const { return fontUnitsToPt(ot->constants.subscriptTopMax); }
    float subSuperscriptGapMin() const { return fontUnitsToPt(ot->constants.subSuperscriptGapMin); }
    float superscriptBottomMaxWithSubscript() const { return fontUnitsToPt(ot->constants.superscriptBottomMaxWithSubscript); }
    float spaceAfterScript() const { return fontUnitsToPt(ot->constants.spaceAfterScript); }
    float radicalRuleThickness() const { return fontUnitsToPt(ot->constants.radicalRuleThickness); }
    float radicalExtraAscender() const { return fontUnitsToPt(ot->constants.radicalExtraAscender); }
    float radicalVerticalGap() const { return fontUnitsToPt(ot->constants.radicalVerticalGap); }
    float radicalDisplayStyleVerticalGap() const { return fontUnitsToPt(ot->constants.radicalDisplayStyleVerticalGap); }
    float radicalKernBeforeDegree() const { return fontUnitsToPt(ot->constants.radicalKernBeforeDegree); }
    float radicalKernAfterDegree() const { return fontUnitsToPt(ot->constants.radicalKernAfterDegree); }
    float radicalDegreeBottomRaisePercent() const { return ot->constants.radicalDegreeBottomRaisePercent / 100.0f; }
    float upperLimitGapMin() const { return fontUnitsToPt(ot->constants.upperLimitGapMin); }
    float upperLimitBaselineRiseMin() const { return fontUnitsToPt(ot->constants.upperLimitBaselineRiseMin); }
    float lowerLimitGapMin() const { return fontUnitsToPt(ot->constants.lowerLimitGapMin); }
    float lowerLimitBaselineDropMin() const { return fontUnitsToPt(ot->constants.lowerLimitBaselineDropMin); }
    float overbarExtraAscender() const { return fontUnitsToPt(ot->constants.overbarExtraAscender); }
    float overbarRuleThickness() const { return fontUnitsToPt(ot->constants.overbarRuleThickness); }
    float overbarVerticalGap() const { return fontUnitsToPt(ot->constants.overbarVerticalGap); }
    float underbarExtraDescender() const { return fontUnitsToPt(ot->constants.underbarExtraDescender); }
    float underbarRuleThickness() const { return fontUnitsToPt(ot->constants.underbarRuleThickness); }
    float underbarVerticalGap() const { return fontUnitsToPt(ot->constants.underbarVerticalGap); }
    float minConnectorOverlap() const { return fontUnitsToPt(ot->minConnectorOverlap); }
};

// ============================================================================
// MTCharset: Mathematical Alphanumeric Symbols Mapping (1:1 port of MTCharset.kt)
// ============================================================================

enum class MTFontStyle {
    Default,
    Roman,
    Bold,
    Caligraphic,
    Typewriter,
    Italic,
    SansSerif,
    Fraktur,
    Blackboard,
    BoldItalic
};

constexpr char32_t kGreekLowerStart = 0x03B1;
constexpr char32_t kGreekLowerEnd = 0x03C9;
constexpr char32_t kGreekCapitalStart = 0x0391;
constexpr char32_t kGreekCapitalEnd = 0x03A9;

bool isLowerEn(char32_t ch) { return ch >= U'a' && ch <= U'z'; }
bool isUpperEn(char32_t ch) { return ch >= U'A' && ch <= U'Z'; }
bool isNumber(char32_t ch) { return ch >= U'0' && ch <= U'9'; }
bool isLowerGreek(char32_t ch) { return ch >= kGreekLowerStart && ch <= kGreekLowerEnd; }
bool isCapitalGreek(char32_t ch) { return ch >= kGreekCapitalStart && ch <= kGreekCapitalEnd; }

int greekSymbolOrder(char32_t ch) {
    static constexpr char32_t syms[6] = {0x03F5, 0x03D1, 0x03F0, 0x03D5, 0x03F1, 0x03D6};
    for (int i = 0; i < 6; ++i) {
        if (syms[i] == ch) return i;
    }
    return -1;
}

bool isGreekSymbol(char32_t ch) { return greekSymbolOrder(ch) != -1; }

char32_t getItalicized(char32_t ch) {
    if (ch == U'h') return 0x210E; // Planck's constant
    if (isUpperEn(ch)) return 0x1D434 + (ch - U'A');
    if (isLowerEn(ch)) return 0x1D44E + (ch - U'a');
    if (isCapitalGreek(ch)) return 0x1D6E2 + (ch - kGreekCapitalStart);
    if (isLowerGreek(ch)) return 0x1D6FC + (ch - kGreekLowerStart);
    if (isGreekSymbol(ch)) return 0x1D716 + static_cast<char32_t>(greekSymbolOrder(ch));
    return ch;
}

char32_t getBold(char32_t ch) {
    if (isUpperEn(ch)) return 0x1D400 + (ch - U'A');
    if (isLowerEn(ch)) return 0x1D41A + (ch - U'a');
    if (isCapitalGreek(ch)) return 0x1D6A8 + (ch - kGreekCapitalStart);
    if (isLowerGreek(ch)) return 0x1D6C2 + (ch - kGreekLowerStart);
    if (isGreekSymbol(ch)) return 0x1D6DC + static_cast<char32_t>(greekSymbolOrder(ch));
    if (isNumber(ch)) return 0x1D7CE + (ch - U'0');
    return ch;
}

char32_t getBoldItalic(char32_t ch) {
    if (isUpperEn(ch)) return 0x1D468 + (ch - U'A');
    if (isLowerEn(ch)) return 0x1D482 + (ch - U'a');
    if (isCapitalGreek(ch)) return 0x1D71C + (ch - kGreekCapitalStart);
    if (isLowerGreek(ch)) return 0x1D736 + (ch - kGreekLowerStart);
    if (isGreekSymbol(ch)) return 0x1D750 + static_cast<char32_t>(greekSymbolOrder(ch));
    if (isNumber(ch)) return getBold(ch);
    return ch;
}

char32_t getDefaultStyle(char32_t ch) {
    if (isLowerEn(ch) || isUpperEn(ch) || isLowerGreek(ch) || isGreekSymbol(ch)) {
        return getItalicized(ch);
    }
    if (isNumber(ch) || isCapitalGreek(ch) || ch == U'.') {
        return ch;
    }
    throw MathEngineException("Unknown character for default math style");
}

char32_t getCaligraphic(char32_t ch) {
    switch (ch) {
        case U'B': return 0x212C;
        case U'E': return 0x2130;
        case U'F': return 0x2131;
        case U'H': return 0x210B;
        case U'I': return 0x2110;
        case U'L': return 0x2112;
        case U'M': return 0x2133;
        case U'R': return 0x211B;
        case U'e': return 0x212F;
        case U'g': return 0x210A;
        case U'o': return 0x2134;
        default: break;
    }
    if (isUpperEn(ch)) return 0x1D49C + (ch - U'A');
    return getDefaultStyle(ch);
}

char32_t getTypewriter(char32_t ch) {
    if (isUpperEn(ch)) return 0x1D670 + (ch - U'A');
    if (isLowerEn(ch)) return 0x1D68A + (ch - U'a');
    if (isNumber(ch)) return 0x1D7F6 + (ch - U'0');
    return getDefaultStyle(ch);
}

char32_t getSansSerif(char32_t ch) {
    if (isUpperEn(ch)) return 0x1D5A0 + (ch - U'A');
    if (isLowerEn(ch)) return 0x1D5BA + (ch - U'a');
    if (isNumber(ch)) return 0x1D7E2 + (ch - U'0');
    return getDefaultStyle(ch);
}

char32_t getFraktur(char32_t ch) {
    switch (ch) {
        case U'C': return 0x212D;
        case U'H': return 0x210C;
        case U'I': return 0x2111;
        case U'R': return 0x211C;
        case U'Z': return 0x2128;
        default: break;
    }
    if (isUpperEn(ch)) return 0x1D504 + (ch - U'A');
    if (isLowerEn(ch)) return 0x1D51E + (ch - U'a');
    return getDefaultStyle(ch);
}

char32_t getBlackboard(char32_t ch) {
    switch (ch) {
        case U'C': return 0x2102;
        case U'H': return 0x210D;
        case U'N': return 0x2115;
        case U'P': return 0x2119;
        case U'Q': return 0x211A;
        case U'R': return 0x211D;
        case U'Z': return 0x2124;
        default: break;
    }
    if (isUpperEn(ch)) return 0x1D538 + (ch - U'A');
    if (isLowerEn(ch)) return 0x1D552 + (ch - U'a');
    if (isNumber(ch)) return 0x1D7D8 + (ch - U'0');
    return getDefaultStyle(ch);
}

char32_t styleCharacter(char32_t ch, MTFontStyle style) {
    switch (style) {
        case MTFontStyle::Default: return getDefaultStyle(ch);
        case MTFontStyle::Roman: return ch;
        case MTFontStyle::Bold: return getBold(ch);
        case MTFontStyle::Italic: return getItalicized(ch);
        case MTFontStyle::BoldItalic: return getBoldItalic(ch);
        case MTFontStyle::Caligraphic: return getCaligraphic(ch);
        case MTFontStyle::Typewriter: return getTypewriter(ch);
        case MTFontStyle::SansSerif: return getSansSerif(ch);
        case MTFontStyle::Fraktur: return getFraktur(ch);
        case MTFontStyle::Blackboard: return getBlackboard(ch);
    }
    return ch;
}

std::string changeFont(const std::string &str, MTFontStyle style) {
    auto u32 = utf8ToU32(str);
    std::string out;
    out.reserve(u32.size() * 4);
    for (char32_t cp : u32) {
        appendCpUtf8(out, styleCharacter(cp, style));
    }
    return out;
}

// ============================================================================
// AST & MathList (1:1 port of MTMathAtom.kt, MTMathList.kt, MTMathTable.kt)
// ============================================================================

enum class MTMathAtomType {
    None = 0,
    Ordinary,
    Number,
    Variable,
    LargeOperator,
    BinaryOperator,
    UnaryOperator,
    Relation,
    Open,
    Close,
    Fraction,
    Radical,
    Punctuation,
    Placeholder,
    Inner,
    Underline,
    Overline,
    Accent,
    // Atoms after this point do not support subscripts or superscripts
    Boundary,
    Space,
    Style,
    Color,
    TextColor,
    Table
};

enum class MTLineStyle {
    Display = 0,
    Text = 1,
    Script = 2,
    ScriptScript = 3
};

enum class MTColumnAlignment {
    Left,
    Center,
    Right
};

constexpr int kNSNotFound = -1;

struct NSRange {
    int location = kNSNotFound;
    int length = 0;

    int maxrange() const { return location + length; }
    bool equal(const NSRange &o) const { return location == o.location && length == o.length; }
    NSRange unionWith(const NSRange &o) const {
        int e = std::max(maxrange(), o.maxrange());
        int s = std::min(location, o.location);
        return {s, e - s};
    }
};

struct MTMathList;
using MTMathListPtr = std::shared_ptr<MTMathList>;
struct MTMathAtom;
using MTMathAtomPtr = std::shared_ptr<MTMathAtom>;

struct MTMathAtom {
    MTMathAtomType type = MTMathAtomType::None;
    std::string nucleus;
    MTMathListPtr superScript;
    MTMathListPtr subScript;
    MTFontStyle fontStyle = MTFontStyle::Default;
    std::vector<MTMathAtomPtr> fusedAtoms;
    NSRange indexRange{0, 0};

    MTMathAtom(MTMathAtomType t, std::string n) : type(t), nucleus(std::move(n)) {}
    virtual ~MTMathAtom() = default;

    bool scriptsAllowed() const {
        return static_cast<int>(type) < static_cast<int>(MTMathAtomType::Boundary);
    }

    void copyDeepContent(MTMathAtom &dst) const;
    void finalizeBase(MTMathAtom &dst) const;

    virtual MTMathAtomPtr copyDeep() const {
        auto a = std::make_shared<MTMathAtom>(type, nucleus);
        copyDeepContent(*a);
        return a;
    }

    virtual MTMathAtomPtr finalized() const {
        auto a = copyDeep();
        finalizeBase(*a);
        return a;
    }

    void fuse(const MTMathAtomPtr &atom) {
        if (subScript || superScript || type != atom->type) {
            throw MathEngineException("Invalid atom fusion");
        }
        if (fusedAtoms.empty()) {
            fusedAtoms.push_back(copyDeep());
        }
        if (!atom->fusedAtoms.empty()) {
            fusedAtoms.insert(fusedAtoms.end(), atom->fusedAtoms.begin(), atom->fusedAtoms.end());
        } else {
            fusedAtoms.push_back(atom);
        }
        nucleus += atom->nucleus;
        indexRange.length += atom->indexRange.length;
        subScript = atom->subScript;
        superScript = atom->superScript;
    }

    static bool isNotBinaryOperator(const MTMathAtom *prevNode) {
        if (!prevNode) return true;
        switch (prevNode->type) {
            case MTMathAtomType::BinaryOperator:
            case MTMathAtomType::Relation:
            case MTMathAtomType::Open:
            case MTMathAtomType::Punctuation:
            case MTMathAtomType::LargeOperator:
                return true;
            default:
                return false;
        }
    }
};

struct MTMathList {
    std::vector<MTMathAtomPtr> atoms;

    void addAtom(const MTMathAtomPtr &atom) {
        if (atom->type == MTMathAtomType::Boundary) {
            throw MathEngineException("Cannot add boundary atom to math list");
        }
        atoms.push_back(atom);
    }

    void insertAtom(const MTMathAtomPtr &atom, size_t index) {
        if (atom->type == MTMathAtomType::Boundary) {
            throw MathEngineException("Cannot insert boundary atom into math list");
        }
        atoms.insert(atoms.begin() + static_cast<std::ptrdiff_t>(index), atom);
    }

    void append(const MTMathList &other) {
        atoms.insert(atoms.end(), other.atoms.begin(), other.atoms.end());
    }

    MTMathListPtr copyDeep() const {
        auto out = std::make_shared<MTMathList>();
        out->atoms.reserve(atoms.size());
        for (const auto &a : atoms) {
            out->addAtom(a->copyDeep());
        }
        return out;
    }

    MTMathListPtr finalized() const {
        auto newList = std::make_shared<MTMathList>();
        const NSRange zeroRange{0, 0};
        MTMathAtomPtr prevNode;

        for (const auto &atom : atoms) {
            MTMathAtomPtr newNode = atom->finalized();
            bool skip = false;
            if (zeroRange.equal(atom->indexRange)) {
                int idx = prevNode ? (prevNode->indexRange.location + prevNode->indexRange.length) : 0;
                newNode->indexRange = {idx, 1};
            }

            switch (newNode->type) {
                case MTMathAtomType::BinaryOperator:
                    if (MTMathAtom::isNotBinaryOperator(prevNode.get())) {
                        newNode->type = MTMathAtomType::UnaryOperator;
                    }
                    break;
                case MTMathAtomType::Relation:
                case MTMathAtomType::Punctuation:
                case MTMathAtomType::Close:
                    if (prevNode && prevNode->type == MTMathAtomType::BinaryOperator) {
                        prevNode->type = MTMathAtomType::UnaryOperator;
                    }
                    break;
                case MTMathAtomType::Number:
                    if (prevNode && prevNode->type == MTMathAtomType::Number &&
                        !prevNode->subScript && !prevNode->superScript) {
                        prevNode->fuse(newNode);
                        skip = true;
                    }
                    break;
                default:
                    break;
            }

            if (!skip) {
                newList->addAtom(newNode);
                prevNode = newNode;
            }
        }
        if (prevNode && prevNode->type == MTMathAtomType::BinaryOperator) {
            prevNode->type = MTMathAtomType::UnaryOperator;
        }
        return newList;
    }
};

void MTMathAtom::copyDeepContent(MTMathAtom &dst) const {
    if (subScript) dst.subScript = subScript->copyDeep();
    if (superScript) dst.superScript = superScript->copyDeep();
    dst.fontStyle = fontStyle;
    dst.indexRange = indexRange;
}

void MTMathAtom::finalizeBase(MTMathAtom &dst) const {
    if (dst.superScript) dst.superScript = dst.superScript->finalized();
    if (dst.subScript) dst.subScript = dst.subScript->finalized();
    dst.fontStyle = fontStyle;
    dst.indexRange = indexRange;
}

struct MTFraction : public MTMathAtom {
    MTMathListPtr numerator;
    MTMathListPtr denominator;
    bool hasRule = true;
    std::string leftDelimiter;
    std::string rightDelimiter;
    bool hasDelimiters = false;

    explicit MTFraction(bool rule = true)
        : MTMathAtom(MTMathAtomType::Fraction, ""), hasRule(rule) {}

    MTMathAtomPtr copyDeep() const override {
        auto f = std::make_shared<MTFraction>(hasRule);
        copyDeepContent(*f);
        if (numerator) f->numerator = numerator->copyDeep();
        if (denominator) f->denominator = denominator->copyDeep();
        f->leftDelimiter = leftDelimiter;
        f->rightDelimiter = rightDelimiter;
        f->hasDelimiters = hasDelimiters;
        return f;
    }

    MTMathAtomPtr finalized() const override {
        auto f = std::static_pointer_cast<MTFraction>(copyDeep());
        finalizeBase(*f);
        if (f->numerator) f->numerator = f->numerator->finalized();
        if (f->denominator) f->denominator = f->denominator->finalized();
        return f;
    }
};

struct MTRadical : public MTMathAtom {
    MTMathListPtr degree;
    MTMathListPtr radicand;

    MTRadical() : MTMathAtom(MTMathAtomType::Radical, "") {}

    MTMathAtomPtr copyDeep() const override {
        auto r = std::make_shared<MTRadical>();
        copyDeepContent(*r);
        if (degree) r->degree = degree->copyDeep();
        if (radicand) r->radicand = radicand->copyDeep();
        return r;
    }

    MTMathAtomPtr finalized() const override {
        auto r = std::static_pointer_cast<MTRadical>(copyDeep());
        finalizeBase(*r);
        if (r->degree) r->degree = r->degree->finalized();
        if (r->radicand) r->radicand = r->radicand->finalized();
        return r;
    }
};

struct MTLargeOperator : public MTMathAtom {
    bool hasLimits = false;

    MTLargeOperator(std::string n, bool lim)
        : MTMathAtom(MTMathAtomType::LargeOperator, std::move(n)), hasLimits(lim) {}

    MTMathAtomPtr copyDeep() const override {
        auto op = std::make_shared<MTLargeOperator>(nucleus, hasLimits);
        copyDeepContent(*op);
        return op;
    }
};

struct MTInner : public MTMathAtom {
    MTMathListPtr innerList;
    MTMathAtomPtr leftBoundary;
    MTMathAtomPtr rightBoundary;

    MTInner() : MTMathAtom(MTMathAtomType::Inner, "") {}

    MTMathAtomPtr copyDeep() const override {
        auto in = std::make_shared<MTInner>();
        copyDeepContent(*in);
        if (innerList) in->innerList = innerList->copyDeep();
        if (leftBoundary) in->leftBoundary = leftBoundary->copyDeep();
        if (rightBoundary) in->rightBoundary = rightBoundary->copyDeep();
        return in;
    }

    MTMathAtomPtr finalized() const override {
        auto in = std::static_pointer_cast<MTInner>(copyDeep());
        finalizeBase(*in);
        if (in->innerList) in->innerList = in->innerList->finalized();
        if (in->leftBoundary) in->leftBoundary = in->leftBoundary->finalized();
        if (in->rightBoundary) in->rightBoundary = in->rightBoundary->finalized();
        return in;
    }
};

struct MTOverLine : public MTMathAtom {
    MTMathListPtr innerList;
    MTOverLine() : MTMathAtom(MTMathAtomType::Overline, "") {}

    MTMathAtomPtr copyDeep() const override {
        auto o = std::make_shared<MTOverLine>();
        copyDeepContent(*o);
        if (innerList) o->innerList = innerList->copyDeep();
        return o;
    }

    MTMathAtomPtr finalized() const override {
        auto o = std::static_pointer_cast<MTOverLine>(copyDeep());
        finalizeBase(*o);
        if (o->innerList) o->innerList = o->innerList->finalized();
        return o;
    }
};

struct MTUnderLine : public MTMathAtom {
    MTMathListPtr innerList;
    MTUnderLine() : MTMathAtom(MTMathAtomType::Underline, "") {}

    MTMathAtomPtr copyDeep() const override {
        auto u = std::make_shared<MTUnderLine>();
        copyDeepContent(*u);
        if (innerList) u->innerList = innerList->copyDeep();
        return u;
    }

    MTMathAtomPtr finalized() const override {
        auto u = std::static_pointer_cast<MTUnderLine>(copyDeep());
        finalizeBase(*u);
        if (u->innerList) u->innerList = u->innerList->finalized();
        return u;
    }
};

struct MTAccent : public MTMathAtom {
    MTMathListPtr innerList;
    explicit MTAccent(std::string n) : MTMathAtom(MTMathAtomType::Accent, std::move(n)) {}

    MTMathAtomPtr copyDeep() const override {
        auto a = std::make_shared<MTAccent>(nucleus);
        copyDeepContent(*a);
        if (innerList) a->innerList = innerList->copyDeep();
        return a;
    }

    MTMathAtomPtr finalized() const override {
        auto a = std::static_pointer_cast<MTAccent>(copyDeep());
        finalizeBase(*a);
        if (a->innerList) a->innerList = a->innerList->finalized();
        return a;
    }
};

struct MTMathSpace : public MTMathAtom {
    float space = 0.0f;
    explicit MTMathSpace(float sp) : MTMathAtom(MTMathAtomType::Space, ""), space(sp) {}

    MTMathAtomPtr copyDeep() const override {
        auto s = std::make_shared<MTMathSpace>(space);
        copyDeepContent(*s);
        return s;
    }
};

struct MTMathStyle : public MTMathAtom {
    MTLineStyle style = MTLineStyle::Display;
    explicit MTMathStyle(MTLineStyle st) : MTMathAtom(MTMathAtomType::Style, ""), style(st) {}

    MTMathAtomPtr copyDeep() const override {
        auto s = std::make_shared<MTMathStyle>(style);
        copyDeepContent(*s);
        return s;
    }
};

struct MTMathColor : public MTMathAtom {
    MTMathListPtr innerList;
    uint32_t colorArgb = 0xFF000000u;

    MTMathColor() : MTMathAtom(MTMathAtomType::Color, "") {}

    MTMathAtomPtr copyDeep() const override {
        auto c = std::make_shared<MTMathColor>();
        copyDeepContent(*c);
        if (innerList) c->innerList = innerList->copyDeep();
        c->colorArgb = colorArgb;
        return c;
    }

    MTMathAtomPtr finalized() const override {
        auto c = std::static_pointer_cast<MTMathColor>(copyDeep());
        finalizeBase(*c);
        if (c->innerList) c->innerList = c->innerList->finalized();
        return c;
    }
};

struct MTMathTextColor : public MTMathAtom {
    MTMathListPtr innerList;
    uint32_t colorArgb = 0xFF000000u;

    MTMathTextColor() : MTMathAtom(MTMathAtomType::TextColor, "") {}

    MTMathAtomPtr copyDeep() const override {
        auto c = std::make_shared<MTMathTextColor>();
        copyDeepContent(*c);
        if (innerList) c->innerList = innerList->copyDeep();
        c->colorArgb = colorArgb;
        return c;
    }

    MTMathAtomPtr finalized() const override {
        auto c = std::static_pointer_cast<MTMathTextColor>(copyDeep());
        finalizeBase(*c);
        if (c->innerList) c->innerList = c->innerList->finalized();
        return c;
    }
};

struct MTMathTable : public MTMathAtom {
    std::vector<MTColumnAlignment> alignments;
    std::vector<std::vector<MTMathListPtr>> cells;
    std::string environment;
    float interColumnSpacing = 0.0f;
    float interRowAdditionalSpacing = 0.0f;

    explicit MTMathTable(std::string env = "")
        : MTMathAtom(MTMathAtomType::Table, ""), environment(std::move(env)) {}

    MTMathAtomPtr copyDeep() const override {
        auto t = std::make_shared<MTMathTable>(environment);
        copyDeepContent(*t);
        t->alignments = alignments;
        t->interColumnSpacing = interColumnSpacing;
        t->interRowAdditionalSpacing = interRowAdditionalSpacing;
        t->cells.resize(cells.size());
        for (size_t r = 0; r < cells.size(); ++r) {
            t->cells[r].resize(cells[r].size());
            for (size_t c = 0; c < cells[r].size(); ++c) {
                t->cells[r][c] = cells[r][c] ? cells[r][c]->copyDeep() : std::make_shared<MTMathList>();
            }
        }
        return t;
    }

    MTMathAtomPtr finalized() const override {
        auto t = std::static_pointer_cast<MTMathTable>(copyDeep());
        finalizeBase(*t);
        for (auto &row : t->cells) {
            for (auto &cell : row) {
                if (cell) cell = cell->finalized();
            }
        }
        return t;
    }

    void setAlignment(MTColumnAlignment align, size_t col) {
        if (alignments.size() <= col) {
            alignments.resize(col + 1, MTColumnAlignment::Center);
        }
        alignments[col] = align;
    }

    MTColumnAlignment getAlignmentForColumn(size_t col) const {
        return (col < alignments.size()) ? alignments[col] : MTColumnAlignment::Center;
    }

    size_t numColumns() const {
        size_t n = 0;
        for (const auto &row : cells) {
            n = std::max(n, row.size());
        }
        return n;
    }

    size_t numRows() const {
        return cells.size();
    }
};

// ============================================================================
// MTMathAtomFactory & MTMathListBuilder (1:1 port)
// ============================================================================

struct AtomCatalog {
    std::unordered_map<std::string, MTMathAtomPtr> symbols;
    std::unordered_map<std::string, std::string> aliases;
    std::unordered_map<std::string, std::string> accents;
    std::unordered_map<std::string, std::string> delimiters;
    std::unordered_map<std::string, MTFontStyle> fontStyles;

    static MTMathAtomPtr atom(MTMathAtomType t, char32_t cp) {
        return std::make_shared<MTMathAtom>(t, cpToUtf8(cp));
    }

    static MTMathAtomPtr atomStr(MTMathAtomType t, const std::string &s) {
        return std::make_shared<MTMathAtom>(t, s);
    }

    static MTMathAtomPtr op(const std::string &name, bool limits) {
        return std::make_shared<MTLargeOperator>(name, limits);
    }

    static MTMathAtomPtr opCp(char32_t cp, bool limits) {
        return std::make_shared<MTLargeOperator>(cpToUtf8(cp), limits);
    }

    AtomCatalog() {
        symbols = {
            {"square", atom(MTMathAtomType::Placeholder, 0x25A1)},

            // Greek lowercase
            {"alpha", atom(MTMathAtomType::Variable, 0x03B1)},
            {"beta", atom(MTMathAtomType::Variable, 0x03B2)},
            {"gamma", atom(MTMathAtomType::Variable, 0x03B3)},
            {"delta", atom(MTMathAtomType::Variable, 0x03B4)},
            {"varepsilon", atom(MTMathAtomType::Variable, 0x03B5)},
            {"zeta", atom(MTMathAtomType::Variable, 0x03B6)},
            {"eta", atom(MTMathAtomType::Variable, 0x03B7)},
            {"theta", atom(MTMathAtomType::Variable, 0x03B8)},
            {"iota", atom(MTMathAtomType::Variable, 0x03B9)},
            {"kappa", atom(MTMathAtomType::Variable, 0x03BA)},
            {"lambda", atom(MTMathAtomType::Variable, 0x03BB)},
            {"mu", atom(MTMathAtomType::Variable, 0x03BC)},
            {"nu", atom(MTMathAtomType::Variable, 0x03BD)},
            {"xi", atom(MTMathAtomType::Variable, 0x03BE)},
            {"omicron", atom(MTMathAtomType::Variable, 0x03BF)},
            {"pi", atom(MTMathAtomType::Variable, 0x03C0)},
            {"rho", atom(MTMathAtomType::Variable, 0x03C1)},
            {"varsigma", atom(MTMathAtomType::Variable, 0x03C2)},
            {"sigma", atom(MTMathAtomType::Variable, 0x03C3)},
            {"tau", atom(MTMathAtomType::Variable, 0x03C4)},
            {"upsilon", atom(MTMathAtomType::Variable, 0x03C5)},
            {"varphi", atom(MTMathAtomType::Variable, 0x03C6)},
            {"chi", atom(MTMathAtomType::Variable, 0x03C7)},
            {"psi", atom(MTMathAtomType::Variable, 0x03C8)},
            {"omega", atom(MTMathAtomType::Variable, 0x03C9)},

            // Greek symbol variants
            {"vartheta", atom(MTMathAtomType::Variable, 0x03D1)},
            {"phi", atom(MTMathAtomType::Variable, 0x03D5)},
            {"varpi", atom(MTMathAtomType::Variable, 0x03D6)},
            {"varkappa", atom(MTMathAtomType::Variable, 0x03F0)},
            {"varrho", atom(MTMathAtomType::Variable, 0x03F1)},
            {"epsilon", atom(MTMathAtomType::Variable, 0x03F5)},

            // Capital Greek
            {"Gamma", atom(MTMathAtomType::Variable, 0x0393)},
            {"Delta", atom(MTMathAtomType::Variable, 0x0394)},
            {"Theta", atom(MTMathAtomType::Variable, 0x0398)},
            {"Lambda", atom(MTMathAtomType::Variable, 0x039B)},
            {"Xi", atom(MTMathAtomType::Variable, 0x039E)},
            {"Pi", atom(MTMathAtomType::Variable, 0x03A0)},
            {"Sigma", atom(MTMathAtomType::Variable, 0x03A3)},
            {"Upsilon", atom(MTMathAtomType::Variable, 0x03A5)},
            {"Phi", atom(MTMathAtomType::Variable, 0x03A6)},
            {"Psi", atom(MTMathAtomType::Variable, 0x03A8)},
            {"Omega", atom(MTMathAtomType::Variable, 0x03A9)},

            // Open
            {"lceil", atom(MTMathAtomType::Open, 0x2308)},
            {"lfloor", atom(MTMathAtomType::Open, 0x230A)},
            {"langle", atom(MTMathAtomType::Open, 0x27E8)},
            {"lgroup", atom(MTMathAtomType::Open, 0x27EE)},

            // Close
            {"rceil", atom(MTMathAtomType::Close, 0x2309)},
            {"rfloor", atom(MTMathAtomType::Close, 0x230B)},
            {"rangle", atom(MTMathAtomType::Close, 0x27E9)},
            {"rgroup", atom(MTMathAtomType::Close, 0x27EF)},

            // Arrows
            {"leftarrow", atom(MTMathAtomType::Relation, 0x2190)},
            {"uparrow", atom(MTMathAtomType::Relation, 0x2191)},
            {"rightarrow", atom(MTMathAtomType::Relation, 0x2192)},
            {"downarrow", atom(MTMathAtomType::Relation, 0x2193)},
            {"leftrightarrow", atom(MTMathAtomType::Relation, 0x2194)},
            {"updownarrow", atom(MTMathAtomType::Relation, 0x2195)},
            {"nwarrow", atom(MTMathAtomType::Relation, 0x2196)},
            {"nearrow", atom(MTMathAtomType::Relation, 0x2197)},
            {"searrow", atom(MTMathAtomType::Relation, 0x2198)},
            {"swarrow", atom(MTMathAtomType::Relation, 0x2199)},
            {"mapsto", atom(MTMathAtomType::Relation, 0x21A6)},
            {"Leftarrow", atom(MTMathAtomType::Relation, 0x21D0)},
            {"Uparrow", atom(MTMathAtomType::Relation, 0x21D1)},
            {"Rightarrow", atom(MTMathAtomType::Relation, 0x21D2)},
            {"Downarrow", atom(MTMathAtomType::Relation, 0x21D3)},
            {"Leftrightarrow", atom(MTMathAtomType::Relation, 0x21D4)},
            {"Updownarrow", atom(MTMathAtomType::Relation, 0x21D5)},
            {"longleftarrow", atom(MTMathAtomType::Relation, 0x27F5)},
            {"longrightarrow", atom(MTMathAtomType::Relation, 0x27F6)},
            {"longleftrightarrow", atom(MTMathAtomType::Relation, 0x27F7)},
            {"Longleftarrow", atom(MTMathAtomType::Relation, 0x27F8)},
            {"Longrightarrow", atom(MTMathAtomType::Relation, 0x27F9)},
            {"Longleftrightarrow", atom(MTMathAtomType::Relation, 0x27FA)},

            // Relations
            {"leq", atom(MTMathAtomType::Relation, 0x2264)},
            {"geq", atom(MTMathAtomType::Relation, 0x2265)},
            {"neq", atom(MTMathAtomType::Relation, 0x2260)},
            {"in", atom(MTMathAtomType::Relation, 0x2208)},
            {"notin", atom(MTMathAtomType::Relation, 0x2209)},
            {"ni", atom(MTMathAtomType::Relation, 0x220B)},
            {"propto", atom(MTMathAtomType::Relation, 0x221D)},
            {"mid", atom(MTMathAtomType::Relation, 0x2223)},
            {"parallel", atom(MTMathAtomType::Relation, 0x2225)},
            {"sim", atom(MTMathAtomType::Relation, 0x223C)},
            {"simeq", atom(MTMathAtomType::Relation, 0x2243)},
            {"cong", atom(MTMathAtomType::Relation, 0x2245)},
            {"approx", atom(MTMathAtomType::Relation, 0x2248)},
            {"asymp", atom(MTMathAtomType::Relation, 0x224D)},
            {"doteq", atom(MTMathAtomType::Relation, 0x2250)},
            {"equiv", atom(MTMathAtomType::Relation, 0x2261)},
            {"gg", atom(MTMathAtomType::Relation, 0x226A)},
            {"ll", atom(MTMathAtomType::Relation, 0x226B)},
            {"prec", atom(MTMathAtomType::Relation, 0x227A)},
            {"succ", atom(MTMathAtomType::Relation, 0x227B)},
            {"subset", atom(MTMathAtomType::Relation, 0x2282)},
            {"supset", atom(MTMathAtomType::Relation, 0x2283)},
            {"subseteq", atom(MTMathAtomType::Relation, 0x2286)},
            {"supseteq", atom(MTMathAtomType::Relation, 0x2287)},
            {"sqsubset", atom(MTMathAtomType::Relation, 0x228F)},
            {"sqsupset", atom(MTMathAtomType::Relation, 0x2290)},
            {"sqsubseteq", atom(MTMathAtomType::Relation, 0x2291)},
            {"sqsupseteq", atom(MTMathAtomType::Relation, 0x2292)},
            {"models", atom(MTMathAtomType::Relation, 0x22A7)},
            {"perp", atom(MTMathAtomType::Relation, 0x27C2)},

            // Binary operators
            {"times", atom(MTMathAtomType::BinaryOperator, 0x00D7)},
            {"div", atom(MTMathAtomType::BinaryOperator, 0x00F7)},
            {"pm", atom(MTMathAtomType::BinaryOperator, 0x00B1)},
            {"dagger", atom(MTMathAtomType::BinaryOperator, 0x2020)},
            {"ddagger", atom(MTMathAtomType::BinaryOperator, 0x2021)},
            {"mp", atom(MTMathAtomType::BinaryOperator, 0x2213)},
            {"setminus", atom(MTMathAtomType::BinaryOperator, 0x2216)},
            {"ast", atom(MTMathAtomType::BinaryOperator, 0x2217)},
            {"circ", atom(MTMathAtomType::BinaryOperator, 0x2218)},
            {"bullet", atom(MTMathAtomType::BinaryOperator, 0x2219)},
            {"wedge", atom(MTMathAtomType::BinaryOperator, 0x2227)},
            {"vee", atom(MTMathAtomType::BinaryOperator, 0x2228)},
            {"cap", atom(MTMathAtomType::BinaryOperator, 0x2229)},
            {"cup", atom(MTMathAtomType::BinaryOperator, 0x222A)},
            {"wr", atom(MTMathAtomType::BinaryOperator, 0x2240)},
            {"uplus", atom(MTMathAtomType::BinaryOperator, 0x228E)},
            {"sqcap", atom(MTMathAtomType::BinaryOperator, 0x2293)},
            {"sqcup", atom(MTMathAtomType::BinaryOperator, 0x2294)},
            {"oplus", atom(MTMathAtomType::BinaryOperator, 0x2295)},
            {"ominus", atom(MTMathAtomType::BinaryOperator, 0x2296)},
            {"otimes", atom(MTMathAtomType::BinaryOperator, 0x2297)},
            {"oslash", atom(MTMathAtomType::BinaryOperator, 0x2298)},
            {"odot", atom(MTMathAtomType::BinaryOperator, 0x2299)},
            {"star", atom(MTMathAtomType::BinaryOperator, 0x22C6)},
            {"cdot", atom(MTMathAtomType::BinaryOperator, 0x22C5)},
            {"amalg", atom(MTMathAtomType::BinaryOperator, 0x2A3F)},

            // No-limit operators
            {"log", op("log", false)},
            {"lg", op("lg", false)},
            {"ln", op("ln", false)},
            {"sin", op("sin", false)},
            {"arcsin", op("arcsin", false)},
            {"sinh", op("sinh", false)},
            {"cos", op("cos", false)},
            {"arccos", op("arccos", false)},
            {"cosh", op("cosh", false)},
            {"tan", op("tan", false)},
            {"arctan", op("arctan", false)},
            {"tanh", op("tanh", false)},
            {"cot", op("cot", false)},
            {"coth", op("coth", false)},
            {"sec", op("sec", false)},
            {"csc", op("csc", false)},
            {"arg", op("arg", false)},
            {"ker", op("ker", false)},
            {"dim", op("dim", false)},
            {"hom", op("hom", false)},
            {"exp", op("exp", false)},
            {"deg", op("deg", false)},

            // Limit operators
            {"lim", op("lim", true)},
            {"limsup", op("lim sup", true)},
            {"liminf", op("lim inf", true)},
            {"max", op("max", true)},
            {"min", op("min", true)},
            {"sup", op("sup", true)},
            {"inf", op("inf", true)},
            {"det", op("det", true)},
            {"Pr", op("Pr", true)},
            {"gcd", op("gcd", true)},

            // Large symbol operators
            {"prod", opCp(0x220F, true)},
            {"coprod", opCp(0x2210, true)},
            {"sum", opCp(0x2211, true)},
            {"int", opCp(0x222B, false)},
            {"oint", opCp(0x222E, false)},
            {"bigwedge", opCp(0x22C0, true)},
            {"bigvee", opCp(0x22C1, true)},
            {"bigcap", opCp(0x22C2, true)},
            {"bigcup", opCp(0x22C3, true)},
            {"bigodot", opCp(0x2A00, true)},
            {"bigoplus", opCp(0x2A01, true)},
            {"bigotimes", opCp(0x2A02, true)},
            {"biguplus", opCp(0x2A04, true)},
            {"bigsqcup", opCp(0x2A06, true)},

            // Escaped LaTeX characters
            {"{", atomStr(MTMathAtomType::Open, "{")},
            {"}", atomStr(MTMathAtomType::Close, "}")},
            {"$", atomStr(MTMathAtomType::Ordinary, "$")},
            {"&", atomStr(MTMathAtomType::Ordinary, "&")},
            {"#", atomStr(MTMathAtomType::Ordinary, "#")},
            {"%", atomStr(MTMathAtomType::Ordinary, "%")},
            {"_", atomStr(MTMathAtomType::Ordinary, "_")},
            {" ", atomStr(MTMathAtomType::Ordinary, " ")},
            {"backslash", atomStr(MTMathAtomType::Ordinary, "\\")},

            // Punctuation
            {"colon", atomStr(MTMathAtomType::Punctuation, ":")},
            {"cdotp", atom(MTMathAtomType::Punctuation, 0x00B7)},

            // Other symbols
            {"degree", atom(MTMathAtomType::Ordinary, 0x00B0)},
            {"neg", atom(MTMathAtomType::Ordinary, 0x00AC)},
            {"angstrom", atom(MTMathAtomType::Ordinary, 0x00C5)},
            {"|", atom(MTMathAtomType::Ordinary, 0x2016)},
            {"vert", atomStr(MTMathAtomType::Ordinary, "|")},
            {"ldots", atom(MTMathAtomType::Ordinary, 0x2026)},
            {"prime", atom(MTMathAtomType::Ordinary, 0x2032)},
            {"hbar", atom(MTMathAtomType::Ordinary, 0x210F)},
            {"Im", atom(MTMathAtomType::Ordinary, 0x2111)},
            {"ell", atom(MTMathAtomType::Ordinary, 0x2113)},
            {"wp", atom(MTMathAtomType::Ordinary, 0x2118)},
            {"Re", atom(MTMathAtomType::Ordinary, 0x211C)},
            {"mho", atom(MTMathAtomType::Ordinary, 0x2127)},
            {"aleph", atom(MTMathAtomType::Ordinary, 0x2135)},
            {"forall", atom(MTMathAtomType::Ordinary, 0x2200)},
            {"exists", atom(MTMathAtomType::Ordinary, 0x2203)},
            {"emptyset", atom(MTMathAtomType::Ordinary, 0x2205)},
            {"nabla", atom(MTMathAtomType::Ordinary, 0x2207)},
            {"infty", atom(MTMathAtomType::Ordinary, 0x221E)},
            {"angle", atom(MTMathAtomType::Ordinary, 0x2220)},
            {"top", atom(MTMathAtomType::Ordinary, 0x22A4)},
            {"bot", atom(MTMathAtomType::Ordinary, 0x22A5)},
            {"vdots", atom(MTMathAtomType::Ordinary, 0x22EE)},
            {"cdots", atom(MTMathAtomType::Ordinary, 0x22EF)},
            {"ddots", atom(MTMathAtomType::Ordinary, 0x22F1)},
            {"triangle", atom(MTMathAtomType::Ordinary, 0x25B3)},
            {"diamond", atom(MTMathAtomType::Ordinary, 0x2662)},
            {"imath", atom(MTMathAtomType::Ordinary, 0x1D6A4)},
            {"jmath", atom(MTMathAtomType::Ordinary, 0x1D6A5)},
            {"partial", atom(MTMathAtomType::Ordinary, 0x1D715)},

            // Spacing
            {",", std::make_shared<MTMathSpace>(3.0f)},
            {">", std::make_shared<MTMathSpace>(4.0f)},
            {";", std::make_shared<MTMathSpace>(5.0f)},
            {"!", std::make_shared<MTMathSpace>(-3.0f)},
            {"quad", std::make_shared<MTMathSpace>(18.0f)},
            {"qquad", std::make_shared<MTMathSpace>(36.0f)},

            // Style
            {"displaystyle", std::make_shared<MTMathStyle>(MTLineStyle::Display)},
            {"textstyle", std::make_shared<MTMathStyle>(MTLineStyle::Text)},
            {"scriptstyle", std::make_shared<MTMathStyle>(MTLineStyle::Script)},
            {"scriptscriptstyle", std::make_shared<MTMathStyle>(MTLineStyle::ScriptScript)},
        };

        aliases = {
            {"lnot", "neg"},
            {"land", "wedge"},
            {"lor", "vee"},
            {"ne", "neq"},
            {"le", "leq"},
            {"ge", "geq"},
            {"lbrace", "{"},
            {"rbrace", "}"},
            {"Vert", "|"},
            {"gets", "leftarrow"},
            {"to", "rightarrow"},
            {"iff", "Longleftrightarrow"},
            {"AA", "angstrom"},
        };

        accents = {
            {"grave", cpToUtf8(0x0300)},
            {"acute", cpToUtf8(0x0301)},
            {"hat", cpToUtf8(0x0302)},
            {"tilde", cpToUtf8(0x0303)},
            {"bar", cpToUtf8(0x0304)},
            {"breve", cpToUtf8(0x0306)},
            {"dot", cpToUtf8(0x0307)},
            {"ddot", cpToUtf8(0x0308)},
            {"check", cpToUtf8(0x030C)},
            {"vec", cpToUtf8(0x20D7)},
            {"widehat", cpToUtf8(0x0302)},
            {"widetilde", cpToUtf8(0x0303)},
        };

        delimiters = {
            {".", ""},
            {"(", "("},
            {")", ")"},
            {"[", "["},
            {"]", "]"},
            {"<", cpToUtf8(0x2329)},
            {">", cpToUtf8(0x232A)},
            {"/", "/"},
            {"\\", "\\"},
            {"|", "|"},
            {"lgroup", cpToUtf8(0x27EE)},
            {"rgroup", cpToUtf8(0x27EF)},
            {"||", cpToUtf8(0x2016)},
            {"Vert", cpToUtf8(0x2016)},
            {"vert", "|"},
            {"uparrow", cpToUtf8(0x2191)},
            {"downarrow", cpToUtf8(0x2193)},
            {"updownarrow", cpToUtf8(0x2195)},
            {"Uparrow", cpToUtf8(0x21D1)},
            {"Downarrow", cpToUtf8(0x21D3)},
            {"Updownarrow", cpToUtf8(0x21D5)},
            {"backslash", "\\"},
            {"rangle", cpToUtf8(0x232A)},
            {"langle", cpToUtf8(0x2329)},
            {"rbrace", "}"},
            {"}", "}"},
            {"{", "{"},
            {"lbrace", "{"},
            {"lceil", cpToUtf8(0x2308)},
            {"rceil", cpToUtf8(0x2309)},
            {"lfloor", cpToUtf8(0x230A)},
            {"rfloor", cpToUtf8(0x230B)},
        };

        fontStyles = {
            {"mathnormal", MTFontStyle::Default},
            {"mathrm", MTFontStyle::Roman},
            {"textrm", MTFontStyle::Roman},
            {"rm", MTFontStyle::Roman},
            {"mathbf", MTFontStyle::Bold},
            {"bf", MTFontStyle::Bold},
            {"textbf", MTFontStyle::Bold},
            {"mathcal", MTFontStyle::Caligraphic},
            {"cal", MTFontStyle::Caligraphic},
            {"mathtt", MTFontStyle::Typewriter},
            {"texttt", MTFontStyle::Typewriter},
            {"mathit", MTFontStyle::Italic},
            {"textit", MTFontStyle::Italic},
            {"mit", MTFontStyle::Italic},
            {"mathsf", MTFontStyle::SansSerif},
            {"textsf", MTFontStyle::SansSerif},
            {"mathfrak", MTFontStyle::Fraktur},
            {"frak", MTFontStyle::Fraktur},
            {"mathbb", MTFontStyle::Blackboard},
            {"mathbfit", MTFontStyle::BoldItalic},
            {"bm", MTFontStyle::BoldItalic},
            {"text", MTFontStyle::Roman},
        };
    }

    MTMathAtomPtr atomForSymbol(const std::string &name) const {
        std::string key = name;
        auto aliasIt = aliases.find(name);
        if (aliasIt != aliases.end()) {
            key = aliasIt->second;
        }
        auto it = symbols.find(key);
        if (it != symbols.end()) {
            return it->second->copyDeep();
        }
        return nullptr;
    }

    std::shared_ptr<MTAccent> accentWithName(const std::string &name) const {
        auto it = accents.find(name);
        if (it != accents.end()) {
            return std::make_shared<MTAccent>(it->second);
        }
        return nullptr;
    }

    MTMathAtomPtr boundaryAtomForDelimiterName(const std::string &name) const {
        auto it = delimiters.find(name);
        if (it == delimiters.end()) return nullptr;
        return std::make_shared<MTMathAtom>(MTMathAtomType::Boundary, it->second);
    }

    static MTMathAtomPtr atomForCharacter(char32_t ch) {
        if (ch < 0x21 || ch > 0x7E) return nullptr;
        if (ch == U'$' || ch == U'%' || ch == U'#' || ch == U'&' || ch == U'~' || ch == U'\'') {
            return nullptr;
        }
        if (ch == U'^' || ch == U'_' || ch == U'{' || ch == U'}' || ch == U'\\') {
            return nullptr;
        }
        std::string s(1, static_cast<char>(ch));
        if (ch == U'(' || ch == U'[') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Open, s);
        }
        if (ch == U')' || ch == U']' || ch == U'!' || ch == U'?') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Close, s);
        }
        if (ch == U',' || ch == U';') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Punctuation, s);
        }
        if (ch == U'=' || ch == U'>' || ch == U'<') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Relation, s);
        }
        if (ch == U':') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Relation, cpToUtf8(0x2236));
        }
        if (ch == U'-') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::BinaryOperator, cpToUtf8(0x2212));
        }
        if (ch == U'+' || ch == U'*') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::BinaryOperator, s);
        }
        if (ch == U'.' || (ch >= U'0' && ch <= U'9')) {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Number, s);
        }
        if ((ch >= U'a' && ch <= U'z') || (ch >= U'A' && ch <= U'Z')) {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Variable, s);
        }
        if (ch == U'"' || ch == U'/' || ch == U'@' || ch == U'`' || ch == U'|') {
            return std::make_shared<MTMathAtom>(MTMathAtomType::Ordinary, s);
        }
        throw MathEngineException("Unhandled ASCII character");
    }
};

const AtomCatalog &catalog() {
    static const AtomCatalog kCatalog;
    return kCatalog;
}

std::optional<uint32_t> parseColorString(const std::string &s) {
    if (s.empty()) return std::nullopt;
    if (s[0] == '#') {
        auto hexVal = [](char c) -> int {
            if (c >= '0' && c <= '9') return c - '0';
            if (c >= 'a' && c <= 'f') return 10 + (c - 'a');
            if (c >= 'A' && c <= 'F') return 10 + (c - 'A');
            return -1;
        };
        if (s.size() == 4) {
            int r = hexVal(s[1]), g = hexVal(s[2]), b = hexVal(s[3]);
            if (r < 0 || g < 0 || b < 0) return std::nullopt;
            return 0xFF000000u | (static_cast<uint32_t>(r * 17) << 16) |
                   (static_cast<uint32_t>(g * 17) << 8) | static_cast<uint32_t>(b * 17);
        }
        if (s.size() == 7 || s.size() == 9) {
            uint32_t v = 0;
            for (size_t i = 1; i < s.size(); ++i) {
                int h = hexVal(s[i]);
                if (h < 0) return std::nullopt;
                v = (v << 4) | static_cast<uint32_t>(h);
            }
            return (s.size() == 7) ? (0xFF000000u | v) : v;
        }
        return std::nullopt;
    }
    std::string low;
    low.reserve(s.size());
    for (char c : s) low.push_back(static_cast<char>(std::tolower(static_cast<unsigned char>(c))));
    static const std::unordered_map<std::string, uint32_t> kNamedColors = {
        {"black", 0xFF000000u},
        {"blue", 0xFF0000FFu},
        {"brown", 0xFF996633u},
        {"cyan", 0xFF00FFFFu},
        {"darkgray", 0xFF555555u},
        {"darkgrey", 0xFF555555u},
        {"gray", 0xFF808080u},
        {"grey", 0xFF808080u},
        {"green", 0xFF008000u},
        {"lightgray", 0xFFAAAAAAu},
        {"lightgrey", 0xFFAAAAAAu},
        {"magenta", 0xFFFF00FFu},
        {"orange", 0xFFFF8000u},
        {"purple", 0xFF800080u},
        {"red", 0xFFFF0000u},
        {"white", 0xFFFFFFFFu},
        {"yellow", 0xFFFFFF00u},
    };
    auto it = kNamedColors.find(low);
    if (it != kNamedColors.end()) return it->second;
    return std::nullopt;
}

MTMathAtomPtr tableWithEnvironment(const std::optional<std::string> &env,
                                   std::vector<std::vector<MTMathListPtr>> &cells,
                                   const std::vector<MTColumnAlignment> &explicitAlignments,
                                   std::string &errorOut) {
    auto table = std::make_shared<MTMathTable>(env.value_or(""));
    table->cells = cells;

    static const std::unordered_map<std::string, std::pair<std::string, std::string>> kMatrixEnvs = {
        {"matrix", {"", ""}},
        {"pmatrix", {"(", ")"}},
        {"bmatrix", {"[", "]"}},
        {"Bmatrix", {"{", "}"}},
        {"vmatrix", {"vert", "vert"}},
        {"Vmatrix", {"Vert", "Vert"}},
    };

    if (env.has_value() && kMatrixEnvs.find(*env) != kMatrixEnvs.end()) {
        table->environment = "matrix";
        table->interRowAdditionalSpacing = 0.0f;
        table->interColumnSpacing = 18.0f;
        auto style = std::make_shared<MTMathStyle>(MTLineStyle::Text);
        for (auto &row : table->cells) {
            for (auto &cell : row) {
                cell->insertAtom(style->copyDeep(), 0);
            }
        }
        const auto &delims = kMatrixEnvs.at(*env);
        if (!delims.first.empty() || !delims.second.empty()) {
            auto inner = std::make_shared<MTInner>();
            inner->leftBoundary = catalog().boundaryAtomForDelimiterName(delims.first);
            inner->rightBoundary = catalog().boundaryAtomForDelimiterName(delims.second);
            inner->innerList = std::make_shared<MTMathList>();
            inner->innerList->addAtom(table);
            return inner;
        }
        return table;
    }

    if (env.has_value() && *env == "array") {
        table->interRowAdditionalSpacing = 0.0f;
        table->interColumnSpacing = 18.0f;
        for (size_t i = 0; i < explicitAlignments.size(); ++i) {
            table->setAlignment(explicitAlignments[i], i);
        }
        auto style = std::make_shared<MTMathStyle>(MTLineStyle::Text);
        for (auto &row : table->cells) {
            for (auto &cell : row) {
                cell->insertAtom(style->copyDeep(), 0);
            }
        }
        return table;
    }

    if (!env.has_value()) {
        table->interRowAdditionalSpacing = 1.0f;
        table->interColumnSpacing = 0.0f;
        size_t cols = table->numColumns();
        for (size_t i = 0; i < cols; ++i) {
            table->setAlignment(MTColumnAlignment::Left, i);
        }
        return table;
    }

    if (*env == "eqalign" || *env == "split" || *env == "aligned") {
        if (table->numColumns() != 2) {
            errorOut = *env + " environment can only have 2 columns";
            return nullptr;
        }
        for (auto &row : table->cells) {
            if (row.size() > 1) {
                row[1]->insertAtom(std::make_shared<MTMathAtom>(MTMathAtomType::Ordinary, ""), 0);
            }
        }
        table->interRowAdditionalSpacing = 1.0f;
        table->interColumnSpacing = 0.0f;
        table->setAlignment(MTColumnAlignment::Right, 0);
        table->setAlignment(MTColumnAlignment::Left, 1);
        return table;
    }

    if (*env == "displaylines" || *env == "gather") {
        if (table->numColumns() != 1) {
            errorOut = *env + " environment can only have 1 column";
            return nullptr;
        }
        table->interRowAdditionalSpacing = 1.0f;
        table->interColumnSpacing = 0.0f;
        table->setAlignment(MTColumnAlignment::Center, 0);
        return table;
    }

    if (*env == "eqnarray") {
        if (table->numColumns() != 3) {
            errorOut = "eqnarray environment can only have 3 columns";
            return nullptr;
        }
        table->interRowAdditionalSpacing = 1.0f;
        table->interColumnSpacing = 18.0f;
        table->setAlignment(MTColumnAlignment::Right, 0);
        table->setAlignment(MTColumnAlignment::Center, 1);
        table->setAlignment(MTColumnAlignment::Left, 2);
        return table;
    }

    if (*env == "cases") {
        if (table->numColumns() != 2) {
            errorOut = "cases environment can only have 2 columns";
            return nullptr;
        }
        table->interRowAdditionalSpacing = 0.0f;
        table->interColumnSpacing = 18.0f;
        table->setAlignment(MTColumnAlignment::Left, 0);
        table->setAlignment(MTColumnAlignment::Left, 1);
        auto style = std::make_shared<MTMathStyle>(MTLineStyle::Text);
        for (auto &row : table->cells) {
            for (auto &cell : row) {
                cell->insertAtom(style->copyDeep(), 0);
            }
        }
        auto inner = std::make_shared<MTInner>();
        inner->leftBoundary = catalog().boundaryAtomForDelimiterName("{");
        inner->rightBoundary = catalog().boundaryAtomForDelimiterName(".");
        inner->innerList = std::make_shared<MTMathList>();
        auto space = catalog().atomForSymbol(",");
        if (space) inner->innerList->addAtom(space);
        inner->innerList->addAtom(table);
        return inner;
    }

    errorOut = "Unknown environment: " + *env;
    return nullptr;
}

struct MTEnvProperties {
    std::optional<std::string> envName;
    bool ended = false;
    size_t numRows = 0;
};

class MTMathListBuilder {
public:
    explicit MTMathListBuilder(const std::string &str) : chars_(utf8ToU32(str)) {}

    bool hasError() const { return hasError_; }
    const std::string &errorMessage() const { return errorMsg_; }

    MTMathListPtr build() {
        MTMathListPtr list = buildInternal(false, 0);
        if (hasCharacters() && !hasError_) {
            setError("Mismatched braces");
            return nullptr;
        }
        if (hasError_) return nullptr;
        return list;
    }

private:
    std::u32string chars_;
    size_t pos_ = 0;
    std::shared_ptr<MTInner> currentInnerAtom_;
    MTEnvProperties *currentEnv_ = nullptr;
    MTFontStyle currentFontStyle_ = MTFontStyle::Default;
    bool spacesAllowed_ = false;
    bool hasError_ = false;
    std::string errorMsg_;

    bool hasCharacters() const { return pos_ < chars_.size(); }

    char32_t getNextCharacter() {
        if (pos_ >= chars_.size()) {
            throw MathEngineException("Unexpected end of LaTeX input");
        }
        return chars_[pos_++];
    }

    void unlookCharacter() {
        if (pos_ == 0) {
            throw MathEngineException("Cannot unlook past start");
        }
        --pos_;
    }

    void setError(const std::string &msg) {
        if (!hasError_) {
            hasError_ = true;
            errorMsg_ = msg;
        }
    }

    static bool nonSpaceChar(char32_t ch) {
        return ch < 0x21 || ch > 0x7E;
    }

    void skipSpaces() {
        while (hasCharacters()) {
            char32_t ch = getNextCharacter();
            if (nonSpaceChar(ch)) {
                continue;
            }
            unlookCharacter();
            return;
        }
    }

    bool expectCharacter(char32_t expected) {
        skipSpaces();
        if (hasCharacters()) {
            char32_t c = getNextCharacter();
            if (c == expected) return true;
            unlookCharacter();
        }
        return false;
    }

    std::string readString() {
        std::string out;
        while (hasCharacters()) {
            char32_t ch = getNextCharacter();
            if ((ch >= U'a' && ch <= U'z') || (ch >= U'A' && ch <= U'Z')) {
                out.push_back(static_cast<char>(ch));
            } else {
                unlookCharacter();
                break;
            }
        }
        return out;
    }

    std::string readCommand() {
        static constexpr char32_t kSingleChars[] = {
            U'{', U'}', U'$', U'#', U'%', U'_', U'|', U' ', U',', U'>', U';', U'!', U'\\'
        };
        if (hasCharacters()) {
            char32_t ch = getNextCharacter();
            for (char32_t sc : kSingleChars) {
                if (ch == sc) {
                    return std::string(1, static_cast<char>(ch));
                }
            }
            unlookCharacter();
        }
        return readString();
    }

    std::optional<std::string> readDelimiter() {
        skipSpaces();
        while (hasCharacters()) {
            char32_t ch = getNextCharacter();
            if (ch == U'\\') {
                std::string cmd = readCommand();
                if (cmd == "|") return std::string("||");
                return cmd;
            }
            return cpToUtf8(ch);
        }
        return std::nullopt;
    }

    MTMathAtomPtr getBoundaryAtom(const std::string &delimType) {
        auto delim = readDelimiter();
        if (!delim.has_value()) {
            setError("Missing delimiter for \\" + delimType);
            return nullptr;
        }
        auto b = catalog().boundaryAtomForDelimiterName(*delim);
        if (!b) {
            setError("Invalid delimiter for \\" + delimType + ": " + *delim);
            return nullptr;
        }
        return b;
    }

    std::optional<std::string> readEnvironment() {
        if (!expectCharacter(U'{')) {
            setError("Missing { for environment");
            return std::nullopt;
        }
        skipSpaces();
        std::string env = readString();
        skipSpaces();
        if (!expectCharacter(U'}')) {
            setError("Missing } for environment");
            return std::nullopt;
        }
        return env;
    }

    bool readArrayAlignments(std::vector<MTColumnAlignment> &alignments) {
        if (!expectCharacter(U'{')) {
            setError("Missing { for array column specification");
            return false;
        }
        while (hasCharacters()) {
            char32_t ch = getNextCharacter();
            if (ch == U'}') return true;
            if (nonSpaceChar(ch) || ch == U'|') continue;
            if (ch == U'l') {
                alignments.push_back(MTColumnAlignment::Left);
            } else if (ch == U'c') {
                alignments.push_back(MTColumnAlignment::Center);
            } else if (ch == U'r') {
                alignments.push_back(MTColumnAlignment::Right);
            } else {
                setError("Invalid array column alignment");
                return false;
            }
        }
        setError("Missing } for array column specification");
        return false;
    }

    std::optional<uint32_t> readColor() {
        if (!expectCharacter(U'{')) {
            setError("Missing { for color");
            return std::nullopt;
        }
        skipSpaces();
        std::string raw;
        while (hasCharacters()) {
            char32_t ch = getNextCharacter();
            if (ch == U'#' || (ch >= U'0' && ch <= U'9') ||
                (ch >= U'a' && ch <= U'z') || (ch >= U'A' && ch <= U'Z')) {
                raw.push_back(static_cast<char>(ch));
            } else {
                unlookCharacter();
                break;
            }
        }
        skipSpaces();
        if (!expectCharacter(U'}')) {
            setError("Missing } for color");
            return std::nullopt;
        }
        auto parsed = parseColorString(raw);
        if (!parsed.has_value()) {
            setError("Invalid color: " + raw);
            return std::nullopt;
        }
        return parsed;
    }

    bool applyModifier(const std::string &modifier, const MTMathAtomPtr &atom) {
        if (modifier == "limits") {
            if (!atom || atom->type != MTMathAtomType::LargeOperator) {
                setError("\\limits can only be applied to an operator");
            } else {
                std::static_pointer_cast<MTLargeOperator>(atom)->hasLimits = true;
            }
            return true;
        }
        if (modifier == "nolimits") {
            if (!atom || atom->type != MTMathAtomType::LargeOperator) {
                setError("\\nolimits can only be applied to an operator");
            } else {
                std::static_pointer_cast<MTLargeOperator>(atom)->hasLimits = false;
            }
            return true;
        }
        return false;
    }

    MTMathAtomPtr buildTable(const std::optional<std::string> &env,
                             const MTMathListPtr &firstList,
                             bool isRow,
                             const std::vector<MTColumnAlignment> &explicitAligns = {}) {
        MTEnvProperties *oldEnv = currentEnv_;
        MTEnvProperties newEnv;
        newEnv.envName = env;
        currentEnv_ = &newEnv;

        size_t currentRow = 0;
        std::vector<std::vector<MTMathListPtr>> rows(1);
        if (firstList) {
            rows[currentRow].push_back(firstList);
            if (isRow) {
                newEnv.numRows++;
                currentRow++;
                rows.emplace_back();
            }
        }

        while (!newEnv.ended && hasCharacters()) {
            MTMathListPtr list = buildInternal(false, 0);
            if (!list) {
                currentEnv_ = oldEnv;
                return nullptr;
            }
            rows[currentRow].push_back(list);
            if (newEnv.numRows > currentRow) {
                currentRow = newEnv.numRows;
                rows.emplace_back();
            }
        }

        if (!newEnv.ended && newEnv.envName.has_value()) {
            setError("Missing \\end");
            currentEnv_ = oldEnv;
            return nullptr;
        }

        std::string tableErr;
        MTMathAtomPtr table = tableWithEnvironment(newEnv.envName, rows, explicitAligns, tableErr);
        currentEnv_ = oldEnv;
        if (!table) {
            setError(tableErr);
            return nullptr;
        }
        return table;
    }

    MTMathAtomPtr atomForCommand(const std::string &command) {
        if (auto sym = catalog().atomForSymbol(command)) {
            return sym;
        }
        if (auto accent = catalog().accentWithName(command)) {
            accent->innerList = buildInternal(true, 0);
            if (hasError_) return nullptr;
            return accent;
        }
        if (command == "frac") {
            auto frac = std::make_shared<MTFraction>(true);
            frac->numerator = buildInternal(true, 0);
            frac->denominator = buildInternal(true, 0);
            return hasError_ ? nullptr : frac;
        }
        if (command == "binom") {
            auto frac = std::make_shared<MTFraction>(false);
            frac->numerator = buildInternal(true, 0);
            frac->denominator = buildInternal(true, 0);
            frac->leftDelimiter = "(";
            frac->rightDelimiter = ")";
            frac->hasDelimiters = true;
            return hasError_ ? nullptr : frac;
        }
        if (command == "sqrt") {
            auto rad = std::make_shared<MTRadical>();
            skipSpaces();
            if (hasCharacters()) {
                char32_t ch = getNextCharacter();
                if (ch == U'[') {
                    rad->degree = buildInternal(false, U']');
                    rad->radicand = buildInternal(true, 0);
                } else {
                    unlookCharacter();
                    rad->radicand = buildInternal(true, 0);
                }
            } else {
                rad->radicand = std::make_shared<MTMathList>();
            }
            return hasError_ ? nullptr : rad;
        }
        if (command == "left") {
            auto oldInner = currentInnerAtom_;
            auto newInner = std::make_shared<MTInner>();
            currentInnerAtom_ = newInner;
            newInner->leftBoundary = getBoundaryAtom("left");
            if (!newInner->leftBoundary) {
                currentInnerAtom_ = oldInner;
                return nullptr;
            }
            newInner->innerList = buildInternal(false, 0);
            if (!newInner->rightBoundary) {
                setError("Missing \\right");
                currentInnerAtom_ = oldInner;
                return nullptr;
            }
            currentInnerAtom_ = oldInner;
            return hasError_ ? nullptr : newInner;
        }
        if (command == "overline") {
            auto over = std::make_shared<MTOverLine>();
            over->innerList = buildInternal(true, 0);
            return hasError_ ? nullptr : over;
        }
        if (command == "underline") {
            auto under = std::make_shared<MTUnderLine>();
            under->innerList = buildInternal(true, 0);
            return hasError_ ? nullptr : under;
        }
        if (command == "begin") {
            auto env = readEnvironment();
            if (!env.has_value()) return nullptr;
            std::vector<MTColumnAlignment> aligns;
            if (*env == "array") {
                if (!readArrayAlignments(aligns)) return nullptr;
            }
            return buildTable(env, nullptr, false, aligns);
        }
        if (command == "color") {
            auto col = readColor();
            if (!col.has_value()) return nullptr;
            auto mc = std::make_shared<MTMathColor>();
            mc->colorArgb = *col;
            mc->innerList = buildInternal(true, 0);
            return hasError_ ? nullptr : mc;
        }
        if (command == "textcolor") {
            auto col = readColor();
            if (!col.has_value()) return nullptr;
            auto mc = std::make_shared<MTMathTextColor>();
            mc->colorArgb = *col;
            mc->innerList = buildInternal(true, 0);
            return hasError_ ? nullptr : mc;
        }

        setError("Invalid command: \\" + command);
        return nullptr;
    }

    MTMathListPtr stopCommand(const std::string &command, const MTMathListPtr &list, char32_t stopChar) {
        if (command == "right") {
            if (!currentInnerAtom_) {
                setError("Missing \\left");
                return nullptr;
            }
            currentInnerAtom_->rightBoundary = getBoundaryAtom("right");
            if (!currentInnerAtom_->rightBoundary) return nullptr;
            return list;
        }
        if (command == "over" || command == "atop" || command == "choose" ||
            command == "brack" || command == "brace") {
            auto frac = std::make_shared<MTFraction>(command == "over");
            if (command == "choose") {
                frac->leftDelimiter = "(";
                frac->rightDelimiter = ")";
                frac->hasDelimiters = true;
            } else if (command == "brack") {
                frac->leftDelimiter = "[";
                frac->rightDelimiter = "]";
                frac->hasDelimiters = true;
            } else if (command == "brace") {
                frac->leftDelimiter = "{";
                frac->rightDelimiter = "}";
                frac->hasDelimiters = true;
            }
            frac->numerator = list;
            frac->denominator = buildInternal(false, stopChar);
            if (hasError_) return nullptr;
            auto out = std::make_shared<MTMathList>();
            out->addAtom(frac);
            return out;
        }
        if (command == "\\" || command == "cr") {
            if (currentEnv_) {
                currentEnv_->numRows++;
                return list;
            }
            auto table = buildTable(std::nullopt, list, true);
            if (!table) return nullptr;
            auto out = std::make_shared<MTMathList>();
            out->addAtom(table);
            return out;
        }
        if (command == "end") {
            if (!currentEnv_) {
                setError("Missing \\begin");
                return nullptr;
            }
            auto env = readEnvironment();
            if (!env.has_value()) return nullptr;
            if (!currentEnv_->envName.has_value() || *env != *currentEnv_->envName) {
                setError("Environment mismatch at \\end{" + *env + "}");
                return nullptr;
            }
            currentEnv_->ended = true;
            return list;
        }
        return nullptr;
    }

    MTMathListPtr buildInternal(bool oneCharOnly, char32_t stopChar) {
        auto list = std::make_shared<MTMathList>();
        MTMathAtomPtr prevAtom;

        while (hasCharacters()) {
            if (hasError_) return nullptr;
            char32_t ch = getNextCharacter();
            if (oneCharOnly) {
                if (ch == U'^' || ch == U'}' || ch == U'_' || ch == U'&') {
                    unlookCharacter();
                    return list;
                }
            }
            if (stopChar != 0 && ch == stopChar) {
                return list;
            }

            MTMathAtomPtr atom;
            if (ch == U'^') {
                if (!prevAtom || prevAtom->superScript || !prevAtom->scriptsAllowed()) {
                    prevAtom = std::make_shared<MTMathAtom>(MTMathAtomType::Ordinary, "");
                    list->addAtom(prevAtom);
                }
                prevAtom->superScript = buildInternal(true, 0);
                continue;
            } else if (ch == U'_') {
                if (!prevAtom || prevAtom->subScript || !prevAtom->scriptsAllowed()) {
                    prevAtom = std::make_shared<MTMathAtom>(MTMathAtomType::Ordinary, "");
                    list->addAtom(prevAtom);
                }
                prevAtom->subScript = buildInternal(true, 0);
                continue;
            } else if (ch == U'{') {
                MTMathListPtr sublist = buildInternal(false, U'}');
                if (sublist) {
                    if (!sublist->atoms.empty()) prevAtom = sublist->atoms.back();
                    list->append(*sublist);
                }
                if (oneCharOnly) return list;
                continue;
            } else if (ch == U'}') {
                setError("Mismatched braces");
                return nullptr;
            } else if (ch == U'\\') {
                std::string command = readCommand();
                MTMathListPtr done = stopCommand(command, list, stopChar);
                if (done) return done;
                if (hasError_) return nullptr;
                if (applyModifier(command, prevAtom)) {
                    if (hasError_) return nullptr;
                    continue;
                }
                auto fsIt = catalog().fontStyles.find(command);
                if (fsIt != catalog().fontStyles.end()) {
                    bool oldSpaces = spacesAllowed_;
                    spacesAllowed_ = (command == "text");
                    MTFontStyle oldStyle = currentFontStyle_;
                    currentFontStyle_ = fsIt->second;
                    MTMathListPtr sublist = buildInternal(true, 0);
                    currentFontStyle_ = oldStyle;
                    spacesAllowed_ = oldSpaces;
                    if (sublist) {
                        if (!sublist->atoms.empty()) prevAtom = sublist->atoms.back();
                        list->append(*sublist);
                    }
                    if (oneCharOnly) return list;
                    continue;
                }
                atom = atomForCommand(command);
                if (!atom) {
                    setError("Internal parse error");
                    return nullptr;
                }
            } else if (ch == U'&') {
                if (currentEnv_) {
                    return list;
                }
                auto table = buildTable(std::nullopt, list, false);
                if (!table) return nullptr;
                auto out = std::make_shared<MTMathList>();
                out->addAtom(table);
                return out;
            } else {
                if (spacesAllowed_ && ch == U' ') {
                    atom = catalog().atomForSymbol(" ");
                } else {
                    atom = AtomCatalog::atomForCharacter(ch);
                    if (!atom) continue;
                }
            }

            atom->fontStyle = currentFontStyle_;
            list->addAtom(atom);
            prevAtom = atom;
            if (oneCharOnly) return list;
        }

        if (stopChar != 0) {
            if (stopChar == U'}') {
                setError("Missing closing brace");
            } else {
                setError(std::string("Expected character not found: ") + cpToUtf8(stopChar));
            }
            return nullptr;
        }
        return list;
    }
};

// ============================================================================
// MTSpacing (1:1 port of MTSpacing.kt)
// ============================================================================

enum class MTSpaceType {
    Invalid,
    None,
    Thin,
    NSThin,
    NSMedium,
    NSThick
};

const MTSpaceType kInterElementSpaceArray[9][8] = {
    // ordinary            operator              binary                relation              open                  close                 punct                 fraction
    {MTSpaceType::None,     MTSpaceType::Thin,     MTSpaceType::NSMedium, MTSpaceType::NSThick, MTSpaceType::None,     MTSpaceType::None,    MTSpaceType::None,    MTSpaceType::NSThin},   // ordinary
    {MTSpaceType::Thin,     MTSpaceType::Thin,     MTSpaceType::Invalid,  MTSpaceType::NSThick, MTSpaceType::None,     MTSpaceType::None,    MTSpaceType::None,    MTSpaceType::NSThin},   // operator
    {MTSpaceType::NSMedium, MTSpaceType::NSMedium, MTSpaceType::Invalid,  MTSpaceType::Invalid, MTSpaceType::NSMedium, MTSpaceType::Invalid, MTSpaceType::Invalid, MTSpaceType::NSMedium}, // binary
    {MTSpaceType::NSThick,  MTSpaceType::NSThick,  MTSpaceType::Invalid,  MTSpaceType::None,    MTSpaceType::NSThick,  MTSpaceType::None,    MTSpaceType::None,    MTSpaceType::NSThick},  // relation
    {MTSpaceType::None,     MTSpaceType::None,     MTSpaceType::Invalid,  MTSpaceType::None,    MTSpaceType::None,     MTSpaceType::None,    MTSpaceType::None,    MTSpaceType::None},     // open
    {MTSpaceType::None,     MTSpaceType::Thin,     MTSpaceType::NSMedium, MTSpaceType::NSThick, MTSpaceType::None,     MTSpaceType::None,    MTSpaceType::None,    MTSpaceType::NSThin},   // close
    {MTSpaceType::NSThin,   MTSpaceType::NSThin,   MTSpaceType::Invalid,  MTSpaceType::NSThin,  MTSpaceType::NSThin,   MTSpaceType::NSThin,  MTSpaceType::NSThin,  MTSpaceType::NSThin},   // punct
    {MTSpaceType::NSThin,   MTSpaceType::Thin,     MTSpaceType::NSMedium, MTSpaceType::NSThick, MTSpaceType::NSThin,   MTSpaceType::None,    MTSpaceType::NSThin,  MTSpaceType::NSThin},   // fraction
    {MTSpaceType::NSMedium, MTSpaceType::NSThin,   MTSpaceType::NSMedium, MTSpaceType::NSThick, MTSpaceType::None,     MTSpaceType::None,    MTSpaceType::None,    MTSpaceType::NSThin},   // radical
};

int getInterElementSpaceIndex(MTMathAtomType type, bool row) {
    switch (type) {
        case MTMathAtomType::Color:
        case MTMathAtomType::TextColor:
        case MTMathAtomType::Ordinary:
        case MTMathAtomType::Placeholder:
            return 0;
        case MTMathAtomType::LargeOperator:
            return 1;
        case MTMathAtomType::BinaryOperator:
            return 2;
        case MTMathAtomType::Relation:
            return 3;
        case MTMathAtomType::Open:
            return 4;
        case MTMathAtomType::Close:
            return 5;
        case MTMathAtomType::Punctuation:
            return 6;
        case MTMathAtomType::Fraction:
        case MTMathAtomType::Inner:
            return 7;
        case MTMathAtomType::Radical:
            if (row) return 8;
            return 0;
        default:
            throw MathEngineException("Undefined inter-element spacing type");
    }
}

// ============================================================================
// MTDisplay Hierarchy & Draw Primitives (1:1 port of MTMathListDisplay.kt)
// ============================================================================

struct CGPoint {
    float x = 0.0f;
    float y = 0.0f;
};

struct DrawCmd {
    bool isLine = false;
    // Glyph
    uint32_t gid = 0;
    float fontSize = 0.0f;
    float x = 0.0f; // math X
    float y = 0.0f; // math Y (up from baseline)
    // Horizontal line
    float x1 = 0.0f;
    float thickness = 0.0f;
    uint32_t color = 0xFF000000u;
};

struct MTDisplay {
    float baseAscent = 0.0f;
    float baseDescent = 0.0f;
    float baseWidth = 0.0f;
    float shiftDown = 0.0f;
    NSRange range;
    bool hasScript = false;
    CGPoint position;
    uint32_t textColor = 0xFF000000u;
    bool hasLocalColor = false;
    uint32_t localTextColor = 0;

    explicit MTDisplay(NSRange r = {}) : range(r) {}
    virtual ~MTDisplay() = default;

    virtual float ascent() const { return baseAscent; }
    virtual void setAscent(float v) { baseAscent = v; }
    virtual float descent() const { return baseDescent; }
    virtual void setDescent(float v) { baseDescent = v; }
    virtual float width() const { return baseWidth; }
    virtual void setWidth(float v) { baseWidth = v; }

    void setPosition(CGPoint p) {
        position = p;
        positionChanged();
    }

    void setColor(uint32_t c) {
        textColor = c;
        colorChanged();
    }

    virtual void positionChanged() {}
    virtual void colorChanged() {}
    virtual void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const = 0;
};

using MTDisplayPtr = std::shared_ptr<MTDisplay>;

struct MTCTLineDisplay : public MTDisplay {
    std::string str;
    MTFont font;
    std::vector<MTMathAtomPtr> atoms;
    std::vector<uint32_t> glyphs;
    std::vector<float> advances;

    MTCTLineDisplay(std::string s, NSRange r, const MTFont &f, std::vector<MTMathAtomPtr> a)
        : MTDisplay(r), str(std::move(s)), font(f), atoms(std::move(a)) {
        glyphs = font.getGidListForString(str);
        std::vector<BoundingBox> bboxes;
        font.getBoundingRectsForGlyphs(glyphs, &bboxes);
        font.getAdvancesForGlyphs(glyphs, advances);
        baseWidth = 0.0f;
        for (size_t i = 0; i < glyphs.size(); ++i) {
            float asc = std::max(0.0f, bboxes[i].upperRightY);
            float desc = std::max(0.0f, -bboxes[i].lowerLeftY);
            baseAscent = std::max(baseAscent, asc);
            baseDescent = std::max(baseDescent, desc);
            baseWidth += advances[i];
        }
    }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        float x = ox + position.x;
        float y = oy + position.y;
        for (size_t i = 0; i < glyphs.size(); ++i) {
            if (glyphs[i] != 0) {
                DrawCmd cmd;
                cmd.isLine = false;
                cmd.gid = glyphs[i];
                cmd.fontSize = font.fontSize;
                cmd.x = x;
                cmd.y = y;
                cmd.color = textColor;
                cmds.push_back(cmd);
            }
            x += advances[i];
        }
    }
};

enum class MTLinePosition {
    Regular,
    Subscript,
    Superscript
};

struct MTMathListDisplay : public MTDisplay {
    MTLinePosition type = MTLinePosition::Regular;
    std::vector<MTDisplayPtr> subDisplays;
    int index = kNSNotFound;

    MTMathListDisplay(std::vector<MTDisplayPtr> displays, NSRange r)
        : MTDisplay(r), subDisplays(std::move(displays)) {
        recomputeDimensions();
    }

    void recomputeDimensions() {
        float maxAsc = 0.0f;
        float maxDesc = 0.0f;
        float maxW = 0.0f;
        for (const auto &atom : subDisplays) {
            maxAsc = std::max(maxAsc, std::max(0.0f, atom->position.y + atom->ascent()));
            maxDesc = std::max(maxDesc, std::max(0.0f, -(atom->position.y - atom->descent())));
            maxW = std::max(maxW, atom->width() + atom->position.x);
        }
        baseAscent = maxAsc;
        baseDescent = maxDesc;
        baseWidth = maxW;
    }

    void colorChanged() override {
        for (const auto &d : subDisplays) {
            d->setColor(d->hasLocalColor ? d->localTextColor : textColor);
        }
    }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        float nx = ox + position.x;
        float ny = oy + position.y;
        for (const auto &d : subDisplays) {
            d->collectCommands(nx, ny, cmds);
        }
    }
};

using MTMathListDisplayPtr = std::shared_ptr<MTMathListDisplay>;

struct MTFractionDisplay : public MTDisplay {
    MTMathListDisplayPtr numerator;
    MTMathListDisplayPtr denominator;
    float linePosition = 0.0f;
    float lineThickness = 0.0f;
    float numeratorUp = 0.0f;
    float denominatorDown = 0.0f;

    MTFractionDisplay(MTMathListDisplayPtr num, MTMathListDisplayPtr den, NSRange r)
        : MTDisplay(r), numerator(std::move(num)), denominator(std::move(den)) {}

    float ascent() const override { return numerator->ascent() + numeratorUp; }
    float descent() const override { return denominator->descent() + denominatorDown; }
    float width() const override { return std::max(numerator->width(), denominator->width()); }

    void setNumeratorUp(float v) {
        numeratorUp = v;
        updateNumeratorPosition();
    }

    void setDenominatorDown(float v) {
        denominatorDown = v;
        updateDenominatorPosition();
    }

    void updateNumeratorPosition() {
        float w = width();
        numerator->setPosition({position.x + (w - numerator->width()) * 0.5f, position.y + numeratorUp});
    }

    void updateDenominatorPosition() {
        float w = width();
        denominator->setPosition({position.x + (w - denominator->width()) * 0.5f, position.y - denominatorDown});
    }

    void positionChanged() override {
        updateDenominatorPosition();
        updateNumeratorPosition();
    }

    void colorChanged() override {
        numerator->setColor(textColor);
        denominator->setColor(textColor);
    }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        numerator->collectCommands(ox, oy, cmds);
        denominator->collectCommands(ox, oy, cmds);
        if (lineThickness > 0.0f) {
            DrawCmd line;
            line.isLine = true;
            line.x = ox + position.x;
            line.x1 = ox + position.x + width();
            line.y = oy + position.y + linePosition;
            line.thickness = lineThickness;
            line.color = textColor;
            cmds.push_back(line);
        }
    }
};

struct MTRadicalDisplay : public MTDisplay {
    MTMathListDisplayPtr radicand;
    MTDisplayPtr radicalGlyph;
    MTMathListDisplayPtr degree;
    float radicalShift = 0.0f;
    float degreeKernBefore = 0.0f;
    float degreeRaise = 0.0f;
    float topKern = 0.0f;
    float lineThickness = 0.0f;

    MTRadicalDisplay(MTMathListDisplayPtr rad, MTDisplayPtr glyph, NSRange r)
        : MTDisplay(r), radicand(std::move(rad)), radicalGlyph(std::move(glyph)) {
        updateRadicandPosition();
    }

    void setDegree(MTMathListDisplayPtr deg, const MTFont &metrics) {
        float kernBefore = metrics.radicalKernBeforeDegree();
        float kernAfter = metrics.radicalKernAfterDegree();
        float raise = metrics.radicalDegreeBottomRaisePercent() * (ascent() - descent());
        degree = std::move(deg);
        radicalShift = kernBefore + degree->width() + kernAfter;
        if (radicalShift < 0.0f) {
            kernBefore -= radicalShift;
            radicalShift = 0.0f;
        }
        degreeKernBefore = kernBefore;
        degreeRaise = raise;
        degree->setPosition({position.x + degreeKernBefore, position.y + degreeRaise});
        baseWidth = radicalShift + radicalGlyph->width() + radicand->width();
        updateRadicandPosition();
    }

    void positionChanged() override {
        updateRadicandPosition();
        if (degree) {
            degree->setPosition({position.x + degreeKernBefore, position.y + degreeRaise});
        }
    }

    void updateRadicandPosition() {
        radicand->setPosition({position.x + radicalShift + radicalGlyph->width(), position.y});
    }

    void colorChanged() override {
        radicand->setColor(textColor);
        radicalGlyph->setColor(textColor);
        if (degree) degree->setColor(textColor);
    }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        radicand->collectCommands(ox, oy, cmds);
        if (degree) degree->collectCommands(ox, oy, cmds);
        float rx = ox + position.x + radicalShift;
        float ry = oy + position.y;
        radicalGlyph->collectCommands(rx, ry, cmds);
        if (lineThickness > 0.0f) {
            DrawCmd line;
            line.isLine = true;
            // Slight overlap (-0.5 * lineThickness) mirrors Android Paint.Cap.ROUND joining the surd top
            line.x = rx + radicalGlyph->width() - lineThickness * 0.25f;
            line.x1 = rx + radicalGlyph->width() + radicand->width();
            line.y = ry + ascent() - topKern - lineThickness * 0.5f;
            line.thickness = lineThickness;
            line.color = textColor;
            cmds.push_back(line);
        }
    }
};

struct MTGlyphDisplay : public MTDisplay {
    CGGlyph glyph;
    MTFont font;

    MTGlyphDisplay(CGGlyph g, NSRange r, const MTFont &f)
        : MTDisplay(r), glyph(g), font(f) {}

    float ascent() const override { return baseAscent - shiftDown; }
    float descent() const override { return baseDescent + shiftDown; }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        if (glyph.gid != 0) {
            DrawCmd cmd;
            cmd.isLine = false;
            cmd.gid = glyph.gid;
            cmd.fontSize = font.fontSize;
            cmd.x = ox + position.x;
            cmd.y = oy + position.y - shiftDown;
            cmd.color = textColor;
            cmds.push_back(cmd);
        }
    }
};

struct MTGlyphConstructionDisplay : public MTDisplay {
    std::vector<uint32_t> glyphs;
    std::vector<float> offsets;
    MTFont font;

    MTGlyphConstructionDisplay(std::vector<uint32_t> g, std::vector<float> off, const MTFont &f)
        : glyphs(std::move(g)), offsets(std::move(off)), font(f) {}

    float ascent() const override { return baseAscent - shiftDown; }
    float descent() const override { return baseDescent + shiftDown; }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        float bx = ox + position.x;
        float by = oy + position.y - shiftDown;
        for (size_t i = 0; i < glyphs.size(); ++i) {
            if (glyphs[i] != 0) {
                DrawCmd cmd;
                cmd.isLine = false;
                cmd.gid = glyphs[i];
                cmd.fontSize = font.fontSize;
                cmd.x = bx;
                cmd.y = by + offsets[i];
                cmd.color = textColor;
                cmds.push_back(cmd);
            }
        }
    }
};

struct MTLargeOpLimitsDisplay : public MTDisplay {
    MTDisplayPtr nucleus;
    MTMathListDisplayPtr upperLimit;
    MTMathListDisplayPtr lowerLimit;
    float limitShift = 0.0f;
    float extraPadding = 0.0f;
    float upperLimitGap = 0.0f;
    float lowerLimitGap = 0.0f;

    MTLargeOpLimitsDisplay(MTDisplayPtr nuc, MTMathListDisplayPtr up, MTMathListDisplayPtr low,
                           float shift, float pad)
        : nucleus(std::move(nuc)),
          upperLimit(std::move(up)),
          lowerLimit(std::move(low)),
          limitShift(shift),
          extraPadding(pad) {
        float maxW = nucleus->width();
        if (upperLimit) maxW = std::max(maxW, upperLimit->width());
        if (lowerLimit) maxW = std::max(maxW, lowerLimit->width());
        baseWidth = maxW;
    }

    float ascent() const override {
        if (upperLimit) {
            return nucleus->ascent() + extraPadding + upperLimit->ascent() + upperLimitGap + upperLimit->descent();
        }
        return nucleus->ascent();
    }

    float descent() const override {
        if (lowerLimit) {
            return nucleus->descent() + extraPadding + lowerLimitGap + lowerLimit->descent() + lowerLimit->ascent();
        }
        return nucleus->descent();
    }

    void setUpperLimitGap(float g) {
        upperLimitGap = g;
        updateUpperLimitPosition();
    }

    void setLowerLimitGap(float g) {
        lowerLimitGap = g;
        updateLowerLimitPosition();
    }

    void updateLowerLimitPosition() {
        if (lowerLimit) {
            lowerLimit->setPosition({
                position.x - limitShift + (baseWidth - lowerLimit->width()) * 0.5f,
                position.y - nucleus->descent() - lowerLimitGap - lowerLimit->ascent()
            });
        }
    }

    void updateUpperLimitPosition() {
        if (upperLimit) {
            upperLimit->setPosition({
                position.x + limitShift + (baseWidth - upperLimit->width()) * 0.5f,
                position.y + nucleus->ascent() + upperLimitGap + upperLimit->descent()
            });
        }
    }

    void updateNucleusPosition() {
        nucleus->setPosition({position.x + (baseWidth - nucleus->width()) * 0.5f, position.y});
    }

    void positionChanged() override {
        updateLowerLimitPosition();
        updateUpperLimitPosition();
        updateNucleusPosition();
    }

    void colorChanged() override {
        nucleus->setColor(textColor);
        if (upperLimit) upperLimit->setColor(textColor);
        if (lowerLimit) lowerLimit->setColor(textColor);
    }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        if (upperLimit) upperLimit->collectCommands(ox, oy, cmds);
        if (lowerLimit) lowerLimit->collectCommands(ox, oy, cmds);
        nucleus->collectCommands(ox, oy, cmds);
    }
};

struct MTLineDisplay : public MTDisplay {
    MTMathListDisplayPtr inner;
    float lineShiftUp = 0.0f;
    float lineThickness = 0.0f;

    MTLineDisplay(MTMathListDisplayPtr in, NSRange r) : MTDisplay(r), inner(std::move(in)) {}

    void positionChanged() override {
        inner->setPosition(position);
    }

    void colorChanged() override {
        inner->setColor(textColor);
    }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        inner->collectCommands(ox, oy, cmds);
        if (lineThickness > 0.0f) {
            DrawCmd line;
            line.isLine = true;
            line.x = ox + position.x;
            line.x1 = ox + position.x + width();
            line.y = oy + position.y + lineShiftUp;
            line.thickness = lineThickness;
            line.color = textColor;
            cmds.push_back(line);
        }
    }
};

struct MTAccentDisplay : public MTDisplay {
    std::shared_ptr<MTGlyphDisplay> accent;
    MTMathListDisplayPtr accentee;

    MTAccentDisplay(std::shared_ptr<MTGlyphDisplay> acc, MTMathListDisplayPtr accee, NSRange r)
        : MTDisplay(r), accent(std::move(acc)), accentee(std::move(accee)) {
        accentee->setPosition({0.0f, 0.0f});
    }

    void positionChanged() override {
        accentee->setPosition(position);
    }

    void colorChanged() override {
        accentee->setColor(textColor);
        accent->setColor(textColor);
    }

    void collectCommands(float ox, float oy, std::vector<DrawCmd> &cmds) const override {
        accentee->collectCommands(ox, oy, cmds);
        accent->collectCommands(ox + position.x, oy + position.y, cmds);
    }
};

// ============================================================================
// MTTypesetter (1:1 port of MTTypesetter.kt + fetch-androidmath.sh fix)
// ============================================================================

constexpr int kDelimiterFactor = 901;
constexpr float kDelimiterShortfallPoints = 5.0f;
constexpr float kBaseLineSkipMultiplier = 1.2f;
constexpr float kLineSkipMultiplier = 0.1f;
constexpr float kLineSkipLimitMultiplier = 0.0f;
constexpr float kJotMultiplier = 0.3f;

class MTTypesetter {
public:
    static MTMathListDisplayPtr createLineForMathList(const MTMathList &mathList,
                                                      const MTFont &font,
                                                      MTLineStyle style) {
        MTMathListPtr finalizedList = mathList.finalized();
        return createLineInternal(*finalizedList, font, style, false, false);
    }

private:
    MTFont font_;
    MTFont styleFont_;
    MTLineStyle style_ = MTLineStyle::Display;
    bool cramped_ = false;
    bool spaced_ = false;
    std::vector<MTDisplayPtr> displayAtoms_;
    CGPoint currentPosition_{0.0f, 0.0f};
    std::string currentLine_;
    std::vector<MTMathAtomPtr> currentAtoms_;
    NSRange currentLineIndexRange_;

    MTTypesetter(const MTFont &font, MTLineStyle style, bool cramped, bool spaced)
        : font_(font), styleFont_(font), cramped_(cramped), spaced_(spaced) {
        setStyle(style);
    }

    void setStyle(MTLineStyle s) {
        style_ = s;
        styleFont_ = font_.copyFontWithSize(getStyleSize(s, font_));
    }

    static float getStyleSize(MTLineStyle style, const MTFont &font) {
        switch (style) {
            case MTLineStyle::Display:
            case MTLineStyle::Text:
                return font.fontSize;
            case MTLineStyle::Script:
                return font.fontSize * font.scriptScaleDown();
            case MTLineStyle::ScriptScript:
                return font.fontSize * font.scriptScriptScaleDown();
        }
        return font.fontSize;
    }

    static MTMathListDisplayPtr createLineInternal(MTMathList &mathList,
                                                   const MTFont &font,
                                                   MTLineStyle style,
                                                   bool cramped,
                                                   bool spaced) {
        auto preprocessed = preprocessMathList(mathList);
        MTTypesetter ts(font, style, cramped, spaced);
        ts.createDisplayAtoms(preprocessed);
        int maxRange = mathList.atoms.empty() ? 0 : mathList.atoms.back()->indexRange.maxrange();
        return std::make_shared<MTMathListDisplay>(std::move(ts.displayAtoms_), NSRange{0, maxRange});
    }

    static std::vector<MTMathAtomPtr> preprocessMathList(MTMathList &ml) {
        std::vector<MTMathAtomPtr> preprocessed;
        MTMathAtomPtr prevNode;
        for (const auto &atom : ml.atoms) {
            if (atom->type == MTMathAtomType::Variable || atom->type == MTMathAtomType::Number) {
                atom->nucleus = changeFont(atom->nucleus, atom->fontStyle);
                atom->type = MTMathAtomType::Ordinary;
            } else if (atom->type == MTMathAtomType::UnaryOperator) {
                atom->type = MTMathAtomType::Ordinary;
            }
            if (atom->type == MTMathAtomType::Ordinary) {
                if (prevNode && prevNode->type == MTMathAtomType::Ordinary &&
                    !prevNode->subScript && !prevNode->superScript) {
                    prevNode->fuse(atom);
                    continue;
                }
            }
            prevNode = atom;
            preprocessed.push_back(atom);
        }
        return preprocessed;
    }

    int getSpacingInMu(MTSpaceType type) const {
        bool notScript = static_cast<int>(style_) < static_cast<int>(MTLineStyle::Script);
        switch (type) {
            case MTSpaceType::Invalid: return -1;
            case MTSpaceType::None: return 0;
            case MTSpaceType::Thin: return 3;
            case MTSpaceType::NSThin: return notScript ? 3 : 0;
            case MTSpaceType::NSMedium: return notScript ? 4 : 0;
            case MTSpaceType::NSThick: return notScript ? 5 : 0;
        }
        return 0;
    }

    float getInterElementSpace(MTMathAtomType left, MTMathAtomType right) const {
        int leftIdx = getInterElementSpaceIndex(left, true);
        int rightIdx = getInterElementSpaceIndex(right, false);
        MTSpaceType st = kInterElementSpaceArray[leftIdx][rightIdx];
        if (st == MTSpaceType::Invalid) {
            throw MathEngineException("Invalid inter-element space");
        }
        int mult = getSpacingInMu(st);
        return (mult > 0) ? (static_cast<float>(mult) * styleFont_.muUnit()) : 0.0f;
    }

    void addInterElementSpace(const MTMathAtom *prevNode, MTMathAtomType currentType) {
        float space = 0.0f;
        if (prevNode) {
            space = getInterElementSpace(prevNode->type, currentType);
        } else if (spaced_) {
            space = getInterElementSpace(MTMathAtomType::Open, currentType);
        }
        currentPosition_.x += space;
    }

    std::shared_ptr<MTCTLineDisplay> addDisplayLine() {
        auto disp = std::make_shared<MTCTLineDisplay>(
            currentLine_, currentLineIndexRange_, styleFont_, currentAtoms_);
        disp->setPosition(currentPosition_);
        displayAtoms_.push_back(disp);
        currentPosition_.x += disp->width();
        currentLine_.clear();
        currentAtoms_.clear();
        currentLineIndexRange_ = NSRange{};
        return disp;
    }

    void createDisplayAtoms(const std::vector<MTMathAtomPtr> &preprocessed) {
        MTMathAtomPtr prevNode;
        MTMathAtomType lastType = MTMathAtomType::None;

        for (const auto &atom : preprocessed) {
            switch (atom->type) {
                case MTMathAtomType::None:
                    break;
                case MTMathAtomType::Number:
                case MTMathAtomType::Variable:
                case MTMathAtomType::UnaryOperator:
                case MTMathAtomType::Boundary:
                    throw MathEngineException("Unexpected atom type after preprocessing");

                case MTMathAtomType::Space: {
                    if (!currentLine_.empty()) addDisplayLine();
                    auto sp = std::static_pointer_cast<MTMathSpace>(atom);
                    currentPosition_.x += sp->space * styleFont_.muUnit();
                    continue;
                }

                case MTMathAtomType::Style: {
                    if (!currentLine_.empty()) addDisplayLine();
                    auto st = std::static_pointer_cast<MTMathStyle>(atom);
                    setStyle(st->style);
                    continue;
                }

                case MTMathAtomType::Color: {
                    if (!currentLine_.empty()) addDisplayLine();
                    auto ca = std::static_pointer_cast<MTMathColor>(atom);
                    if (ca->innerList) {
                        auto disp = createLineInternal(*ca->innerList, font_, style_, false, false);
                        disp->hasLocalColor = true;
                        disp->localTextColor = ca->colorArgb;
                        disp->setPosition(currentPosition_);
                        currentPosition_.x += disp->width();
                        displayAtoms_.push_back(disp);
                    }
                    break;
                }

                case MTMathAtomType::TextColor: {
                    if (!currentLine_.empty()) addDisplayLine();
                    auto ca = std::static_pointer_cast<MTMathTextColor>(atom);
                    if (ca->innerList) {
                        auto disp = createLineInternal(*ca->innerList, font_, style_, false, false);
                        disp->hasLocalColor = true;
                        disp->localTextColor = ca->colorArgb;
                        if (prevNode && !disp->subDisplays.empty()) {
                            auto firstLine = std::dynamic_pointer_cast<MTCTLineDisplay>(disp->subDisplays[0]);
                            if (firstLine && !firstLine->atoms.empty()) {
                                currentPosition_.x += getInterElementSpace(prevNode->type, firstLine->atoms[0]->type);
                            }
                        }
                        disp->setPosition(currentPosition_);
                        currentPosition_.x += disp->width();
                        displayAtoms_.push_back(disp);
                    }
                    break;
                }

                case MTMathAtomType::Radical: {
                    if (!currentLine_.empty()) addDisplayLine();
                    auto rad = std::static_pointer_cast<MTRadical>(atom);
                    addInterElementSpace(prevNode.get(), MTMathAtomType::Ordinary);
                    auto dispRad = makeRadical(*rad->radicand, rad->indexRange);
                    if (rad->degree) {
                        auto deg = createLineInternal(*rad->degree, font_, MTLineStyle::ScriptScript, false, false);
                        dispRad->setDegree(deg, styleFont_);
                    }
                    displayAtoms_.push_back(dispRad);
                    currentPosition_.x += dispRad->width();
                    if (atom->subScript || atom->superScript) {
                        makeScripts(*atom, dispRad, rad->indexRange.location, 0.0f);
                    }
                    break;
                }

                case MTMathAtomType::Fraction: {
                    if (!currentLine_.empty()) addDisplayLine();
                    auto frac = std::static_pointer_cast<MTFraction>(atom);
                    addInterElementSpace(prevNode.get(), atom->type);
                    auto dispFrac = makeFraction(*frac);
                    displayAtoms_.push_back(dispFrac);
                    currentPosition_.x += dispFrac->width();
                    if (atom->subScript || atom->superScript) {
                        makeScripts(*atom, dispFrac, frac->indexRange.location, 0.0f);
                    }
                    break;
                }

                case MTMathAtomType::LargeOperator: {
                    if (!currentLine_.empty()) addDisplayLine();
                    addInterElementSpace(prevNode.get(), atom->type);
                    auto op = std::static_pointer_cast<MTLargeOperator>(atom);
                    auto dispOp = makeLargeOp(op);
                    displayAtoms_.push_back(dispOp);
                    break;
                }

                case MTMathAtomType::Inner: {
                    if (!currentLine_.empty()) addDisplayLine();
                    addInterElementSpace(prevNode.get(), atom->type);
                    auto inner = std::static_pointer_cast<MTInner>(atom);
                    MTDisplayPtr dispInner;
                    if (inner->leftBoundary || inner->rightBoundary) {
                        dispInner = makeLeftRight(*inner);
                    } else if (inner->innerList) {
                        dispInner = createLineInternal(*inner->innerList, font_, style_, cramped_, false);
                    }
                    if (dispInner) {
                        dispInner->setPosition(currentPosition_);
                        currentPosition_.x += dispInner->width();
                        displayAtoms_.push_back(dispInner);
                        if (atom->subScript || atom->superScript) {
                            makeScripts(*atom, dispInner, inner->indexRange.location, 0.0f);
                        }
                    }
                    break;
                }

                case MTMathAtomType::Underline: {
                    if (!currentLine_.empty()) addDisplayLine();
                    addInterElementSpace(prevNode.get(), MTMathAtomType::Ordinary);
                    atom->type = MTMathAtomType::Ordinary;
                    auto under = std::static_pointer_cast<MTUnderLine>(atom);
                    auto dispUnder = makeUnderline(*under);
                    if (dispUnder) {
                        displayAtoms_.push_back(dispUnder);
                        currentPosition_.x += dispUnder->width();
                        if (atom->subScript || atom->superScript) {
                            makeScripts(*atom, dispUnder, under->indexRange.location, 0.0f);
                        }
                    }
                    break;
                }

                case MTMathAtomType::Overline: {
                    if (!currentLine_.empty()) addDisplayLine();
                    addInterElementSpace(prevNode.get(), MTMathAtomType::Ordinary);
                    atom->type = MTMathAtomType::Ordinary;
                    auto over = std::static_pointer_cast<MTOverLine>(atom);
                    auto dispOver = makeOverline(*over);
                    if (dispOver) {
                        displayAtoms_.push_back(dispOver);
                        currentPosition_.x += dispOver->width();
                        if (atom->subScript || atom->superScript) {
                            makeScripts(*atom, dispOver, over->indexRange.location, 0.0f);
                        }
                    }
                    break;
                }

                case MTMathAtomType::Accent: {
                    if (!currentLine_.empty()) addDisplayLine();
                    addInterElementSpace(prevNode.get(), MTMathAtomType::Ordinary);
                    atom->type = MTMathAtomType::Ordinary;
                    auto acc = std::static_pointer_cast<MTAccent>(atom);
                    auto dispAcc = makeAccent(*acc);
                    if (dispAcc) {
                        displayAtoms_.push_back(dispAcc);
                        currentPosition_.x += dispAcc->width();
                        if (atom->subScript || atom->superScript) {
                            makeScripts(*atom, dispAcc, acc->indexRange.location, 0.0f);
                        }
                    }
                    break;
                }

                case MTMathAtomType::Table: {
                    if (!currentLine_.empty()) addDisplayLine();
                    addInterElementSpace(prevNode.get(), MTMathAtomType::Inner);
                    atom->type = MTMathAtomType::Inner;
                    auto tbl = std::static_pointer_cast<MTMathTable>(atom);
                    auto dispTbl = makeTable(*tbl);
                    displayAtoms_.push_back(dispTbl);
                    currentPosition_.x += dispTbl->width();
                    break;
                }

                case MTMathAtomType::Ordinary:
                case MTMathAtomType::BinaryOperator:
                case MTMathAtomType::Relation:
                case MTMathAtomType::Open:
                case MTMathAtomType::Close:
                case MTMathAtomType::Placeholder:
                case MTMathAtomType::Punctuation: {
                    if (!currentLine_.empty()) addDisplayLine();
                    if (prevNode) {
                        currentPosition_.x += getInterElementSpace(prevNode->type, atom->type);
                    }
                    currentLine_ += atom->nucleus;
                    if (currentLineIndexRange_.location == kNSNotFound) {
                        currentLineIndexRange_ = atom->indexRange;
                    } else {
                        currentLineIndexRange_.length += atom->indexRange.length;
                    }
                    if (!atom->fusedAtoms.empty()) {
                        currentAtoms_.insert(currentAtoms_.end(), atom->fusedAtoms.begin(), atom->fusedAtoms.end());
                    } else {
                        currentAtoms_.push_back(atom);
                    }
                    if (atom->subScript || atom->superScript) {
                        auto line = addDisplayLine();
                        float delta = 0.0f;
                        if (!atom->nucleus.empty()) {
                            // Use italic correction of the last character in the fused run
                            CGGlyph g = styleFont_.findGlyphForCodepoint(lastCodepoint(atom->nucleus));
                            delta = styleFont_.getItalicCorrection(g.gid);
                        }
                        if (delta > 0.0f && !atom->subScript) {
                            currentPosition_.x += delta;
                        }
                        makeScripts(*atom, line, atom->indexRange.maxrange() - 1, delta);
                    }
                    break;
                }
            }
            lastType = atom->type;
            prevNode = atom;
        }

        if (!currentLine_.empty()) {
            addDisplayLine();
        }
        if (spaced_ && lastType != MTMathAtomType::None && !displayAtoms_.empty()) {
            float space = getInterElementSpace(lastType, MTMathAtomType::Close);
            displayAtoms_.back()->setWidth(displayAtoms_.back()->width() + space);
        }
    }

    MTLineStyle scriptStyle() const {
        switch (style_) {
            case MTLineStyle::Display:
            case MTLineStyle::Text:
                return MTLineStyle::Script;
            case MTLineStyle::Script:
            case MTLineStyle::ScriptScript:
                return MTLineStyle::ScriptScript;
        }
        return MTLineStyle::Script;
    }

    float superScriptShiftUpVal() const {
        return cramped_ ? styleFont_.superscriptShiftUpCramped() : styleFont_.superscriptShiftUp();
    }

    void makeScripts(const MTMathAtom &atom, const MTDisplayPtr &display, int index, float delta) {
        display->hasScript = true;
        MTFont scriptFont = font_.copyFontWithSize(getStyleSize(scriptStyle(), font_));

        // Exact fetch-androidmath.sh baseline fix matching SwiftMath / iosMath:
        bool isPlainLine = (dynamic_cast<const MTCTLineDisplay *>(display.get()) != nullptr);
        float superScriptShiftUp = isPlainLine ? 0.0f : (display->ascent() - scriptFont.superscriptBaselineDropMax());
        float subscriptShiftDown = isPlainLine ? 0.0f : (display->descent() + scriptFont.subscriptBaselineDropMin());

        if (!atom.superScript && atom.subScript) {
            auto sub = createLineInternal(*atom.subScript, font_, scriptStyle(), true, false);
            sub->type = MTLinePosition::Subscript;
            sub->index = index;
            subscriptShiftDown = std::max(subscriptShiftDown, styleFont_.subscriptShiftDown());
            subscriptShiftDown = std::max(subscriptShiftDown, sub->ascent() - styleFont_.subscriptTopMax());
            sub->setPosition({currentPosition_.x, currentPosition_.y - subscriptShiftDown});
            displayAtoms_.push_back(sub);
            currentPosition_.x += sub->width() + styleFont_.spaceAfterScript();
            return;
        }

        auto sup = createLineInternal(*atom.superScript, font_, scriptStyle(), cramped_, false);
        sup->type = MTLinePosition::Superscript;
        sup->index = index;
        superScriptShiftUp = std::max(superScriptShiftUp, superScriptShiftUpVal());
        superScriptShiftUp = std::max(superScriptShiftUp, sup->descent() + styleFont_.superscriptBottomMin());

        if (!atom.subScript) {
            sup->setPosition({currentPosition_.x, currentPosition_.y + superScriptShiftUp});
            displayAtoms_.push_back(sup);
            currentPosition_.x += sup->width() + styleFont_.spaceAfterScript();
            return;
        }

        auto sub = createLineInternal(*atom.subScript, font_, scriptStyle(), true, false);
        sub->type = MTLinePosition::Subscript;
        sub->index = index;
        subscriptShiftDown = std::max(subscriptShiftDown, styleFont_.subscriptShiftDown());

        float gap = (superScriptShiftUp - sup->descent()) + (subscriptShiftDown - sub->ascent());
        if (gap < styleFont_.subSuperscriptGapMin()) {
            subscriptShiftDown += styleFont_.subSuperscriptGapMin() - gap;
            float bottomDelta = styleFont_.superscriptBottomMaxWithSubscript() - (superScriptShiftUp - sup->descent());
            if (bottomDelta > 0.0f) {
                superScriptShiftUp += bottomDelta;
                subscriptShiftDown -= bottomDelta;
            }
        }

        sup->setPosition({currentPosition_.x + delta, currentPosition_.y + superScriptShiftUp});
        displayAtoms_.push_back(sup);
        sub->setPosition({currentPosition_.x, currentPosition_.y - subscriptShiftDown});
        displayAtoms_.push_back(sub);
        currentPosition_.x += std::max(sup->width() + delta, sub->width()) + styleFont_.spaceAfterScript();
    }

    // Fractions
    MTLineStyle fractionStyle() const {
        switch (style_) {
            case MTLineStyle::Display: return MTLineStyle::Text;
            case MTLineStyle::Text: return MTLineStyle::Script;
            case MTLineStyle::Script:
            case MTLineStyle::ScriptScript:
                return MTLineStyle::ScriptScript;
        }
        return MTLineStyle::Script;
    }

    float numeratorShiftUp(bool hasRule) const {
        if (hasRule) {
            return (style_ == MTLineStyle::Display)
                       ? styleFont_.fractionNumeratorDisplayStyleShiftUp()
                       : styleFont_.fractionNumeratorShiftUp();
        }
        return (style_ == MTLineStyle::Display)
                   ? styleFont_.stackTopDisplayStyleShiftUp()
                   : styleFont_.stackTopShiftUp();
    }

    float denominatorShiftDown(bool hasRule) const {
        if (hasRule) {
            return (style_ == MTLineStyle::Display)
                       ? styleFont_.fractionDenominatorDisplayStyleShiftDown()
                       : styleFont_.fractionDenominatorShiftDown();
        }
        return (style_ == MTLineStyle::Display)
                   ? styleFont_.stackBottomDisplayStyleShiftDown()
                   : styleFont_.stackBottomShiftDown();
    }

    MTDisplayPtr makeFraction(const MTFraction &frac) {
        MTLineStyle fStyle = fractionStyle();
        auto numDisp = createLineInternal(*frac.numerator, font_, fStyle, false, false);
        auto denDisp = createLineInternal(*frac.denominator, font_, fStyle, true, false);

        float numUp = numeratorShiftUp(frac.hasRule);
        float denDown = denominatorShiftDown(frac.hasRule);
        float barLoc = styleFont_.axisHeight();
        float barThick = frac.hasRule ? styleFont_.fractionRuleThickness() : 0.0f;

        if (frac.hasRule) {
            float numToBar = (numUp - numDisp->descent()) - (barLoc + barThick * 0.5f);
            float minNumGap = (style_ == MTLineStyle::Display)
                                  ? styleFont_.fractionNumeratorDisplayStyleGapMin()
                                  : styleFont_.fractionNumeratorGapMin();
            if (numToBar < minNumGap) {
                numUp += (minNumGap - numToBar);
            }
            float denToBar = (barLoc - barThick * 0.5f) - (denDisp->ascent() - denDown);
            float minDenGap = (style_ == MTLineStyle::Display)
                                  ? styleFont_.fractionDenominatorDisplayStyleGapMin()
                                  : styleFont_.fractionDenominatorGapMin();
            if (denToBar < minDenGap) {
                denDown += (minDenGap - denToBar);
            }
        } else {
            float clearance = (numUp - numDisp->descent()) - (denDisp->ascent() - denDown);
            float minGap = (style_ == MTLineStyle::Display)
                               ? styleFont_.stackDisplayStyleGapMin()
                               : styleFont_.stackGapMin();
            if (clearance < minGap) {
                numUp += (minGap - clearance) * 0.5f;
                denDown += (minGap - clearance) * 0.5f;
            }
        }

        auto dispFrac = std::make_shared<MTFractionDisplay>(numDisp, denDisp, frac.indexRange);
        dispFrac->setPosition(currentPosition_);
        dispFrac->setNumeratorUp(numUp);
        dispFrac->setDenominatorDown(denDown);
        dispFrac->lineThickness = barThick;
        dispFrac->linePosition = barLoc;

        if (!frac.hasDelimiters) {
            return dispFrac;
        }

        std::vector<MTDisplayPtr> elems;
        float glyphH = (style_ == MTLineStyle::Display)
                           ? styleFont_.fractionDelimiterDisplayStyleSize()
                           : styleFont_.fractionDelimiterSize();
        CGPoint pos{0.0f, 0.0f};
        if (!frac.leftDelimiter.empty()) {
            auto lg = findGlyphForBoundary(frac.leftDelimiter, glyphH);
            lg->setPosition(pos);
            pos.x += lg->width();
            elems.push_back(lg);
        }
        dispFrac->setPosition(pos);
        pos.x += dispFrac->width();
        elems.push_back(dispFrac);
        if (!frac.rightDelimiter.empty()) {
            auto rg = findGlyphForBoundary(frac.rightDelimiter, glyphH);
            rg->setPosition(pos);
            pos.x += rg->width();
            elems.push_back(rg);
        }
        auto wrap = std::make_shared<MTMathListDisplay>(std::move(elems), frac.indexRange);
        wrap->setPosition(currentPosition_);
        return wrap;
    }

    // Glyphs, Variants & Assembly
    static float bboxAscent(const BoundingBox &b) {
        return std::max(0.0f, std::max(b.upperRightY, b.lowerLeftY));
    }

    static float bboxDescent(const BoundingBox &b) {
        return std::max(0.0f, -std::min(b.upperRightY, b.lowerLeftY));
    }

    CGGlyph findGlyph(CGGlyph glyph, float height) const {
        auto variants = styleFont_.ot->getVerticalVariants(glyph.gid);
        std::vector<BoundingBox> bboxes;
        std::vector<float> advances;
        styleFont_.getBoundingRectsForGlyphs(variants, &bboxes);
        styleFont_.getAdvancesForGlyphs(variants, advances);

        float asc = 0.0f, desc = 0.0f, w = 0.0f;
        for (size_t i = 0; i < variants.size(); ++i) {
            w = advances[i];
            asc = bboxAscent(bboxes[i]);
            desc = bboxDescent(bboxes[i]);
            if (asc + desc >= height) {
                return {variants[i], asc, desc, w};
            }
        }
        return {variants.back(), asc, desc, w};
    }

    float constructGlyphWithParts(const std::vector<MTGlyphPart> &parts,
                                  float glyphHeight,
                                  std::vector<uint32_t> &glyphs,
                                  std::vector<float> &offsets) const {
        bool hasExtender = false;
        for (const auto &p : parts) {
            if (p.isExtender) hasExtender = true;
        }
        int maxExtenders = hasExtender ? 512 : 1;
        for (int numExtenders = 0; numExtenders <= maxExtenders; ++numExtenders) {
            const MTGlyphPart *prev = nullptr;
            float minDistance = styleFont_.minConnectorOverlap();
            float minOffset = 0.0f;
            float maxDelta = 1000000.0f;
            glyphs.clear();
            offsets.clear();

            for (const auto &part : parts) {
                int repeats = part.isExtender ? numExtenders : 1;
                for (int i = 0; i < repeats; ++i) {
                    glyphs.push_back(part.glyph);
                    if (prev) {
                        float maxOverlap = std::min(prev->endConnectorLength, part.startConnectorLength);
                        float minOffsetDelta = prev->fullAdvance - maxOverlap;
                        float maxOffsetDelta = prev->fullAdvance - minDistance;
                        maxDelta = std::min(maxDelta, maxOffsetDelta - minOffsetDelta);
                        minOffset += minOffsetDelta;
                    }
                    offsets.push_back(minOffset);
                    prev = &part;
                }
            }
            if (!prev) continue;
            float minHeight = minOffset + prev->fullAdvance;
            float maxHeight = minHeight + maxDelta * static_cast<float>(glyphs.size() - 1);
            if (minHeight >= glyphHeight || !hasExtender || numExtenders == maxExtenders) {
                return minHeight;
            } else if (glyphHeight <= maxHeight && glyphs.size() > 1) {
                float delta = glyphHeight - minHeight;
                float deltaInc = delta / static_cast<float>(glyphs.size() - 1);
                float lastOffset = 0.0f;
                for (size_t i = 0; i < offsets.size(); ++i) {
                    offsets[i] += static_cast<float>(i) * deltaInc;
                    lastOffset = offsets[i];
                }
                return lastOffset + prev->fullAdvance;
            }
        }
        return glyphHeight;
    }

    std::shared_ptr<MTGlyphConstructionDisplay> constructGlyph(CGGlyph glyph, float glyphHeight) const {
        auto parts = styleFont_.getVerticalGlyphAssemblyForGlyph(glyph.gid);
        if (!parts.has_value() || parts->empty()) return nullptr;
        std::vector<uint32_t> glyphs;
        std::vector<float> offsets;
        float height = constructGlyphWithParts(*parts, glyphHeight, glyphs, offsets);
        std::vector<float> adv;
        styleFont_.getAdvancesForGlyphs({glyphs[0]}, adv);
        auto disp = std::make_shared<MTGlyphConstructionDisplay>(std::move(glyphs), std::move(offsets), styleFont_);
        disp->setWidth(adv[0]);
        disp->setAscent(height);
        disp->setDescent(0.0f);
        return disp;
    }

    // Radicals
    MTDisplayPtr getRadicalGlyphWithHeight(float radicalHeight) const {
        CGGlyph radGlyph = styleFont_.findGlyphForCodepoint(0x221A);
        CGGlyph glyph = findGlyph(radGlyph, radicalHeight);
        MTDisplayPtr disp;
        if (glyph.glyphAscent + glyph.glyphDescent < radicalHeight) {
            disp = constructGlyph(radGlyph, radicalHeight);
        }
        if (!disp) {
            auto gd = std::make_shared<MTGlyphDisplay>(glyph, NSRange{-1, 0}, styleFont_);
            gd->setAscent(glyph.glyphAscent);
            gd->setDescent(glyph.glyphDescent);
            gd->setWidth(glyph.glyphWidth);
            disp = gd;
        }
        return disp;
    }

    std::shared_ptr<MTRadicalDisplay> makeRadical(MTMathList &radicand, NSRange range) {
        auto innerDisp = createLineInternal(radicand, font_, style_, true, false);
        float clearance = (style_ == MTLineStyle::Display)
                              ? styleFont_.radicalDisplayStyleVerticalGap()
                              : styleFont_.radicalVerticalGap();
        float ruleThick = styleFont_.radicalRuleThickness();
        float radHeight = innerDisp->ascent() + innerDisp->descent() + clearance + ruleThick;

        MTDisplayPtr glyph = getRadicalGlyphWithHeight(radHeight);
        float delta = (glyph->descent() + glyph->ascent()) -
                      (innerDisp->ascent() + innerDisp->descent() + clearance + ruleThick);
        if (delta > 0.0f) {
            clearance += delta * 0.5f;
        }

        float radAscent = ruleThick + clearance + innerDisp->ascent();
        float shiftUp = radAscent - glyph->ascent();
        glyph->shiftDown = -shiftUp;

        auto radDisp = std::make_shared<MTRadicalDisplay>(innerDisp, glyph, range);
        radDisp->setPosition(currentPosition_);
        radDisp->setAscent(radAscent + styleFont_.radicalExtraAscender());
        radDisp->topKern = styleFont_.radicalExtraAscender();
        radDisp->lineThickness = ruleThick;
        radDisp->setDescent(std::max(glyph->ascent() + glyph->descent() - radAscent, innerDisp->descent()));
        radDisp->setWidth(glyph->width() + innerDisp->width());
        return radDisp;
    }

    // Large Operators
    MTDisplayPtr makeLargeOp(const std::shared_ptr<MTLargeOperator> &op) {
        bool limits = (op->hasLimits && style_ == MTLineStyle::Display);
        if (numberOfGlyphs(op->nucleus) == 1) {
            CGGlyph glyph = styleFont_.findGlyphForCodepoint(firstCodepoint(op->nucleus));
            if (style_ == MTLineStyle::Display && glyph.isValid()) {
                glyph.gid = styleFont_.getLargerGlyph(glyph.gid);
            }
            float delta = styleFont_.getItalicCorrection(glyph.gid);
            std::vector<BoundingBox> bboxes;
            std::vector<float> advances;
            styleFont_.getBoundingRectsForGlyphs({glyph.gid}, &bboxes);
            styleFont_.getAdvancesForGlyphs({glyph.gid}, advances);

            float asc = bboxAscent(bboxes[0]);
            float desc = bboxDescent(bboxes[0]);
            float shiftDown = 0.5f * (asc - desc) - styleFont_.axisHeight();
            auto gd = std::make_shared<MTGlyphDisplay>(glyph, op->indexRange, styleFont_);
            gd->setAscent(asc);
            gd->setDescent(desc);
            float w = advances[0];
            if (op->subScript && !limits) {
                w -= delta;
            }
            gd->setWidth(w);
            gd->shiftDown = shiftDown;
            gd->setPosition(currentPosition_);
            return addLimitsToDisplay(gd, *op, delta);
        } else {
            std::vector<MTMathAtomPtr> atoms{op};
            auto lineDisp = std::make_shared<MTCTLineDisplay>(op->nucleus, op->indexRange, styleFont_, atoms);
            lineDisp->setPosition(currentPosition_);
            return addLimitsToDisplay(lineDisp, *op, 0.0f);
        }
    }

    MTDisplayPtr addLimitsToDisplay(const MTDisplayPtr &display, const MTLargeOperator &op, float delta) {
        if (!op.subScript && !op.superScript) {
            currentPosition_.x += display->width();
            return display;
        }
        if (op.hasLimits && style_ == MTLineStyle::Display) {
            MTMathListDisplayPtr sup, sub;
            if (op.superScript) {
                sup = createLineInternal(*op.superScript, font_, scriptStyle(), cramped_, false);
            }
            if (op.subScript) {
                sub = createLineInternal(*op.subScript, font_, scriptStyle(), true, false);
            }
            auto opsDisp = std::make_shared<MTLargeOpLimitsDisplay>(display, sup, sub, delta * 0.5f, 0.0f);
            if (sup) {
                opsDisp->setUpperLimitGap(std::max(
                    styleFont_.upperLimitGapMin(),
                    styleFont_.upperLimitBaselineRiseMin() - sup->descent()));
            }
            if (sub) {
                opsDisp->setLowerLimitGap(std::max(
                    styleFont_.lowerLimitGapMin(),
                    styleFont_.lowerLimitBaselineDropMin() - sub->ascent()));
            }
            opsDisp->setPosition(currentPosition_);
            opsDisp->range = op.indexRange;
            currentPosition_.x += opsDisp->width();
            return opsDisp;
        }
        currentPosition_.x += display->width();
        makeScripts(op, display, op.indexRange.location, delta);
        return display;
    }

    // Delimiters (\left ... \right)
    MTDisplayPtr findGlyphForBoundary(const std::string &delimiter, float glyphHeight) const {
        CGGlyph bg = styleFont_.findGlyphForCodepoint(firstCodepoint(delimiter));
        CGGlyph glyph = findGlyph(bg, glyphHeight);
        MTDisplayPtr disp;
        if (glyph.glyphAscent + glyph.glyphDescent < glyphHeight) {
            disp = constructGlyph(bg, glyphHeight);
        }
        if (!disp) {
            auto gd = std::make_shared<MTGlyphDisplay>(glyph, NSRange{-1, 0}, styleFont_);
            gd->setAscent(glyph.glyphAscent);
            gd->setDescent(glyph.glyphDescent);
            gd->setWidth(glyph.glyphWidth);
            disp = gd;
        }
        disp->shiftDown = 0.5f * (disp->ascent() - disp->descent()) - styleFont_.axisHeight();
        return disp;
    }

    MTDisplayPtr makeLeftRight(const MTInner &inner) {
        auto innerListDisp = createLineInternal(*inner.innerList, font_, style_, cramped_, true);
        float axis = styleFont_.axisHeight();
        float delta = std::max(innerListDisp->ascent() - axis, innerListDisp->descent() + axis);
        float d1 = (delta / 500.0f) * static_cast<float>(kDelimiterFactor);
        float d2 = 2.0f * delta - kDelimiterShortfallPoints;
        float glyphHeight = std::max(d1, d2);

        std::vector<MTDisplayPtr> elems;
        CGPoint pos{0.0f, 0.0f};
        if (inner.leftBoundary && !inner.leftBoundary->nucleus.empty()) {
            auto lg = findGlyphForBoundary(inner.leftBoundary->nucleus, glyphHeight);
            lg->setPosition(pos);
            pos.x += lg->width();
            elems.push_back(lg);
        }
        innerListDisp->setPosition(pos);
        pos.x += innerListDisp->width();
        elems.push_back(innerListDisp);
        if (inner.rightBoundary && !inner.rightBoundary->nucleus.empty()) {
            auto rg = findGlyphForBoundary(inner.rightBoundary->nucleus, glyphHeight);
            rg->setPosition(pos);
            pos.x += rg->width();
            elems.push_back(rg);
        }
        return std::make_shared<MTMathListDisplay>(std::move(elems), inner.indexRange);
    }

    // Overline / Underline
    MTDisplayPtr makeUnderline(const MTUnderLine &under) {
        if (!under.innerList) return nullptr;
        auto innerDisp = createLineInternal(*under.innerList, font_, style_, cramped_, false);
        auto disp = std::make_shared<MTLineDisplay>(innerDisp, under.indexRange);
        disp->lineShiftUp = -(innerDisp->descent() + styleFont_.underbarVerticalGap());
        disp->lineThickness = styleFont_.underbarRuleThickness();
        disp->setAscent(innerDisp->ascent());
        disp->setDescent(innerDisp->descent() + styleFont_.underbarVerticalGap() +
                         styleFont_.underbarRuleThickness() + styleFont_.underbarExtraDescender());
        disp->setWidth(innerDisp->width());
        disp->setPosition(currentPosition_);
        return disp;
    }

    MTDisplayPtr makeOverline(const MTOverLine &over) {
        if (!over.innerList) return nullptr;
        auto innerDisp = createLineInternal(*over.innerList, font_, style_, cramped_, false);
        auto disp = std::make_shared<MTLineDisplay>(innerDisp, over.indexRange);
        disp->lineShiftUp = innerDisp->ascent() + styleFont_.overbarVerticalGap();
        disp->lineThickness = styleFont_.overbarRuleThickness();
        disp->setAscent(innerDisp->ascent() + styleFont_.overbarVerticalGap() +
                        styleFont_.overbarRuleThickness() + styleFont_.overbarExtraAscender());
        disp->setDescent(innerDisp->descent());
        disp->setWidth(innerDisp->width());
        disp->setPosition(currentPosition_);
        return disp;
    }

    // Accents
    static bool isSingleCharAccentee(const MTAccent &accent) {
        if (!accent.innerList || accent.innerList->atoms.size() != 1) return false;
        const auto &a = accent.innerList->atoms[0];
        if (numberOfGlyphs(a->nucleus) != 1) return false;
        if (a->subScript || a->superScript) return false;
        return true;
    }

    float getSkew(const MTAccent &accent, float accenteeWidth, CGGlyph accentGlyph) const {
        if (accent.nucleus.empty()) return 0.0f;
        float accAdj = styleFont_.getTopAccentAdjustment(accentGlyph.gid);
        float acceeAdj = 0.0f;
        if (!isSingleCharAccentee(accent)) {
            acceeAdj = accenteeWidth * 0.5f;
        } else {
            const auto &innerAtom = accent.innerList->atoms[0];
            CGGlyph acceeGlyph = styleFont_.findGlyphForCodepoint(firstCodepoint(innerAtom->nucleus));
            acceeAdj = styleFont_.getTopAccentAdjustment(acceeGlyph.gid);
        }
        return acceeAdj - accAdj;
    }

    CGGlyph findVariantGlyph(CGGlyph glyph, float maxWidth) const {
        auto variants = styleFont_.ot->getHorizontalVariants(glyph.gid);
        std::vector<BoundingBox> bboxes;
        std::vector<float> advances;
        styleFont_.getBoundingRectsForGlyphs(variants, &bboxes);
        styleFont_.getAdvancesForGlyphs(variants, advances);

        CGGlyph ret;
        ret.gid = glyph.gid;
        for (size_t i = 0; i < variants.size(); ++i) {
            float asc = bboxAscent(bboxes[i]);
            float desc = bboxDescent(bboxes[i]);
            float w = std::max(bboxes[i].lowerLeftX, bboxes[i].upperRightX);
            if (w > maxWidth) {
                if (i == 0) {
                    ret.gid = variants[0];
                    ret.glyphWidth = advances[0];
                    ret.glyphAscent = asc;
                    ret.glyphDescent = desc;
                }
                return ret;
            } else {
                ret.gid = variants[i];
                ret.glyphWidth = advances[i];
                ret.glyphAscent = asc;
                ret.glyphDescent = desc;
            }
        }
        return ret;
    }

    MTDisplayPtr makeAccent(MTAccent &accent) {
        if (!accent.innerList) return nullptr;
        auto accentee = createLineInternal(*accent.innerList, font_, style_, true, false);
        if (accent.nucleus.empty()) return accentee;

        CGGlyph accGlyph = styleFont_.findGlyphForCodepoint(firstCodepoint(accent.nucleus));
        float accenteeWidth = accentee->width();
        accGlyph = findVariantGlyph(accGlyph, accenteeWidth);
        float delta = std::min(accentee->ascent(), styleFont_.accentBaseHeight());
        float skew = getSkew(accent, accenteeWidth, accGlyph);
        float height = accentee->ascent() - delta;

        auto accDisp = std::make_shared<MTGlyphDisplay>(accGlyph, accent.indexRange, styleFont_);
        accDisp->setAscent(accGlyph.glyphAscent);
        accDisp->setDescent(accGlyph.glyphDescent);
        accDisp->setWidth(accGlyph.glyphWidth);
        accDisp->setPosition({skew, height});

        if (isSingleCharAccentee(accent) && (accent.subScript || accent.superScript)) {
            auto &innerAtom = accent.innerList->atoms[0];
            innerAtom->superScript = accent.superScript;
            innerAtom->subScript = accent.subScript;
            accent.superScript = nullptr;
            accent.subScript = nullptr;
            accentee = createLineInternal(*accent.innerList, font_, style_, cramped_, false);
        }

        auto disp = std::make_shared<MTAccentDisplay>(accDisp, accentee, accent.indexRange);
        disp->setWidth(accentee->width());
        disp->setDescent(accentee->descent());
        disp->setAscent(std::max(accentee->ascent(), accentee->ascent() - delta + accGlyph.glyphAscent));
        disp->setPosition(currentPosition_);
        return disp;
    }

    // Tables / Matrices
    MTDisplayPtr makeTable(const MTMathTable &table) {
        size_t numCols = table.numColumns();
        size_t numRows = table.numRows();
        if (numCols == 0 || numRows == 0) {
            return std::make_shared<MTMathListDisplay>(std::vector<MTDisplayPtr>{}, table.indexRange);
        }

        std::vector<float> colWidths(numCols, 0.0f);
        std::vector<std::vector<MTDisplayPtr>> cellDisplays(numRows);
        for (size_t r = 0; r < numRows; ++r) {
            cellDisplays[r].resize(table.cells[r].size());
            for (size_t c = 0; c < table.cells[r].size(); ++c) {
                auto d = createLineInternal(*table.cells[r][c], font_, style_, false, false);
                colWidths[c] = std::max(colWidths[c], d->width());
                cellDisplays[r][c] = d;
            }
        }

        std::vector<MTDisplayPtr> rowDisplays;
        rowDisplays.reserve(numRows);
        for (size_t r = 0; r < numRows; ++r) {
            float colStart = 0.0f;
            NSRange rowRange;
            for (size_t c = 0; c < cellDisplays[r].size(); ++c) {
                auto &col = cellDisplays[r][c];
                float cw = colWidths[c];
                float cellPos = colStart;
                switch (table.getAlignmentForColumn(c)) {
                    case MTColumnAlignment::Right:
                        cellPos += cw - col->width();
                        break;
                    case MTColumnAlignment::Center:
                        cellPos += (cw - col->width()) * 0.5f;
                        break;
                    case MTColumnAlignment::Left:
                        break;
                }
                if (rowRange.location != kNSNotFound) {
                    rowRange = rowRange.unionWith(col->range);
                } else {
                    rowRange = col->range;
                }
                col->setPosition({cellPos, 0.0f});
                colStart += cw + table.interColumnSpacing * styleFont_.muUnit();
            }
            rowDisplays.push_back(std::make_shared<MTMathListDisplay>(cellDisplays[r], rowRange));
        }

        // Position rows vertically & center around math axis
        float currPos = 0.0f;
        float openup = table.interRowAdditionalSpacing * kJotMultiplier * styleFont_.fontSize;
        float baselineSkip = openup + kBaseLineSkipMultiplier * styleFont_.fontSize;
        float lineSkip = openup + kLineSkipMultiplier * styleFont_.fontSize;
        float lineSkipLimit = openup + kLineSkipLimitMultiplier * styleFont_.fontSize;
        float prevRowDescent = 0.0f;
        float asc = 0.0f;
        bool first = true;

        for (auto &row : rowDisplays) {
            if (first) {
                row->setPosition({0.0f, 0.0f});
                asc += row->ascent();
                first = false;
            } else {
                float skip = baselineSkip;
                if (skip - (prevRowDescent + row->ascent()) < lineSkipLimit) {
                    skip = prevRowDescent + row->ascent() + lineSkip;
                }
                currPos -= skip;
                row->setPosition({0.0f, currPos});
            }
            prevRowDescent = row->descent();
        }

        float desc = -currPos + prevRowDescent;
        float shiftDown = 0.5f * (asc - desc) - styleFont_.axisHeight();
        for (auto &row : rowDisplays) {
            row->setPosition({row->position.x, row->position.y - shiftDown});
        }

        auto tableDisp = std::make_shared<MTMathListDisplay>(std::move(rowDisplays), table.indexRange);
        tableDisp->setPosition(currentPosition_);
        return tableDisp;
    }
};

// ============================================================================
// Software Premultiplied RGBA_8888 Rasterizer & Global Font State
// ============================================================================

std::mutex g_mutex;
FT_Library g_ftLib = nullptr;
FT_Face g_ftFace = nullptr;
std::vector<uint8_t> g_fontData;
OTMathTable g_mathTable;
bool g_fontReady = false;

inline void blendPremulRgba(uint8_t *dst, uint8_t cov, uint32_t argbColor) {
    if (cov == 0) return;
    uint32_t colA = (argbColor >> 24) & 0xFFu;
    if (colA == 0) colA = 0xFFu;
    uint32_t colR = (argbColor >> 16) & 0xFFu;
    uint32_t colG = (argbColor >> 8) & 0xFFu;
    uint32_t colB = argbColor & 0xFFu;

    uint32_t srcA = (static_cast<uint32_t>(cov) * colA + 127u) / 255u;
    if (srcA == 0) return;
    uint32_t srcR = (colR * srcA + 127u) / 255u;
    uint32_t srcG = (colG * srcA + 127u) / 255u;
    uint32_t srcB = (colB * srcA + 127u) / 255u;

    if (srcA == 255u || dst[3] == 0) {
        dst[0] = static_cast<uint8_t>(srcR);
        dst[1] = static_cast<uint8_t>(srcG);
        dst[2] = static_cast<uint8_t>(srcB);
        dst[3] = static_cast<uint8_t>(srcA);
        return;
    }

    uint32_t invA = 255u - srcA;
    dst[0] = static_cast<uint8_t>(std::min(255u, srcR + (dst[0] * invA + 127u) / 255u));
    dst[1] = static_cast<uint8_t>(std::min(255u, srcG + (dst[1] * invA + 127u) / 255u));
    dst[2] = static_cast<uint8_t>(std::min(255u, srcB + (dst[2] * invA + 127u) / 255u));
    dst[3] = static_cast<uint8_t>(std::min(255u, srcA + (dst[3] * invA + 127u) / 255u));
}

void setFacePixelSize(FT_Face face, float fontSizePx) {
    FT_F26Dot6 charHeight = std::max<FT_F26Dot6>(64, static_cast<FT_F26Dot6>(std::lround(fontSizePx * 64.0f)));
    FT_Set_Char_Size(face, 0, charHeight, 0, 0);
}

void drawHLineAA(std::vector<uint8_t> &rgba, int bmpW, int bmpH,
                 float x0, float x1, float yc, float thickness, uint32_t color) {
    float left = std::min(x0, x1);
    float right = std::max(x0, x1);
    if (right <= left || thickness <= 0.0f) return;

    float top = yc - thickness * 0.5f;
    float bot = yc + thickness * 0.5f;

    int pyStart = std::max(0, static_cast<int>(std::floor(top)));
    int pyEnd = std::min(bmpH - 1, static_cast<int>(std::ceil(bot)) - 1);
    int pxStart = std::max(0, static_cast<int>(std::floor(left)));
    int pxEnd = std::min(bmpW - 1, static_cast<int>(std::ceil(right)) - 1);

    for (int py = pyStart; py <= pyEnd; ++py) {
        float covY = std::min(static_cast<float>(py + 1), bot) - std::max(static_cast<float>(py), top);
        if (covY <= 0.0f) continue;
        covY = std::min(1.0f, covY);
        for (int px = pxStart; px <= pxEnd; ++px) {
            float covX = std::min(static_cast<float>(px + 1), right) - std::max(static_cast<float>(px), left);
            if (covX <= 0.0f) continue;
            covX = std::min(1.0f, covX);
            uint8_t cov = static_cast<uint8_t>(std::lround(covX * covY * 255.0f));
            blendPremulRgba(&rgba[(static_cast<size_t>(py) * bmpW + px) * 4], cov, color);
        }
    }
}

} // namespace

namespace hermesh_math {

bool InitMathFont(const uint8_t *otfData, size_t otfLen) {
    std::lock_guard<std::mutex> lock(g_mutex);
    if (!otfData || otfLen < 16) {
        return false;
    }

    if (!g_ftLib) {
        if (FT_Init_FreeType(&g_ftLib) != 0) {
            g_ftLib = nullptr;
            return false;
        }
    }

    std::vector<uint8_t> newBytes(otfData, otfData + otfLen);
    FT_Face newFace = nullptr;
    if (FT_New_Memory_Face(g_ftLib, newBytes.data(), static_cast<FT_Long>(newBytes.size()), 0, &newFace) != 0 ||
        !newFace) {
        return false;
    }

    FT_ULong mathTag = FT_MAKE_TAG('M', 'A', 'T', 'H');
    FT_ULong mathLen = 0;
    if (FT_Load_Sfnt_Table(newFace, mathTag, 0, nullptr, &mathLen) != 0 || mathLen == 0) {
        FT_Done_Face(newFace);
        return false;
    }
    std::vector<uint8_t> mathBytes(mathLen);
    if (FT_Load_Sfnt_Table(newFace, mathTag, 0, mathBytes.data(), &mathLen) != 0) {
        FT_Done_Face(newFace);
        return false;
    }

    OTMathTable newMathTable;
    if (!newMathTable.parse(mathBytes.data(), mathBytes.size())) {
        FT_Done_Face(newFace);
        return false;
    }

    // Release previous face BEFORE freeing previous g_fontData buffer
    if (g_ftFace) {
        FT_Done_Face(g_ftFace);
        g_ftFace = nullptr;
    }
    g_fontData.swap(newBytes);
    g_ftFace = newFace;
    g_mathTable = std::move(newMathTable);
    g_fontReady = true;
    return true;
}

MathBitmap RenderLatex(const std::string &latex, float fontSizePx, bool displayMode, uint32_t argbColor) {
    std::lock_guard<std::mutex> lock(g_mutex);
    MathBitmap result;

    if (!g_fontReady || !g_ftFace) {
        result.error = "Math font not initialized";
        return result;
    }
    if (!(fontSizePx > 0.0f) || !std::isfinite(fontSizePx) || fontSizePx > 2048.0f) {
        result.error = "Invalid fontSizePx";
        return result;
    }

    uint32_t rootColor = argbColor;
    if (((rootColor >> 24) & 0xFFu) == 0) {
        rootColor |= 0xFF000000u;
    }

    try {
        MTMathListBuilder builder(latex);
        MTMathListPtr mathList = builder.build();
        if (!mathList || builder.hasError()) {
            result.error = builder.hasError() ? builder.errorMessage() : "Failed to parse LaTeX";
            return result;
        }
        if (mathList->atoms.empty()) {
            result.error = "Empty LaTeX formula";
            return result;
        }

        MTFont baseFont;
        baseFont.face = g_ftFace;
        baseFont.ot = &g_mathTable;
        baseFont.unitsPerEm = (g_ftFace->units_per_EM > 0) ? g_ftFace->units_per_EM : 1000;
        baseFont.fontSize = fontSizePx;

        MTLineStyle lineStyle = displayMode ? MTLineStyle::Display : MTLineStyle::Text;
        MTMathListDisplayPtr displayList = MTTypesetter::createLineForMathList(*mathList, baseFont, lineStyle);
        if (!displayList) {
            result.error = "Failed to typeset formula";
            return result;
        }

        displayList->setColor(rootColor);
        displayList->setPosition({0.0f, 0.0f});

        std::vector<DrawCmd> cmds;
        displayList->collectCommands(0.0f, 0.0f, cmds);
        if (cmds.empty() && displayList->width() <= 0.0f) {
            result.error = "Empty rendered formula";
            return result;
        }

        // Compute tight + unclipped pixel bounds around logical layout box
        float lineAscent = displayList->ascent();
        float lineDescent = displayList->descent();
        float minTotalH = fontSizePx * 0.5f;
        float extraVPad = 0.0f;
        if (lineAscent + lineDescent < minTotalH) {
            extraVPad = (minTotalH - (lineAscent + lineDescent)) * 0.5f;
        }

        float minX = 0.0f;
        float maxX = displayList->width();
        float maxYUp = lineAscent + extraVPad;
        float maxYDown = lineDescent + extraVPad;

        float lastLoadedSize = -1.0f;
        for (const auto &cmd : cmds) {
            if (cmd.isLine) {
                minX = std::min(minX, std::min(cmd.x, cmd.x1));
                maxX = std::max(maxX, std::max(cmd.x, cmd.x1));
                maxYUp = std::max(maxYUp, cmd.y + cmd.thickness * 0.5f);
                maxYDown = std::max(maxYDown, -cmd.y + cmd.thickness * 0.5f);
            } else {
                if (cmd.fontSize != lastLoadedSize) {
                    setFacePixelSize(g_ftFace, cmd.fontSize);
                    lastLoadedSize = cmd.fontSize;
                }
                if (FT_Load_Glyph(g_ftFace, cmd.gid, FT_LOAD_RENDER) == 0) {
                    const FT_GlyphSlot slot = g_ftFace->glyph;
                    if (slot->bitmap.width > 0 && slot->bitmap.rows > 0) {
                        int penX = static_cast<int>(std::lround(cmd.x));
                        int penYUp = static_cast<int>(std::lround(cmd.y));
                        int gx0 = penX + slot->bitmap_left;
                        int gx1 = gx0 + static_cast<int>(slot->bitmap.width);
                        int gyTopUp = penYUp + slot->bitmap_top;
                        int gyBotDown = static_cast<int>(slot->bitmap.rows) - slot->bitmap_top - penYUp;
                        minX = std::min(minX, static_cast<float>(gx0));
                        maxX = std::max(maxX, static_cast<float>(gx1));
                        maxYUp = std::max(maxYUp, static_cast<float>(gyTopUp));
                        maxYDown = std::max(maxYDown, static_cast<float>(gyBotDown));
                    }
                }
            }
        }

        int leftShift = (minX < 0.0f) ? static_cast<int>(std::ceil(-minX)) : 0;
        int ascentPx = std::max(1, static_cast<int>(std::ceil(maxYUp)));
        int descentPx = std::max(0, static_cast<int>(std::ceil(maxYDown)));
        int bmpW = std::max(1, static_cast<int>(std::ceil(maxX)) + leftShift);
        int bmpH = std::max(1, ascentPx + descentPx);

        if (bmpW > 16384 || bmpH > 16384) {
            result.error = "Rendered formula dimensions exceed maximum limit";
            return result;
        }

        result.rgba.assign(static_cast<size_t>(bmpW) * static_cast<size_t>(bmpH) * 4u, 0);

        lastLoadedSize = -1.0f;
        for (const auto &cmd : cmds) {
            if (cmd.isLine) {
                float lx0 = static_cast<float>(leftShift) + cmd.x;
                float lx1 = static_cast<float>(leftShift) + cmd.x1;
                float ly = static_cast<float>(ascentPx) - cmd.y;
                drawHLineAA(result.rgba, bmpW, bmpH, lx0, lx1, ly, cmd.thickness, cmd.color);
            } else {
                if (cmd.fontSize != lastLoadedSize) {
                    setFacePixelSize(g_ftFace, cmd.fontSize);
                    lastLoadedSize = cmd.fontSize;
                }
                if (FT_Load_Glyph(g_ftFace, cmd.gid, FT_LOAD_RENDER) == 0) {
                    const FT_GlyphSlot slot = g_ftFace->glyph;
                    const FT_Bitmap &bmp = slot->bitmap;
                    if (bmp.width == 0 || bmp.rows == 0 || !bmp.buffer) continue;

                    int dstX0 = leftShift + static_cast<int>(std::lround(cmd.x)) + slot->bitmap_left;
                    int dstY0 = ascentPx - static_cast<int>(std::lround(cmd.y)) - slot->bitmap_top;

                    for (unsigned int r = 0; r < bmp.rows; ++r) {
                        int py = dstY0 + static_cast<int>(r);
                        if (py < 0 || py >= bmpH) continue;
                        const uint8_t *srcRow = (bmp.pitch >= 0)
                                                    ? (bmp.buffer + static_cast<int>(r) * bmp.pitch)
                                                    : (bmp.buffer + static_cast<int>(bmp.rows - 1 - r) * (-bmp.pitch));
                        for (unsigned int c = 0; c < bmp.width; ++c) {
                            int px = dstX0 + static_cast<int>(c);
                            if (px < 0 || px >= bmpW) continue;
                            uint8_t cov = 0;
                            if (bmp.pixel_mode == FT_PIXEL_MODE_GRAY) {
                                cov = srcRow[c];
                            } else if (bmp.pixel_mode == FT_PIXEL_MODE_MONO) {
                                cov = ((srcRow[c >> 3] & (0x80u >> (c & 7u))) != 0) ? 255u : 0u;
                            }
                            if (cov > 0) {
                                blendPremulRgba(&result.rgba[(static_cast<size_t>(py) * bmpW + px) * 4u],
                                                cov, cmd.color);
                            }
                        }
                    }
                }
            }
        }

        result.ok = true;
        result.width = bmpW;
        result.height = bmpH;
        result.ascent = static_cast<float>(ascentPx);
        result.descent = static_cast<float>(descentPx);
        return result;
    } catch (const std::exception &e) {
        result.ok = false;
        result.error = e.what();
        result.rgba.clear();
        return result;
    }
}

} // namespace hermesh_math
