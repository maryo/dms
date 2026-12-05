package dmsconfig

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/tailscale/hujson"

	"github.com/anacrolix/dms/netid"
)

// Serves says whether dms serves on the network of the router (its MAC
// address, as netid tells it; "" unknown): on any network without
// AllowedNetworks, else on those allowed. A network without a router (a
// VPN's, a virtual one) is served always: the caller tells.
func (c *Config) Serves(router string) bool {
	if c.AllowedNetworks == nil {
		return true
	}
	for _, mac := range c.AllowedNetworks {
		if m := netid.NormalMAC(mac); m != "" && m == router {
			return true
		}
	}
	return false
}

// Network is an allowed network as a settings GUI shows it: its router
// and the name in the comment after it in the config ("" none).
type Network struct {
	MAC, Name string
}

// AllowedNetworks are the config's networks served on, with their names
// (comments): present, as AllowedNetworks; commented, as a commented out
// AllowedNetworks (a GUI's "serve on any network", the list kept); else
// none.
func AllowedNetworks(data []byte) (networks []Network, present, commented bool, err error) {
	root, err := hujson.Parse(orEmpty(data))
	if err != nil {
		return nil, false, false, err
	}
	o, ok := root.Value.(*hujson.Object)
	if !ok {
		return nil, false, false, nil
	}
	if i := memberIndex(o, "AllowedNetworks"); i >= 0 {
		networks, err = networksOfMember(o, i, false)
		return networks, true, false, err
	}
	if _, block, _ := commentedNetworks(o); block != "" {
		networks, err = networksOfComment(block)
		return networks, false, err == nil, err
	}
	return nil, false, false, nil
}

// networksOf are the array's MAC addresses and the comments after them.
func networksOf(v hujson.Value) ([]Network, error) {
	a, ok := v.Value.(*hujson.Array)
	if !ok {
		return nil, fmt.Errorf("AllowedNetworks: not a list")
	}
	var networks []Network
	for i, e := range a.Elements {
		l, ok := e.Value.(hujson.Literal)
		if !ok || l.Kind() != '"' {
			return nil, fmt.Errorf("AllowedNetworks: not a list of MAC addresses")
		}
		// the comment on its line: before its comma, or after it (the next
		// element's leading extra, the array's end)
		after := string(e.AfterExtra)
		if i+1 < len(a.Elements) {
			after += "," + string(a.Elements[i+1].BeforeExtra)
		} else {
			after += string(a.AfterExtra)
		}
		networks = append(networks, Network{MAC: l.String(), Name: lineComment(after)})
	}
	return networks, nil
}

// lineComment is the text of the // comment on the first line of the
// extra; "" none.
func lineComment(extra string) string {
	line, _, _ := strings.Cut(extra, "\n")
	_, comment, ok := strings.Cut(line, "//")
	if !ok {
		return ""
	}
	return strings.TrimSpace(comment)
}

var commentedStart = regexp.MustCompile(`(?m)^[ \t]*//[ \t]*"AllowedNetworks"[ \t]*:`)

// commentedNetworks finds a commented out AllowedNetworks in the object's
// comments: where (the index of the member whose leading extra has it, or
// len(Members) for the object's end), the block's text (its lines with
// their line ends) and the extra holding it.
func commentedNetworks(o *hujson.Object) (at int, block string, extra *hujson.Extra) {
	extras := make([]*hujson.Extra, 0, len(o.Members)+1)
	for i := range o.Members {
		extras = append(extras, &o.Members[i].Name.BeforeExtra)
	}
	extras = append(extras, &o.AfterExtra)
	for i, e := range extras {
		loc := commentedStart.FindIndex(*e)
		if loc == nil {
			continue
		}
		// from its line's start through the line closing the list
		text := string(*e)
		start := strings.LastIndex(text[:loc[0]+1], "\n") + 1
		end := start
		for end < len(text) {
			line := text[end:]
			if next := strings.IndexByte(line, '\n'); next >= 0 {
				line = line[:next+1]
			}
			end += len(line)
			body := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "//"))
			if strings.HasPrefix(body, "]") || strings.HasSuffix(body, "[]") || strings.HasSuffix(body, "[],") {
				break
			}
		}
		return i, text[start:end], e
	}
	return -1, "", nil
}

// networksOfComment is the list of a commented out AllowedNetworks.
func networksOfComment(block string) ([]Network, error) {
	var b strings.Builder
	b.WriteString("{\n")
	for _, line := range strings.SplitAfter(block, "\n") {
		t := strings.TrimPrefix(strings.TrimSpace(line), "//")
		b.WriteString(strings.TrimPrefix(t, " ") + "\n")
	}
	b.WriteString("}")
	root, err := hujson.Parse([]byte(b.String()))
	if err != nil {
		return nil, fmt.Errorf("the commented out AllowedNetworks: %w", err)
	}
	o := root.Value.(*hujson.Object)
	i := memberIndex(o, "AllowedNetworks")
	if i < 0 {
		return nil, fmt.Errorf("the commented out AllowedNetworks: none")
	}
	return networksOfMember(o, i, false)
}

