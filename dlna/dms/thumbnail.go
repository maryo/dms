package dms

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// Thumbnails are made by ffmpeg (ffmpegthumbnailer, used before, isn't
// on Windows): a representative frame (ffmpeg's thumbnail filter) from a
// tenth into a video, or the image itself, as JPEG (the default, and what
// the content directory offers: DLNA's JPEG_TN, at most 160×160) or PNG.

// thumbnailSize is DLNA's JPEG_TN: at most 160×160.
const thumbnailSize = 160

// thumbnailSlots limits the ffmpeg runs at once: renderers ask for the
// thumbnails of a whole folder together.
var thumbnailSlots = make(chan struct{}, 4)

// serveIcon serves the thumbnail of the file in path, c=jpeg (default) or
// c=png; the server's icon if none can be made.
func (me *Server) serveIcon(w http.ResponseWriter, r *http.Request) {
	filePath := me.filePath(r.URL.Query().Get("path"))
	format := r.URL.Query().Get("c")
	if format != "png" {
		format = "jpeg"
	}
	fi, err := fs.Stat(me.FS, filePath)
	if err != nil || !fi.Mode().IsRegular() {
		http.Error(w, "no such object", http.StatusNotFound)
		return
	}
	img, err := me.thumbnail(filePath, fi, format)
	if err != nil {
		me.Logger.Debug("thumbnail", "path", filePath, "error", err)
		w.Header().Set("Content-Type", me.Icons[0].Mimetype)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(me.Icons[0].Bytes))
		return
	}
	w.Header().Set("Content-Type", "image/"+format)
	http.ServeContent(w, r, "", fi.ModTime(), bytes.NewReader(img))
}

// thumbnail is the file's thumbnail, from ThumbnailCachePath if it was
// made before.
func (me *Server) thumbnail(path string, fi fs.FileInfo, format string) ([]byte, error) {
	_, fullQuality := os.LookupEnv("DMS_THUMBNAIL_FULLQUALITY")
	_, random := os.LookupEnv("DMS_THUMBNAIL_RANDOM")
	var cached string
	if me.ThumbnailCachePath != "" && !random {
		h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d\x00%s\x00%v", path, fi.Size(), fi.ModTime().UnixNano(), format, fullQuality)))
		cached = filepath.Join(me.ThumbnailCachePath, hex.EncodeToString(h[:12])+"."+format)
		if img, err := os.ReadFile(cached); err == nil {
			return img, nil
		}
	}
	img, err := me.makeThumbnail(path, format, fullQuality, random)
	if err != nil {
		return nil, err
	}
	if cached != "" {
		if err := os.MkdirAll(me.ThumbnailCachePath, 0o755); err == nil {
			tmp := cached + ".tmp"
			if os.WriteFile(tmp, img, 0o644) == nil {
				os.Rename(tmp, cached)
			}
		}
	}
	return img, nil
}

func (me *Server) makeThumbnail(path, format string, fullQuality, random bool) ([]byte, error) {
	thumbnailSlots <- struct{}{}
	defer func() { <-thumbnailSlots }()

	args := []string{"-nostdin", "-hide_banner", "-loglevel", "error"}
	mime, _ := MimeTypeByPath(me.FS, path)
	if mime.IsVideo() {
		var at time.Duration
		if info, err := me.ffmpegProbe(path); err == nil && info != nil {
			if d, err := info.Duration(); err == nil && d > 0 {
				at = d / 10 // past the opening titles, mostly
				if random {
					at = time.Duration(rand.Int63n(int64(d)))
				}
			}
		}
		args = append(args, "-ss", strconv.FormatFloat(at.Seconds(), 'f', 3, 64))
	}
	args = append(args, "-i", me.realFilePath(path), "-frames:v", "1")
	filter := "thumbnail=25"
	if !mime.IsVideo() {
		filter = "null"
	}
	if !fullQuality {
		filter += fmt.Sprintf(",scale=%d:%d:force_original_aspect_ratio=decrease", thumbnailSize, thumbnailSize)
	}
	args = append(args, "-vf", filter)
	if format == "png" {
		args = append(args, "-c:v", "png")
	} else {
		args = append(args, "-c:v", "mjpeg", "-q:v", "4", "-pix_fmt", "yuvj420p")
	}
	args = append(args, "-f", "image2pipe", "pipe:")

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var out, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	if out.Len() == 0 {
		return nil, fmt.Errorf("ffmpeg: no image")
	}
	return out.Bytes(), nil
}
