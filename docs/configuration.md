# Configuration

dms runs without any configuration, serving the current folder (or `-path`).
Everything below is optional. Most settings can be given as command-line
flags too (`-friendlyName`, `-cachePath`, …, see `dms -h`); renderer
profiles only in the config file.

- [The config file](#the-config-file)
- [Server settings](#server-settings)
- [Renderer profiles](#renderer-profiles)
- [Profile settings](#profile-settings)
- [Subtitles](#subtitles)
- [Transcoding](#transcoding)
- [Bookmarks](#bookmarks)
- [Thumbnails and the cache](#thumbnails-and-the-cache)
- [Windows](#windows)
- [Examples](#examples)

## The config file

`dms -config config.json`. The file is JSON with comments (`//`, `/* */`) and
trailing commas allowed (JSONC/HuJSON). Setting names are not case-sensitive.

- A setting dms doesn't know is logged as an error and left out; the rest of
  the file still applies.
- A setting in the file wins over the same flag.
- Relative paths of `ProfilesPath`, `CachePath` and `BookmarksPath` are
  relative to the config file's folder.

## Server settings

What to serve:

- `Path`: the folder served. Several folders can be served side by side, as
  top-level folders: a list (`["E:\\TV Shows", "E:\\Movies"]`, named as they
  are), or an object of folder and name, in its order
  (`{"/srv/tv": "TV", "/srv/films": ""}`, an empty name: as the folder is
  named).
- `IgnoreHidden`, `IgnoreUnreadable`: leave out hidden or unreadable files
  and folders.
- `IgnorePaths`: names of folders left out wherever they are
  (`["thumbs", ".git"]`).
- `AllowDynamicStreams`: serve streams described by `.dms.json` files (off:
  whoever can write to the media folder could make dms run commands).

The server:

- `FriendlyName`: the name renderers show (default: dms, the user's and the
  computer's name).
- `Http`: the address to listen on (default `:1338`).
- `IfName`: the only network interface to announce on.
- `AllowedIps`: clients allowed, comma-separated IPs and CIDR ranges.
- `DeviceIcon`, `DeviceIconSizes`: the server's icon.
- `NotifyInterval`: between SSDP announcements (default 30 s; in the config
  file in nanoseconds, as a flag `-notifyInterval 60s`).
- `StallEventSubscribe`: never answer event subscriptions (some renderers
  misbehave with them; it applies to all renderers).
- `LogHeaders`: log every HTTP request's and response's headers.

Media handling:

- `NoProbe`: don't run ffprobe (no durations, no transcoding).
- `NoTranscode`: transcode nothing (see [Transcoding](#transcoding)).
- `ForceTranscodeTo`: serve every video as one of the generic transcodes
  (`chromecast`, `vp8`, `web`), for renderers that play nothing else.
- `TranscodeLogPattern`: where ffmpeg's output of transcodes is written;
  `[tsname]` is the item's name.
- `SubtitleFallbackCharset`: the character set of subtitle files that are
  neither UTF-8 nor UTF-16, e.g. `windows-1250` (see
  [Subtitles](#subtitles)).

Files dms keeps:

- `CachePath`: what dms makes once and keeps: ffprobe's results
  (`ffprobe.json`), thumbnails, subtitles extracted from videos. Default:
  `dms` in the user's cache folder (`%LOCALAPPDATA%\dms`,
  `~/.cache/dms`). Anything in it can be deleted; it is made again.
- `FFprobeCachePath`: the ffprobe cache file, when not in `CachePath` (kept
  for configs from before `CachePath`).
- `BookmarksPath`: where renderers stopped playing (see
  [Bookmarks](#bookmarks)). Default: `dms/bookmarks.json` in the user's
  config folder (`%APPDATA%`, `~/.config`). Not in the cache folder: it can't
  be made again.
- `BookmarkMinSeconds`: positions under this remove the bookmark (default
  30, as MiniDLNA).

Renderer profiles:

- `ProfilesPath`: the folder of supplied or imported profiles (default
  `profiles` beside the config file).
- `Profiles`: your own profiles, by name.

## Renderer profiles

A renderer (a TV, a player) gets its own settings from profiles: what it
plays, what subtitles it wants, how it seeks. Without any profile, dms
serves every renderer alike, as upstream dms does.

### Where profiles are

Profiles are in two places, in the same format:

- the folder `ProfilesPath`: one profile per file, named as the file without
  `.json`. These are profiles supplied with dms or imported; you don't edit
  them.
- `Profiles` in the config file: an object of profiles by name. These are
  your own.

Names are not case-sensitive; the same name in both places is an error. They
show in the log and in the URLs of what a renderer is offered.

### Which devices a profile is for

A profile's selectors say which devices it is for:

- none: all devices;
- a kind of device (a brand, a series, a model), by regular expressions (Go's
  syntax; `(?i)` for any case):
  - `UserAgent`: the HTTP User-Agent the device sends;
  - `Manufacturer`, `ModelName`, `ModelNumber`, `FriendlyName`: fields of its
    UPnP device description;
  - the profile is the device's if the User-Agent matches, or all the given
    description fields do;
- one device: `Uuid` (the UDN of its description, `uuid:…`) or `Ip`, alone.

dms reads the description of every renderer that announces itself on the
network (or answers its search), and logs it:

```
INFO device ip=192.168.1.13 type=urn:schemas-upnp-org:device:MediaRenderer:1 manufacturer="Samsung Electronics" model_name=UE55H6200 model_number=AllShare1.0 friendly_name="[TV]Samsung LED55" udn=uuid:0a21fe81-…
```

### How a device's settings are made up

In each place, the folder's and then the config's, a device gets up to three
profiles, each over the ones before, setting by setting:

1. the profile without selectors (at most one per place);
2. the best profile of its kind;
3. its own profile (by `Uuid` over by `Ip`; one per device per place).

So the config's profiles win over the folder's, and a device's own over its
kind's. Objects (`Transcode`) are merged key by key; lists (`Supported`,
`PreferredSubtitleLanguages`) are replaced whole.

Profiles of a kind never combine with each other. Of those matching a device,
the most specific applies:

1. by its description with `ModelName`, `ModelNumber` or `FriendlyName` (a
   series, a model);
2. by its description with `Manufacturer` alone (a brand);
3. by its User-Agent;

then the one of the highest `Priority`; then the first (and the tie is
logged). A device seen only by its User-Agent so far (dms hasn't read its
description yet) gets its profile by the User-Agent.

On a device's first browse, the profiles it gets are logged in the order
applied:

```
INFO profiles client=192.168.1.13 user_agent="SEC_HHP_[TV]Samsung LED55/1.0 DLNADOC/1.50" profiles="samsung-ue55h6200 + All TVs"
```

What is wrong in a profile (an unknown setting, a bad expression, two
profiles for the same device) is logged; the other profiles still apply.

## Profile settings

- `Supported`: what the device plays (see [Transcoding](#transcoding)).
  Without it, the device is taken to play everything. A list of formats:
  - `Containers`: by ffprobe's names (`matroska`, `mp4`, `mpegts`, `avi`,
    `asf`, `mpeg`) or the usual extensions (`mkv`, `ts`, `m2ts`, `mp4`, `mov`,
    `wmv`, `mpg`, `vob`); left out: any;
  - `Video`: `{"Codec": …, "Profiles": […], "MaxLevel": …}` by ffprobe's
    `codec_name`, `profile` and `level` (HEVC's level is 30 times the level:
    93 is 3.1; H.264's 10 times: 41 is 4.1); left out: any;
  - `Audio`: codecs by ffprobe's `codec_name`; left out: any;
  - `MimeType`: the MIME type to give files in these containers, for devices
    that take only another one.
- `MaxTracks`: the most tracks a Matroska file may have; files with more are
  served with fewer subtitle tracks, rewritten on the fly (the file isn't
  changed). Some TVs crash seeking in files with many tracks.
- `PreferredSubtitleLanguages`: subtitle languages wanted first, ISO 639
  (`["cze", "eng"]`).
- `PlainSubtitles`: subtitle files without markup (`<i>`, `{\an8}`), for
  devices that show it as text.
- `PreferredSubtitleCharset`: the character set subtitle files are sent in,
  for devices that don't take UTF-8; subtitles with characters it hasn't go
  as UTF-8.
- `Transcode`: how videos the device doesn't play are transcoded:
  - `Enabled`: `false` transcodes nothing for it (default `true`);
  - `Format`: `"ts"` (the default) or `"ts-bytes"` (see
    [Seeking](#seeking));
  - `BurnInSubtitles`: `"image"` (the default), `"all"` or `"none"` (see
    [Subtitles burnt in](#subtitles-burnt-in));
  - `BurnInTextSize`: the height of burnt-in text subtitles' letters, in
    percent of the picture's (default 7.6);
  - advanced: `VideoArgs`, `AudioArgs` (ffmpeg's arguments for the video and
    audio transcoded), `MuxRateMbps`, `VideoRateFactor`, `MuxRateMinMbps`,
    `MuxRateMaxMbps` (the rate of `"ts-bytes"` transcodes).

## Subtitles

### Subtitle files

Subtitle files next to a video are offered with it, as Jellyfin and Kodi find
them: named as the video, then optional tags, then the extension.

- Extensions: `srt`, `smi`, `ass`, `ssa`, `vtt`. `srt` and `smi` are sent as
  they are; the others as srt, converted by ffmpeg.
- Tags: a language (ISO 639-1 or -2, or its English name: `cs`, `cze`,
  `ces`, `Czech`), `forced` or `foreign` (only the foreign-language parts),
  `sdh`, `cc` or `hi` (for the hard of hearing).
- Examples: `Film.srt`, `Film.cs.srt`, `Film.eng.forced.srt`.

They are sent as UTF-8: a file in UTF-8 or UTF-16 (with a byte order mark or
without) as it is, another as `SubtitleFallbackCharset`. Which 8-bit
character set a file is in can't be told reliably (a detector took Czech
windows-1250 files for windows-1252), so it is a setting.

### Order

Some renderers show only the first subtitles offered, so they are ordered:

1. those in a wanted language, or untagged: files next to the video before
   embedded ones (they were put there on purpose), then by
   `PreferredSubtitleLanguages`, then untagged; of the same language, full
   ones before SDH before forced;
2. then the others, by language.

### Samsung TVs

Older Samsung TVs take subtitle files only from `sec:CaptionInfoEx` in the
item (and from a `CaptionInfo.sec` header, when they ask with
`getCaptionInfo.sec`), as MiniDLNA gives them, and show only the first.
They ignore subtitle URLs longer than about 140 characters (a UE55H6200 took
those of 141, not those of 151, while playing videos at longer URLs), so
subtitle URLs are short: `/subtitle/<token>/<file name, cut short>.srt`. The
token stands for the video and the subtitles until dms restarts; renderers
browse again after that.

When a video has a subtitle file next to it, such a TV shows that one and
not the embedded ones; without one, it shows the embedded ones and lets one
choose.

### Transcodes

Embedded text subtitles don't survive transcoding into MPEG-TS, so for a
transcoded video they are extracted (once, kept in the cache) and offered
as files too. Image subtitles (Blu-ray's PGS, DVD's VobSub) can't be files;
they can be burnt in.

### Subtitles burnt in

`Transcode.BurnInSubtitles` draws subtitles into transcoded video. Burnt in,
they are always shown and can't be turned off, so only subtitles in a
wanted language, or untagged, are burnt in.

- `"image"` (the default): image subtitles, when no text subtitles are in a
  language as wanted. They would be lost otherwise.
- `"all"`: the most wanted subtitles, text or image, for devices that show
  no subtitle files. Text is drawn by libass, with its markup (`<i>`, `<b>`,
  `<font color>`, `{\an8}`).
- `"none"`.

Only videos transcoded anyway are burnt into: a video the device plays isn't
transcoded for its subtitles.

## Transcoding

A device whose profile has `Supported` gets videos it doesn't play
transcoded, only the transcode offered:

- the first video stream and the default (else first) audio stream;
- into MPEG-TS, which DLNA renderers play;
- what the device plays copied, the rest transcoded (default: H.264 at CRF
  18 and AC-3 at 640 kb/s, which keeps 5.1).

A device whose profile doesn't say what it plays gets upstream dms's generic
transcodes besides the file (`t` MPEG-PS, `vp8` WebM, `chromecast` and `web`
MP4), and picks itself.

`NoTranscode` turns off both; a profile's `Transcode.Enabled: false` its
device's. `.ts` files are served as `video/mpeg`, as DLNA's MPEG-TS profiles
give it (some TVs don't take `video/mp2t`).

### Seeking

`Transcode.Format` says how a device seeks in transcodes:

- `"ts"` (the default): by time. The device asks for a time
  (`TimeSeekRange.dlna.org: npt=1200-`) and dms starts ffmpeg there. Windows
  Media Player does so, and most TVs in UMS's profiles (LG, Sony, Panasonic,
  newer Samsung).
- `"ts-bytes"`: by bytes, for devices that seek only so (an older Samsung TV
  shows no time and no seek bar on a transcode seeking by time). The
  transcode has a constant rate, so its size is known before it is made and
  each byte is a time; a range asked for is ffmpeg's output from that time,
  padded to the length asked. Video and audio are then always transcoded
  (copied streams start at the keyframe before, which puts bytes off times).
  The rate follows the source: the video capped at its bitrate times
  `VideoRateFactor` (3.5) gets three quarters of it, within `MuxRateMinMbps`
  (6) and `MuxRateMaxMbps` (40), unless `MuxRateMbps` fixes it.

Players that take a URL as a plain file (VLC, mpv, Kodi) seek by bytes only
in files, not in transcodes.

## Bookmarks

Samsung TVs keep where they stopped playing (`X_SetBookmark`) and resume from
there when dms gives the position back (`sec:dcmInfo`), as MiniDLNA does.
dms keeps each device's own, by its UUID, in `BookmarksPath`:

```json
{
  "Devices": {
    "uuid:0a21fe81-…": {
      "Name": "[TV]Samsung LED55",
      "Positions": {"TV Shows/Fargo/Season 4/01.mkv": 97}
    }
  },
  "Addresses": {"192.168.1.13": "uuid:0a21fe81-…"}
}
```

`Addresses` lets dms know a device by its address after a restart, before it
reads its description again. A TV may reset the position itself near the
end of a video.

## Thumbnails and the cache

Thumbnails are made by ffmpeg (a representative frame a tenth into a video)
as JPEG: DLNA's JPEG_TN (160×160 box) and a bigger JPEG_SM (480×480), with
their sizes given, which older Samsung TVs need not to stretch them. They are
kept in `CachePath`.

## Windows

- dms runs as a service, e.g. with WinSW, with `-config config.json`.
- The firewall must let `dms.exe` in on the network's profile (Private or
  Public); a service gets no prompt.
- Programs on the same computer (Windows Explorer's network view, Windows
  Media Player) find dms: SSDP multicast loopback is on.
- ffmpeg and ffprobe must be on the `PATH` of the service.

## Examples

A minimal config:

```jsonc
{
  "Path": ["D:\\Videos", "E:\\Films"],
  "FriendlyName": "Home",
  "SubtitleFallbackCharset": "windows-1250",
  "Profiles": {
    // for all devices
    "All": { "PreferredSubtitleLanguages": ["cze", "eng"] }
  }
}
```

A profile in the profiles folder, `profiles/samsung-ue55h6200.json`:

```jsonc
// Samsung UE55H6200 (2014)
{
  // by its model; by its User-Agent (that of all Samsung TVs) until dms has
  // read its device description
  "UserAgent": "^SEC_HHP_",
  "ModelName": "^UE55H6200$",
  // seeking crashes it in a Matroska file of more tracks
  "MaxTracks": 32,
  // it hides <i> and the like, and shows {\i1} as text
  "PlainSubtitles": true,
  "Supported": [
    {
      "Video": [
        { "Codec": "h264" },
        { "Codec": "hevc", "Profiles": ["Main"] },
        // 10-bit HEVC only up to level 3.1
        { "Codec": "hevc", "Profiles": ["Main 10"], "MaxLevel": 93 },
        { "Codec": "mpeg4" },
        { "Codec": "mpeg2video" },
        { "Codec": "vc1" }
      ],
      "Audio": ["aac", "ac3", "eac3", "mp3", "dts", "mp2", "flac"]
    }
  ],
  // it seeks in transcodes only by bytes
  "Transcode": { "Format": "ts-bytes" }
}
```

One TV of your own, by its UUID, in the config:

```jsonc
"Profiles": {
  "Kids' room": {
    "Uuid": "uuid:0a21fe81-00aa-1000-adfd-244b0319d200",
    "PreferredSubtitleLanguages": ["cze"],
    "Transcode": { "BurnInSubtitles": "all" }
  }
}
```
