package dmsconfig

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/anacrolix/dms/dlna/dms"
)

func TestMediaPaths(t *testing.T) {
	for _, c := range []struct {
		json string
		want MediaPaths
	}{
		{`"/media"`, MediaPaths{Single: "/media"}},
		{`[]`, MediaPaths{Roots: []dms.Root{}}},
		{`{}`, MediaPaths{Roots: []dms.Root{}}},
		{`["/tv", "/films"]`, MediaPaths{Roots: []dms.Root{{Path: "/tv"}, {Path: "/films"}}}},
		{`{"/tv": "Seriály", "/films": "", "/other": null, "/a": "A"}`, MediaPaths{Roots: []dms.Root{
			{Path: "/tv", Label: "Seriály"}, {Path: "/films"}, {Path: "/other"}, {Path: "/a", Label: "A"}}}},
	} {
		var got struct{ Path MediaPaths }
		if err := json.Unmarshal([]byte(`{"Path": `+c.json+`}`), &got); err != nil {
			t.Errorf("%s: %v", c.json, err)
			continue
		}
		if !reflect.DeepEqual(got.Path, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.json, got.Path, c.want)
		}
	}
	var bad struct{ Path MediaPaths }
	if err := json.Unmarshal([]byte(`{"Path": 1}`), &bad); err == nil {
		t.Error("a number: error")
	}
}
