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
		{`["/tv", "/films"]`, Folders{{Path: "/tv"}, {Path: "/films"}}},
		{`{"/tv": "Seriály", "/films": "", "/other": null, "/a": "A"}`, Folders{
			{Path: "/tv", Label: "Seriály"}, {Path: "/films"}, {Path: "/other"}, {Path: "/a", Label: "A"}}},
	} {
		var got struct{ Folders Folders }
		if err := json.Unmarshal([]byte(`{"Folders": `+c.json+`}`), &got); err != nil {
			t.Errorf("%s: %v", c.json, err)
			continue
		}
		if !reflect.DeepEqual(got.Folders, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.json, got.Folders, c.want)
		}
	}
	for _, bad := range []string{`1`, `"/media"`} {
		var got struct{ Folders Folders }
		if err := json.Unmarshal([]byte(`{"Folders": `+bad+`}`), &got); err == nil {
			t.Errorf("%s: error", bad)
		}
	}
}
