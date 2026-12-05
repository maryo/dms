package dms

import (
	"encoding/json"

	"github.com/anacrolix/dms/dlna/dms/profiles"
)

// The profiles' types and functions (see package profiles), as they were
// here.
type (
	Profile           = profiles.Profile
	Profiles          = profiles.Profiles
	TranscodeSettings = profiles.TranscodeSettings
	SupportedFormat   = profiles.SupportedFormat
	VideoFormat       = profiles.VideoFormat
	DeviceDescription = profiles.DeviceDescription
	KnownDevice       = profiles.KnownDevice
)

const DefaultBurnInTextSize = profiles.DefaultBurnInTextSize

var (
	DefaultTranscodeVideoArgs = profiles.DefaultTranscodeVideoArgs
	DefaultTranscodeAudioArgs = profiles.DefaultTranscodeAudioArgs
)

func LoadProfiles(dir string, config json.RawMessage) (*Profiles, error) {
	return profiles.LoadProfiles(dir, config)
}

func ReadKnownDevices(path string) ([]KnownDevice, error) { return profiles.ReadKnownDevices(path) }

func SortKnownDevices(devices []KnownDevice) { profiles.SortKnownDevices(devices) }
