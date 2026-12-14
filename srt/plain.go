// Package srt is subtitles' text as srt has it.
package srt

import "regexp"

// Markup in srt: the tags players take (<i>, <font color="...">, WebVTT's
// <c.yellow> and <v Name>), opening or closing, paired or not, and ASS
// override blocks ({\an8}, {\i1}). Other text in angle brackets is text:
// srt has no escapes.
var (
	tags     = regexp.MustCompile(`(?i)</?(?:i|b|u|s|font|span|ruby|rt|c|v)(?:[\s.][^<>]*)?>`)
	override = regexp.MustCompile(`\{\\[^{}]*\}`)
)

// Plain is the text without markup, for renderers that show it as text.
func Plain(text []byte) []byte {
	return override.ReplaceAll(tags.ReplaceAll(text, nil), nil)
}
