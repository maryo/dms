package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"io/fs"
	"io/ioutil"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/tailscale/hujson"
	xdraw "golang.org/x/image/draw"

	"github.com/anacrolix/dms/dlna/dms"
	"github.com/anacrolix/dms/rrcache"
)

// The server's icon devices show (gui/icons/dms-source.ico's largest).
//
//go:embed "data/dms.png"
var defaultIcon []byte

type dmsConfig struct {
	Path            mediaPaths
	IfName          string
	Http            string
	FriendlyName    string
	DeviceIcon      string
	DeviceIconSizes []string
	LogHeaders      bool
	// The ffprobe cache file; default ffprobe.json in CachePath.
	FFprobeCachePath    string
	NoTranscode         bool
	ForceTranscodeTo    string
	NoProbe             bool
	StallEventSubscribe bool
	NotifyInterval      time.Duration
	IgnoreHidden        bool
	IgnoreUnreadable    bool
	IgnorePaths         []string
	AllowedIps          string       // Comma-separated IPs/CIDRs for JSON config
	AllowedIpNets       []*net.IPNet `json:"-"` // Parsed IP networks, not directly from JSON
	AllowDynamicStreams bool
	TranscodeLogPattern string
	// The user's own renderer profiles (see dms.Profile) by name, besides
	// those in ProfilesPath.
	Profiles json.RawMessage
	// The folder of supplied or imported profiles (see dms.LoadProfiles),
	// relative to the config file's (without one, to dms'); default
	// "profiles".
	ProfilesPath string
	// The character set subtitle files are read in when they aren't UTF-8,
	// nor UTF-16 (with a byte order mark or without), e.g. "windows-1250":
	// it can't be told reliably which 8-bit one it is.
	SubtitleFallbackCharset string
	// The file keeping where renderers stopped playing videos, relative to
	// the config file's. Default: dms/bookmarks.json in the user's config
	// folder (os.UserConfigDir): not in CachePath, as it can't be made again.
	BookmarksPath string
	// Positions under this many seconds remove a bookmark (stopped right at
	// the start, or played to the end).
	BookmarkMinSeconds int
	// The folder of what is kept once made: ffprobe's results (ffprobe.json,
	// unless FFprobeCachePath is given), thumbnails, embedded subtitles of
	// transcoded videos; relative to the config file's. Default: dms in the
	// user's cache folder (os.UserCacheDir).
	CachePath string
}

// load reads the JSON config file: JSON with comments (// and /* */) and
// trailing commas allowed, as JSONC or HuJSON.
func (config *dmsConfig) load(configPath string) {
	data, err := os.ReadFile(configPath)
	if err != nil {
		slog.Info("config error", "config_file", configPath, "error", err)
		return
	}
	data, err = hujson.Standardize(data)
	if err == nil {
		// settings misspelt, or no longer known, are said, then left out
		d := json.NewDecoder(bytes.NewReader(data))
		d.DisallowUnknownFields()
		if err = d.Decode(&config); err != nil && strings.HasPrefix(err.Error(), "json: unknown field") {
			slog.Error("config", "config_file", configPath, "error", err)
			err = json.Unmarshal(data, &config)
		}
	}
	if err != nil {
		slog.Error("config", "config_file", configPath, "error", err)
		return
	}
}

// default config
var config = &dmsConfig{
	IfName:           "",
	Http:             ":1338",
	FriendlyName:     "",
	DeviceIcon:       "",
	DeviceIconSizes:  []string{"48,120,256"},
	LogHeaders:       false,
	ForceTranscodeTo: "",
}

// oldFFprobeCachePath is where the ffprobe cache was by default before
// CachePath.
func oldFFprobeCachePath() (path string) {
	_user, err := user.Current()
	if err != nil {
		slog.Info("error getting current user", "error", err)
		return
	}
	path = filepath.Join(_user.HomeDir, ".dms-ffprobe-cache")
	return
}

type fFprobeCache struct {
	c *rrcache.RRCache
	sync.Mutex
}

func (fc *fFprobeCache) Get(key interface{}) (value interface{}, ok bool) {
	fc.Lock()
	defer fc.Unlock()
	return fc.c.Get(key)
}

