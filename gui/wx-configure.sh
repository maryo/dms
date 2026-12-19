#!/bin/bash
# Static wxWidgets builds with only what dms-gui uses, for build.sh: 3.3 for
# GTK 3 and Qt 6, 3.2 for Windows (Debian 12's MinGW is too old for 3.3).
#   gui/wx-configure.sh <wxWidgets 3.3 source> <wxWidgets 3.2 source> <dir>
# installs <dir>/gtk, <dir>/qt, <dir>/msw.
set -euo pipefail
src33=$(realpath "$1") src32=$(realpath "$2") dir=$(realpath -m "$3")
features=(--disable-debug --enable-optimise --disable-sys-libs
  --without-opengl --disable-webview --disable-mediactrl --without-libtiff --without-libjpeg
  --disable-stc --disable-ribbon --disable-propgrid --disable-aui --disable-richtext
  --disable-xrc --disable-html --without-sdl --disable-sound --without-liblzma
  --without-libnotify --disable-svg --without-libmspack --disable-webrequest
  --disable-secretstore --without-libcurl --disable-tests
  --disable-grid --disable-calendar --disable-datepick --disable-timepick --disable-animatectrl
  --disable-wizarddlg --disable-treelist --disable-sockets --disable-ipc --disable-url
  --disable-protocol --disable-fs_inet --disable-help --disable-mshtmlhelp --disable-splash
  --disable-joystick --disable-richtooltip --disable-commandlinkbutton --disable-bannerwindow
  --disable-addremovectrl
  --disable-hyperlink --disable-odcombobox --disable-bmpcombobox
  --disable-fontpicker --disable-colourpicker --disable-filepicker --disable-dirpicker
  --disable-searchctrl --disable-infobar --disable-treebook --disable-toolbook --disable-listbook
  --disable-choicebook --disable-splitter --disable-tipdlg --disable-aboutdlg
  --disable-fontdlg --disable-coldlg --disable-finddlg --disable-numberdlg --disable-printarch
  --disable-postscript --disable-prefseditor --disable-uiactionsim --disable-taskbarbutton
  --disable-notifmsg --disable-mdi --disable-docview --disable-tarstream --disable-fswatcher)
# our fixes to wxWidgets 3.3 (wx-patches, upstream candidates), once
for p in "$(dirname "$(realpath "$0")")"/wx-patches/*.patch; do
  patch -d "$src33" -p1 -R -s -f --dry-run <"$p" >/dev/null 2>&1 || patch -d "$src33" -p1 -s <"$p"
done
size=(CFLAGS="-Os -ffunction-sections -fdata-sections -fPIC" CXXFLAGS="-Os -ffunction-sections -fdata-sections -fPIC")
build() { # name, wx source, configure args...
  local name=$1 src=$2; shift 2
  mkdir -p "$dir/build-$name" && cd "$dir/build-$name" && find . -mindepth 1 -delete
  if env "${size[@]}" "$src/configure" --prefix="$dir/$name" --disable-shared "${features[@]}" "$@" >configure.log 2>&1 &&
    make -j"$(nproc)" >make.log 2>&1 && make install >install.log 2>&1; then
    echo "$name done"
  else
    echo "$name FAILED: $dir/build-$name/*.log"
    tail -20 "$dir/build-$name"/*.log
    return 1
  fi
}
build gtk "$src33" --with-gtk=3 & gtk=$!
build qt "$src33" --with-qt --enable-printarch --enable-postscript & qt=$!
build msw "$src32" --host=x86_64-w64-mingw32 --with-msw & msw=$!
failed=0
for pid in $gtk $qt $msw; do wait "$pid" || failed=1; done
exit $failed
