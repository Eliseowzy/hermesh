cmake_minimum_required(VERSION 3.16.5)
project(hermesh_napi C CXX)

set(CMAKE_CXX_STANDARD 17)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

get_filename_component(APP_DIR "${CMAKE_CURRENT_LIST_DIR}/../../../.." ABSOLUTE)
get_filename_component(REPO_DIR "${APP_DIR}/../.." ABSOLUTE)
set(BUILD_DIR "${APP_DIR}/.native-cache")

# 1. Pinned swift-cmark 0.9.0 (populated by scripts/build-core.sh)
file(GLOB CMARK_SOURCES "${BUILD_DIR}/cmark/src/*.c" "${BUILD_DIR}/cmark/extensions/*.c")
add_library(cmark STATIC ${CMARK_SOURCES})
target_include_directories(cmark PUBLIC
  "${BUILD_DIR}/cmark/src/include"
  "${BUILD_DIR}/cmark/extensions/include"
)
target_compile_options(cmark PRIVATE -O2 -w)
set_target_properties(cmark PROPERTIES POSITION_INDEPENDENT_CODE ON)

# 2. FreeType (populated by scripts/build-core.sh)
set(FT_DIR "${BUILD_DIR}/freetype")
set(FT_DISABLE_ZLIB ON CACHE BOOL "" FORCE)
set(FT_DISABLE_BZIP2 ON CACHE BOOL "" FORCE)
set(FT_DISABLE_PNG ON CACHE BOOL "" FORCE)
set(FT_DISABLE_HARFBUZZ ON CACHE BOOL "" FORCE)
set(FT_DISABLE_BROTLI ON CACHE BOOL "" FORCE)
set(CMAKE_POLICY_VERSION_MINIMUM 3.5)
add_subdirectory("${FT_DIR}" "${CMAKE_CURRENT_BINARY_DIR}/freetype" EXCLUDE_FROM_ALL)
set_target_properties(freetype PROPERTIES POSITION_INDEPENDENT_CODE ON)

# 3. Unified Node-API shared library libhermesh_napi.so
add_library(hermesh_napi SHARED
  napi_init.cpp
  core_napi.cpp
  markdown_napi.cpp
  math_engine.cpp
  math_napi.cpp
  office_napi.cpp
  screen_napi.cpp
)

target_include_directories(hermesh_napi PRIVATE
  "${CMAKE_CURRENT_LIST_DIR}"
  "${BUILD_DIR}/core/include"
  "${REPO_DIR}/apps/mobile/office"
  "${FT_DIR}/include"
)

target_compile_options(hermesh_napi PRIVATE -O2 -Wall -Wno-unused-function)

target_link_libraries(hermesh_napi PUBLIC
  cmark
  freetype
  "${BUILD_DIR}/core/libher_office_mobile.a"
  libace_napi.z.so
  libace_ndk.z.so
  libnative_window.so
  libnative_media_codecbase.so
  libnative_media_core.so
  libnative_media_vdec.so
  libtime_service_ndk.so
  libhilog_ndk.z.so
)