func (fc *fFprobeCache) Set(key interface{}, value interface{}) {
	fc.Lock()
	defer fc.Unlock()
	var size int64
	for _, v := range []interface{}{key, value} {
		b, err := json.Marshal(v)
		if err != nil {
			slog.Info("could not marshal value", "value", v, "error", err)
			continue
		}
		size += int64(len(b))
	}
	fc.c.Set(key, value, size)
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "service" {
		if err := serviceCommand(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "dms service:", err)
			if isAccessDenied(err) {
				os.Exit(5) // for a GUI: run it elevated
			}
			os.Exit(1)
		}
		return
	}
	if runAsService() {
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "background" {
		if err := backgroundCommand(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "dms background:", err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "config" {
		if err := configCommand(os.Args[2:], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, "dms config:", err)
			os.Exit(1)
		}
		return
	}
	err := mainErr()
	if err != nil {
		slog.Error("error in main", "error", err)
		os.Exit(1)
	}
}

func mainErr() error {
	path := flag.String("path", config.Path.Single, "browse root path (several, named: the JSON config)")
	ifName := flag.String("ifname", config.IfName, "specific SSDP network interface")
	http := flag.String("http", config.Http, "http server port")
	friendlyName := flag.String("friendlyName", config.FriendlyName, "server friendly name")
	deviceIcon := flag.String("deviceIcon", config.DeviceIcon, "device defaultIcon")
	deviceIconSizes := flag.String("deviceIconSizes", strings.Join(config.DeviceIconSizes, ","), "comma separated list of icon sizes to advertise, eg 48,128,256. Use 48:512,128:512 format to force actual size.")
	logHeaders := flag.Bool("logHeaders", config.LogHeaders, "log HTTP headers")
	fFprobeCachePath := flag.String("fFprobeCachePath", "", "path to FFprobe cache file (default ffprobe.json in the cache folder)")
	flag.StringVar(&config.CachePath, "cachePath", "", "folder to keep ffprobe's results, thumbnails and subtitles in once made (default dms in the user's cache folder)")
	configFilePath := flag.String("config", "", "json configuration file")
	flag.BoolVar(&inBackground, "background", false, "run in the background, as dms background start has it (logs to dms.log, keeps dms.pid beside the config file)")
	flag.BoolVar(&asService, "service", asService, "run as a service, as dms service install has it (on Windows: logs to dms.log beside the config file)")
	flag.StringVar(&config.BookmarksPath, "bookmarksPath", "", "file to keep where renderers stopped playing videos, Samsung TVs resume from there (default dms/bookmarks.json in the user's config folder)")
	flag.StringVar(&config.ProfilesPath, "profilesPath", "", "folder of supplied or imported renderer profiles (default \"profiles\" beside the config file, else beside dms)")
	flag.StringVar(&config.SubtitleFallbackCharset, "subtitleFallbackCharset", "", "character set of subtitle files neither UTF-8 nor UTF-16, e.g. windows-1250")
	flag.IntVar(&config.BookmarkMinSeconds, "bookmarkMinSeconds", dms.DefaultBookmarkMinSeconds, "positions under this many seconds remove a bookmark")
	allowedIps := flag.String("allowedIps", "", "allowed ip of clients, separated by comma")
	forceTranscodeTo := flag.String("forceTranscodeTo", config.ForceTranscodeTo, "force transcoding to certain format, supported: 'chromecast', 'vp8', 'web'")
	transcodeLogPattern := flag.String("transcodeLogPattern", "", "pattern where to write transcode logs to. The [tsname] placeholder is replaced with the name of the item currently being played. The default is $HOME/.dms/log/[tsname]")
	flag.BoolVar(&config.NoTranscode, "noTranscode", false, "disable transcoding")
	flag.BoolVar(&config.NoProbe, "noProbe", false, "disable media probing with ffprobe")
	flag.BoolVar(&config.StallEventSubscribe, "stallEventSubscribe", false, "workaround for some bad event subscribers")
	flag.DurationVar(&config.NotifyInterval, "notifyInterval", 30*time.Second, "interval between SSPD announces")
	flag.BoolVar(&config.IgnoreHidden, "ignoreHidden", false, "ignore hidden files and directories")
	flag.BoolVar(&config.IgnoreUnreadable, "ignoreUnreadable", false, "ignore unreadable files and directories")
	ignorePaths := flag.String("ignore", "", "comma separated list of directories to ignore (i.e. thumbnails,thumbs)")
	flag.BoolVar(&config.AllowDynamicStreams, "allowDynamicStreams", false, "activate support for dynamic streams described via .dms.json metadata files")

	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		return fmt.Errorf("%s: %s\n", "unexpected positional arguments", flag.Args())
	}

	logger := slog.Default()

	config.Path.Single, _ = filepath.Abs(*path)
	config.IfName = *ifName
	config.Http = *http
	config.FriendlyName = *friendlyName
	config.DeviceIcon = *deviceIcon
	config.DeviceIconSizes = strings.Split(*deviceIconSizes, ",")

	config.LogHeaders = *logHeaders
	config.FFprobeCachePath = *fFprobeCachePath
	config.AllowedIpNets = makeIpNets(*allowedIps)
	config.ForceTranscodeTo = *forceTranscodeTo
	config.IgnorePaths = strings.Split(*ignorePaths, ",")
	config.TranscodeLogPattern = *transcodeLogPattern

	if config.TranscodeLogPattern == "" {
		u, err := user.Current()
		if err != nil {
			return fmt.Errorf("unable to resolve current user: %q", err)
		}
		config.TranscodeLogPattern = filepath.Join(u.HomeDir, ".dms", "log", "[tsname]")
	}

	if len(*configFilePath) > 0 {
		config.load(*configFilePath)
		// Parse AllowedIps from config file if provided
		if config.AllowedIps != "" {
			config.AllowedIpNets = makeIpNets(config.AllowedIps)
		}
	}
	// a Windows service logs to dms.log beside its config file
	if logPath := serviceLogPath(); logPath != "" {
		if !filepath.IsAbs(logPath) && *configFilePath != "" {
			logPath = filepath.Join(filepath.Dir(*configFilePath), logPath)
		}
		if err := logToFile(logPath); err != nil {
			logger.Error("log file", "path", logPath, "error", err)
		}
		logger = slog.Default()
	}

	if inBackground && *configFilePath != "" {
		if err := writePID(*configFilePath); err != nil {
			return err
		}
		defer removePID(*configFilePath)
		waitForStop()
	}

	logger.Info("device icon sizes", "sizes", config.DeviceIconSizes)
	logger.Info("allowed ip nets", "nets", config.AllowedIpNets)
	if len(config.Path.Roots) > 0 {
		for _, r := range config.Path.Roots {
			logger.Info("serving folder", "path", r.Path, "name", r.Label)
		}
	} else {
		logger.Info("serving folder", "path", config.Path.Single)
	}
	if config.AllowDynamicStreams {
		logger.Info("dynamic streams ARE allowed")
	}
	profilesPath := config.ProfilesPath
	if profilesPath == "" {
		profilesPath = "profiles"
	}
	if !filepath.IsAbs(profilesPath) {
		// beside the config file, else beside dms, as releases have them
		if *configFilePath != "" {
			profilesPath = filepath.Join(filepath.Dir(*configFilePath), profilesPath)
		} else if exe, err := os.Executable(); err == nil {
			profilesPath = filepath.Join(filepath.Dir(exe), profilesPath)
		}
	}
	profiles, err := dms.LoadProfiles(profilesPath, config.Profiles)
	if err != nil {
		logger.Error("profiles", "path", profilesPath, "error", err)
	}

	cachePath := config.CachePath
	if cachePath == "" {
		if dir, err := os.UserCacheDir(); err == nil {
			cachePath = filepath.Join(dir, "dms")
		} else {
			logger.Error("cache folder", "error", err)
		}
	} else if !filepath.IsAbs(cachePath) && *configFilePath != "" {
		cachePath = filepath.Join(filepath.Dir(*configFilePath), cachePath)
	}
	ffprobeCachePath := config.FFprobeCachePath
	if ffprobeCachePath == "" && cachePath != "" {
		ffprobeCachePath = filepath.Join(cachePath, "ffprobe.json")
	}
	logger.Info("cache", "path", cachePath, "ffprobe", ffprobeCachePath)
	cache := &fFprobeCache{
		c: rrcache.New(64 << 20),
	}
	if err := cache.load(ffprobeCachePath); errors.Is(err, fs.ErrNotExist) && config.FFprobeCachePath == "" {
		// where it was by default before CachePath: read once, saved anew
		err = cache.load(oldFFprobeCachePath())
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Info("error loading cache", "error", err)
		}
	} else if err != nil {
		slog.Info("error loading cache", "error", err)
	}

	var bookmarks *dms.Bookmarks
	bookmarksPath := config.BookmarksPath
	if bookmarksPath == "" {
		if dir, err := os.UserConfigDir(); err == nil {
			bookmarksPath = filepath.Join(dir, "dms", "bookmarks.json")
		} else {
			logger.Error("bookmarks: no config folder; not kept", "error", err)
		}
	} else if !filepath.IsAbs(bookmarksPath) && *configFilePath != "" {
		bookmarksPath = filepath.Join(filepath.Dir(*configFilePath), bookmarksPath)
	}
	if bookmarksPath != "" {
		var err error
		if bookmarks, err = dms.LoadBookmarks(bookmarksPath, config.BookmarkMinSeconds); err != nil {
			return fmt.Errorf("bookmarks: %w", err)
		}
		logger.Info("bookmarks", "path", bookmarksPath, "min_seconds", config.BookmarkMinSeconds)
	}

	var knownDevices *dms.KnownDevices
	if path := knownDevicesPath(*configFilePath); path != "" {
		var err error
		if knownDevices, err = dms.LoadKnownDevices(path); err != nil {
			logger.Error("devices file: not kept", "error", err)
		}
	}

	dmsServer := &dms.Server{
		Bookmarks:    bookmarks,
		KnownDevices: knownDevices,
		Logger:       logger,
		Interfaces: func(ifName string) (ifs []net.Interface) {
			var err error
			if ifName == "" {
				ifs, err = net.Interfaces()
			} else {
				var if_ *net.Interface
				if_, err = net.InterfaceByName(ifName)
				if if_ != nil {
					ifs = append(ifs, *if_)
				}
			}
			if err != nil {
				slog.Error("error getting network interfaces", "error", err)
				os.Exit(1)
			}
			var tmp []net.Interface
			for _, if_ := range ifs {
				if if_.Flags&net.FlagUp == 0 || if_.MTU <= 0 {
					continue
				}
				tmp = append(tmp, if_)
			}
			ifs = tmp
			return
		}(config.IfName),
		HTTPConn: func() net.Listener {
			network := "tcp"
			host, _, err := net.SplitHostPort(config.Http)
			if err != nil {
				slog.Error("error parsing http address", "error", err)
				os.Exit(1)
			}
			if ip := net.ParseIP(host); ip != nil {
				if ip.To4() != nil {
					network = "tcp4"
				} else {
					network = "tcp6"
				}
			}
			conn, err := net.Listen(network, config.Http)
			if err != nil {
				slog.Error("error starting http listener", "error", err)
				os.Exit(1)
			}
			return conn
		}(),
		FriendlyName:        config.FriendlyName,
		RootObjectPath:      filepath.Clean(config.Path.Single),
		Roots:               config.Path.Roots,
		FFProbeCache:        cache,
		LogHeaders:          config.LogHeaders,
		NoTranscode:         config.NoTranscode,
		AllowDynamicStreams: config.AllowDynamicStreams,
		ForceTranscodeTo:    config.ForceTranscodeTo,
		TranscodeLogPattern: config.TranscodeLogPattern,
		NoProbe:             config.NoProbe,
		Icons: func() []dms.Icon {
			var icons []dms.Icon
			for _, size := range config.DeviceIconSizes {
				s := strings.Split(size, ":")
				if len(s) != 1 && len(s) != 2 {
					slog.Error("bad device icon size", "size", size)
					os.Exit(1)
				}
				advertisedSize, err := strconv.Atoi(s[0])
				if err != nil {
					slog.Error("bad device icon size", "size", size, "error", err)
					os.Exit(1)
				}
				actualSize := advertisedSize
				if len(s) == 2 {
					// Force actual icon size to be different from advertised
					actualSize, err = strconv.Atoi(s[1])
					if err != nil {
						slog.Error("bad device icon size", "size", size, "error", err)
						os.Exit(1)
					}
				}
				icons = append(icons, dms.Icon{
					Width:    advertisedSize,
					Height:   advertisedSize,
					Depth:    24,
					Mimetype: "image/png",
					Bytes:    readIcon(config.DeviceIcon, uint(actualSize)),
				})
				if advertisedSize <= 120 {
					// as MiniDLNA has them too: TVs may show only JPEG
					// icons in places (Samsung's large tiles)
					icons = append(icons, dms.Icon{
						Width:    advertisedSize,
						Height:   advertisedSize,
						Depth:    24,
						Mimetype: "image/jpeg",
						Bytes:    readIconJPEG(config.DeviceIcon, uint(actualSize)),
					})
				}
			}
			return icons
		}(),
		StallEventSubscribe:     config.StallEventSubscribe,
		NotifyInterval:          config.NotifyInterval,
		IgnoreHidden:            config.IgnoreHidden,
		IgnoreUnreadable:        config.IgnoreUnreadable,
		IgnorePaths:             config.IgnorePaths,
		AllowedIpNets:           config.AllowedIpNets,
		Profiles:                profiles,
		SubtitleFallbackCharset: config.SubtitleFallbackCharset,
		ThumbnailCachePath:      subfolder(cachePath, "thumbnails"),
		SubtitleCachePath:       subfolder(cachePath, "subtitles"),
	}
	if err := dmsServer.Init(); err != nil {
		slog.Error("error initing dms server", "error", err)
		os.Exit(1)
	}
	go func() {
		if err := dmsServer.Run(); err != nil {
			slog.Error("error running dms server", "error", err)
			os.Exit(1)
		}
	}()
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, os.Interrupt, syscall.SIGTERM)
	select {
	case <-sigs:
	case <-stopServer: // the service stopped
	}
	err = dmsServer.Close()
	if err != nil {
		slog.Error("error closing dms server", "error", err)
		os.Exit(1)
	}
	if err := cache.save(ffprobeCachePath); err != nil {
		slog.Info("error saving cache", "error", err)
	}
	return nil
}

