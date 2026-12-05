#!/bin/bash
# Builds dms-gui: for Linux one file holding a GTK 3 and a Qt 6 module, for
# Windows dms-gui.exe. Takes static wxWidgets builds (see wx-configure.sh):
#   WX_GTK=… WX_QT=… WX_MSW=… gui/build.sh [out dir]
# Needs g++, mingw-w64, zstd, GTK 3 and Qt 6 development files.
set -euo pipefail
cd "$(dirname "$0")"
out=$(realpath -m "${1:-dist}")
mkdir -p "$out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
flags=(-std=c++17 -Os -ffunction-sections -fdata-sections)

if [[ -n ${WX_GTK:-} && -n ${WX_QT:-} ]]; then
  for tk in gtk qt; do
    var=WX_${tk^^}
    # wxQt's list has Qt libraries the window doesn't use
    read -ra wx <<<"$("${!var}/bin/wx-config" --cxxflags --libs core,base | tr '\n' ' ' |
      sed -E 's/-lQt6(OpenGL[A-Za-z]*|Test)\b//g')"
    g++ "${flags[@]}" -fPIC -shared -fvisibility=hidden -DDMS_GUI_MODULE app.cpp -o "$tmp/module-$tk.so" \
      "${wx[@]}" -Wl,--gc-sections -Wl,--exclude-libs,ALL -s
    zstd -q -19 "$tmp/module-$tk.so" -o "$tmp/module-$tk.so.zst"
  done
  g++ "${flags[@]}" -I"$tmp" -Wa,-I"$tmp" launcher.cpp -o "$out/dms-gui" -ldl -l:libzstd.a -Wl,--gc-sections -s
  echo "$out/dms-gui"
fi

if [[ -n ${WX_MSW:-} ]]; then
  # shellcheck disable=SC2046
  x86_64-w64-mingw32-windres $("$WX_MSW/bin/wx-config" --cppflags) app.rc -O coff -o "$tmp/app.res.o"
  # shellcheck disable=SC2046
  x86_64-w64-mingw32-g++ "${flags[@]}" app.cpp "$tmp/app.res.o" -o "$out/dms-gui.exe" \
    $("$WX_MSW/bin/wx-config" --cxxflags --libs core,base) -static -static-libgcc -static-libstdc++ -mwindows \
    -Wl,--gc-sections -s
  echo "$out/dms-gui.exe"
fi
