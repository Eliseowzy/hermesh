cmake_minimum_required(VERSION 3.16.5)
project(harmonylab C CXX)

if(NOT DEFINED ENV{HERMESH_HARMONY_M0_DIR})
  message(FATAL_ERROR "Set HERMESH_HARMONY_M0_DIR to the directory containing cmark/, core/, freetype/, and rust/")
endif()
set(M0_DIR "$ENV{HERMESH_HARMONY_M0_DIR}")
get_filename_component(REPO_DIR "${CMAKE_CURRENT_LIST_DIR}/../../../../../../.." ABSOLUTE)

# 1. swift-cmark 0.9.0
file(GLOB CMARK_SOURCES "${M0_DIR}/cmark/src/*.c" "${M0_DIR}/cmark/extensions/*.c")
add_library(cmark STATIC ${CMARK_SOURCES})
target_include_directories(cmark PUBLIC "${M0_DIR}/cmark/src/include" "${M0_DIR}/cmark/extensions/include")
target_compile_options(cmark PRIVATE -O2 -w)
set_target_properties(cmark PROPERTIES POSITION_INDEPENDENT_CODE ON)

# 2. FreeType (used with Latin Modern Math OpenType MATH font)
set(FT_DIR "${M0_DIR}/freetype")
set(FT_DISABLE_ZLIB ON CACHE BOOL "" FORCE)
set(FT_DISABLE_BZIP2 ON CACHE BOOL "" FORCE)
set(FT_DISABLE_PNG ON CACHE BOOL "" FORCE)
set(FT_DISABLE_HARFBUZZ ON CACHE BOOL "" FORCE)
set(FT_DISABLE_BROTLI ON CACHE BOOL "" FORCE)
set(CMAKE_POLICY_VERSION_MINIMUM 3.5)
add_subdirectory("${FT_DIR}" "${CMAKE_CURRENT_BINARY_DIR}/freetype" EXCLUDE_FROM_ALL)
set_target_properties(freetype PROPERTIES POSITION_INDEPENDENT_CODE ON)

# 3. Node-API bridge + native benchmarks
add_library(harmonylab SHARED harmonylab_napi.cpp)
target_include_directories(harmonylab PRIVATE
  "${M0_DIR}/core"
  "${REPO_DIR}/apps/mobile/office"
  "${FT_DIR}/include"
)
target_compile_options(harmonylab PRIVATE -O2 -Wall -Wno-unused-function)
target_link_libraries(harmonylab PUBLIC
  cmark
  freetype
  "${M0_DIR}/rust/aarch64-unknown-linux-ohos/release/libher_office_mobile.a"
  libace_napi.z.so
  libace_ndk.z.so
  libnative_window.so
  libnative_media_codecbase.so
  libnative_media_core.so
  libnative_media_vdec.so
  libtime_service_ndk.so
  libhilog_ndk.z.so
)