func (cache *fFprobeCache) load(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	var items []dms.FfprobeCacheItem
	err = dec.Decode(&items)
	if err != nil {
		return err
	}
	added := 0
	for _, item := range items {
		// failed probes are tried again after a restart: the file, or dms,
		// may have been fixed since
		if item.Value == nil || len(item.Value.Streams) == 0 {
			continue
		}
		cache.Set(item.Key, item.Value)
		added++
	}
	slog.Info("added items from cache", "count", added, "skipped_failed", len(items)-added)
	return nil
}

func (cache *fFprobeCache) save(path string) error {
	cache.Lock()
	items := cache.c.Items()
	cache.Unlock()
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	err = enc.Encode(items)
	f.Close()
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	// os.Rename replaces the file on Windows too (MoveFileEx with
	// MOVEFILE_REPLACE_EXISTING), so the cache is never missing on disk.
	err = os.Rename(f.Name(), path)
	if err == nil {
		slog.Info("saved cache", "count", len(items))
	} else {
		os.Remove(f.Name())
	}
	return err
}

func getIconReader(path string) (io.ReadCloser, error) {
	if path == "" {
		return ioutil.NopCloser(bytes.NewReader(defaultIcon)), nil
	}
	return os.Open(path)
}

func readIcon(path string, size uint) []byte {
	r, err := getIconReader(path)
	if err != nil {
		panic(err)
	}
	defer r.Close()
	imageData, _, err := image.Decode(r)
	if err != nil {
		panic(err)
	}
	return resizeImage(imageData, size)
}

