package mod

import (
	"bytes"
	"encoding/json"
	"path"
)

type Manifest struct {
	ID, Name, Version, Author, Description, Patches string
	API                                             int
	Entry                                           *string
	Packs, Depends                                  []string
}

func DecodeManifest(data []byte, base string, se bool) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &m); err != nil {
		return m, err
	}
	if se && m.Version == "" {
		m.Version = "0.1.0"
	}
	if se && m.ID == "" {
		m.ID = path.Base(base)
	}
	if m.Name == "" {
		m.Name = m.ID
	}
	return m, nil
}
