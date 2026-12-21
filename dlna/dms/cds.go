package dms

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"

	"github.com/anacrolix/ffprobe"

	"github.com/anacrolix/dms/dlna"
	"github.com/anacrolix/dms/misc"
	"github.com/anacrolix/dms/upnp"
	"github.com/anacrolix/dms/upnpav"
)

const dmsMetadataSuffix = ".dms.json"

type contentDirectoryService struct {
	*Server
	upnp.Eventing
}

func (cds *contentDirectoryService) updateIDString() string {
	return fmt.Sprintf("%d", uint32(os.Getpid()))
}

type dmsDynamicStreamResource struct {
	// (optional) DLNA profile name to include in the response e.g. MPEG_PS_PAL
	DlnaProfileName string
	// (optional) DLNA.ORG_FLAGS if you need to override the default (8D500000000000000000000000000000)
	DlnaFlags string
	// required: mime type, e.g. video/mpeg
	MimeType string
	// (optional) resolution, e.g. 640x360
	Resolution string
	// (optional) bitrate, e.g. 721
	Bitrate uint
	// required: OS command to generate this resource on the fly
	Command string
}

type dmsDynamicMediaItem struct {
	// (optional) Title of this media item. Defaults to the filename, if omitted
	Title string
	// (optional) Type of media. Allowed values: "audio", "video". Defaults to video if omitted
	Type string
	// (optional) duration, e.g. 0:21:37.922
	Duration string
	// required: an array of available versions
	Resources []dmsDynamicStreamResource
}

func readDynamicStream(fsys fs.FS, metadataPath string) (*dmsDynamicMediaItem, error) {
	bytes, err := fs.ReadFile(fsys, metadataPath)
	if err != nil {
		return nil, err
	}
	var re dmsDynamicMediaItem
	err = json.Unmarshal(bytes, &re)
	if err != nil {
		return nil, err
	}
	return &re, nil
}

func (me *contentDirectoryService) cdsObjectDynamicStreamToUpnpavObject(cdsObject object, fileInfo fs.FileInfo, host, userAgent string) (ret interface{}, err error) {
	// at this point we know that entryFilePath points to a .dms.json file; slurp and parse
	dmsMediaItem, err := readDynamicStream(me.FS, cdsObject.FilePath())
	if err != nil {
		me.Logger.Info("file ignored", "path", cdsObject.FilePath(), "error", err)
		return
	}

	obj := upnpav.Object{
		ID:         cdsObject.ID(),
		Restricted: 1,
		ParentID:   cdsObject.ParentID(),
	}
	iconURI := (&url.URL{
		Scheme: "http",
		Host:   host,
		Path:   iconPath,
		RawQuery: url.Values{
			"path": {cdsObject.Path},
		}.Encode(),
	}).String()
	obj.Icon = iconURI
	// TODO(anacrolix): This might not be necessary due to item res image
	// element.
	obj.AlbumArtURI = &upnpav.AlbumArtURI{URL: iconURI}

	switch dmsMediaItem.Type {
	case "video":
		obj.Class = "object.item.videoItem"
	case "audio":
		obj.Class = "object.item.audioItem"
	default:
		obj.Class = "object.item.videoItem"
	}

	obj.Title = dmsMediaItem.Title
	if obj.Title == "" {
		obj.Title = strings.TrimSuffix(fileInfo.Name(), dmsMetadataSuffix)
	}
	obj.Date = upnpav.Timestamp{Time: fileInfo.ModTime()}

	item := upnpav.Item{
		Object: obj,
		// Capacity: 1 for icon, plus resources.
		Res: make([]upnpav.Resource, 0, 1+len(dmsMediaItem.Resources)),
	}
	for i, dmsStream := range dmsMediaItem.Resources {
		// default flags borrowed from Serviio: DLNA_ORG_FLAG_SENDER_PACED | DLNA_ORG_FLAG_S0_INCREASE | DLNA_ORG_FLAG_SN_INCREASE | DLNA_ORG_FLAG_STREAMING_TRANSFER_MODE | DLNA_ORG_FLAG_BACKGROUND_TRANSFERT_MODE | DLNA_ORG_FLAG_DLNA_V15
		flags := "8D500000000000000000000000000000"
		if dmsStream.DlnaFlags != "" {
			flags = dmsStream.DlnaFlags
		}
		item.Res = append(item.Res, upnpav.Resource{
			URL: (&url.URL{
				Scheme: "http",
				Host:   host,
				Path:   resPath,
				RawQuery: url.Values{
					"path":  {cdsObject.Path},
					"index": {strconv.Itoa(i)},
				}.Encode(),
			}).String(),
			ProtocolInfo: fmt.Sprintf("http-get:*:%s:%s", dmsStream.MimeType, dlna.ContentFeatures{
				ProfileName:     dmsStream.DlnaProfileName,
				SupportRange:    false,
				SupportTimeSeek: false,
				Transcoded:      true,
				Flags:           flags,
			}.String()),
			Bitrate:    dmsStream.Bitrate,
			Duration:   dmsMediaItem.Duration,
			Resolution: dmsStream.Resolution,
		})
	}

	// and an icon
	item.Res = append(item.Res, upnpav.Resource{
		URL: (&url.URL{
			Scheme: "http",
			Host:   host,
			Path:   iconPath,
			RawQuery: url.Values{
				"path": {cdsObject.Path},
				"c":    {"jpeg"},
			}.Encode(),
		}).String(),
		ProtocolInfo: "http-get:*:image/jpeg:" + thumbnailContentFeatures,
	})

	ret = item
	return
}

