package main

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/anacrolix/dms/dlna/dms"
)

func TestMediaPaths(t *testing.T) {
	for _, c := range []struct {
		json string
		want mediaPaths
	}{
		{`"/media"`, mediaPaths{Single: "/media"}},
		{`["/tv", "/films"]`, mediaPaths{Roots: []dms.Root{{Path: "/tv"}, {Path: "/films"}}}},
		{`{"/tv": "Seriály", "/films": "", "/other": null, "/a": "A"}`, mediaPaths{Roots: []dms.Root{
			{Path: "/tv", Label: "Seriály"}, {Path: "/films"}, {Path: "/other"}, {Path: "/a", Label: "A"}}}},
	} {
		var got struct{ Path mediaPaths }
		if err := json.Unmarshal([]byte(`{"Path": `+c.json+`}`), &got); err != nil {
			t.Errorf("%s: %v", c.json, err)
			continue
		}
		if !reflect.DeepEqual(got.Path, c.want) {
			t.Errorf("%s: got %+v, want %+v", c.json, got.Path, c.want)
		}
	}
	var bad struct{ Path mediaPaths }
	if err := json.Unmarshal([]byte(`{"Path": 1}`), &bad); err == nil {
		t.Error("a number: error")
	}
}
