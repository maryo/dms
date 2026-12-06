package dmsconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Root is a folder served side by side with others, and its name (empty:
// the folder's own).
type Root struct {
	Label string
	Path  string
}

// Folders is the config's Folders: folders served side by side as top
// level folders, a list (named as they are) or an object of folder: name,
// in its order (an empty name: as the folder is named). An empty list or
// object serves nothing (empty, not nil); without it, Path is served.
type Folders []Root

func (f *Folders) UnmarshalJSON(b []byte) error {
	*f = nil
	b = bytes.TrimSpace(b)
	switch {
	case bytes.HasPrefix(b, []byte("null")):
		return nil
	case bytes.HasPrefix(b, []byte("[")):
		var paths []string
		if err := json.Unmarshal(b, &paths); err != nil {
			return err
		}
		*f = Folders{}
		for _, p := range paths {
			*f = append(*f, Root{Path: p})
		}
		return nil
	case bytes.HasPrefix(b, []byte("{")):
		// a map would lose the order
		*f = Folders{}
		d := json.NewDecoder(bytes.NewReader(b))
		d.Token() // {
		for d.More() {
			t, err := d.Token()
			if err != nil {
				return err
			}
			var label *string
			if err := d.Decode(&label); err != nil {
				return fmt.Errorf("Folders %q: %w", t, err)
			}
			r := Root{Path: t.(string)}
			if label != nil {
				r.Label = *label
			}
			*f = append(*f, r)
		}
		return nil
	}
	return fmt.Errorf("Folders: a list of folders or an object of folder: name")
}