// browseClient is the renderer browsing.
type browseClient struct {
	profile *Profile
	device  string // its UUID (see Server.deviceID), "" if unknown
}

// Turns the given entry and DMS host into a UPnP object. A nil object is
// returned if the entry is not of interest.
// titleFor is the file's title as the renderer is shown it: marked if it
// is what it played last in its folder (see MarkLastPlayed).
func (me *contentDirectoryService) titleFor(title string, o object, client *browseClient) string {
	if me.MarkLastPlayed && client != nil && me.Bookmarks.lastPlayed(client.device, o.Path) {
		return markTitle(title)
	}
	return title
}

func (me *contentDirectoryService) cdsObjectToUpnpavObject(
	cdsObject object,
	fileInfo fs.FileInfo,
	host, userAgent string,
	client *browseClient,
) (ret interface{}, err error) {
	profile := client.profile
	entryFilePath := cdsObject.FilePath()
	ignored, err := me.IgnorePath(entryFilePath)
	if err != nil {
		return
	}
	if ignored {
		return
	}
	isDmsMetadata := strings.HasSuffix(entryFilePath, dmsMetadataSuffix)
	if !fileInfo.IsDir() && me.AllowDynamicStreams && isDmsMetadata {
		return me.cdsObjectDynamicStreamToUpnpavObject(cdsObject, fileInfo, host, userAgent)
	}

	obj := upnpav.Object{
		ID:         cdsObject.ID(),
		Restricted: 1,
		ParentID:   cdsObject.ParentID(),
	}
	if fileInfo.IsDir() {
		obj.Class = "object.container.storageFolder"
		obj.Title = fileInfo.Name()
		// marked first: TVs sorting by title put it at the top too
		if me.MarkLastPlayed && client != nil && path.Dir(path.Clean(cdsObject.Path)) != "." &&
			me.Bookmarks.lastPlayed(client.device, cdsObject.Path) {
			obj.Title = LastPlayedMark + " " + obj.Title
		}
		childCount := me.objectChildCount(cdsObject)
		if childCount != 0 {
			ret = upnpav.Container{Object: obj, ChildCount: childCount}
		}
		return
	}
	if !fileInfo.Mode().IsRegular() {
		me.Logger.Info("ignored: non-regular file", "path", cdsObject.FilePath())
		return
	}
	mimeType, err := MimeTypeByPath(me.FS, entryFilePath)
	if err != nil {
		return
	}
	if !mimeType.IsMedia() {
		if isDmsMetadata {
			me.Logger.Debug(
				"ignored: enable support for dynamic streams via the -allowDynamicStreams command line flag",
				"path", cdsObject.FilePath())
		} else {
			me.Logger.Debug("ignored: non-media file", "path", cdsObject.FilePath(), "mime_type", mimeType)
		}
		return
	}
	iconURI := (&url.URL{
		Scheme: "http",
		Host:   host,
		Path:   iconPath,
		RawQuery: url.Values{
			"path": {cdsObject.Path},
		}.Encode(),
	}).String()
	obj.Icon = iconURI
	// A bigger picture, JPEG_SM, as Jellyfin gives: an older Samsung TV
	// stretches the small one (JPEG_TN, in a 160×160 box) to a square.
	obj.AlbumArtURI = &upnpav.AlbumArtURI{
		ProfileID: "JPEG_SM",
		URL: (&url.URL{
			Scheme: "http",
			Host:   host,
			Path:   iconPath,
			RawQuery: url.Values{
				"path": {cdsObject.Path},
				"c":    {"jpeg"},
				"size": {"sm"},
			}.Encode(),
		}).String(),
	}
	obj.Class = "object.item." + mimeType.Type() + "Item"
	var (
		ffInfo        *ffprobe.Info
		nativeBitrate uint
		resDuration   string
	)
	if !me.NoProbe {
		var probeErr error
		ffInfo, probeErr = me.ffmpegProbe(entryFilePath)
		switch probeErr {
		case nil:
			if ffInfo != nil {
				nativeBitrate, _ = ffInfo.Bitrate()
				if d, err := ffInfo.Duration(); err == nil {
					resDuration = misc.FormatDurationSexagesimal(d)
				}
			}
		case ffprobe.ExeNotFound:
		default:
			me.Logger.Info("error probing", "path", entryFilePath, "error", probeErr)
		}
	}
	if obj.Title == "" {
		obj.Title = fileInfo.Name()
	}
	// marked for the title shown, not for the bookmark's (dcmInfo's)
	shownTitle := me.titleFor(obj.Title, cdsObject, client)
	resolution := func() string {
		if ffInfo != nil {
			for _, strm := range ffInfo.Streams {
				if strm["codec_type"] != "video" {
					continue
				}
				width, err := ffprobe.AnyAsFloat64(strm["width"])
				if err != nil {
					continue
				}
				height, err := ffprobe.AnyAsFloat64(strm["height"])
				if err != nil {
					continue
				}
				return fmt.Sprintf("%.0fx%.0f", width, height)
			}
		}
		return ""
	}()
	item := upnpav.Item{
		Object: obj,
		// Capacity: 1 for raw, 1 for icon, plus transcodes.
		Res: make([]upnpav.Resource, 0, 2+len(transcodes)),
	}
	item.Title = shownTitle
	resQuery := url.Values{"path": {cdsObject.Path}}
	if profile.Name != "" && (mimeType.IsVideo() || mimeType.IsAudio()) {
		// The renderer may not send its User-Agent when it fetches the
		// file, so the profile goes in the URL.
		resQuery.Set("profile", profile.Name)
	}
	// For a renderer whose profile says it doesn't play the file, only the
	// transcode: offered the file too, an older Samsung TV took the file,
	// which it can seek in by bytes.
	plan, transcoded := me.planTranscode(entryFilePath, profile)
	transcoded = transcoded && mimeType.IsVideo()
	if transcoded {
		var size, rate int64
		switch {
		case profile.Matroska():
			plan = byteSeekPlan(profile, plan)
			rate = matroskaRate(profile, plan)
			size = matroskaLayout(profile, plan).Size
		case profile.SeeksByBytes():
			plan = byteSeekPlan(profile, plan)
			rate = muxRate(profile, plan)
			size = byteSeekSize(rate, plan.duration)
		}
		item.Res = append(item.Res, profileTranscodeResource(host, resQuery, profile,
			plan.dlnaProfileName(), resolution, resDuration, size, rate))
	} else {
		item.Res = append(item.Res, upnpav.Resource{
			URL: (&url.URL{
				Scheme:   "http",
				Host:     host,
				Path:     resPath,
				RawQuery: resQuery.Encode(),
			}).String(),
			ProtocolInfo: fmt.Sprintf("http-get:*:%s:%s", me.mimeTypeFor(profile, entryFilePath, mimeType), dlna.ContentFeatures{
				SupportRange: true,
			}.String()),
			Bitrate:    nativeBitrate,
			Duration:   resDuration,
			Size:       uint64(fileInfo.Size()),
			Resolution: resolution,
		})
	}
	if mimeType.IsVideo() {
		item.SecDcmInfo = me.dcmInfo(client.device, cdsObject.Path, obj.Title)
		// the generic transcodes, only for renderers whose profile doesn't
		// say what they play: one whose profile does is given the file or the
		// profile's transcode
		if !me.NoTranscode && !transcoded && len(profile.Supported) == 0 {
			item.Res = append(item.Res, transcodeResources(host, cdsObject.Path, resolution, resDuration)...)
		}
		captions := me.captionsFor(cdsObject.Path, transcoded, profile)
		if transcoded && profile.Matroska() {
			captions = nil // all in the Matroska transcode
		} else if transcoded && plan.burnsIn() {
			if plan.burnText != nil {
				me.prefetchEmbeddedCaptions([]caption{*plan.burnText})
			}
			captions = nil // subtitles burnt into the video: no others over them
		}
		me.prefetchEmbeddedCaptions(captions)
		for i, c := range captions {
			u := me.captionURL(host, cdsObject.Path, i, resQuery.Get("profile"), c.captionType())
			item.Res = append(item.Res, upnpav.Resource{
				URL:          u,
				ProtocolInfo: "http-get:*:text/" + c.captionType() + ":*",
			})
			item.SecCaptionInfoEx = append(item.SecCaptionInfoEx, upnpav.SecCaptionInfo{Type: c.captionType(), URL: u})
		}
	}
	if mimeType.IsVideo() || mimeType.IsImage() {
		item.Res = append(item.Res, upnpav.Resource{
			URL: (&url.URL{
				Scheme: "http",
				Host:   host,
				Path:   iconPath,
				RawQuery: url.Values{
					"path": {cdsObject.Path},
					"c":    {"jpeg"},
				}.Encode(),
			}).String(),
			ProtocolInfo: "http-get:*:image/jpeg:" + thumbnailContentFeatures,
			Resolution:   thumbnailResolution(ffInfo, thumbnailSize),
		})
	}
	ret = item
	return
}

