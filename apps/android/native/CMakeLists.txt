cmake_minimum_required(VERSION 3.22.1)
project(hermesh_native C CXX)

# libhermeshcore.so and its header, from scripts/build-core.sh (the Gradle build runs it first).
set(CORE_DIR ${CMAKE_CURRENT_SOURCE_DIR}/../build/core)
add_library(hermeshcore SHARED IMPORTED)
set_target_properties(hermeshcore PROPERTIES IMPORTED_LOCATION ${CORE_DIR}/jniLibs/${ANDROID_ABI}/libhermeshcore.so)

# swift-cmark, the Markdown parser iOS has through swift-markdown: the same release (0.9.0, pinned in
# apps/ios/Hermesh.xcodeproj's Package.resolved), built from the same sources as its Swift package builds them.
include(FetchContent)
FetchContent_Declare(
  swift_cmark
  URL https://github.com/swiftlang/swift-cmark/archive/08ddb528923cc1a6527e02b7a1aee9e516ca749a.tar.gz
  URL_HASH SHA256=84bbb47d2c2ef9144786916bdce22b01dd5bd1d724ba0ec7b7b794e94616a73d
)
FetchContent_GetProperties(swift_cmark)
if(NOT swift_cmark_POPULATED)
  FetchContent_Populate(swift_cmark)
endif()
file(GLOB CMARK_SOURCES ${swift_cmark_SOURCE_DIR}/src/*.c ${swift_cmark_SOURCE_DIR}/extensions/*.c)
add_library(cmark STATIC ${CMARK_SOURCES})
target_include_directories(cmark PUBLIC ${swift_cmark_SOURCE_DIR}/src/include ${swift_cmark_SOURCE_DIR}/extensions/include)
target_compile_options(cmark PRIVATE -O2 -w)
set_target_properties(cmark PROPERTIES POSITION_INDEPENDENT_CODE ON)

add_library(hermeshjni SHARED hermesh_jni.c markdown_jni.c office_jni.c)
target_include_directories(hermeshjni PRIVATE ${CORE_DIR}/include)
target_compile_options(hermeshjni PRIVATE -Wall -Werror -O2)
# 16 KB pages (Android 15 and later devices).
target_link_options(hermeshjni PRIVATE -Wl,-z,max-page-size=16384)
target_link_libraries(hermeshjni hermeshcore cmark ${CORE_DIR}/libher_office_mobile.a log android dl m)

# AndroidMath's FreeType and its JNI, which load as libmain.so (scripts/fetch-androidmath.sh fetches them).
set(AM_DIR ${CMAKE_CURRENT_SOURCE_DIR}/../build/androidmath/cpp)
set(FT_DISABLE_ZLIB ON CACHE BOOL "" FORCE)
set(FT_DISABLE_BZIP2 ON CACHE BOOL "" FORCE)
set(FT_DISABLE_PNG ON CACHE BOOL "" FORCE)
set(FT_DISABLE_HARFBUZZ ON CACHE BOOL "" FORCE)
set(FT_DISABLE_BROTLI ON CACHE BOOL "" FORCE)
set(CMAKE_POLICY_VERSION_MINIMUM 3.5)
add_subdirectory(${AM_DIR}/freetype ${CMAKE_CURRENT_BINARY_DIR}/freetype EXCLUDE_FROM_ALL)
set_target_properties(freetype PROPERTIES POSITION_INDEPENDENT_CODE ON)
add_library(main SHARED ${AM_DIR}/freetype_jni.cpp)
target_include_directories(main PRIVATE ${AM_DIR}/freetype/include)
target_compile_options(main PRIVATE -O2 -w)
target_link_options(main PRIVATE -Wl,-z,max-page-size=16384)
target_link_libraries(main freetype log android)
