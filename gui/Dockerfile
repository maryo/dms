# What gui/ci.sh needs, as CI has it (Debian 12: its MinGW is too old for
# wxWidgets 3.3, hence 3.2 for Windows); Go for the config library
# (gui/lib):
#   docker build -t dms-gui-build gui
#   docker run --rm -v "$PWD:/src" -w /src dms-gui-build gui/ci.sh
FROM debian:bookworm
RUN apt-get update -qq && DEBIAN_FRONTEND=noninteractive apt-get install -y -qq --no-install-recommends \
      build-essential pkg-config curl ca-certificates bzip2 zstd libzstd-dev \
      libgtk-3-dev qt6-base-dev qt6-base-dev-tools libgl-dev \
      g++-mingw-w64-x86-64 binutils-mingw-w64-x86-64 >/dev/null && \
    rm -rf /var/lib/apt/lists/*
COPY --from=golang:1.24-bookworm /usr/local/go /usr/local/go
ENV PATH=/usr/local/go/bin:$PATH GOTOOLCHAIN=local