// Returns all the upnpav objects in a directory.
func (me *contentDirectoryService) readContainer(
	o object,
	host, userAgent string,
	client *browseClient,
) (ret []interface{}, err error) {
	sfis := sortableFileInfoSlice{
		// TODO(anacrolix): Dig up why this special cast was added.
		FoldersLast: strings.Contains(userAgent, `AwoX/1.1`),
	}
	sfis.fileInfoSlice, err = o.readDir(me.FS)
	if err != nil {
		return
	}
	top := path.Clean(o.Path) == "."
	sort.Sort(sfis)
	if me.MarkLastPlayed && !top && client != nil {
		// the folder holding what the renderer played last first (a
		// series, a season); not at the top (the folders served, or a
		// library's sections: Movies, TV Shows)
		for i, fi := range sfis.fileInfoSlice {
			if fi.IsDir() && me.Bookmarks.lastPlayed(client.device, path.Join(o.Path, fi.Name())) {
				copy(sfis.fileInfoSlice[1:i+1], sfis.fileInfoSlice[:i])
				sfis.fileInfoSlice[0] = fi
				break
			}
		}
	}
	for _, fi := range sfis.fileInfoSlice {
		child := object{path.Join(o.Path, fi.Name()), me.RootObjectPath}
		obj, err := me.cdsObjectToUpnpavObject(child, fi, host, userAgent, client)
		if err != nil {
			me.Logger.Info("error with object", "path", child.FilePath(), "error", err)
			continue
		}
		if obj != nil {
			ret = append(ret, obj)
		}
	}
	return
}

