# delta-jsonui: Delta's JSON UI layout helper on Perlin's jsonui (MIT, see NOTICE). Built apart from
# Delta's Go code (which stays pure Go) and shipped next to its binaries.
cmake_minimum_required(VERSION 3.25)
project(delta_jsonui CXX)
include(FetchContent)
# Pinned: change only together with a check of the drawn screens (docs/PACKS.md).
# ezchr/jsonui: Perlin's jsonui with Delta's fixes on top (hidden subtrees left unevaluated,
# cached file lookups, filtered small bitmap glyphs), kept as clean commits for upstream.
set(PERLIN_JSONUI_COMMIT 5df0d784483441f778083fb7e84e3102ac01efab)
set(JSONUI_BUILD_TESTS OFF CACHE BOOL "" FORCE)
set(JSONUI_BUILD_TOOLS OFF CACHE BOOL "" FORCE)
set(JSONUI_DOWNLOAD_FONTS OFF CACHE BOOL "" FORCE) # Delta gives it the game's own fonts
if(PERLIN_JSONUI_SOURCE)
  add_subdirectory(${PERLIN_JSONUI_SOURCE} perlin-jsonui)
else()
  FetchContent_Declare(perlin_jsonui GIT_REPOSITORY https://github.com/ezchr/jsonui.git GIT_TAG ${PERLIN_JSONUI_COMMIT})
  FetchContent_MakeAvailable(perlin_jsonui)
endif()
add_executable(delta-jsonui main.cpp)
target_link_libraries(delta-jsonui PRIVATE jsonui)
target_compile_features(delta-jsonui PRIVATE cxx_std_23)
if(NOT MSVC AND NOT DELTA_JSONUI_ZIG)
  target_link_options(delta-jsonui PRIVATE -static-libstdc++ -static-libgcc)
endif()
target_compile_definitions(delta-jsonui PRIVATE PERLIN_JSONUI_COMMIT_STR="${PERLIN_JSONUI_COMMIT}")
