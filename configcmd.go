package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/anacrolix/dms/dlna/dms"
)

// configCommand is "dms config": reading and changing the config file as
// a settings GUI does, keeping its comments and layout.
//
//	dms config [-config file] get [path]
//	dms config [-config file] set <path> <JSON value>
//	dms config [-config file] unset <path>
//	dms config defaults [device]
//
// A path is setting names separated by dots, quoted when they hold a dot or
// a space: Profiles."All TVs".PreferredSubtitleLanguages. get prints JSON
// (without comments): the whole config, or the value at the path. set and
// unset check the config they make as dms reads it, and leave the file as
// it was when it is wrong. defaults prints the defaults a GUI shows that
// depend on the computer, as JSON: {"FriendlyName": "dms: … on …"}; with
// a device (its UDN or address, as dms service devices tells them), what
// it gets without a profile of its own: {"Transcode": true,
// "BurnInSubtitles": "image", "PreferredSubtitleLanguages": ["cze"]}.
func configCommand(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("config", flag.ContinueOnError)
	path := fs.String("config", defaultConfigPath(), "the config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	args = fs.Args()
	if len(args) == 0 {
		return errors.New("dms config get [path] | set <path> <JSON value> | unset <path> | defaults")
	}
	if args[0] == "defaults" && len(args) <= 2 {
		var v any = map[string]string{"FriendlyName": dms.DefaultFriendlyName()}
		if len(args) == 2 {
			d, err := deviceDefaults(*path, args[1])
			if err != nil {
				return err
			}
			v = d
		}
		out, err := json.Marshal(v)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, string(out))
		return err
	}
	data, err := os.ReadFile(*path)
	if errors.Is(err, os.ErrNotExist) {
		data, err = []byte("{\n}\n"), nil // all defaults; made by the first setting
	}
	if err != nil {
		return err
	}
	root, err := hujson.Parse(data)
	if err != nil {
		return fmt.Errorf("%s: %w", *path, err)
	}
	switch {
	case args[0] == "get" && len(args) <= 2:
		v := root
		if len(args) == 2 {
			keys, err := parseConfigPath(args[1])
			if err != nil {
				return err
			}
			found := findConfigValue(&root, keys)
			if found == nil {
				return fmt.Errorf("%s: not set", args[1])
			}
			v = *found
		}
		v = v.Clone()
		v.Standardize()
		var out bytes.Buffer
		if err := json.Indent(&out, v.Pack(), "", "  "); err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, out.String())
		return err
	case args[0] == "set" && len(args) == 3, args[0] == "unset" && len(args) == 2:
		keys, err := parseConfigPath(args[1])
		if err != nil {
			return err
		}
		if args[0] == "set" {
			if !json.Valid([]byte(args[2])) {
				return fmt.Errorf("%s: not a JSON value (a string is quoted: '\"text\"')", args[2])
			}
			err = setConfigValue(&root, keys, args[2], lineEnding(data))
		} else {
			err = unsetConfigValue(&root, keys)
		}
		if err != nil {
			return err
		}
		out := root.Pack()
		if err := checkConfig(out, filepath.Dir(*path)); err != nil {
			return fmt.Errorf("not changed: %w", err)
		}
		tmp := *path + ".tmp"
		if err := os.WriteFile(tmp, out, 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, *path)
	}
	return fmt.Errorf("dms config %s: get [path] | set <path> <JSON value> | unset <path> | defaults", strings.Join(args, " "))
}

// deviceDefaults are the settings the device of the UDN or address gets
// without a profile of its own (by Uuid or Ip), as dms with the config
// would give them.
func deviceDefaults(configPath, device string) (map[string]any, error) {
	data, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		data, err = []byte("{}"), nil
	}
	if err != nil {
		return nil, err
	}
	std, err := hujson.Standardize(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	var c dmsConfig
	if err := json.Unmarshal(std, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", configPath, err)
	}
	// the config's profiles but those for one device
	var profiles map[string]map[string]any
	if len(c.Profiles) > 0 {
		if err := json.Unmarshal(c.Profiles, &profiles); err != nil {
			return nil, err
		}
	}
	for name, p := range profiles {
		for k := range p {
			if strings.EqualFold(k, "Uuid") || strings.EqualFold(k, "Ip") {
				delete(profiles, name)
			}
		}
	}
	others, err := json.Marshal(profiles)
	if err != nil {
		return nil, err
	}
	profilesPath := c.ProfilesPath
	if profilesPath == "" {
		profilesPath = "profiles"
	}
	if !filepath.IsAbs(profilesPath) {
		profilesPath = filepath.Join(filepath.Dir(configPath), profilesPath)
	}
	ps, err := dms.LoadProfiles(profilesPath, others)
	if err != nil {
		return nil, err
	}
	known, err := dms.ReadKnownDevices(knownDevicesPath(configPath))
	if err != nil {
		return nil, err
	}
	var desc dms.DeviceDescription
	var userAgent string
	for _, k := range known {
		if k.UDN == device || (k.UDN == "" && k.Address == device) {
			desc = dms.DeviceDescription{UDN: k.UDN, Manufacturer: k.Manufacturer, ModelName: k.Model,
				ModelNumber: k.ModelNumber, FriendlyName: k.Name}
			userAgent = k.UserAgent
		}
	}
	transcode, burnIn, languages := ps.DeviceDefaults(userAgent, desc)
	if languages == nil {
		languages = []string{}
	}
	return map[string]any{
		"Transcode":                  transcode && !c.NoTranscode,
		"BurnInSubtitles":            burnIn,
		"PreferredSubtitleLanguages": languages,
	}, nil
}

// defaultConfigPath is config.json next to dms, as releases have it.
func defaultConfigPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "config.json"
	}
	return filepath.Join(filepath.Dir(exe), "config.json")
}

// checkConfig says what is wrong with the config, as dms reads it: unknown
// or ill-typed settings, wrong profiles.
func checkConfig(data []byte, dir string) error {
	std, err := hujson.Standardize(bytes.Clone(data))
	if err != nil {
		return err
	}
	var c dmsConfig
	d := json.NewDecoder(bytes.NewReader(std))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return err
	}
	profilesPath := c.ProfilesPath
	if profilesPath == "" {
		profilesPath = "profiles"
	}
	if !filepath.IsAbs(profilesPath) {
		profilesPath = filepath.Join(dir, profilesPath)
	}
	_, err = dms.LoadProfiles(profilesPath, c.Profiles)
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