type browse struct {
	ObjectID       string
	BrowseFlag     string
	Filter         string
	StartingIndex  int
	RequestedCount int
}

// ContentDirectory object from ObjectID.
func (me *contentDirectoryService) objectFromID(id string) (o object, err error) {
	o.Path, err = url.QueryUnescape(id)
	if err != nil {
		return
	}
	if o.Path == "0" {
		o.Path = "./"
	}
	o.Path = path.Clean(o.Path)
	o.RootObjectPath = me.RootObjectPath
	return
}

func (me *contentDirectoryService) Handle(action string, argsXML []byte, r *http.Request) ([][2]string, error) {
	host := r.Host
	userAgent := r.UserAgent()
	var client *browseClient
	if action == "Browse" {
		client = &browseClient{profile: me.profileFor(r), device: me.deviceID(r)}
	}
	switch action {
	case "GetSystemUpdateID":
		return [][2]string{
			{"Id", me.updateIDString()},
		}, nil
	case "GetSortCapabilities":
		return [][2]string{
			{"SortCaps", "dc:title"},
		}, nil
	case "Browse":
		var browse browse
		if err := xml.Unmarshal([]byte(argsXML), &browse); err != nil {
			return nil, err
		}
		obj, err := me.objectFromID(browse.ObjectID)
		if err != nil {
			return nil, upnp.Errorf(upnpav.NoSuchObjectErrorCode, "%s", err.Error())
		}
		switch browse.BrowseFlag {
		case "BrowseDirectChildren":
			var objs []interface{}
			if me.OnBrowseDirectChildren == nil {
				objs, err = me.readContainer(obj, host, userAgent, client)
			} else {
				objs, err = me.OnBrowseDirectChildren(obj.Path, obj.RootObjectPath, host, userAgent)
			}
			if err != nil {
				return nil, upnp.Errorf(upnpav.NoSuchObjectErrorCode, "%s", err.Error())
			}
			totalMatches := len(objs)
			objs = objs[func() (low int) {
				low = browse.StartingIndex
				if low > len(objs) {
					low = len(objs)
				}
				return
			}():]
			if browse.RequestedCount != 0 && int(browse.RequestedCount) < len(objs) {
				objs = objs[:browse.RequestedCount]
			}
			result, err := xml.Marshal(objs)
			if err != nil {
				return nil, err
			}
			return [][2]string{
				{"Result", didl_lite(string(result))},
				{"NumberReturned", fmt.Sprint(len(objs))},
				{"TotalMatches", fmt.Sprint(totalMatches)},
				{"UpdateID", me.updateIDString()},
			}, nil
		case "BrowseMetadata":
			var ret interface{}
			var err error
			if me.OnBrowseMetadata == nil {
				var fileInfo fs.FileInfo
				fileInfo, err = fs.Stat(me.FS, obj.FilePath())
				if err != nil {
					if os.IsNotExist(err) {
						return nil, &upnp.Error{
							Code: upnpav.NoSuchObjectErrorCode,
							Desc: err.Error(),
						}
					}
					return nil, err
				}
				ret, err = me.cdsObjectToUpnpavObject(obj, fileInfo, host, userAgent, client)
			} else {
				ret, err = me.OnBrowseMetadata(obj.Path, obj.RootObjectPath, host, userAgent)
			}
			if err != nil {
				return nil, err
			}
			buf, err := xml.Marshal(ret)
			if err != nil {
				return nil, err
			}
			return [][2]string{
				{"Result", didl_lite(func() string { return string(buf) }())},
				{"NumberReturned", "1"},
				{"TotalMatches", "1"},
				{"UpdateID", me.updateIDString()},
			}, nil
		default:
			return nil, upnp.Errorf(
				upnp.ArgumentValueInvalidErrorCode,
				"unhandled browse flag: %v",
				browse.BrowseFlag,
			)
		}
	case "GetSearchCapabilities":
		return [][2]string{
			{"SearchCaps", ""},
		}, nil
	// Samsung Extensions
	case "X_GetFeatureList":
		// TODO: make it dependable on model
		// https://github.com/1100101/minidlna/blob/ca6dbba18390ad6f8b8d7b7dbcf797dbfd95e2db/upnpsoap.c#L2153-L2199
		return [][2]string{
			{"FeatureList", `<Features xmlns="urn:schemas-upnp-org:av:avs" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance" xsi:schemaLocation="urn:schemas-upnp-org:av:avs http://www.upnp.org/schemas/av/avs.xsd">
	<Feature name="samsung.com_BASICVIEW" version="1">
		<container id="0" type="object.item.audioItem"/> // "A"
		<container id="0" type="object.item.videoItem"/> // "V"
		<container id="0" type="object.item.imageItem"/> // "I"
	</Feature>
</Features>`},
		}, nil
	case "X_SetBookmark":
		if err := me.setBookmark(argsXML, r); err != nil {
			me.Logger.Info("X_SetBookmark", "error", err)
			return nil, upnp.Errorf(upnp.ArgumentValueInvalidErrorCode, "%s", err.Error())
		}
		return [][2]string{}, nil
	default:
		return nil, upnp.InvalidActionError
	}
}

