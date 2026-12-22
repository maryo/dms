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
An example with the settings commented out is `config.example.json`
(`config.dist.json` in releases): renamed `config.json`, beside dms-gui,
the settings and dms's data stay in that folder (portable).

- A setting dms doesn't know is logged as an error and left out; the rest of
  the file still applies.
- A setting in the file wins over the same flag.
- Relative paths of `dataPath`, `profilesPath`, `cachePath` and
  `bookmarksPath` are relative to the config file's folder.

## Server settings

What to serve:

- `path`: the folder served; its content is shown at the top level.
- `folders`: several folders served side by side instead, each shown as a
  top-level folder: a list (`["E:\\TV Shows", "E:\\Movies"]`, named as they
  are), or an object of folder and name (`{"/srv/tv": "TV", "/srv/films":
  ""}`, an empty name: as the folder is named). They are shown sorted by
  name. An empty list (`[]`) serves nothing. On the command line:
  `-folders` for each (`dms -folders "E:\TV Shows" -folders E:\Movies`).
- `ignoreHidden`, `ignoreUnreadable`: leave out hidden or unreadable files
  and folders.
- `ignorePaths`: names of folders left out wherever they are
  (`["thumbs", ".git"]`).
- `allowDynamicStreams`: serve streams described by `.dms.json` files (off:
  whoever can write to the media folder could make dms run commands).

The server:

- `friendlyName`: the name renderers show (default: dms on the computer's
  name, such as `dms on DESKTOP-1`).
- `http`: the address to listen on (default `:1338`).
- `ifName`: the only network interface to announce on.
- `allowedIps`: clients allowed, comma-separated IPs and CIDR ranges.
  Default: those of local networks (private, shared and link-local
  addresses, this computer), not the internet's; all: `0.0.0.0/0, ::/0`.
- `allowedNetworks`: serve only on these networks, a laptop at home, not
  in a café. On Windows a Wi-Fi is told by its name, and only one with a
  password (WPA, WPA2, WPA3): the computer joins it only if the network
  knows the password too, so one of the same name set up by someone else
  can't pass for it. A cable's network, a Wi-Fi without a password (and
  every network elsewhere) is told by its router, the MAC address of the
  default gateway; that is weaker, the address being no secret (the Wi-Fi
  a router runs sends one next to it to anyone near), but better than
  nothing:
  `"allowedNetworks": ["wifi:Home", "98:3b:67:a5:c2:a0"]`. On others dms
  doesn't announce itself, nor answer. Networks without a router (VPNs,
  virtual ones) are served still. Not given: all networks; empty: none.
  The settings window names them in comments after them, and comments the
  setting out for "Serve on any network".
- `deviceIcon`, `deviceIconSizes`: the server's icon (default: dms's, 48, 120 and 256 pixels).
- `notifyInterval`: between SSDP announcements (default 30 s; in the config
  file in nanoseconds, as a flag `-notifyInterval 60s`).
- `stallEventSubscribe`: never answer event subscriptions (some renderers
  misbehave with them; it applies to all renderers).
- `logHeaders`: log every HTTP request's and response's headers.
- `logLevel`: `"debug"`, `"info"` (the default), `"warn"` or `"error"`. With `"debug"`, each request for a video or subtitles is logged too: when, which part, and how much was sent.

Media handling:

