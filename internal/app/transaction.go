package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const stateFile = "state.json"
const journalFile = "pending.json"
const blobs = "backups/"

type component struct{ Name, Source, Version string }
type owned struct{ ID, Hash, Original string }
type state struct {
	Root            string
	Generation      uint64
	Revision        int
	SENeedsOriginal bool `json:",omitempty"`
	Components      map[string]component
	Disabled        map[string]bool       `json:",omitempty"`
	Details         map[string]modDetails `json:",omitempty"`
	Files           map[string]owned
	Dirs            map[string]bool
	Migrated        bool
}
type change struct{ Path, ID, Before, After string }
type journal struct {
	Root       string
	Generation uint64
	Changes    []change
	Created    []string
	Retire     map[string]string `json:",omitempty"`
}
type plan struct {
	catalogRevision int64
	notices         []string
	old, next       state
	changes         map[string]change
	payload         map[string][]byte
	originals       map[string][]byte
	retire          map[string]string
	kept            []string
}

func empty(root string) state {
	return state{Root: root, Components: map[string]component{}, Files: map[string]owned{}, Dirs: map[string]bool{}}
}
func allowed(id, p string) bool {
	if !platform.SafePath(p) {
		return false
	}
	if spec, ok := standalone[id]; ok {
		return spec.allows(p) || p == spec.config()
	}
	if id == kinds.SE {
		return p == seDLL || strings.HasPrefix(p, seDir+"core/") || strings.HasPrefix(p, seDir+"ui/")
	}
	if kinds.IsSE(id) {
		return validSEID(kinds.RawID(id)) && strings.HasPrefix(p, pluginDir(id)+"/") && !personal(p)
	}
	if id == kinds.DFL {
		switch p {
		case platform.DLL, backupDLL, marker, "dfl/core.gd", "dfl/game_version.gd", "dfl/games.json", "dfl/lobby.gd", "dfl/matching.gd", "dfl/notice.gd", "dfl/RELEASE":
			return true
		}
		return false
	}
	return validID(id) && (strings.HasPrefix(p, "dfl/plugins/"+id+"/") || p == teamsConfig && id == "dynamic_teams" || p == report && id == "battle_reports")
}
func managedDir(d string) bool {
	if d == "mods" || d == "dfl" || d == "dfl/plugins" || d == "defilade_zh" || d == "defilade_zh/fonts" || d == "defilade_zh/licenses" {
		return true
	}
	s := strings.Split(d, "/")
	if len(s) >= 2 && s[0] == "mods" {
		return platform.SafePath(d) && (s[1] == "DefiladeSE" || validSEID(s[1]))
	}
	return platform.SafePath(d) && len(s) >= 3 && s[0] == "dfl" && s[1] == "plugins" && validID(s[2])
}
func readState(root string) (state, error) {
	return readStateAt(root, gameStore(root))
}
func readStateAt(root, dir string) (state, error) {
	p, e := platform.Checked(dir, stateFile)
	if e != nil {
		return state{}, e
	}
	var s state
	e = storage.LoadJSON(p, &s)
	if os.IsNotExist(e) {
		return empty(root), nil
	}
	if e != nil {
		return state{}, e
	}
	if !platform.SamePath(root, s.Root) || s.Components == nil || s.Files == nil || s.Dirs == nil || s.Generation == 0 {
		return state{}, errors.New("安装记录损坏或目录已变更")
	}
	for name, f := range s.Files {
		if spec, ok := standalone[f.ID]; ok && (s.Components[f.ID].Version == "" || name == spec.config() || f.Original != "" || name == spec.loader && f.Hash != spec.hash) {
			return state{}, fmt.Errorf("独立 MOD 文件记录无效：%s", name)
		}
		if !allowed(f.ID, name) || !storage.ValidHash(f.Hash) || f.Original != "" && !storage.ValidHash(f.Original) {
			return state{}, fmt.Errorf("文件记录无效：%s", name)
		}
	}
	for id, c := range s.Components {
		if spec, ok := standalone[id]; ok {
			if !validTag(c.Version) || s.Files[spec.loader].ID != id || s.Files[spec.dir+"/"+spec.entry].ID != id || s.Files[spec.dir+"/"+spec.versionFile].ID != id {
				return state{}, errors.New("独立 MOD 记录无效")
			}
		} else if kinds.IsSE(id) {
			if id != kinds.SE && !validSEID(kinds.RawID(id)) || !validTag(c.Version) || s.Files[seDLL].ID != kinds.SE {
				return state{}, errors.New("DefiladeSE 记录无效")
			}
		} else if id != kinds.DFL && (!validID(id) || !validTag(c.Version) || s.Revision == 0) {
			return state{}, errors.New("组件记录无效")
		}
	}
	_, hasCore := s.Components[kinds.DFL]
	if hasCore != (s.Revision > 0) || !hasCore && s.Files[platform.DLL].ID != "" {
		return state{}, errors.New("加载器记录不一致")
	}
	if (s.Components[kinds.SE].Version != "") != (s.Files[seDLL].ID == kinds.SE) {
		return state{}, errors.New("DefiladeSE 加载器记录不一致")
	}
	if s.SENeedsOriginal && (s.Files[seDLL].ID != kinds.SE || s.Files[seDLL].Original != "" || s.Disabled[kinds.SE]) {
		return state{}, errors.New("SE 原件状态无效")
	}
	for id, meta := range s.Details {
		if r := meta.Registry; r != nil && (s.Components[id].Source != registrySource || r.RegistryID != registryID || !modKey.MatchString(r.ModID) || !releaseKey.MatchString(r.ReleaseID) || r.Sequence < 1 || r.ArtifactID != "main" || !storage.ValidHash(r.SHA256) || r.SHA256 != meta.PackageHash) {
			return state{}, invalidCatalog
		}
		if (meta.Directory != "" || meta.UserData) && (!kinds.IsSE(id) || id == kinds.SE || !validModDir(meta.Directory) || s.Components[id].Version == "") {
			return state{}, errors.New("SE 模组位置无效")
		}
	}
	for id := range s.Disabled {
		if s.Components[id].Version == "" || s.Files[activationFile(id)].ID != id {
			return state{}, errors.New("组件启停记录无效")
		}
	}
	if e := s.dependencies(); e != nil {
		return state{}, e
	}
	for d := range s.Dirs {
		if !managedDir(d) {
			return state{}, errors.New("目录记录无效")
		}
	}
	if s.Revision > 0 && (s.Files[platform.DLL].Original == "" || s.Files[platform.DLL].Original != s.Files[backupDLL].Hash) {
		return state{}, errors.New("原版 DLL 记录不一致")
	}
	return s, nil
}
func newPlan(s state) *plan {
	n := s
	n.Generation++
	n.Components = maps.Clone(s.Components)
	n.Disabled = maps.Clone(s.Disabled)
	n.Details = maps.Clone(s.Details)
	n.Files = maps.Clone(s.Files)
	n.Dirs = maps.Clone(s.Dirs)
	return &plan{old: s, next: n, changes: map[string]change{}, payload: map[string][]byte{}, originals: map[string][]byte{}}
}
func (p *plan) preview() string {
	var lines []string
	for _, c := range p.changes {
		action := "替换"
		if c.Before == "" {
			action = "新增"
		} else if c.After == "" {
			action = "移除"
		} else if c.After == p.old.Files[c.Path].Original {
			action = "恢复"
		}
		base, rel := p.old.target(c.ID, c.Path)
		if base != p.old.Root {
			rel = filepath.Join(base, rel)
		}
		lines = append(lines, action+"  "+rel)
	}
	slices.Sort(lines)
	for _, q := range p.kept {
		lines = append(lines, "保留  "+q)
	}
	return p.next.Root + "\n" + strings.Join(append(p.notices, lines...), "\n")
}
func blob(dir, h string) (string, error) {
	if !storage.ValidHash(h) {
		return "", errors.New("备份摘要无效")
	}
	return platform.Checked(dir, blobs+h)
}
func verified(root, h string) (string, error) {
	return verifiedAt(gameStore(root), h)
}
func verifiedAt(dir, h string) (string, error) {
	f, e := blob(dir, h)
	if e != nil {
		return "", e
	}
	if got, e := storage.HashFile(f); e != nil || got != h {
		return "", fmt.Errorf("备份缺失或校验失败：%.12s", h)
	}
	return f, nil
}
func (p *plan) prepare() (journal, error) {
	root := p.old.Root
	j := journal{Root: root, Generation: p.next.Generation, Retire: p.retire}
	if len(p.retire) > 0 {
		if err := integrityWithoutBackup(p.next); err != nil {
			return j, err
		}
		for k, h := range p.retire {
			if got, e := platform.Current(root, legacy+"/"+k); e != nil || got != h {
				return j, fmt.Errorf("旧版记录已改变：%s", k)
			}
		}
	}
	var needed, backupSpace uint64
	for _, c := range p.changes {
		base, rel := p.old.target(c.ID, c.Path)
		got, e := platform.Current(base, rel)
		if e != nil {
			return j, e
		}
		if got != c.Before {
			return j, fmt.Errorf("预览后文件已改变：%s", c.Path)
		}
		if c.Before != "" {
			st, e := os.Stat(filepath.Join(base, rel))
			if e != nil {
				return j, e
			}
			backupSpace += uint64(st.Size())
		}
		needed += uint64(len(p.payload[c.Path]))
		j.Changes = append(j.Changes, c)
		if c.After == "" || rel != c.Path || base != root {
			continue
		}
		for d := path.Dir(c.Path); d != "."; d = path.Dir(d) {
			if !managedDir(d) {
				return j, errors.New("目录越界")
			}
			_, e := os.Stat(filepath.Join(root, d))
			if os.IsNotExist(e) {
				if !slices.Contains(j.Created, d) {
					j.Created = append(j.Created, d)
				}
				p.next.Dirs[d] = true
			} else if e != nil {
				return j, e
			}
		}
	}
	for _, b := range p.originals {
		backupSpace += uint64(len(b))
	}
	dir := gameStore(root)
	if _, err := platform.Checked(dir, stateFile); err != nil {
		return j, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return j, err
	}
	if strings.EqualFold(filepath.VolumeName(dir), filepath.VolumeName(root)) {
		needed += backupSpace
	}
	for base, size := range map[string]uint64{root: needed, dir: backupSpace} {
		free, err := platform.FreeSpace(base)
		if err != nil {
			return j, err
		}
		if free < size+1<<20 {
			return j, fmt.Errorf("磁盘空间不足：%s", base)
		}
	}
	slices.SortFunc(j.Changes, func(a, b change) int {
		if a.Path == b.Path {
			return 0
		}
		// Restore originals before removing scripts; activate loaders last.
		order := func(c change) int {
			if c.Path != platform.DLL && c.Path != seDLL && c.Path != standalone[c.ID].loader {
				return 0
			}
			if p.next.Components[c.ID].Version == "" || p.next.Disabled[c.ID] {
				return -1
			}
			return 1
		}
		if diff := order(a) - order(b); diff != 0 {
			return diff
		}
		return strings.Compare(a.Path, b.Path)
	})
	for h, b := range p.originals {
		dst, e := blob(dir, h)
		if e != nil {
			return j, e
		}
		if storage.Digest(b) != h {
			return j, errors.New("迁移备份无效")
		}
		if e = storage.AtomicWrite(dst, bytes.NewReader(b)); e != nil {
			return j, e
		}
	}
	for _, c := range j.Changes {
		if c.Before == "" {
			continue
		}
		dst, e := blob(dir, c.Before)
		if e != nil {
			return j, e
		}
		base, rel := p.old.target(c.ID, c.Path)
		if e = storage.CopyAtomic(filepath.Join(base, rel), dst); e != nil {
			return j, e
		}
		if _, e = verified(root, c.Before); e != nil {
			return j, e
		}
	}
	for h := range originals(p.next) {
		if _, e := verified(root, h); e != nil {
			return j, e
		}
	}
	return j, nil
}
func replace(s state, c change, data []byte) error {
	root, rel := s.target(c.ID, c.Path)
	if !allowed(c.ID, c.Path) {
		return errors.New("非法事务路径")
	}
	got, e := platform.Current(root, rel)
	if e != nil {
		return e
	}
	if got == c.After {
		return nil
	}
	if got != c.Before {
		return fmt.Errorf("外部修改冲突：%s", c.Path)
	}
	dst := filepath.Join(root, rel)
	switch {
	case c.After == "":
		e = os.Remove(dst)
	case storage.Digest(data) == c.After:
		e = storage.AtomicWrite(dst, bytes.NewReader(data))
	default:
		var src string
		src, e = verified(s.Root, c.After)
		if e == nil {
			e = storage.CopyAtomic(src, dst)
		}
	}
	if e != nil {
		return e
	}
	if got, e = platform.Current(root, rel); e != nil || got != c.After {
		return fmt.Errorf("写入校验失败：%s", c.Path)
	}
	return nil
}
func finish(root string, j journal, s state) error {
	if !platform.SamePath(j.Root, root) || j.Generation == 0 || j.Generation != s.Generation && j.Generation != s.Generation+1 {
		return errors.New("事务与安装记录不匹配")
	}
	dirs := j.Created
	if s.Generation != j.Generation {
		for _, c := range slices.Backward(j.Changes) {
			c.Before, c.After = c.After, c.Before
			if e := replace(s, c, nil); e != nil {
				return fmt.Errorf("回滚暂停：%w", e)
			}
		}
	} else {
		if len(j.Retire) > 0 {
			if err := retireLegacy(s, j.Retire); err != nil {
				return err
			}
		}
		dirs = slices.Collect(maps.Keys(s.Dirs))
	}
	slices.Sort(dirs)
	for _, d := range slices.Backward(dirs) {
		if !managedDir(d) {
			return errors.New("目录记录异常")
		}
		if err := removeEmpty(root, d); err != nil {
			return err
		}
	}
	if e := os.Remove(filepath.Join(gameStore(root), journalFile)); e != nil {
		return e
	}
	return collect(s)
}
func collect(s state) error {
	base := gameStore(s.Root)
	dir, e := platform.Checked(base, strings.TrimSuffix(blobs, "/"))
	if e != nil {
		return e
	}
	entries, e := os.ReadDir(dir)
	if e != nil && !os.IsNotExist(e) {
		return e
	}
	keep := originals(s)
	for _, entry := range entries {
		h := entry.Name()
		if storage.ValidHash(h) && !keep[h] {
			if f, e := verifiedAt(base, h); e == nil {
				if e = os.Remove(f); e != nil {
					return e
				}
			}
		}
	}
	if len(s.Files) == 0 && len(s.Components) == 0 {
		if e := os.Remove(filepath.Join(base, stateFile)); e != nil && !os.IsNotExist(e) {
			return e
		}
		if e := removeEmpty(base, "backups"); e != nil {
			return e
		}
		return removeEmpty(filepath.Dir(base), filepath.Base(base))
	}
	return nil
}
func withLock(root string, fn func() error) error {
	unlock, e := platform.LockGame(root)
	if e != nil {
		return fmt.Errorf("目录写锁：%w", e)
	}
	defer unlock()
	if e = platform.CheckClosed(root); e != nil {
		return e
	}
	return fn()
}
func pending(root string) bool {
	_, e := os.Lstat(filepath.Join(gameStore(root), journalFile))
	return !os.IsNotExist(e)
}
func recoverPlan(root string) error {
	return withLock(root, func() error {
		s, e := readState(root)
		if e != nil {
			return e
		}
		f, e := platform.Checked(gameStore(root), journalFile)
		if e != nil {
			return e
		}
		var j journal
		if e = storage.LoadJSON(f, &j); e != nil {
			return e
		}
		return finish(root, j, s)
	})
}
func (p *plan) commit(ctx context.Context, progress func(string, float64)) error {
	root := p.old.Root
	return withLock(root, func() error {
		if _, e := platform.Path(root); e != nil {
			return e
		}
		s, e := readState(root)
		if e != nil {
			return e
		}
		if s.Generation != p.old.Generation || pending(root) {
			return errors.New("目录状态已变更，请先恢复或刷新")
		}
		dir := gameStore(root)
		file, e := platform.Checked(dir, journalFile)
		if e != nil {
			return e
		}
		j, e := p.prepare()
		if e != nil {
			return e
		}
		if e = storage.SaveJSON(file, j); e != nil {
			return e
		}
		for i, c := range j.Changes {
			progress(c.Path, float64(i)/float64(len(j.Changes)))
			if e = ctx.Err(); e != nil {
				break
			}
			if e = replace(s, c, p.payload[c.Path]); e != nil {
				break
			}
		}
		if e == nil {
			e = ctx.Err()
		}
		if e == nil {
			e = storage.SaveJSON(filepath.Join(dir, stateFile), p.next)
		}
		if e != nil {
			return errors.Join(e, finish(root, j, s))
		}
		return finish(root, j, p.next)
	})
}
