package dmsconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/anacrolix/dms/dlna/dms/profiles"
)

// Get is the value at the path in the config (all of it for ""), as
// indented JSON without comments. A path is setting names separated by
// dots, quoted when they hold a dot or a space:
// Profiles."All TVs".PreferredSubtitleLanguages.
func Get(data []byte, path string) ([]byte, error) {
	root, err := hujson.Parse(orEmpty(data))
	if err != nil {
		return nil, err
	}
	v := &root
	if path != "" {
		keys, err := parseConfigPath(path)
		if err != nil {
			return nil, err
		}
		if v = findConfigValue(&root, keys); v == nil {
			return nil, fmt.Errorf("%s: not set", path)
		}
	}
	c := v.Clone()
	c.Standardize()
	var out bytes.Buffer
	if err := json.Indent(&out, c.Pack(), "", "  "); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// Set is the config with the JSON value at the path, objects made on the
// way, comments and layout kept; an error when dms wouldn't take the
// config it makes (see Check; dir is the config file's folder).
func Set(data []byte, path, value, dir string) ([]byte, error) {
	return change(data, path, dir, func(root *hujson.Value, keys []string) error {
		if !json.Valid([]byte(value)) {
			return fmt.Errorf("%s: not a JSON value (a string is quoted: '\"text\"')", value)
		}
		return setConfigValue(root, keys, value, lineEnding(data))
	})
}

// Unset is the config without the setting at the path.
func Unset(data []byte, path, dir string) ([]byte, error) {
	return change(data, path, dir, unsetConfigValue)
}

func change(data []byte, path, dir string, f func(*hujson.Value, []string) error) ([]byte, error) {
	data = orEmpty(data)
	root, err := hujson.Parse(data)
	if err != nil {
		return nil, err
	}
	keys, err := parseConfigPath(path)
	if err != nil {
		return nil, err
	}
	if err := f(&root, keys); err != nil {
		return nil, err
	}
	out := root.Pack()
	if err := Check(out, dir); err != nil {
		return nil, fmt.Errorf("not changed: %w", err)
	}
	return out, nil
}

// orEmpty is the config, {} for none yet (all defaults; made by the first
// setting).
func orEmpty(data []byte) []byte {
	if len(bytes.TrimSpace(data)) == 0 {
		return []byte("{\n}\n")
	}
	return data
}

// WriteFile writes the config file whole or not at all.
func WriteFile(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// DeviceDefaults are the settings the device of the UDN or address (as
// the devices file has them) gets without a profile of its own (by Uuid or
// Ip), as dms with the config of the file would give them:
// {"Transcode": true, "BurnInSubtitles": "image",
// "PreferredSubtitleLanguages": ["cze"], "PreferOriginalAudio": true,
// "PreferredAudioLanguages": [], "AvoidedAudioLanguages": ["cze"],
// "PlainSubtitles": true, "EmbeddedSubtitleLineBreak": "cr"}.
func DeviceDefaults(configPath, device string) (map[string]any, error) {
	data, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		data, err = []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if _, err := Parse(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	// the config's profiles but those for one device
	var configs map[string]map[string]any
	if len(c.Profiles) > 0 {
		if err := json.Unmarshal(c.Profiles, &configs); err != nil {
			return nil, err
		}
	}
	for name, p := range configs {
		for k := range p {
			if strings.EqualFold(k, "Uuid") || strings.EqualFold(k, "Ip") {
				delete(configs, name)
			}
		}
	}
	others, err := json.Marshal(configs)
	if err != nil {
		return nil, err
	}
	l := c.Locate(configPath)
	ps, err := profiles.LoadProfiles(l.Profiles, others)
	if err != nil {
		return nil, err
	}
	known, err := profiles.ReadKnownDevices(l.Devices)
	if err != nil {
		return nil, err
	}
	var desc profiles.DeviceDescription
	var userAgent string
	for _, k := range known {
		if k.UDN == device || (k.UDN == "" && k.Address == device) {
			desc = profiles.DeviceDescription{UDN: k.UDN, Manufacturer: k.Manufacturer, ModelName: k.Model,
				ModelNumber: k.ModelNumber, FriendlyName: k.Name}
			userAgent = k.UserAgent
		}
	}
	s := ps.DeviceDefaults(userAgent, desc)
	list := func(l []string) []string {
		if l == nil {
			return []string{}
		}
		return l
	}
	return map[string]any{
		"Transcode":                  s.Transcode && !c.NoTranscode,
		"BurnInSubtitles":            s.BurnInSubtitles,
		"PreferredSubtitleLanguages": list(s.PreferredSubtitleLanguages),
		"PreferOriginalAudio":        s.PreferOriginalAudio,
		"PreferredAudioLanguages":    list(s.PreferredAudioLanguages),
		"AvoidedAudioLanguages":      list(s.AvoidedAudioLanguages),
		"PlainSubtitles":             s.PlainSubtitles,
		"EmbeddedSubtitleLineBreak":  s.EmbeddedSubtitleLineBreak,
	}, nil
}

// Check says what is wrong with the config, as dms reads it: unknown or
// ill-typed settings, wrong profiles (dir: the config file's folder).
func Check(data []byte, dir string) error {
	std, err := hujson.Standardize(bytes.Clone(data))
	if err != nil {
		return err
	}
	var c Config
	d := json.NewDecoder(bytes.NewReader(std))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return err
	}
	_, err = profiles.LoadProfiles(c.Locate(filepath.Join(dir, "config.json")).Profiles, c.Profiles)
	return err
}

// parseConfigPath splits a path into setting names: by dots, but not in
// quotes.
func parseConfigPath(path string) ([]string, error) {
	var keys []string
	var cur strings.Builder
	quoted, started := false, false
	for _, r := range path {
		switch {
		case r == '"':
			quoted, started = !quoted, true
		case r == '.' && !quoted:
			if !started {
				return nil, fmt.Errorf("%s: an empty setting name", path)
			}
			keys = append(keys, cur.String())
			cur.Reset()
			started = false
		default:
			cur.WriteRune(r)
			started = true
		}
	}
	if quoted || !started {
		return nil, fmt.Errorf("%s: not a path of setting names (Profiles.\"All TVs\".MaxTracks)", path)
	}
	return append(keys, cur.String()), nil
}

// memberName is an object member's name, unquoted.
func memberName(m hujson.ObjectMember) string {
	if l, ok := m.Name.Value.(hujson.Literal); ok {
		return l.String()
	}
	return ""
}

// findMember is the member of the name (as dms reads names: any case).
func findMember(o *hujson.Object, name string) *hujson.ObjectMember {
	for i := range o.Members {
		if strings.EqualFold(memberName(o.Members[i]), name) {
			return &o.Members[i]
		}
	}
	return nil
}

func findConfigValue(v *hujson.Value, keys []string) *hujson.Value {
	for _, k := range keys {
		o, ok := v.Value.(*hujson.Object)
		if !ok {
			return nil
		}
		m := findMember(o, k)
		if m == nil {
			return nil
		}
		v = &m.Value
	}
	return v
}

// setConfigValue puts the value at the path, making objects on the way.
// A new member goes on a line of its own, indented as the members beside it
// (or one level in from its object), with the file's line ends.
func setConfigValue(root *hujson.Value, keys []string, value, eol string) error {
	v := root
	for i, k := range keys {
		o, ok := v.Value.(*hujson.Object)
		if !ok {
			return fmt.Errorf("%s: not an object", strings.Join(keys[:i], "."))
		}
		last := i == len(keys)-1
		if m := findMember(o, k); m != nil {
			if last {
				nv, err := oneLineValue(value)
				if err != nil {
					return err
				}
				m.Value.Value = nv
				return nil
			}
			v = &m.Value
			continue
		}
		indent := memberIndent(o, objectIndent(root, keys[:i]))
		member := hujson.ObjectMember{
			Name:  hujson.Value{BeforeExtra: hujson.Extra(eol + indent), Value: hujson.String(k)},
			Value: hujson.Value{BeforeExtra: hujson.Extra(" ")},
		}
		if last {
			nv, err := oneLineValue(value)
			if err != nil {
				return err
			}
			member.Value.Value = nv
		} else {
			member.Value.Value = &hujson.Object{AfterExtra: hujson.Extra(eol + indent)}
		}
		if len(o.Members) == 0 {
			// the closing brace on its own line, at the object's indent
			o.AfterExtra = hujson.Extra(eol + objectIndent(root, keys[:i]))
		}
		o.Members = append(o.Members, member)
		v = &o.Members[len(o.Members)-1].Value
	}
	return nil
}

func unsetConfigValue(root *hujson.Value, keys []string) error {
	parent := findConfigValue(root, keys[:len(keys)-1])
	if parent == nil {
		return fmt.Errorf("%s: not set", strings.Join(keys, "."))
	}
	o, ok := parent.Value.(*hujson.Object)
	if !ok {
		return fmt.Errorf("%s: not set", strings.Join(keys, "."))
	}
	for i := range o.Members {
		if strings.EqualFold(memberName(o.Members[i]), keys[len(keys)-1]) {
			o.Members = append(o.Members[:i], o.Members[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("%s: not set", strings.Join(keys, "."))
}

// memberIndent is the indent of the object's members: that of the last
// one's line, else one level in from the object's.
func memberIndent(o *hujson.Object, objIndent string) string {
	for i := len(o.Members) - 1; i >= 0; i-- {
		before := string(o.Members[i].Name.BeforeExtra)
		if j := strings.LastIndexAny(before, "\n"); j >= 0 {
			return before[j+1:]
		}
	}
	return objIndent + "  "
}

// objectIndent is the indent of the line the object at the path starts on
// (the member holding it); "" for the top.
func objectIndent(root *hujson.Value, keys []string) string {
	if len(keys) == 0 {
		return ""
	}
	parent := findConfigValue(root, keys[:len(keys)-1])
	if parent == nil {
		return ""
	}
	o, ok := parent.Value.(*hujson.Object)
	if !ok {
		return ""
	}
	return memberIndent(o, objectIndent(root, keys[:len(keys)-1]))
}

// oneLineValue is the JSON value on one line, spaced as people write it:
// ["cze", "eng"], {"BurnInSubtitles": "all"}.
func oneLineValue(value string) (hujson.ValueTrimmed, error) {
	v, err := hujson.Parse([]byte(value))
	if err != nil {
		return nil, err
	}
	v.Minimize()
	var spaced func(v *hujson.Value)
	spaced = func(v *hujson.Value) {
		switch c := v.Value.(type) {
		case *hujson.Object:
			for i := range c.Members {
				if i > 0 {
					c.Members[i].Name.BeforeExtra = hujson.Extra(" ")
				}
				c.Members[i].Value.BeforeExtra = hujson.Extra(" ")
				spaced(&c.Members[i].Value)
			}
		case *hujson.Array:
			for i := range c.Elements {
				if i > 0 {
					c.Elements[i].BeforeExtra = hujson.Extra(" ")
				}
				spaced(&c.Elements[i])
			}
		}
	}
	spaced(&v)
	return v.Value, nil
}

// lineEnding is the file's: "\r\n" or "\n".
func lineEnding(data []byte) string {
	if bytes.Contains(data, []byte("\r\n")) {
		return "\r\n"
	}
	return "\n"
}
