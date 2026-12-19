// Package mkvpatch serves Matroska files changed for renderers, without
// copying anything: the changed bytes take the place of the old ones, so
// that the file keeps its size and everything stays where it was.
//
// For renderers that take fewer tracks than a file has (an older Samsung
// TV crashes on seeking in a file with more than 32), the Tracks element at
// the start of the file is sent rewritten, with fewer subtitle tracks and
// an EBML Void element where the rest were. The blocks of the tracks left
// out are still in the clusters: those of text subtitles (as tracks left
// out are) are made Void elements too, as players may skip the rest of a
// cluster at a block of a track they don't know.
//
// For the audio and subtitles wanted (see MakePlan), the Tracks element is
// sent with its entries in another order and other default flags; flags
// written out where they weren't take the room of the Void element muxers
// leave after it.
//
// For renderers that show the markup of text subtitles as text, or take
// other line breaks, the subtitles' blocks are sent changed (see
// subtitles.go).
package mkvpatch
