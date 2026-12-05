package dms

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"math"
	"math/rand"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"github.com/anacrolix/ffprobe"

	"github.com/anacrolix/dms/dlna"
)

// Thumbnails are made by ffmpeg (ffmpegthumbnailer, used before, isn't
// on Windows): a representative frame (ffmpeg's thumbnail filter) from a
// tenth into a video, or the image itself, as JPEG (the default, and what
// the content directory offers: DLNA's JPEG_TN, at most 160×160) or PNG.

// Thumbnail sizes, the box they fit in: DLNA's JPEG_TN (at most 160×160)
// and, with size=sm, a 480×480 box within JPEG_SM (at most 640×480), as
// Jellyfin gives.
const (
	thumbnailSize      = 160
	thumbnailSizeSmall = 480
)

// thumbnailContentFeatures are a JPEG_TN thumbnail's: no seeking, not
// converted, interactive transfer (DLNA's flags for images), as Jellyfin
// gives them.
const thumbnailContentFeatures = "DLNA.ORG_PN=JPEG_TN;DLNA.ORG_OP=00;DLNA.ORG_CI=0;DLNA.ORG_FLAGS=00D00000000000000000000000000000"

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
	box := thumbnailSize
	if r.URL.Query().Get("size") == "sm" {
		box = thumbnailSizeSmall
	}
	img, err := me.thumbnail(filePath, fi, format, box)
	if err != nil {
		me.Logger.Debug("thumbnail", "path", filePath, "error", err)
		w.Header().Set("Content-Type", me.Icons[0].Mimetype)
		http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(me.Icons[0].Bytes))
		return
	}
	w.Header().Set("Content-Type", "image/"+format)
	// DLNA's headers for images, as Jellyfin gives them (an older Samsung
	// TV stretched thumbnails to its tiles without them): the transfer mode
	// asked echoed, and the content features when asked
	if tm := r.Header.Get(dlna.TransferModeDomain); tm != "" {
		w.Header().Set(dlna.TransferModeDomain, tm)
	}
	if r.Header.Get("getContentFeatures.dlna.org") != "" && format == "jpeg" {
		w.Header().Set(dlna.ContentFeaturesDomain, thumbnailContentFeatures)
	}
	http.ServeContent(w, r, "", fi.ModTime(), bytes.NewReader(img))
}

// thumbnail is the file's thumbnail, from ThumbnailCachePath if it was
// made before.
func (me *Server) thumbnail(path string, fi fs.FileInfo, format string, box int) ([]byte, error) {
	_, fullQuality := os.LookupEnv("DMS_THUMBNAIL_FULLQUALITY")
	_, random := os.LookupEnv("DMS_THUMBNAIL_RANDOM")
	var cached string
	if me.ThumbnailCachePath != "" && !random {
		h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%d\x00%d\x00%s\x00%v\x00%d", path, fi.Size(), fi.ModTime().UnixNano(), format, fullQuality, box)))
		cached = filepath.Join(me.ThumbnailCachePath, cacheFileName(path, hex.EncodeToString(h[:8]), format))
		if img, err := os.ReadFile(cached); err == nil {
			return img, nil
		}
	}
	img, err := me.makeThumbnail(path, format, box, fullQuality, random)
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

func (me *Server) makeThumbnail(path, format string, box int, fullQuality, random bool) ([]byte, error) {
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
	// square pixels first: a 720×576 DVD is 16:9 or 4:3, as its sample
	// aspect ratio says
	filter += ",scale='trunc(iw*sar/2)*2':ih,setsar=1"
	if !fullQuality {
		filter += fmt.Sprintf(",scale=%d:%d:force_original_aspect_ratio=decrease", box, box)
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

// thumbnailResolution is the size ("160x68") of the thumbnail of a video or
// image ffprobe saw, fitting the box as makeThumbnail scales it: its
// display aspect ratio (square pixels), scaled down to fit. Empty when
// unknown.
func thumbnailResolution(info *ffprobe.Info, box int) string {
	if info == nil {
		return ""
	}
	for _, st := range info.Streams {
		if st["codec_type"] != "video" {
			continue
		}
		w, err1 := ffprobe.AnyAsFloat64(st["width"])
		h, err2 := ffprobe.AnyAsFloat64(st["height"])
		if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
			continue
		}
		if sar, ok := st["sample_aspect_ratio"].(string); ok {
			var num, den float64
			if _, err := fmt.Sscanf(sar, "%g:%g", &num, &den); err == nil && num > 0 && den > 0 {
				w = math.Trunc(w*num/den/2) * 2
			}
		}
		b := float64(box)
		if w > b || h > b {
			if w/h >= 1 {
				w, h = b, math.Round(b*h/w)
			} else {
				w, h = math.Round(b*w/h), b
			}
		}
		return fmt.Sprintf("%dx%d", int(w), int(h))
	}
	return ""
}
