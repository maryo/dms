package main

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/anacrolix/dms/dlna/dms"
)

// mediaPaths is the config's Path: a folder whose content is served, or
// folders served side by side as top level folders: a list (named as they
// are) or an object of folder: name, in its order (an empty name: as the
// folder is named).
type mediaPaths struct {
	Single string
	Roots  []dms.Root
}

func (m *mediaPaths) UnmarshalJSON(b []byte) error {
	*m = mediaPaths{}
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
		for _, p := range paths {
			m.Roots = append(m.Roots, dms.Root{Path: p})
		}
		return nil
	case bytes.HasPrefix(b, []byte("{")):
		// a map would lose the order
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
			r := dms.Root{Path: t.(string)}
			if label != nil {
				r.Label = *label
			}
			m.Roots = append(m.Roots, r)
		}
		return nil
	}
	return fmt.Errorf("Path: a folder, a list of folders or an object of folder: name")
}
