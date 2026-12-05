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

// MediaPaths is the config's Path: a folder whose content is served, or
// folders served side by side as top level folders: a list (named as they
// are) or an object of folder: name, in its order (an empty name: as the
// folder is named). An empty list or object serves nothing (Roots empty,
// not nil).
type MediaPaths struct {
	Single string
	Roots  []Root
}

func (m *MediaPaths) UnmarshalJSON(b []byte) error {
	*m = MediaPaths{}
	b = bytes.TrimSpace(b)
	switch {
	case bytes.HasPrefix(b, []byte("null")):
		return nil
	case bytes.HasPrefix(b, []byte(`"`)):
		return json.Unmarshal(b, &m.Single)
	case bytes.HasPrefix(b, []byte("[")):
		var paths []string
		if err := json.Unmarshal(b, &paths); err != nil {
			return err
		}
		m.Roots = []Root{}
		for _, p := range paths {
			m.Roots = append(m.Roots, Root{Path: p})
		}
		return nil
	case bytes.HasPrefix(b, []byte("{")):
		// a map would lose the order
		m.Roots = []Root{}
		d := json.NewDecoder(bytes.NewReader(b))
		d.Token() // {
		for d.More() {
			t, err := d.Token()
			if err != nil {
				return err
			}
			var label *string
			if err := d.Decode(&label); err != nil {
				return fmt.Errorf("Path %q: %w", t, err)
			}
			r := Root{Path: t.(string)}
			if label != nil {
				r.Label = *label
			}
			m.Roots = append(m.Roots, r)
		}
		return nil
	}
	return fmt.Errorf("Path: a folder, a list of folders or an object of folder: name")
}