- `noProbe`: don't run ffprobe (no durations, no transcoding).
- `noTranscode`: transcode nothing (see [Transcoding](#transcoding)).
- `forceTranscodeTo`: serve every video as one of the generic transcodes
  (`chromecast`, `vp8`, `web`), for renderers that play nothing else.
- `transcodeLogPattern`: where ffmpeg's output of transcodes is written;
  `[tsname]` is the item's name. Default: `log/[tsname]` in `dataPath`
  (`~/.dms/log/[tsname]`).
- `subtitleFallbackCharset`: the character set of subtitle files that are
  neither UTF-8 nor UTF-16, e.g. `windows-1250` (see
  [Subtitles](#subtitles)).

Files dms keeps:

- `dataPath`: the folder dms keeps its data in. Default: `.dms` in the
  user's home folder. In it, unless set apart below:
  - `cache`: what dms makes once and keeps (`cachePath`);
  - `bookmarks.json`: where renderers stopped playing (`bookmarksPath`);
  - `devices.json`: the devices dms has seen: what they are, the profiles
    they got, when they were last seen on the network and last connected.
    A device not seen for 90 days is left out;
  - `log`: transcode logs (`transcodeLogPattern`).
- `cachePath`: what dms makes once and keeps: ffprobe's results
  (`ffprobe.json`), thumbnails, subtitles extracted from videos. Its files
  are named after the videos (or subtitle files) they are made from.
  Anything in it can be deleted; it is made again.
- `ffprobeCachePath`: the ffprobe cache file, when not in `cachePath` (kept
  for configs from before `cachePath`).
- `bookmarksPath`: where renderers stopped playing (see
  [Bookmarks](#bookmarks)).
- `bookmarkMinSeconds`: positions under this remove the bookmark (default
  30).
- `markLastPlayed`: show what each TV played last. In its folder the file
  is marked: `(▶)` replaces the separator after an episode's number
  (`03 - The War`: `03 (▶) The War`), else goes first (`(▶) Film.mkv`).
  Above, the folders holding it (the series, the season) are marked so
  and come first, also for TVs sorting by title; not at the top (the
  folders served, or a library's sections).

Renderer profiles:

- `profilesPath`: the folder of supplied or imported profiles (default
  `profiles` beside the config file, or beside dms without one, as releases
  have it).
- `profiles`: your own profiles, by name.

## Renderer profiles

A renderer (a TV, a player) gets its own settings from profiles: what it
plays, what subtitles it wants, how it seeks. Without any profile, dms
serves every renderer alike, as upstream dms does.

### Where profiles are

Profiles are in two places, in the same format:

- the folder `profilesPath`: one profile per file, named as the file without
  `.json`. These are profiles supplied with dms (in the repository's and
  releases' `profiles` folder) or imported; you don't edit them.
- `profiles` in the config file: an object of profiles by name. These are
  your own.

Names are not case-sensitive; the same name in both places is an error. They
show in the log and in the URLs of what a renderer is offered.

### Which devices a profile is for

A profile's selectors say which devices it is for:

- none: all devices;
- a kind of device (a brand, a series, a model), by regular expressions (Go's
  syntax; `(?i)` for any case):
  - `userAgent`: the HTTP User-Agent the device sends;
  - `manufacturer`, `modelName`, `modelNumber`, `friendlyName`: fields of its
    UPnP device description;
  - the profile is the device's if the User-Agent matches, or all the given
    description fields do;
- one device: `uuid` (the UDN of its description, `uuid:…`) or `ip`, alone.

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
3. its own profile (by `uuid` over by `ip`; one per device per place).

So the config's profiles win over the folder's, and a device's own over its
kind's. Objects (`transcode`) are merged key by key; lists (`supported`,
`preferredSubtitleLanguages`) are replaced whole.

Profiles of a kind never combine with each other. Of those matching a device,
the most specific applies:

1. by its description with `modelName`, `modelNumber` or `friendlyName` (a
   series, a model);
2. by its description with `manufacturer` alone (a brand);
3. by its User-Agent;

then the one of the highest `priority`; then the first (and the tie is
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

- `supported`: what the device plays (see [Transcoding](#transcoding)).
  Without it, the device is taken to play everything. A list of formats:
  - `containers`: by ffprobe's names (`matroska`, `mp4`, `mpegts`, `avi`,
    `asf`, `mpeg`) or the usual extensions (`mkv`, `ts`, `m2ts`, `mp4`, `mov`,
    `wmv`, `mpg`, `vob`); left out: any;
  - `video`: `{"codec": …, "profiles": […], "maxLevel": …}` by ffprobe's
    `codec_name`, `profile` and `level` (HEVC's level is 30 times the level:
    93 is 3.1; H.264's 10 times: 41 is 4.1); left out: any;
  - `audio`: codecs by ffprobe's `codec_name`; left out: any;
  - `mimeType`: the MIME type to give files in these containers, for devices
    that take only another one.
- `maxTracks`: the most tracks a Matroska file may have; files with more are
  served with fewer subtitle tracks (the file itself isn't changed), for TVs
  that crash seeking in files with many tracks. The subtitles kept are the
  most wanted, in the order below.
- `preferredSubtitleLanguages`: subtitle languages wanted first, ISO 639
  (`["cze", "eng"]`). In Matroska files they are also put first, and the
  first is turned on, unless it is in the language of the audio played (or
  in one listed after it): then only forced subtitles in that language are.
- `preferOriginalAudio`: in Matroska files, the original audio first and
  turned on: the track flagged so, or else one named so (`"English
  [Original]"`, `"Noruego [V.O.]"`).
- `preferredAudioLanguages`: audio languages next, ISO 639 (`["cze"]` to
  get Czech dubbing).
- `avoidedAudioLanguages`: audio languages last, as they are often dubbed
  (`["cze", "slo"]` for originals rather than Czech or Slovak dubbing).
  With none of these three, the audio is as in the file.
- `plainSubtitles`: subtitles without markup (`<i>`, `{\an8}`), for devices
  that show it as text; also those in Matroska files (the files themselves
  aren't changed).
- `embeddedSubtitleLineBreak`: `"cr"` or `"lf"`, for devices that break the
  lines of subtitles in a video only at that one (the Samsung UE55H6200:
  `"cr"`). For now in Matroska files only.
- `preferredSubtitleCharset`: the character set subtitle files are sent in,
  for devices that don't take UTF-8; subtitles with characters it hasn't go
  as UTF-8.
- `transcode`: how videos the device doesn't play are transcoded:
  - `enabled`: `false` transcodes nothing for it (default `true`);
  - `format`: `"ts"` (the default), `"ts-bytes"` or `"mkv"` (see
    [Seeking](#seeking));
  - `burnInSubtitles`: `"image"` (the default), `"all"` or `"none"` (see
    [Subtitles burnt in](#subtitles-burnt-in));
  - `burnInTextSize`: the height of burnt-in text subtitles' letters, in
    percent of the picture's (default 7.6);
  - advanced, rarely needed: `videoArgs`, `audioArgs` (ffmpeg's arguments
    for the video and audio transcoded); `muxRateMbps`, `videoRateFactor`,
    `muxRateMinMbps`, `muxRateMaxMbps` (the bitrate of `"ts-bytes"` and
    `"mkv"` transcodes, by default following the original's).

## Subtitles

### Subtitle files

Subtitle files next to a video are offered with it, as Jellyfin and Kodi find
them: named as the video, then optional tags, then the extension.

- Extensions: `srt`, `smi`, `ass`, `ssa`, `vtt`.
- Tags: a language (ISO 639-1 or -2, or its English name: `cs`, `cze`,
  `ces`, `Czech`), `forced` or `foreign` (only the foreign-language parts),
  `sdh`, `cc` or `hi` (for the hard of hearing).
- Examples: `Film.srt`, `Film.cs.srt`, `Film.eng.forced.srt`.

Files in UTF-8 or UTF-16 are read as they are; others in
`subtitleFallbackCharset`: which older character set a file is in can't be
told reliably.

### Order

Some TVs show only the first subtitles offered, so they are ordered:

1. those in a wanted language, or untagged: files next to the video before
   embedded ones (they were put there on purpose), then by
   `preferredSubtitleLanguages`, then untagged; of the same language, full
   ones before SDH before forced;
2. then the others, by language.

Some TVs don't offer a video's embedded subtitles when it has a subtitle
file next to it.

### Transcodes

A transcoded video's embedded text subtitles are offered as subtitle files.
Image subtitles (Blu-ray's PGS, DVD's VobSub) can't be; they can be burnt
in.

### Subtitles burnt in

`transcode.burnInSubtitles` draws subtitles into transcoded video. Burnt in,
they are always shown and can't be turned off, so only subtitles in a
wanted language, or untagged, are burnt in.

- `"image"` (the default): image subtitles, when no text subtitles are in a
  language as wanted. They would be lost otherwise.
- `"all"`: the most wanted subtitles, text or image, for devices that show
  no subtitle files. Their formatting (italics, colours, position) is kept.
- `"none"`.

Only videos transcoded anyway are burnt into: a video the device plays isn't
transcoded for its subtitles.

## Transcoding

A device whose profile has `supported` gets videos it doesn't play
transcoded, only the transcode offered:

- with its video and its default (else first) audio track;
- into MPEG-TS, which DLNA renderers play;
- what the device plays kept as it is, the rest converted (by default to
  H.264 and to AC-3, which keeps 5.1).

A device whose profile doesn't say what it plays gets upstream dms's generic
transcodes besides the file (`t` MPEG-PS, `vp8` WebM, `chromecast` and `web`
MP4), and picks itself.

`noTranscode` turns off both; a profile's `transcode.Enabled: false` its
device's.

### Seeking

`transcode.format` says how a device seeks in transcodes:

- `"ts"` (the default): by time, as most TVs and Windows Media Player do.
- `"ts-bytes"`: for TVs that can't seek by time (older Samsungs, for
  example): the transcode has a constant bitrate, so that they can seek in
  it by bytes.
- `"mkv"`: for the same TVs, Matroska with all the video's subtitles and
  audio tracks in it, so that they are chosen (and subtitles switched off)
  on the TV; its index is made up front, a point every two seconds, and
  the TV seeks by it. The video is always transcoded.

## Bookmarks

TVs that support it resume videos where they stopped. dms keeps each TV's
positions in `bookmarksPath`:

```json
{
  "Devices": {
    "uuid:0a21fe81-…": {
      "Name": "[TV]Samsung LED55",
      "Positions": {"E:\\TV Shows\\Fargo\\Season 4\\01.mkv": 97}
    }
  },
  "Addresses": {"192.168.1.13": "uuid:0a21fe81-…"}
}
```

Positions are kept by the files' paths on the disk, so they stay when the
folders served are set differently.

A TV may reset the position itself near the end of a video.

## Thumbnails and the cache

Thumbnails of videos and pictures are made by ffmpeg and kept in
`cachePath`.

## Running as a service

dms logs to its output (standard error), as services do; it has no service
code of its own. A service manager runs it and keeps its log: systemd (in
its journal), or on Windows a service wrapper such as
[WinSW](https://github.com/winsw/winsw) (in log files).

The settings window installs it so:

- On Windows, one service for the computer, `dms`, run by WinSW as
  LocalService and started with the computer. WinSW and its settings are
  in `%ProgramData%\dms`; by default the config, dms's data and the log
  (`logs\dms.err.log`) too. With the settings in the program's folder,
  the log goes there too. LocalService must be able to read the folders
  served (other users' profile folders it can't) and to write to the data
  folder. The user who installed it may start and stop it without being
  an administrator.
- On Linux, a systemd user service, kept running without a session
  (`loginctl enable-linger`); its log in the journal (`journalctl --user
  -u dms`). Its config is `~/.dms/config.json` by default.

On Linux, where firewalld runs (Fedora, openSUSE, RHEL and its kin; the
others have no firewall on by default), the settings window tells whether
the zones of the computer's networks let in dms's port (TCP) and SSDP (UDP
1900, by which devices find dms), and lets them in (Allow access, asking
for the password).

## The settings window

`dms-gui`, beside dms in the Linux and Windows releases, changes the most
used settings (the server's name, folders, subtitle languages, a device's
own settings), keeping the config file's comments, and installs,
uninstalls, starts and stops the service. It shows the devices dms has
seen and the service's log. It changes the config given by `-config
file`, else the installed service's, else a `config.json` beside dms-gui
(portable: settings and data in the program's folder), else the default
one: `%ProgramData%\dms\config.json` on Windows, `~/.dms/config.json` on
Linux, with dms's data beside it. Installing the service, it asks where
to keep them: there, or in the program's folder (if it can be written
to), moved there. Its allowed
networks keep dms to them (a config it makes starts with the network the
computer is on; "Serve on any network" lifts it); elsewhere the window says
dms isn't served there, and Allow adds that network. On
Linux it adds itself to the desktop's menu.

## Windows

- The firewall must let `dms.exe` in on the network's profile (Private or
  Public); a service gets no prompt. The settings window tells whether it
  does on the network the computer is on and sets it: Allow makes a rule
  for private networks (as installing the service does), Firewall… changes
  it. Allowed on public networks, dms can in some cases be seen from the
  internet too: a computer with a public address and no router, or one
  whose router lets IPv6 connections in.
- Programs on the same computer (Windows Explorer's network view, Windows
  Media Player) find dms too.
- ffmpeg and ffprobe must be on the `PATH` of the service.

## Examples

A minimal config:

```jsonc
{
  "folders": ["D:\\Videos", "E:\\Films"],
  "friendlyName": "Home",
  "subtitleFallbackCharset": "windows-1250",
  "profiles": {
    // for all devices
    "All": { "preferredSubtitleLanguages": ["cze", "eng"] }
  }
}
```

A profile in the profiles folder, `profiles/samsung-ue55h6200.json`:

```jsonc
// Samsung UE55H6200 (2014)
{
  // by its model; by its User-Agent (that of all Samsung TVs) until dms has
  // read its device description
  "userAgent": "^SEC_HHP_",
  "modelName": "^UE55H6200$",
  // seeking crashes it in a Matroska file of more tracks
  "maxTracks": 32,
  // it hides <i> and the like, and shows {\i1} as text
  "plainSubtitles": true,
  // in Matroska files it breaks subtitle lines only at a CR
  "embeddedSubtitleLineBreak": "cr",
  "supported": [
    {
      "video": [
        { "codec": "h264" },
        { "codec": "hevc", "profiles": ["Main"] },
        // 10-bit HEVC only up to level 3.1
        { "codec": "hevc", "profiles": ["Main 10"], "maxLevel": 93 },
        { "codec": "mpeg4" },
        { "codec": "mpeg2video" },
        { "codec": "vc1" }
      ],
      // FLAC only in audio files (they aren't transcoded), not in videos
      "audio": ["aac", "ac3", "eac3", "mp3", "dts", "mp2"]
    }
  ],
  // it seeks in transcodes only by bytes
  "transcode": { "format": "ts-bytes" }
}
```

One TV of your own, by its UUID, in the config:

```jsonc
"profiles": {
  "Kids' room": {
    "uuid": "uuid:0a21fe81-00aa-1000-adfd-244b0319d200",
    "preferredSubtitleLanguages": ["cze"],
    "transcode": { "burnInSubtitles": "all" }
  }
}
```
