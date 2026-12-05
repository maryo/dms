#!/bin/bash
# Builds dms-gui for releases: wxWidgets (pinned, checked) into $WX_DIR
# (default gui/.wx; kept between builds, a cache in CI), then
# gui/dist/linux/dms-gui and gui/dist/windows/dms-gui.exe. Needs what
# gui/Dockerfile installs.
set -euo pipefail
cd "$(dirname "$0")"
wx_dir=$(realpath -m "${WX_DIR:-.wx}")
wx33=3.3.3 sum33=81b09d6dd9f1ed9301f8c55a968a488d0491f264dc2bab19a7e407ac67009482
wx32=3.2.10 sum32=d66e929569947a4a5920699539089a9bda83a93e5f4917fb313a61f0c344b896

if [[ ! -x $wx_dir/min/gtk/bin/wx-config || ! -x $wx_dir/min/qt/bin/wx-config || ! -x $wx_dir/min/msw/bin/wx-config ]]; then
  mkdir -p "$wx_dir"
  for v in "$wx33:$sum33" "$wx32:$sum32"; do
    version=${v%%:*} sum=${v#*:}
    tarball=$wx_dir/wxWidgets-$version.tar.bz2
    [[ -f $tarball ]] || curl -fsSL -o "$tarball" \
      "https://github.com/wxWidgets/wxWidgets/releases/download/v$version/wxWidgets-$version.tar.bz2"
    echo "$sum  $tarball" | sha256sum -c --quiet
    [[ -d $wx_dir/wxWidgets-$version ]] || tar -xjf "$tarball" -C "$wx_dir"
  done
  ./wx-configure.sh "$wx_dir/wxWidgets-$wx33" "$wx_dir/wxWidgets-$wx32" "$wx_dir/min"
  # only the builds are kept
  rm -rf "$wx_dir"/wxWidgets-* "$wx_dir"/min/build-*
fi

rm -rf dist
WX_GTK=$wx_dir/min/gtk WX_QT=$wx_dir/min/qt ./build.sh dist/linux
WX_MSW=$wx_dir/min/msw ./build.sh dist/windows
