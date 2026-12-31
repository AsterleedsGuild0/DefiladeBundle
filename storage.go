package main

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
)

func gameKey(root string) string {
	return "defilade-" + digest([]byte(pathKey(filepath.Clean(root))))
}
func gameStore(root string) string { return filepath.Join(dataDir, "games", gameKey(root)) }

func originals(s state) map[string]bool {
	hashes := map[string]bool{}
	for name, f := range s.Files {
		if f.ID == seCore || name == dll && s.Disabled[coreID] || name == standalone[f.ID].loader {
			hashes[f.Hash] = true
		}
		if f.Original != "" {
			hashes[f.Original] = true
		}
	}
	return hashes
}

func stageStore(root string) (string, error) {
	if _, err := checked(gameStore(root), stateFile); err != nil {
		return "", err
	}
	parent := filepath.Dir(gameStore(root))
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(parent, ".staging-")
}

// Only publish a complete, independently verified copy on the data volume.
func verifyStore(s state, dir string) error {
	loaded, err := readStateAt(s.Root, dir)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(loaded, s) {
		return errors.New("安装记录不一致，未覆盖已有数据")
	}
	return integrityAt(loaded, dir)
}
