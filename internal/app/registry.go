package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"github.com/theupdateframework/go-tuf/v2/metadata/trustedmetadata"
	"golang.org/x/mod/semver"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Set only public information with -ldflags -X. Never load trust from settings or a backup.
var registryURL, packagesURL, registryRootB64 string

const registryID = "official-community"
const registrySource = "registry:" + registryID
const community = "社区 Registry"

var modKey = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,126}[a-z0-9]$`)
var releaseKey = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,80}$`)
var invalidCatalog = errors.New("社区目录无效或版本不匹配")

type registryRecord struct {
	RegistryID, ModID, ReleaseID, ArtifactID, SHA256 string
	Sequence                                         int64
}
type constraint struct {
	ModID                    string
	MinSequence, MaxSequence int64
}
type recommendation struct {
	ReleaseID, ArtifactID, Handler, Version, SHA256, Channel, MinSE string
	Size, Sequence                                                  int64
	DFLApi                                                          int
	GameVersions                                                    []string
	Dependencies, Conflicts                                         []constraint
}
type listing struct {
	ModID, PluginID, Loader, Name, Author, Description, SourceURL, Distribution string
	Latest                                                                      *recommendation
}
type revocation struct{ Scope, ModID, ReleaseID, SHA256, Reason string }
type directory struct {
	SchemaVersion int
	RegistryID    string
	Revision      int64
	Mods          []listing
	Revocations   []revocation
}
type registryCache struct {
	Roots                                        [][]byte
	Timestamp, Snapshot, Targets, Index, Catalog []byte
	Checked                                      time.Time
}

func registryConfigured() bool {
	return registryRootB64 != "" || registryURL != "" || packagesURL != ""
}
func registryPath() string {
	return filepath.Join(platform.DataDir, "registry-"+storage.Digest([]byte(registryRootB64))+".json")
}
func (d *directory) revoked(h string, rec *registryRecord) string {
	if d == nil {
		return ""
	}
	for _, r := range d.Revocations {
		if r.Scope == "hash" && strings.EqualFold(h, r.SHA256) || r.Scope == "release" && rec != nil && rec.ModID == r.ModID && rec.ReleaseID == r.ReleaseID {
			return "发布已撤销：" + r.Reason
		}
	}
	return ""
}
func (n *network) registryFile(ctx context.Context, path string) ([]byte, error) {
	r, e := n.get(ctx, strings.TrimRight(registryURL, "/")+"/"+path, nil)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	if r.StatusCode != 200 {
		return nil, invalidCatalog
	}
	return readLimit(r.Body, 8<<20)
}