// Represents a ContentDirectory object.
type object struct {
	Path           string // The cleaned, absolute path for the object relative to the server.
	RootObjectPath string
}

func (me *contentDirectoryService) isOfInterest(
	cdsObject object,
	fileInfo fs.FileInfo,
) (ret bool, err error) {
	return me.isOfInterestBelow(cdsObject, fileInfo, nil)
}

// isOfInterestBelow is isOfInterest for an entry found while searching the
// directories in ancestors, which is used to stop at symlink loops.
func (me *contentDirectoryService) isOfInterestBelow(
	cdsObject object,
	fileInfo fs.FileInfo,
	ancestors []fs.FileInfo,
) (ret bool, err error) {
	entryFilePath := cdsObject.FilePath()
	ignored, err := me.IgnorePath(entryFilePath)
	if err != nil {
		return
	}
	if ignored {
		return
	}
	isDmsMetadata := strings.HasSuffix(entryFilePath, dmsMetadataSuffix)
	if !fileInfo.IsDir() && me.AllowDynamicStreams && isDmsMetadata {
		return true, nil
	}

	if fileInfo.IsDir() {
		hasChildren, err := me.objectHasChildrenBelow(cdsObject, fileInfo, ancestors)
		return hasChildren, err
	}
	if !fileInfo.Mode().IsRegular() {
		me.Logger.Info("ignored: non-regular file", "path", cdsObject.FilePath())
		return
	}

	mimeType, err := MimeTypeByPath(me.FS, entryFilePath)
	if err != nil {
		return
	}

	if !mimeType.IsMedia() {
		return
	}
	return true, nil
}

