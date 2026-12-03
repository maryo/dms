package dms

import (
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Bookmarks are where renderers stopped playing videos (Samsung TVs send
// X_SetBookmark and resume from the position given back in sec:dcmInfo),
// kept in a JSON file: object path → seconds.
type Bookmarks struct {
	path string
	mu   sync.Mutex
	pos  map[string]int
}

// LoadBookmarks reads the bookmarks file, if there is one yet.
func LoadBookmarks(path string) (*Bookmarks, error) {
	b := &Bookmarks{path: path, pos: make(map[string]int)}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return b, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, &b.pos); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return b, nil
}

// Get is the position in seconds; 0 for none.
func (b *Bookmarks) Get(objectPath string) int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.pos[objectPath]
}

// Set keeps the position and saves the file; positions under 30 seconds
// (stopped right at the start, or played to the end) remove the bookmark,
// as MiniDLNA does.
func (b *Bookmarks) Set(objectPath string, seconds int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if seconds < 30 {
		if _, ok := b.pos[objectPath]; !ok {
			return nil
		}
		delete(b.pos, objectPath)
	} else {
		b.pos[objectPath] = seconds
	}
	data, err := json.MarshalIndent(b.pos, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(b.path), 0o755); err != nil {
		return err
	}
	tmp := b.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, b.path)
}

// setBookmark handles X_SetBookmark.
func (me *contentDirectoryService) setBookmark(argsXML []byte) error {
	var args struct {
		ObjectID  string
		PosSecond string
	}
	if err := xml.Unmarshal(argsXML, &args); err != nil {
		return err
	}
	sec, err := strconv.Atoi(strings.TrimSpace(args.PosSecond))
	if err != nil {
		return fmt.Errorf("PosSecond %q: %w", args.PosSecond, err)
	}
	obj, err := me.objectFromID(args.ObjectID)
	if err != nil {
		return err
	}
	if me.Bookmarks == nil {
		return nil
	}
	me.Logger.Info("bookmark", "path", obj.Path, "seconds", sec)
	return me.Bookmarks.Set(obj.Path, sec)
}

// dcmInfo is a video's sec:dcmInfo with its bookmark, as MiniDLNA gives it;
// empty without one.
func (me *contentDirectoryService) dcmInfo(objectPath, title string) string {
	sec := me.Bookmarks.Get(objectPath)
	if sec <= 0 {
		return ""
	}
	return fmt.Sprintf("CREATIONDATE=0,FOLDER=%s,BM=%d", title, sec)
}
