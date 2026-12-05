// dms-gui on Linux: one file holding the GTK and the Qt module; the one
// whose toolkit the system has is loaded from memory (Qt first on KDE and
// LXQt, GTK first elsewhere).
#include <dlfcn.h>
#include <sys/mman.h>
#include <unistd.h>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <string>
#include <vector>
#include <zstd.h>

#define EMBED(name, file)                                                     \
  __asm__(".section .rodata\n.global " #name "_start\n.balign 16\n" #name     \
          "_start:\n.incbin \"" file "\"\n.global " #name "_end\n" #name "_end:\n" \
          ".previous\n");                                                     \
  extern "C" const unsigned char name##_start[], name##_end[];

EMBED(gtk, "module-gtk.so.zst")
EMBED(qt, "module-qt.so.zst")

typedef int (*entry_fn)(int, char **);

static entry_fn load(const char *name, const unsigned char *start, const unsigned char *end) {
  // the module is kept compressed (zstd)
  unsigned long long size = ZSTD_getFrameContentSize(start, end - start);
  if (size == ZSTD_CONTENTSIZE_ERROR || size == ZSTD_CONTENTSIZE_UNKNOWN) return nullptr;
  std::vector<unsigned char> data(size);
  if (ZSTD_isError(ZSTD_decompress(data.data(), size, start, end - start))) return nullptr;
  int fd = memfd_create(name, MFD_CLOEXEC);
  if (fd < 0) return nullptr;
  size_t n = data.size();
  for (size_t off = 0; off < n;) {
    ssize_t w = write(fd, data.data() + off, n - off);
    if (w <= 0) return nullptr;
    off += w;
  }
  std::string path = "/proc/self/fd/" + std::to_string(fd);
  void *h = dlopen(path.c_str(), RTLD_NOW | RTLD_LOCAL);
  if (!h) {
    fprintf(stderr, "dms-gui: %s: %s\n", name, dlerror());
    return nullptr;
  }
  return (entry_fn)dlsym(h, "dms_gui_main");
}

int main(int argc, char **argv) {
  const char *de = getenv("XDG_CURRENT_DESKTOP");
  bool qtFirst = de && (strstr(de, "KDE") || strstr(de, "LXQt"));
  const char *force = getenv("DMS_GUI_TOOLKIT"); // gtk or qt, for trying
  if (force) qtFirst = !strcmp(force, "qt");
  entry_fn f = nullptr;
  if (qtFirst) {
    f = load("qt", qt_start, qt_end);
    if (!f) f = load("gtk", gtk_start, gtk_end);
  } else {
    f = load("gtk", gtk_start, gtk_end);
    if (!f) f = load("qt", qt_start, qt_end);
  }
  if (!f) {
    fprintf(stderr, "dms-gui: neither GTK 3 nor Qt 6 found\n");
    return 1;
  }
  return f(argc, argv);
}