// Returns the number of children this object has, such as for a container.
func (cds *contentDirectoryService) objectChildCount(me object) (count int) {
	fileInfoSlice, err := me.readDir(cds.FS)
	if err != nil {
		return
	}
	for _, fi := range fileInfoSlice {
		child := object{path.Join(me.Path, fi.Name()), cds.RootObjectPath}
		isChild, err := cds.isOfInterest(child, fi)
		if err != nil {
			cds.Logger.Info("error with object", "path", child.FilePath(), "error", err)
			continue
		}

		if isChild {
			count++
		}
	}
	return
}

// Returns true if a recursive search for playable items in the provided
// directory succeeds. Returns true on first hit.
func (me *contentDirectoryService) objectHasChildren(
	cdsObject object,
	fileInfo fs.FileInfo,
) (ret bool, err error) {
	return me.objectHasChildrenBelow(cdsObject, fileInfo, nil)
}

// objectHasChildrenBelow is objectHasChildren for a directory found while
// searching the directories in ancestors. Directory symlinks are followed, so a
// directory that is one of its own ancestors is a loop and has nothing new to
// find. Without this check, two symlinks back to an ancestor make the search
// exponential.
func (me *contentDirectoryService) objectHasChildrenBelow(
	cdsObject object,
	fileInfo fs.FileInfo,
	ancestors []fs.FileInfo,
) (ret bool, err error) {
	if !fileInfo.IsDir() {
		panic("Expected directory")
	}
	for _, ancestor := range ancestors {
		if os.SameFile(ancestor, fileInfo) {
			return false, nil
		}
	}
	ancestors = append(ancestors[:len(ancestors):len(ancestors)], fileInfo)

	files, err := cdsObject.readDir(me.FS)
	if err != nil {
		return
	}
	for _, fi := range files {
		child := object{path.Join(cdsObject.Path, fi.Name()), me.RootObjectPath}
		isCdsObj, err := me.isOfInterestBelow(child, fi, ancestors)
		if err != nil {
			return false, err
		}
		if isCdsObj {
			// Return on first hit. We don't want a full library scan.
			return true, nil
		}
	}
	return
}