func memberIndex(o *hujson.Object, name string) int {
	for i := range o.Members {
		if strings.EqualFold(memberName(o.Members[i]), name) {
			return i
		}
	}
	return -1
}

// networksOfMember are the networks of the object's member i. A list of
// one on one line is named by the comment after it, on that line:
// "AllowedNetworks": ["…"] // Home. take: that comment taken out (the name
// is written after the MAC address then).
func networksOfMember(o *hujson.Object, i int, take bool) ([]Network, error) {
	m := &o.Members[i]
	networks, err := networksOf(m.Value)
	if err != nil || len(networks) != 1 || networks[0].Name != "" || strings.Contains(string(hujson.Value{Value: m.Value.Value}.Pack()), "\n") {
		return networks, err
	}
	// after it: before the comma, then after it (the next member's leading
	// extra, the object's end)
	next := &o.AfterExtra
	if i+1 < len(o.Members) {
		next = &o.Members[i+1].Name.BeforeExtra
	}
	for _, e := range []*hujson.Extra{&m.Value.AfterExtra, next} {
		line, rest, more := strings.Cut(string(*e), "\n")
		if at := strings.Index(line, "//"); at >= 0 {
			networks[0].Name = strings.TrimSpace(line[at+2:])
			if take {
				cut := strings.TrimRight(line[:at], " \t")
				if strings.HasSuffix(line, "\r") {
					cut += "\r"
				}
				if more {
					cut += "\n" + rest
				}
				*e = hujson.Extra(cut)
			}
			break
		}
		if more {
			break
		}
	}
	return networks, nil
}

// SetAllowedNetworks is the config with these networks, their names in
// comments after them, each on a line of its own: as AllowedNetworks (on),
// else commented out (dms serves on any network; the list kept, none for
// an empty one). Its other comments and layout are kept; the setting goes
// where it was, commented out or not. dir is the config file's folder.
func SetAllowedNetworks(data []byte, networks []Network, on bool, dir string) ([]byte, error) {
	data = orEmpty(data)
	root, err := hujson.Parse(data)
	if err != nil {
		return nil, err
	}
	o, ok := root.Value.(*hujson.Object)
	if !ok {
		return nil, fmt.Errorf("the config isn't an object")
	}
	eol := lineEnding(data)
	indent := memberIndent(o, "")
	// where the setting is, with the comments before it kept
	at, lead := len(o.Members), ""
	for i := range o.Members {
		if strings.EqualFold(memberName(o.Members[i]), "AllowedNetworks") {
			// a name after a list of one goes after its MAC address
			networksOfMember(o, i, true)
			at, lead = i, string(o.Members[i].Name.BeforeExtra)
			if j := strings.LastIndex(lead, "\n"); j >= 0 {
				lead = lead[:j]
				lead = strings.TrimSuffix(lead, "\r")
			}
			o.Members = append(o.Members[:i], o.Members[i+1:]...)
			break
		}
	}
	if i, block, extra := commentedNetworks(o); block != "" {
		// the comments before it go with it, the rest stays
		pre, post, _ := strings.Cut(string(*extra), block)
		at, lead = i, strings.TrimSuffix(strings.TrimSuffix(pre, "\n"), "\r")
		*extra = hujson.Extra(eol + post)
	}
	var lines []string
	for i, n := range networks {
		mac := netid.NormalMAC(n.MAC)
		if mac == "" {
			return nil, fmt.Errorf("%q: not a MAC address", n.MAC)
		}
		line := indent + "  " + jsonString(mac)
		if i < len(networks)-1 {
			line += ","
		}
		if name := strings.Join(strings.Fields(n.Name), " "); name != "" {
			line += " // " + name
		}
		lines = append(lines, line)
	}
	list := "[]"
	if len(lines) > 0 {
		list = "[" + eol + strings.Join(lines, eol) + eol + indent + "]"
	}
	switch {
	case on:
		v, err := hujson.Parse([]byte(list))
		if err != nil {
			return nil, err
		}
		m := hujson.ObjectMember{
			Name:  hujson.Value{BeforeExtra: hujson.Extra(lead + eol + indent), Value: hujson.String("AllowedNetworks")},
			Value: hujson.Value{BeforeExtra: hujson.Extra(" "), Value: v.Value},
		}
		if len(o.Members) == 0 {
			o.AfterExtra = hujson.Extra(eol)
		}
		o.Members = append(o.Members[:at], append([]hujson.ObjectMember{m}, o.Members[at:]...)...)
	case len(networks) > 0:
		// each line commented, where the setting was
		var b strings.Builder
		b.WriteString(lead)
		for _, l := range strings.Split(`"AllowedNetworks": `+list+",", eol) {
			b.WriteString(eol + indent + "// " + strings.TrimPrefix(l, indent))
		}
		if at < len(o.Members) {
			e := &o.Members[at].Name.BeforeExtra
			*e = hujson.Extra(b.String() + string(*e))
		} else {
			o.AfterExtra = hujson.Extra(b.String() + string(o.AfterExtra))
		}
	}
	out := root.Pack()
	if err := Check(out, dir); err != nil {
		return nil, fmt.Errorf("not changed: %w", err)
	}
	return out, nil
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