// readIconJPEG is the icon as a JPEG, on white where it is transparent.
func readIconJPEG(path string, size uint) []byte {
	img, _, err := image.Decode(bytes.NewReader(readIcon(path, size)))
	if err != nil {
		panic(err)
	}
	flat := image.NewRGBA(img.Bounds())
	draw.Draw(flat, flat.Bounds(), image.White, image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
	var buff bytes.Buffer
	jpeg.Encode(&buff, flat, &jpeg.Options{Quality: 90})
	return buff.Bytes()
}

func resizeImage(imageData image.Image, size uint) []byte {
	// x/image/draw clamps what its filter overshoots; nfnt/resize's
	// Lanczos wrapped it round on light edges (dark and coloured dots)
	img := image.NewRGBA(image.Rect(0, 0, int(size), int(size)))
	xdraw.CatmullRom.Scale(img, img.Bounds(), imageData, imageData.Bounds(), xdraw.Src, nil)
	var buff bytes.Buffer
	png.Encode(&buff, img)
	return buff.Bytes()
}

func makeIpNets(s string) []*net.IPNet {
	var nets []*net.IPNet
	if len(s) < 1 {
		_, ipnet, _ := net.ParseCIDR("0.0.0.0/0")
		nets = append(nets, ipnet)
		_, ipnet, _ = net.ParseCIDR("::/0")
		nets = append(nets, ipnet)
	} else {
		for _, el := range strings.Split(s, ",") {
			ip := net.ParseIP(el)

			if ip == nil {
				_, ipnet, err := net.ParseCIDR(el)
				if err == nil {
					nets = append(nets, ipnet)
				} else {
					slog.Info("unable to parse expression", "expression", el)
				}

			} else {
				_, ipnet, err := net.ParseCIDR(el + "/32")
				if err == nil {
					nets = append(nets, ipnet)
				} else {
					slog.Info("unable to parse ip", "ip", el)
				}
			}
		}
	}
	return nets
}

// subfolder is the folder in dir; "" without dir.
func subfolder(dir, name string) string {
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, name)
}
