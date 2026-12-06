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

	xdraw "golang.org/x/image/draw"

	"github.com/anacrolix/dms/dlna/dms"
	"github.com/anacrolix/dms/dmsconfig"
	"github.com/anacrolix/dms/netid"
	"github.com/anacrolix/dms/rrcache"
)

// The server's icon devices show (gui/icons/dms-source.ico's largest).
//
//go:embed "data/dms.png"
var defaultIcon []byte

// dmsConfig is the config file's settings (see dmsconfig.Config).
type dmsConfig = dmsconfig.Config

// loadConfig reads the JSON config file into config: JSON with comments
// (// and /* */) and trailing commas allowed, as JSONC or HuJSON.
func loadConfig(config *dmsConfig, configPath string) {
	unknown, err := dmsconfig.Read(configPath, config)
	if unknown != nil {
		// settings misspelt, or no longer known, are said, then left out
		slog.Error("config", "config_file", configPath, "error", unknown)
	}
	if err != nil {
		slog.Error("config", "config_file", configPath, "error", err)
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

// oldFFprobeCachePaths are where the ffprobe cache was by default before:
// in the user's cache folder (before DataPath), in the home folder (before
// CachePath).
func oldFFprobeCachePaths() []string {
	var paths []string
	if dir, err := os.UserCacheDir(); err == nil {
		paths = append(paths, filepath.Join(dir, "dms", "ffprobe.json"))
	}
	return append(paths, oldHomeFFprobeCachePath())
}

func oldHomeFFprobeCachePath() (path string) {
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
	err := mainErr()
	if err != nil {
		slog.Error("error in main", "error", err)
		os.Exit(1)
	}
}

func mainErr() error {
	path := flag.String("path", config.Path, "browse root path")
	flag.Func("folders", "folder to serve as a top level folder, repeated for each (named: folders in the JSON config)", func(folder string) error {
		config.Folders = append(config.Folders, dmsconfig.Root{Path: folder})
		return nil
	})
	ifName := flag.String("ifname", config.IfName, "specific SSDP network interface")
	http := flag.String("http", config.Http, "http server port")
	friendlyName := flag.String("friendlyName", config.FriendlyName, "server friendly name")
	deviceIcon := flag.String("deviceIcon", config.DeviceIcon, "device defaultIcon")
	deviceIconSizes := flag.String("deviceIconSizes", strings.Join(config.DeviceIconSizes, ","), "comma separated list of icon sizes to advertise, eg 48,128,256. Use 48:512,128:512 format to force actual size.")
	logHeaders := flag.Bool("logHeaders", config.LogHeaders, "log HTTP headers")
	fFprobeCachePath := flag.String("fFprobeCachePath", "", "path to FFprobe cache file (default ffprobe.json in the cache folder)")
	flag.StringVar(&config.CachePath, "cachePath", "", "folder to keep ffprobe's results, thumbnails and subtitles in once made (default cache in the data folder)")
	configFilePath := flag.String("config", "", "json configuration file")
	flag.StringVar(&config.DataPath, "dataPath", "", "folder to keep dms's data in: the cache, bookmarks, the devices seen, transcode logs (default .dms in the home folder)")
	flag.StringVar(&config.BookmarksPath, "bookmarksPath", "", "file to keep where renderers stopped playing videos, Samsung TVs resume from there (default bookmarks.json in the data folder)")
	flag.StringVar(&config.ProfilesPath, "profilesPath", "", "folder of supplied or imported renderer profiles (default \"profiles\" beside the config file, else beside dms)")
	flag.StringVar(&config.SubtitleFallbackCharset, "subtitleFallbackCharset", "", "character set of subtitle files neither UTF-8 nor UTF-16, e.g. windows-1250")
	flag.IntVar(&config.BookmarkMinSeconds, "bookmarkMinSeconds", dms.DefaultBookmarkMinSeconds, "positions under this many seconds remove a bookmark")
	allowedIps := flag.String("allowedIps", "", "allowed ip of clients, separated by comma (default: those of local networks; all: 0.0.0.0/0,::/0)")
	forceTranscodeTo := flag.String("forceTranscodeTo", config.ForceTranscodeTo, "force transcoding to certain format, supported: 'chromecast', 'vp8', 'web'")
	transcodeLogPattern := flag.String("transcodeLogPattern", "", "pattern where to write transcode logs to. The [tsname] placeholder is replaced with the name of the item currently being played. The default is log/[tsname] in the data folder ($HOME/.dms/log/[tsname])")
	flag.BoolVar(&config.NoTranscode, "noTranscode", false, "disable transcoding")
	flag.BoolVar(&config.NoProbe, "noProbe", false, "disable media probing with ffprobe")
	flag.BoolVar(&config.StallEventSubscribe, "stallEventSubscribe", false, "workaround for some bad event subscribers")
	flag.DurationVar(&config.NotifyInterval, "notifyInterval", 30*time.Second, "interval between SSPD announces")
	flag.BoolVar(&config.IgnoreHidden, "ignoreHidden", false, "ignore hidden files and directories")
	flag.BoolVar(&config.IgnoreUnreadable, "ignoreUnreadable", false, "ignore unreadable files and directories")
	ignorePaths := flag.String("ignore", "", "comma separated list of directories to ignore (i.e. thumbnails,thumbs)")
	flag.BoolVar(&config.AllowDynamicStreams, "allowDynamicStreams", false, "activate support for dynamic streams described via .dms.json metadata files")
	flag.TextVar(&config.LogLevel, "logLevel", config.LogLevel, "log level: debug, info, warn or error")

	flag.Parse()
	if flag.NArg() != 0 {
		flag.Usage()
		return fmt.Errorf("%s: %s\n", "unexpected positional arguments", flag.Args())
	}

	logger := slog.Default()

	config.Path, _ = filepath.Abs(*path)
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

	if len(*configFilePath) > 0 {
		loadConfig(config, *configFilePath)
		// Parse AllowedIps from config file if provided
		if config.AllowedIps != "" {
			config.AllowedIpNets = makeIpNets(config.AllowedIps)
		}
	}
	slog.SetLogLoggerLevel(config.LogLevel)
	logger.Info("device icon sizes", "sizes", config.DeviceIconSizes)
	logger.Info("allowed ip nets", "nets", config.AllowedIpNets)
	if config.Folders != nil {
		for _, r := range config.Folders {
			logger.Info("serving folder", "path", r.Path, "name", r.Label)
		}
		if len(config.Folders) == 0 {
			logger.Info("serving no folder")
		}
	} else {
		logger.Info("serving folder", "path", config.Path)
	}
	if config.AllowDynamicStreams {
		logger.Info("dynamic streams ARE allowed")
	}
	where := config.Locate(*configFilePath)
	logger.Info("data", "path", where.Data)
	profilesPath := where.Profiles
	profiles, err := dms.LoadProfiles(profilesPath, config.Profiles)
	if err != nil {
		logger.Error("profiles", "path", profilesPath, "error", err)
	}

	cachePath, ffprobeCachePath := where.Cache, where.FFprobe
	logger.Info("cache", "path", cachePath, "ffprobe", ffprobeCachePath)
	cache := &fFprobeCache{
		c: rrcache.New(64 << 20),
	}
	if err := cache.load(ffprobeCachePath); errors.Is(err, fs.ErrNotExist) && config.FFprobeCachePath == "" && config.CachePath == "" {
		// where it was by default before: read once, saved anew
		for _, old := range oldFFprobeCachePaths() {
			if err = cache.load(old); !errors.Is(err, fs.ErrNotExist) {
				break
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			slog.Info("error loading cache", "error", err)
		}
	} else if err != nil {
		slog.Info("error loading cache", "error", err)
	}

	var bookmarks *dms.Bookmarks
	bookmarksPath := where.Bookmarks
	if config.BookmarksPath == "" && bookmarksPath != "" {
		// where they were by default before DataPath: moved once
		if _, err := os.Stat(bookmarksPath); errors.Is(err, fs.ErrNotExist) {
			if dir, err := os.UserConfigDir(); err == nil {
				old := filepath.Join(dir, "dms", "bookmarks.json")
				if data, err := os.ReadFile(old); err == nil {
					if os.MkdirAll(filepath.Dir(bookmarksPath), 0o755) == nil && os.WriteFile(bookmarksPath, data, 0o644) == nil {
						logger.Info("bookmarks moved", "from", old, "to", bookmarksPath)
					}
				}
			}
		}
	}
	if bookmarksPath != "" {
		var err error
		if bookmarks, err = dms.LoadBookmarks(bookmarksPath, config.BookmarkMinSeconds); err != nil {
			return fmt.Errorf("bookmarks: %w", err)
		}
		logger.Info("bookmarks", "path", bookmarksPath, "min_seconds", config.BookmarkMinSeconds)
	}

	var knownDevices *dms.KnownDevices
	if path := where.Devices; path != "" {
		var err error
		if knownDevices, err = dms.LoadKnownDevices(path); err != nil {
			logger.Error("devices file: not kept", "error", err)
		}
	}

	servingInterface, servingAddr := networksServed(config, logger)
	dmsServer := &dms.Server{
		ServingInterface: servingInterface,
		ServingAddr:      servingAddr,
		Bookmarks:        bookmarks,
		MarkLastPlayed:   config.MarkLastPlayed,
		KnownDevices:     knownDevices,
		Logger:           logger,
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
		RootObjectPath:      filepath.Clean(config.Path),
		Roots:               servedRoots(config.Folders),
		FFProbeCache:        cache,
		LogHeaders:          config.LogHeaders,
		NoTranscode:         config.NoTranscode,
		AllowDynamicStreams: config.AllowDynamicStreams,
		ForceTranscodeTo:    config.ForceTranscodeTo,
		TranscodeLogPattern: where.TranscodeLogPattern,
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
	<-sigs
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

// localNets are the clients allowed by default: those of local networks
// (private, shared and link-local addresses, this computer), not the
// internet's, should dms be reachable from it (a computer with a public
// address and no router, a router letting IPv6 in).
var localNets = "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,169.254.0.0/16,127.0.0.0/8," +
	"fc00::/7,fe80::/10,::1/128"

// makeIpNets are the networks of the comma-separated IPs and CIDR ranges;
// those of local networks for none.
func makeIpNets(s string) []*net.IPNet {
	var nets []*net.IPNet
	if strings.TrimSpace(s) == "" {
		s = localNets
	}
	{
		for _, el := range strings.Split(s, ",") {
			el = strings.TrimSpace(el)
			ip := net.ParseIP(el)

			if ip == nil {
				_, ipnet, err := net.ParseCIDR(el)
				if err == nil {
					nets = append(nets, ipnet)
				} else {
					slog.Info("unable to parse expression", "expression", el)
				}

			} else {
				bits := "/32"
				if ip.To4() == nil {
					bits = "/128"
				}
				_, ipnet, err := net.ParseCIDR(el + bits)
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

// servedRoots are the config's folders as the server takes them (nil:
// none listed, the single folder served; empty: none).
func servedRoots(roots []dmsconfig.Root) []dms.Root {
	if roots == nil {
		return nil
	}
	served := []dms.Root{}
	for _, r := range roots {
		served = append(served, dms.Root{Label: r.Label, Path: r.Path})
	}
	return served
}

// networksServed are dms.Server's ServingInterface and ServingAddr by the
// config (see dmsconfig.Config.Serves): nil for all networks.
func networksServed(config *dmsConfig, logger *slog.Logger) (func(int) bool, func(net.IP) bool) {
	if config.AllowedNetworks == nil {
		return nil, nil
	}
	var w *netid.Watch
	serving := func(index int) bool {
		n, ok := w.Network(index)
		return !ok || config.Serves(n.Router) // !ok: no router
	}
	logNetworks := func() {
		networks, _ := netid.Current()
		for _, n := range networks {
			if config.Serves(n.Router) {
				logger.Info("serving on network", "interface", n.Interface, "router", n.Router)
			} else {
				logger.Info("not serving on network", "interface", n.Interface, "router", n.Router, "gateway", n.Gateway)
			}
		}
	}
	// asked anew each time, announcing, answering or serving: no moment
	// served on a network left (asking costs microseconds to milliseconds)
	w = netid.NewWatch(0, logNetworks)
	return serving, func(ip net.IP) bool {
		if ip == nil || ip.IsLoopback() {
			return true
		}
		index, ok := w.Index(ip)
		return ok && serving(index)
	}
}