// Replay the complete signed chain for cached data too. An expired snapshot is
// checked at its original acceptance time only for browsing and known denials.
func (n *network) verifyRegistry(ctx context.Context, c *registryCache, previous *directory, online bool) (*directory, error) {
	root, e := base64.StdEncoding.DecodeString(registryRootB64)
	if e != nil {
		return nil, e
	}
	t, e := trustedmetadata.New(root)
	if e != nil {
		return nil, e
	}
	if !online {
		if c.Checked.IsZero() || c.Checked.After(time.Now()) {
			return nil, invalidCatalog
		}
		t.RefTime = c.Checked
	}
	// The unsigned hint only limits downloads. Each next root must be
	// authorized by its predecessor and itself before it can verify timestamp.
	var hint struct{ Signed struct{ RootVersion int64 } }
	if json.Unmarshal(c.Timestamp, &hint) != nil {
		return nil, invalidCatalog
	}
	version := hint.Signed.RootVersion
	if version == 0 {
		version = 1
	}
	for _, raw := range c.Roots {
		if _, e = t.UpdateRoot(raw); e != nil {
			return nil, e
		}
	}
	currentVersion := t.Root.Signed.Version
	if version < currentVersion || version-currentVersion > 32 || !online && version != currentVersion {
		return nil, invalidCatalog
	}
	for v := currentVersion + 1; v <= version; v++ {
		raw, err := n.registryFile(ctx, fmt.Sprintf("metadata/%d.root.json", v))
		if err != nil {
			return nil, err
		}
		if _, err = t.UpdateRoot(raw); err != nil {
			return nil, err
		}
		c.Roots = append(c.Roots, raw)
	}
	if t.Root.Signed.IsExpired(t.RefTime) {
		return nil, invalidCatalog
	}
	stamp, e := t.UpdateTimestamp(c.Timestamp)
	if e != nil {
		return nil, e
	}
	rev := stamp.Signed.Version
	if rev < 1 || previous != nil && rev < previous.Revision {
		return nil, invalidCatalog
	}
	prefix := fmt.Sprintf("revisions/%d/", rev)
	fetch := func(path string, dst *[]byte) error {
		if !online || previous != nil && previous.Revision == rev {
			return nil
		}
		b, e := n.registryFile(ctx, prefix+path)
		*dst = b
		return e
	}
	if e = fetch("metadata/snapshot.json", &c.Snapshot); e != nil {
		return nil, e
	}
	snap, e := t.UpdateSnapshot(c.Snapshot, false)
	if e != nil {
		return nil, e
	}
	if e = fetch("metadata/targets.json", &c.Targets); e != nil {
		return nil, e
	}
	targets, e := t.UpdateTargets(c.Targets)
	if e != nil {
		return nil, e
	}
	target := targets.Signed.Targets["index.json"]
	if target == nil || targets.Signed.Version != rev || snap.Signed.Version != rev {
		return nil, invalidCatalog
	}
	if e = fetch("targets/index.json", &c.Index); e != nil {
		return nil, e
	}
	if e = target.VerifyLengthHashes(c.Index); e != nil {
		return nil, e
	}
	var idx struct {
		SchemaVersion int
		RegistryID    string
		Revision      int64
		ExpiresAt     time.Time
		Catalog       struct {
			Path, SHA256 string
			Size         int
		}
	}
	if json.Unmarshal(c.Index, &idx) != nil || idx.SchemaVersion != 1 || idx.RegistryID != registryID || idx.Revision != rev || !idx.ExpiresAt.After(t.RefTime) || idx.Catalog.Path != fmt.Sprintf("snapshots/%d/catalog.json", rev) {
		return nil, invalidCatalog
	}
	if e = fetch(idx.Catalog.Path, &c.Catalog); e != nil {
		return nil, e
	}
	var d directory
	if len(c.Catalog) != idx.Catalog.Size || storage.Digest(c.Catalog) != idx.Catalog.SHA256 || json.Unmarshal(c.Catalog, &d) != nil || d.SchemaVersion != 1 || d.RegistryID != registryID || d.Revision != rev || d.Mods == nil || d.Revocations == nil {
		return nil, invalidCatalog
	}
	for _, r := range d.Revocations {
		if r.Reason == "" || !(r.Scope == "hash" && storage.ValidHash(r.SHA256) || r.Scope == "release" && modKey.MatchString(r.ModID) && releaseKey.MatchString(r.ReleaseID)) {
			return nil, invalidCatalog
		}
	}
	if previous != nil {
		for _, r := range previous.Revocations {
			if d.revoked(r.SHA256, &registryRecord{ModID: r.ModID, ReleaseID: r.ReleaseID}) == "" {
				return nil, errors.New("社区目录遗漏历史撤销记录")
			}
		}
	}
	if _, e = d.rows(); e != nil {
		return nil, e
	}
	return &d, nil
}
func (n *network) registry(ctx context.Context, online bool) (*directory, error) {
	if !registryConfigured() {
		return nil, nil
	}
	if !transport.SecureURL(registryURL) || !transport.SecureURL(packagesURL) || strings.ContainsAny(registryURL+packagesURL, "?") || registryRootB64 == "" {
		return nil, errors.New("社区源配置不完整")
	}
	var cache registryCache
	var old *directory
	e := storage.LoadJSON(registryPath(), &cache)
	if e == nil {
		old, e = n.verifyRegistry(ctx, &cache, nil, false)
		if e != nil {
			return nil, e
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	}
	n.catalog = old
	if !online || n.cfg.RegistryDisabled {
		return old, nil
	}
	stamp, e := n.registryFile(ctx, "metadata/timestamp.json")
	if e != nil {
		return old, e
	}
	cache.Timestamp = stamp
	now := time.Now().UTC()
	d, e := n.verifyRegistry(ctx, &cache, old, true)
	if e != nil {
		return old, e
	}
	if old == nil || old.Revision != d.Revision {
		cache.Checked = now
		if e = storage.SaveJSON(registryPath(), cache); e != nil {
			return old, e
		}
	}
	n.catalog = d
	return d, nil
}
func (d *directory) rows() (map[string]item, error) {
	rows := map[string]item{}
	ids := map[string]bool{}
	names := map[string]bool{}
	for _, m := range official {
		names[m.ID] = true
	}
	for _, m := range d.Mods {
		id := m.PluginID
		switch m.Loader {
		case "se":
			if !validSEID(id) {
				return nil, invalidCatalog
			}
			id = kinds.SE + id
		case "dfl":
			if !validID(id) {
				return nil, invalidCatalog
			}
		default:
			return nil, invalidCatalog
		}
		if !modKey.MatchString(m.ModID) || ids[m.ModID] || names[strings.ToLower(id)] || m.Distribution != "registry" || m.Name == "" || m.SourceURL != "" && !transport.SecureURL(m.SourceURL) {
			return nil, invalidCatalog
		}
		names[strings.ToLower(id)] = true
		ids[m.ModID] = true
		a := m.Latest
		if a == nil {
			continue
		}
		if a.Channel != "stable" || !validTag(a.Version) || semver.Prerelease(a.Version) != "" || !storage.ValidHash(a.SHA256) || a.SHA256 != strings.ToLower(a.SHA256) || a.Size <= 0 || a.Size > limit || a.Sequence <= 0 || !releaseKey.MatchString(a.ReleaseID) || a.ArtifactID != "main" || a.Handler != m.Loader+"-zip" {
			return nil, invalidCatalog
		}
		if kinds.IsSE(id) && (a.DFLApi != 0 || a.MinSE != "" && !validTag(a.MinSE)) || !kinds.IsSE(id) && (a.DFLApi != 2 || a.MinSE != "") {
			return nil, invalidCatalog
		}
		rec := &registryRecord{registryID, m.ModID, a.ReleaseID, a.ArtifactID, a.SHA256, a.Sequence}
		url := strings.TrimRight(packagesURL, "/") + "/blobs/sha256/" + a.SHA256[:2] + "/" + a.SHA256 + ".zip"
		it := item{Mod: mod{ID: id, Name: m.Name, Description: m.Description, Author: m.Author, Homepage: m.SourceURL, Provider: "registry", Source: registrySource, MinSE: a.MinSE, DFLApi: a.DFLApi}, Latest: candidate{Version: a.Version, Hash: a.SHA256, Size: a.Size, URL: url, Name: m.PluginID + ".zip"}, Origin: community, Registry: rec, Release: a, Revision: d.Revision, Err: d.revoked(a.SHA256, rec)}
		if len(a.GameVersions) > 0 {
			it.Err = "无法核实此发布要求的游戏版本"
		}
		rows[id] = it
	}
	return rows, nil
}
func (it item) upgrade(c component, meta modDetails) bool {
	if c.Source == adoptedSource && kinds.IsSE(it.Mod.ID) && it.Mod.Name != c.Name {
		return false
	}
	if it.Err != "" || c.Source != it.Mod.Source && c.Source != adoptedSource && it.Mod.ID != kinds.Hid {
		return false
	}
	if it.Registry == nil {
		return newer(it.Latest.Version, c.Version)
	}
	old := meta.Registry
	return old != nil && c.Source == registrySource && old.ModID == it.Registry.ModID && old.RegistryID == registryID && it.Registry.Sequence > old.Sequence && (newer(it.Latest.Version, c.Version) || it.Latest.Version == c.Version && it.Registry.SHA256 != old.SHA256)
}
func (n *network) checkRevision(ctx context.Context, revision int64) error {
	if n.cfg.RegistryDisabled {
		return errors.New("社区源已停用")
	}
	d, e := n.registry(ctx, true)
	if e != nil {
		return e
	}
	if d == nil || d.Revision != revision {
		return errors.New("社区目录已变更，请重新检查更新并预览")
	}
	return nil
}
func (b *bundle) bind(it item) {
	b.details.PackageHash = it.Latest.Hash
	if it.Registry != nil {
		b.Source = registrySource
		b.details.Registry = it.Registry
		b.details.Requires = it.Release.Dependencies
		b.details.Conflicts = it.Release.Conflicts
		b.details.MinSE = it.Mod.MinSE
	}
}
func (n *network) importPackage(ctx context.Context, src string, items map[string]item, p *plan) ([]bundle, error) {
	st, e := os.Lstat(src)
	if e != nil {
		return nil, e
	}
	if !st.Mode().IsRegular() {
		return readPackages(ctx, src)
	}
	h, e := storage.HashFile(src)
	if e != nil {
		return nil, e
	}
	if reason := n.catalog.revoked(h, nil); reason != "" {
		return nil, errors.New(reason)
	}
	bs, e := readPackages(ctx, src)
	if e != nil {
		return nil, e
	}
	for i := range bs {
		bs[i].details.PackageHash = h
	}
	if len(bs) == 1 && n.associate != nil {
		b := &bs[0]
		it := items[b.id]
		if it.Registry != nil && it.Err == "" && it.Latest.Hash == h && it.Latest.Version == b.Version && it.Latest.Size == st.Size() && n.associate(it) {
			if e = n.checkRevision(ctx, it.Revision); e != nil {
				return nil, e
			}
			if e = communityPackage(src); e != nil {
				return nil, e
			}
			if again, err := storage.HashFile(src); err != nil || again != h {
				return nil, badHash
			}
			b.bind(it)
			p.catalogRevision = it.Revision
		}
	}
	return bs, nil
}
func (s state) registryConstraints() error {
	versions := map[string]int64{}
	for id := range s.Components {
		if r := s.Details[id].Registry; r != nil {
			versions[r.ModID] = r.Sequence
		}
	}
	for id := range s.Components {
		m := s.Details[id]
		if m.Registry == nil {
			continue
		}
		for _, group := range []struct {
			list     []constraint
			required bool
		}{{m.Requires, true}, {m.Conflicts, false}} {
			for _, c := range group.list {
				v := versions[c.ModID]
				matches := v > 0 && v >= c.MinSequence && (c.MaxSequence == 0 || v <= c.MaxSequence)
				if !modKey.MatchString(c.ModID) || c.MinSequence < 0 || c.MaxSequence < 0 || c.MaxSequence != 0 && c.MaxSequence < c.MinSequence || matches != group.required {
					return fmt.Errorf("%s 与 %s 的依赖或冲突约束未满足", id, c.ModID)
				}
			}
		}
	}
	return nil
}
