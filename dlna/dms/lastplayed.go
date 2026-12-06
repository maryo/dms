package dms

import (
	"path"
	"regexp"
	"strings"
)

// LastPlayedMark marks what a renderer played last (with MarkLastPlayed):
// after an episode's number, else (a film, a folder holding it) before the
// title. "(" is first in ASCII order: TVs sorting by title put it at the
// top ("▶" alone went last).
const LastPlayedMark = "(▶)"

// A title's leading number (an episode's: "03", "S01E03", "1x03") and the
// separator after it. A plain number has at most 3 digits (not a year,
// "1923") and needs a separator or the end after it ("3D" isn't one).
var leadingNumber = regexp.MustCompile(
	`^(\s*(?:[Ss]\d{1,3}\s?[Ee]\d{1,4}|\d{1,2}[xX]\d{1,4})|\s*\d{1,3}(?:[-–—.:_\s]|$))`)

// markTitle is the title marked: the mark in place of the separator after
// a leading number ("03 - The War": "03 (▶) The War"), else first.
func markTitle(title string) string {
	m := leadingNumber.FindString(title)
	if m == "" {
		return LastPlayedMark + " " + title
	}
	number := strings.TrimRight(m, "-–—.:_ \t")
	rest := strings.TrimLeft(title[len(number):], "-–—.:_ \t")
	if rest == "" {
		return number + " " + LastPlayedMark
	}
	return number + " " + LastPlayedMark + " " + rest
}

// played notes that the renderer played the object: in each folder up to
// the root, it, or the folder holding it, is the last played. Saved when it
// changes.
func (b *Bookmarks) played(device, objectPath string) {
	if b == nil || device == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.file.Devices[device]
	if d == nil {
		d = &deviceBookmarks{}
		b.file.Devices[device] = d
	}
	if d.LastPlayed == nil {
		d.LastPlayed = map[string]string{}
	}
	changed := false
	for p := path.Clean(objectPath); p != "." && p != "/"; p = path.Dir(p) {
		dir, key := b.keyOf(path.Dir(p)), b.keyOf(p)
		if d.LastPlayed[dir] != key {
			d.LastPlayed[dir], changed = key, true
		}
	}
	if changed {
		b.save()
	}
}

// lastPlayed says whether the object is the last the renderer played in
// its folder (it, or what is in it).
func (b *Bookmarks) lastPlayed(device, objectPath string) bool {
	if b == nil || device == "" {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	d := b.file.Devices[device]
	if d == nil {
		return false
	}
	p := path.Clean(objectPath)
	return d.LastPlayed[b.keyOf(path.Dir(p))] == b.keyOf(p)
}
