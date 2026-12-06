package dmsconfig

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestFolders(t *testing.T) {
	for _, c := range []struct {
		json string
		want Folders
	}{
		{`null`, nil},
		{`[]`, Folders{}},
		{`{}`, Folders{}},
		{`["/videos", "/music"]`, Folders{"/videos": "", "/music": ""}},
		{`{"/videos": "Filmy", "/music": "", "/other": null}`, Folders{"/videos": "Filmy", "/music": "", "/other": ""}},
	} {
		var got struct{ Folders Folders }
		if err := json.Unmarshal([]byte(`{"Folders": `+c.json+`}`), &got); err != nil {
			t.Errorf("%s: %v", c.json, err)
			continue
		}
		if !reflect.DeepEqual(got.Folders, c.want) {
			t.Errorf("%s: got %#v, want %#v", c.json, got.Folders, c.want)
		}
	}
	for _, bad := range []string{`1`, `"/media"`, `[1]`, `{"/a": 1}`} {
		var got struct{ Folders Folders }
		if err := json.Unmarshal([]byte(`{"Folders": `+bad+`}`), &got); err == nil {
			t.Errorf("%s: error", bad)
		}
	}
}
