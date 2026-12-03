package remux

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Cache keeps the copies in a folder, makes them one at a time in the
// background and removes the least recently used ones over its size.
type Cache struct {
	Dir string
	// Bytes; 0 for no limit.
	MaxSize int64
	// The ffmpeg command; "ffmpeg" (from PATH) when empty.
	FFmpeg string
	Logger *slog.Logger

	mu      sync.Mutex
	queue   []job // the next first
	pending map[string]bool
	wake    chan struct{}
	start   sync.Once
}

type job struct {
	name  string // the copy's file name in Dir
	input string // the original, a real path
	plan  Plan
}

// Name is the copy's file name for the original at path (as the server
// names it), changed at modTime, of size, under rules: another version of
// the file or other rules, another name.
func Name(path string, size int64, modTime time.Time, rules Rules) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d\x00%s", path, size, modTime.UnixNano(), rules.Key())))
	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if len(base) > 60 {
		base = base[:60]
	}
	return base + "." + hex.EncodeToString(h[:8]) + ".mkv"
}

// Made returns the copy's size if it is made.
func (c *Cache) Made(name string) (size int64, ok bool) {
	fi, err := os.Stat(filepath.Join(c.Dir, name))
	if err != nil {
		return 0, false
	}
	return fi.Size(), true
}

// Use returns the copy's real path if it is made, and marks it used: the
// least recently used copies go first.
func (c *Cache) Use(name string) (string, bool) {
	p := filepath.Join(c.Dir, name)
	if _, err := os.Stat(p); err != nil {
		return "", false
	}
	now := time.Now()
	_ = os.Chtimes(p, now, now)
	return p, true
}

// Want queues the copy unless it is made or queued. urgent puts it first
// (someone is playing it), otherwise last (seen while browsing).
func (c *Cache) Want(name, input string, plan Plan, urgent bool) {
	if _, err := os.Stat(filepath.Join(c.Dir, name)); err == nil {
		return
	}
	c.start.Do(c.init)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending[name] {
		if !urgent {
			return
		}
		for i, j := range c.queue {
			if j.name == name {
				c.queue = append(c.queue[:i], c.queue[i+1:]...)
				break
			}
		}
	}
	j := job{name, input, plan}
	if urgent {
		c.queue = append([]job{j}, c.queue...)
	} else {
		c.queue = append(c.queue, j)
	}
	c.pending[name] = true
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Cache) init() {
	c.pending = make(map[string]bool)
	c.wake = make(chan struct{}, 1)
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	go c.work()
}

func (c *Cache) work() {
	for range c.wake {
		for {
			c.mu.Lock()
			if len(c.queue) == 0 {
				c.mu.Unlock()
				break
			}
			j := c.queue[0]
			c.queue = c.queue[1:]
			c.mu.Unlock()

			c.make(j)

			c.mu.Lock()
			delete(c.pending, j.name)
			c.mu.Unlock()
		}
	}
}

func (c *Cache) make(j job) {
	final := filepath.Join(c.Dir, j.name)
	if _, err := os.Stat(final); err == nil {
		return
	}
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		c.Logger.Error("remux cache folder", "dir", c.Dir, "error", err)
		return
	}
	// the free space first: the copy is about the size of the original
	if fi, err := os.Stat(j.input); err == nil {
		c.evict(fi.Size())
	}
	tmp := final + ".part"
	ffmpeg := c.FFmpeg
	if ffmpeg == "" {
		ffmpeg = "ffmpeg"
	}
	started := time.Now()
	c.Logger.Info("remuxing", "input", j.input, "copy", j.name)
	cmd := exec.Command(ffmpeg, j.plan.FFmpegArgs(j.input, tmp)...)
	hideWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		os.Remove(tmp)
		c.Logger.Error("remuxing failed", "input", j.input, "error", err, "ffmpeg", strings.TrimSpace(string(out)))
		return
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Remove(tmp)
		c.Logger.Error("remux copy", "error", err)
		return
	}
	c.Logger.Info("remuxed", "input", j.input, "copy", j.name, "took", time.Since(started).Round(time.Second))
}

// evict removes the least recently used copies until incoming more bytes
// fit under MaxSize. Unfinished copies (.part) are left alone.
func (c *Cache) evict(incoming int64) {
	if c.MaxSize <= 0 {
		return
	}
	type entry struct {
		path string
		size int64
		used time.Time
	}
	var entries []entry
	var total int64
	_ = filepath.WalkDir(c.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".mkv") {
			return nil
		}
		if fi, err := d.Info(); err == nil {
			entries = append(entries, entry{p, fi.Size(), fi.ModTime()})
			total += fi.Size()
		}
		return nil
	})
	sort.Slice(entries, func(a, b int) bool { return entries[a].used.Before(entries[b].used) })
	for _, e := range entries {
		if total+incoming <= c.MaxSize {
			break
		}
		if os.Remove(e.path) == nil {
			total -= e.size
			c.Logger.Info("remux cache: removed", "copy", filepath.Base(e.path))
		}
	}
}
