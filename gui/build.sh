#!/bin/bash
# Builds dms-gui: for Linux one file holding a GTK 3 and a Qt 6 module, for
# Windows dms-gui.exe. Takes static wxWidgets builds (see wx-configure.sh):
#   WX_GTK=… WX_QT=… WX_MSW=… gui/build.sh [out dir]
# Needs g++, mingw-w64, zstd, GTK 3 and Qt 6 development files, Go.
set -euo pipefail
cd "$(dirname "$0")"
out=$(realpath -m "${1:-dist}")
mkdir -p "$out"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
flags=(-std=c++17 -Os -ffunction-sections -fdata-sections)

# the config library (gui/lib, Go) as a C archive: $1 GOOS, $2 C compiler
golib() {
  (cd .. && CGO_ENABLED=1 GOOS=$1 GOARCH=amd64 CC=$2 go build -buildmode=c-archive -trimpath -ldflags="-s -w" \
    -o "$tmp/dmscfg-$1.a" ./gui/lib)
}

if [[ -n ${WX_GTK:-} && -n ${WX_QT:-} ]]; then
  for tk in gtk qt; do
    var=WX_${tk^^}
    # wxQt's list has Qt libraries the window doesn't use
    read -ra wx <<<"$("${!var}/bin/wx-config" --cxxflags --libs core,base | tr '\n' ' ' |
      sed -E 's/-lQt6(OpenGL[A-Za-z]*|Test)\b//g')"
    # the Qt module draws a few things with Qt itself
    qt=()
    [[ $tk == qt ]] && read -ra qt <<<"$(pkg-config --cflags Qt6Widgets)"
    g++ "${flags[@]}" "${qt[@]}" -fPIC -shared -fvisibility=hidden -DDMS_GUI_MODULE app.cpp -o "$tmp/module-$tk.so" \
      "${wx[@]}" -Wl,--gc-sections -Wl,--exclude-libs,ALL -s
    zstd -q -19 "$tmp/module-$tk.so" -o "$tmp/module-$tk.so.zst"
  done
  # the library in the launcher, its functions exported to the modules
  # (the launcher calls none of them: pulled in by name)
  golib linux gcc
  read -ra pull <<<"$(sed -n 's/^extern [^(]* \(dmscfg_[a-z_]*\)(.*/-Wl,-u,\1/p' "$tmp/dmscfg-linux.h" | tr '\n' ' ')"
  g++ "${flags[@]}" -I"$tmp" -Wa,-I"$tmp" launcher.cpp "${pull[@]}" "$tmp/dmscfg-linux.a" -o "$out/dms-gui" -ldl \
    -l:libzstd.a -lpthread -Wl,--export-dynamic-symbol='dmscfg_*' -Wl,--gc-sections -s
  echo "$out/dms-gui"
fi

if [[ -n ${WX_MSW:-} ]]; then
  # WinSW for .NET Framework 4.6.2 (in Windows 10 and 11), pinned, checked,
  # kept in .winsw
  winsw=.winsw/WinSW-2.14.2.NET462.exe
  if [[ ! -f $winsw ]]; then
    mkdir -p .winsw
    curl -fsSL -o "$winsw.tmp" https://github.com/winsw/winsw/releases/download/v2.14.2/WinSW.NET462.exe
    mv "$winsw.tmp" "$winsw"
  fi
  echo "362b15af2f8914e56f79b47f464b3ed3b51e11c7aba13a3d33cb536e7e0cdb69  $winsw" | sha256sum -c --quiet
  cp "$winsw" "$tmp/winsw.exe"
  # shellcheck disable=SC2046
  x86_64-w64-mingw32-windres $("$WX_MSW/bin/wx-config" --cppflags) --include-dir "$tmp" app.rc -O coff -o "$tmp/app.res.o"
  # shellcheck disable=SC2046
  golib windows x86_64-w64-mingw32-gcc
  x86_64-w64-mingw32-g++ "${flags[@]}" app.cpp "$tmp/app.res.o" "$tmp/dmscfg-windows.a" -o "$out/dms-gui.exe" \
    $("$WX_MSW/bin/wx-config" --cxxflags --libs core,base) -lws2_32 -lwinmm -lntdll \
    -static -static-libgcc -static-libstdc++ -mwindows \
    -Wl,--gc-sections -s
  echo "$out/dms-gui.exe"
fi
