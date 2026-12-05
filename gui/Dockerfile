# What gui/ci.sh needs, as CI has it (Debian 12: its MinGW is too old for
# wxWidgets 3.3, hence 3.2 for Windows):
#   docker build -t dms-gui-build gui
#   docker run --rm -v "$PWD:/src" -w /src dms-gui-build gui/ci.sh
FROM debian:bookworm
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      build-essential pkg-config curl ca-certificates bzip2 zstd libzstd-dev \
      libgtk-3-dev qt6-base-dev qt6-base-dev-tools libgl-dev \
      g++-mingw-w64-x86-64 binutils-mingw-w64-x86-64 >/dev/null && \
    rm -rf /var/lib/apt/lists/*
