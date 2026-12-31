package app

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type managerEntry struct {
	name, body string
	mode       os.FileMode
}

func managerFixture(t *testing.T, platform string, entries ...managerEntry) []byte {
	t.Helper()
	var b bytes.Buffer
	if platform == "windows" {
		z := zip.NewWriter(&b)
		for _, entry := range entries {
			h := &zip.FileHeader{Name: entry.name, Method: zip.Deflate}
			h.SetMode(entry.mode)
			w, e := z.CreateHeader(h)
			must(t, e)
			_, e = io.WriteString(w, entry.body)
			must(t, e)
		}
		must(t, z.Close())
	} else {
		gz := gzip.NewWriter(&b)
		tw := tar.NewWriter(gz)
		for _, entry := range entries {
			h := &tar.Header{Name: entry.name, Mode: int64(entry.mode.Perm()), Size: int64(len(entry.body)), Typeflag: tar.TypeReg, Format: tar.FormatGNU}
			if entry.mode&os.ModeSymlink != 0 {
				h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, entry.body, 0
			}
			must(t, tw.WriteHeader(h))
			if h.Size > 0 {
				_, e := io.WriteString(tw, entry.body)
				must(t, e)
			}
		}
		must(t, tw.Close())
		_, e := gz.Write(make([]byte, 6<<10))
		must(t, e)
		must(t, gz.Close())
	}
	return b.Bytes()
}

func TestStageManager(t *testing.T) {
	for _, tc := range []struct{ platform, program, license string }{
		{"windows", "DefiladeModManager.exe", "LICENSE"},
		{"linux", "DefiladeModManager/DefiladeModManager", "DefiladeModManager/LICENSE"},
	} {
		t.Run(tc.platform, func(t *testing.T) {
			dir := t.TempDir()
			cache, dst := filepath.Join(dir, "cache"), filepath.Join(dir, "next")
			program := managerEntry{tc.program, "new program", 0755}
			license := managerEntry{tc.license, "license text", 0644}
			data := managerFixture(t, tc.platform, program, license)
			must(t, os.WriteFile(cache, data, 0600))
			hash := strings.ToUpper(storage.Digest(data))
			if tc.platform == runtime.GOOS {
				must(t, stageManager(t.Context(), cache, hash, dst))
			} else {
				must(t, stageManagerFor(t.Context(), tc.platform, cache, hash, dst))
			}
			got, e := os.ReadFile(dst)
			must(t, e)
			if string(got) != program.body {
				t.Fatalf("installed %q", got)
			}
			st, e := os.Stat(dst)
			must(t, e)
			if runtime.GOOS == "linux" && st.Mode()&0100 == 0 {
				t.Fatal("staged file is not executable")
			}
			files, e := os.ReadDir(dir)
			must(t, e)
			if len(files) != 2 {
				t.Fatalf("unexpected extracted files: %v", files)
			}
			if e = stageManagerFor(t.Context(), tc.platform, cache, hash, dst); !errors.Is(e, os.ErrExist) {
				t.Fatalf("existing destination: %v", e)
			}
			must(t, os.Remove(dst))
			if e = stageManagerFor(t.Context(), tc.platform, cache, storage.Digest([]byte("original cache")), dst); !errors.Is(e, badHash) {
				t.Fatalf("changed cache: %v", e)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if e = stageManagerFor(ctx, tc.platform, cache, hash, dst); !errors.Is(e, context.Canceled) {
				t.Fatalf("cancel: %v", e)
			}
			reject := func(t *testing.T, platform string, body []byte) {
				t.Helper()
				must(t, os.WriteFile(cache, body, 0600))
				if e := stageManagerFor(t.Context(), platform, cache, storage.Digest(body), dst); e == nil {
					t.Fatal("accepted invalid release")
				}
				if _, e := os.Lstat(dst); !os.IsNotExist(e) {
					t.Fatalf("partial output: %v", e)
				}
			}
			other := "linux"
			if tc.platform == "linux" {
				other = "windows"
				reject(t, tc.platform, data[:len(data)-1])
				reject(t, tc.platform, managerFixture(t, tc.platform, managerEntry{tc.program, program.body, 0644}, license))
			}
			reject(t, other, data)
			for name, entries := range map[string][]managerEntry{
				"missing license": {program},
				"duplicate":       {program, program},
				"extra":           {program, license, license},
				"traversal":       {{"../" + tc.program, program.body, 0755}, license},
				"wrong case":      {program, {strings.ToLower(tc.license), license.body, 0644}},
				"link":            {program, {tc.license, tc.program, os.ModeSymlink | 0777}},
				"empty program":   {{tc.program, "", 0755}, license},
				"large license":   {program, {tc.license, strings.Repeat("a", managerLicenseLimit+1), 0644}},
			} {
				t.Run(name, func(t *testing.T) {
					reject(t, tc.platform, managerFixture(t, tc.platform, entries...))
				})
			}
		})
	}
}