// Returns the actual local filesystem path for the object.
func (o *object) FilePath() string {
	return path.Join(o.RootObjectPath, path.Clean(o.Path))
}

// Returns the ObjectID for the object. This is used in various ContentDirectory actions.
func (o object) ID() string {
	if len(o.Path) == 1 {
		return "0"
	}
	return url.QueryEscape(o.Path)
}

func (o *object) IsRoot() bool {
	return o.Path == "./"
}

// Returns the object's parent ObjectID. Fortunately it can be deduced from the
// ObjectID (for now).
func (o object) ParentID() string {
	if o.IsRoot() {
		return "-1"
	}
	o.Path = path.Dir(o.Path)
	return o.ID()
}

// This function exists rather than just calling fs.ReadDir because I want to
// stat(), not lstat() each entry, so symlinks are listed as what they point to
// (#191).
func (o *object) readDir(fsys fs.FS) (fis []fs.FileInfo, err error) {
	dirFile, err := fs.ReadDir(fsys, o.Path)
	if err != nil {
		return
	}
	fis = make([]fs.FileInfo, 0, len(dirFile))
	for _, file := range dirFile {
		fi, err := fs.Stat(fsys, path.Join(o.Path, file.Name()))
		if err != nil {
			fi, _ = file.Info()
		}
		if fi == nil {
			continue
		}
		fis = append(fis, fi)
	}
	return
}

type sortableFileInfoSlice struct {
	fileInfoSlice []fs.FileInfo
	FoldersLast   bool
}

func (me sortableFileInfoSlice) Len() int {
	return len(me.fileInfoSlice)
}

func (me sortableFileInfoSlice) Less(i, j int) bool {
	if me.fileInfoSlice[i].IsDir() && !me.fileInfoSlice[j].IsDir() {
		return !me.FoldersLast
	}
	if !me.fileInfoSlice[i].IsDir() && me.fileInfoSlice[j].IsDir() {
		return me.FoldersLast
	}
	return strings.ToLower(me.fileInfoSlice[i].Name()) < strings.ToLower(me.fileInfoSlice[j].Name())
}

func (me sortableFileInfoSlice) Swap(i, j int) {
	me.fileInfoSlice[i], me.fileInfoSlice[j] = me.fileInfoSlice[j], me.fileInfoSlice[i]
}
