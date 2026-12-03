package dms

import (
	"net/http"
	"strconv"
)

// setMediaInfoHeader answers a Samsung renderer's getMediaInfo.sec request
// header (advertised in the device description, as getMediaInfo.sec in
// sec:ProductCap): MediaInfo.sec with the duration in milliseconds, as
// Universal Media Server writes it. Nothing when it isn't known.
func (me *Server) setMediaInfoHeader(w http.ResponseWriter, r *http.Request, path string) {
	if r.Header.Get("getMediaInfo.sec") == "" || me.NoProbe {
		return
	}
	info, err := me.ffmpegProbe(path)
	if err != nil || info == nil {
		return
	}
	d, err := info.Duration()
	if err != nil || d <= 0 {
		return
	}
	// not canonicalized ("Mediainfo.sec"): renderers may match it
	// case-sensitively
	w.Header()["MediaInfo.sec"] = []string{"SEC_Duration=" + strconv.FormatInt(d.Milliseconds(), 10)}
}
