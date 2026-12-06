package dmsconfig

import (
	"bytes"
	"encoding/json"
)

// Folders is the config's folders: served side by side as top level
// folders, a list (named as they are) or an object of folder: name (an
// empty name: as the folder is named). An empty list or object serves
// nothing (empty, not nil); without it, Path is served.
type Folders map[string]string

func (f *Folders) UnmarshalJSON(b []byte) error {
	if bytes.HasPrefix(b, []byte("null")) {
		*f = nil
		return nil
	}
	if bytes.HasPrefix(b, []byte("[")) {
		var list []string
		if err := json.Unmarshal(b, &list); err != nil {
			return err
		}
		*f = make(Folders)
		for _, p := range list {
			(*f)[p] = ""
		}
		return nil
	}
	var named map[string]string
	if err := json.Unmarshal(b, &named); err != nil {
		return err
	}
	*f = named
	return nil
}
