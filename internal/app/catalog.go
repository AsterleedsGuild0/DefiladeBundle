package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	resources "github.com/AsterleedsGuild0/DefiladeBundle/internal/catalog"
	platform "github.com/AsterleedsGuild0/DefiladeBundle/internal/game"
	kinds "github.com/AsterleedsGuild0/DefiladeBundle/internal/loader"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"golang.org/x/mod/semver"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const project = "AsterleedsGuild0/DefiladeModManager"
const loaderRepo = "Tr-st-n/T-Defilade-Mods"
const backupDLL = "libgodotsteam.beforedfl.dll"
const marker = "dfl/ANY_VERSION"
const teamsConfig = "dfl/dynamic_teams.json"
const report = "BattleReports.html"
const limit = 64 << 20

var version string

type loader struct {
	Revision, API int
	Commit        string
	Originals     []string
	Files         map[string]string
}
type mod struct {
	Author, Description, Homepage                           string
	ID, Name, Provider, Repo, Archive, URL, Version, SHA256 string
	Size                                                    int64
	AllowPrerelease                                         bool
	DFLApi                                                  int
	Framework, MinSE                                        string
	Source                                                  string `json:"-"`
}
type source struct {
	BaseURL       string
	Name          string
	SchemaVersion int
	Mods          []mod
}
type artifact struct {
	Name   string
	URL    string `json:"browser_download_url"`
	Size   int64
	Digest string
}
type release struct {
	Tag               string `json:"tag_name"`
	Draft, Prerelease bool
	Assets            []artifact
	Body              string
}
type candidate struct {
	Version, Name, URL, Hash, Sums, Notes string
	Size                                  int64
}

var official = []mod{
	{ID: "dynamic_teams", Name: "多人扩容", Repo: "AsterleedsGuild0/DefiladeMutiPlayer", Archive: "DefiladeMultiPlayer-{tag}.zip", Provider: "github", Source: "官方", AllowPrerelease: true, DFLApi: 2},
	{ID: "defilade_optimizer", Name: "性能优化", Repo: "AsterleedsGuild0/DefiladeOptimizer", Archive: "DefiladeOptimizer-{tag}.zip", Provider: "github", Source: "官方", AllowPrerelease: true, DFLApi: 2},
	{ID: "battle_reports", Name: "战报分析", Repo: "AsterleedsGuild0/Defilade-AAR", Archive: "BattleReports-{tag}.zip", Provider: "github", Source: "官方", AllowPrerelease: true, DFLApi: 2},
	{ID: "defilade_lobby_ui", Name: "大厅优化", Repo: "AsterleedsGuild0/DefiladeLobbyUI", Archive: "DefiladeLobbyUI-{tag}.zip", Provider: "github", Source: "官方", AllowPrerelease: true, DFLApi: 2},
}
var managerMod = mod{Repo: project, Archive: platform.ManagerArchive}
var tagPattern = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9.-]+)?$`)
var idPattern = regexp.MustCompile(`^[a-z0-9_-]{1,80}$`)
var repoPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]+/[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
var archivePattern = regexp.MustCompile(`^[a-zA-Z0-9_.-]*\{tag\}[a-zA-Z0-9_.-]*\.zip$`)

func validID(id string) bool { return idPattern.MatchString(id) && platform.Local(id) && id != "dfl" }
func validTag(v string) bool { return tagPattern.MatchString(v) && semver.IsValid(v) }
func parseLoader(b []byte) (loader, error) {
	var d, base loader
	if json.Unmarshal(b, &d) != nil || json.Unmarshal(resources.Baseline, &base) != nil || d.Revision < base.Revision || d.API != 2 || !regexp.MustCompile(`^[a-f0-9]{40}$`).MatchString(d.Commit) || len(d.Originals) == 0 || len(d.Files) != len(base.Files) {
		return loader{}, errors.New("不兼容的 DFL 清单")
	}
	for path := range base.Files {
		if !storage.ValidHash(d.Files[path]) {
			return loader{}, fmt.Errorf("无效 DFL 文件：%s", path)
		}
		d.Files[path] = strings.ToLower(d.Files[path])
	}
	for i, h := range d.Originals {
		if !storage.ValidHash(h) {
			return loader{}, errors.New("原版摘要无效")
		}
		d.Originals[i] = strings.ToLower(h)
	}
	return d, nil
}
func (d loader) hasUpdate(installed int) bool {
	return installed > 0 && d.Revision > installed
}

const loaderPath = "internal/catalog/dfl.json"

func (n *network) loader(ctx context.Context) (loader, error) {
	b, rawErr := n.metadata(ctx, "https://raw.githubusercontent.com/"+project+"/main/"+loaderPath)
	if rawErr == nil {
		return parseLoader(b)
	}
	if ctx.Err() != nil {
		return loader{}, ctx.Err()
	}
	// The Contents API serves the same file without requiring a connection to Raw.
	b, err := n.metadata(ctx, githubAPI+"repos/"+project+"/contents/"+loaderPath+"?ref=main")
	if err == nil {
		var file struct {
			Encoding string
			Content  []byte
		}
		if json.Unmarshal(b, &file) != nil || file.Encoding != "base64" {
			return loader{}, errors.New("GitHub API 返回的 DFL 清单格式错误")
		}
		return parseLoader(file.Content)
	}
	if ctx.Err() != nil {
		return loader{}, ctx.Err()
	}
	d, _ := parseLoader(resources.Baseline)
	return d, fmt.Errorf("使用内置 DFL 清单：Raw %s，GitHub API %w", probeError(rawErr), err)
}

const sourceTemplate = `{
  "schemaVersion": 1,
  "name": "社区模组库",
  "mods": [
    {
      "id": "my_dfl_mod",
      "name": "DFL 示例",
      "framework": "DFL",
      "dflApi": 2,
      "provider": "github",
      "repo": "owner/my-dfl-mod",
      "archive": "MyMod-{tag}.zip"
    },
    {
      "id": "my_se_mod",
      "name": "SE 示例",
      "framework": "SE",
      "minSE": "v1.3.2",
      "author": "作者",
      "description": "模组说明",
      "homepage": "https://github.com/owner/my-se-mod",
      "provider": "github",
      "repo": "owner/my-se-mod",
      "archive": "MySEMod-{tag}.zip"
    }
  ]
}`

func sourceAddress(input string) (string, error) {
	addr := strings.TrimSpace(input)
	if filepath.IsAbs(addr) {
		return filepath.Clean(addr), nil
	}
	repo := strings.TrimSuffix(strings.TrimPrefix(addr, "https://github.com/"), "/")
	if repoPattern.MatchString(repo) {
		return "https://raw.githubusercontent.com/" + repo + "/main/mods.json", nil
	}
	if !transport.SecureURL(addr) {
		return "", errors.New("请输入 GitHub 用户/仓库、HTTPS 地址或本地 JSON 完整路径")
	}
	if strings.HasPrefix(addr, "https://github.com/") {
		if prefix, rest, ok := strings.Cut(repo, "/blob/"); ok && repoPattern.MatchString(prefix) {
			return "https://raw.githubusercontent.com/" + prefix + "/" + rest, nil
		}
	}
	return addr, nil
}

func (s source) summary() string {
	se := 0
	for _, m := range s.Mods {
		if kinds.IsSE(m.ID) {
			se++
		}
	}
	return fmt.Sprintf("%s  ·  DFL %d  ·  SE %d", s.Name, len(s.Mods)-se, se)
}

func (n *network) source(ctx context.Context, addr string) (source, error) {
	var s source
	var b []byte
	addr, e := sourceAddress(addr)
	if e != nil {
		return s, e
	}
	if filepath.IsAbs(addr) {
		f, err := os.Open(addr)
		if err != nil {
			return s, err
		}
		defer f.Close()
		b, e = readLimit(f, 2<<20)
	} else {
		b, e = n.metadata(ctx, addr)
	}
	if e != nil {
		return s, e
	}
	if json.Unmarshal(b, &s) != nil || s.SchemaVersion != 1 || len(s.Mods) == 0 || len(s.Mods) > 1000 || s.Name == "" {
		return s, errors.New("数据源格式无效")
	}
	var base *url.URL
	if s.BaseURL != "" {
		if !transport.SecureURL(s.BaseURL) {
			return s, errors.New("baseURL 必须为 HTTPS 目录")
		}
		base, _ = url.Parse(s.BaseURL)
		if base.RawQuery != "" || !strings.HasSuffix(base.Path, "/") {
			return s, errors.New("baseURL 必须以 / 结尾且无查询参数")
		}
	} else if transport.SecureURL(addr) {
		base, _ = url.Parse(addr)
	}
	sourceID := storage.Digest([]byte(addr))
	ids := map[string]bool{}
	for _, v := range official {
		ids[v.ID] = true
	}
	for i := range s.Mods {
		m := &s.Mods[i]
		m.Source = sourceID
		if m.Homepage != "" && !transport.SecureURL(m.Homepage) {
			return s, fmt.Errorf("%s 主页须为 HTTPS", m.ID)
		}
		switch strings.ToLower(m.Framework) {
		case "defiladese", "se":
			if !validSEID(m.ID) || m.DFLApi != 0 || m.MinSE != "" && !validTag(m.MinSE) {
				return s, fmt.Errorf("DefiladeSE 插件声明无效：%s", m.ID)
			}
			m.ID = kinds.SE + m.ID
		case "", "dfl":
			if m.Framework != "" && m.DFLApi == 0 {
				m.DFLApi = 2
			}
			if !validID(m.ID) || m.DFLApi != 2 || m.MinSE != "" {
				return s, fmt.Errorf("DFL 插件声明无效：%s", m.ID)
			}
		default:
			return s, fmt.Errorf("未知加载器：%s", m.Framework)
		}
		if ids[m.ID] || m.Name == "" {
			return s, fmt.Errorf("插件 ID 冲突或不兼容：%s", m.ID)
		}
		ids[m.ID] = true
		if m.Provider == "" {
			if m.URL != "" {
				m.Provider = "https"
			} else if m.Repo != "" {
				m.Provider = "github"
			}
		}
		switch m.Provider {
		case "github":
			if !repoPattern.MatchString(m.Repo) || !archivePattern.MatchString(m.Archive) {
				return s, errors.New("GitHub 地址或附件名无效")
			}
		case "https":
			if base != nil && platform.SafePath(m.URL) {
				rel, err := url.Parse(m.URL)
				if err != nil || rel.IsAbs() || !platform.SafePath(rel.Path) {
					return s, fmt.Errorf("无效下载路径：%s", m.ID)
				}
				m.URL = base.ResolveReference(rel).String()
			}
			if !transport.SecureURL(m.URL) || !validTag(m.Version) || !storage.ValidHash(m.SHA256) || m.Size <= 0 || m.Size > limit || (!m.AllowPrerelease && semver.Prerelease(m.Version) != "") {
				return s, errors.New("静态源须指定 HTTPS、v版本、大小与 SHA256")
			}
		default:
			return s, errors.New("不支持的数据源类型")
		}
	}
	return s, nil
}
func choose(m mod, list []release) candidate {
	var best candidate
	for _, r := range list {
		if r.Draft || !validTag(r.Tag) || (!m.AllowPrerelease && (r.Prerelease || semver.Prerelease(r.Tag) != "")) || semver.Compare(r.Tag, best.Version) <= 0 {
			continue
		}
		name := strings.ReplaceAll(m.Archive, "{tag}", r.Tag)
		c := candidate{Name: name, Version: r.Tag, Notes: r.Body}
		prefix := "https://github.com/" + m.Repo + "/releases/download/" + r.Tag + "/"
		for _, a := range r.Assets {
			if !strings.EqualFold(a.URL, prefix+a.Name) {
				continue
			}
			switch a.Name {
			case name:
				c.URL = a.URL
				c.Size = a.Size
				c.Hash, _ = strings.CutPrefix(a.Digest, "sha256:")
			case "SHA256SUMS.txt":
				c.Sums = a.URL
			}
		}
		if c.URL != "" && c.Size > 0 && c.Size <= limit {
			best = c
		}
	}
	return best
}
func (n *network) latest(ctx context.Context, m mod) (candidate, error) {
	if m.Provider == "https" {
		return candidate{Version: m.Version, Name: kinds.RawID(m.ID) + ".zip", URL: m.URL, Hash: m.SHA256, Size: m.Size}, nil
	}
	best, err := n.githubCandidate(ctx, m)
	return n.prepareRelease(ctx, m, best, err)
}

func (n *network) githubCandidate(ctx context.Context, m mod) (candidate, error) {
	var best candidate
	for page := 1; ; page++ {
		b, e := n.metadata(ctx, releasesURL(m.Repo, page))
		if e != nil {
			return best, e
		}
		var list []release
		if e = json.Unmarshal(b, &list); e != nil {
			return best, e
		}
		c := choose(m, list)
		if semver.Compare(c.Version, best.Version) > 0 {
			best = c
		}
		if len(list) < 100 {
			break
		}
		if page >= 20 {
			return candidate{}, errors.New("版本列表过长")
		}
	}
	return best, nil
}

func (n *network) prepareRelease(ctx context.Context, m mod, best candidate, apiErr error) (candidate, error) {
	if apiErr == nil {
		return n.checkRelease(ctx, best)
	}
	var quota *quotaError
	if !errors.As(apiErr, &quota) {
		return candidate{}, apiErr
	}
	best = n.withoutAPI(ctx, m)
	if best.URL == "" {
		n.recordFallback(quota, false)
		return candidate{}, apiErr
	}
	c, err := n.checkRelease(ctx, best)
	n.recordFallback(quota, err == nil)
	return c, err
}

func (n *network) checkRelease(ctx context.Context, best candidate) (candidate, error) {
	if best.URL == "" {
		return candidate{}, errors.New("暂无兼容附件")
	}
	if best.Hash == "" && best.Sums != "" {
		b, e := n.metadata(ctx, best.Sums)
		if e != nil {
			return candidate{}, e
		}
		for line := range strings.Lines(string(b)) {
			fields := strings.Fields(line)
			if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == best.Name {
				best.Hash = fields[0]
				break
			}
		}
	}
	if !storage.ValidHash(best.Hash) {
		return candidate{}, errors.New("缺少可信 SHA256")
	}
	return best, nil
}
func stableManager(v string) bool {
	return validTag(v) && semver.Prerelease(v) == ""
}

func managerUpgrade(installed, target string) bool {
	return stableManager(installed) && stableManager(target) && semver.Compare(target, installed) > 0
}

func (c candidate) managerUpdate() bool {
	return managerUpgrade(version, c.Version) && c.Name == strings.ReplaceAll(platform.ManagerArchive, "{tag}", c.Version) &&
		strings.EqualFold(c.URL, "https://github.com/"+project+"/releases/download/"+c.Version+"/"+c.Name) && storage.ValidHash(c.Hash)
}
func readLimit(r io.Reader, max int64) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, max+1))
	if int64(len(b)) > max {
		return nil, errors.New("文件过大")
	}
	return b, e
}
func extract(file string, m mod, tag string) (map[string][]byte, error) {
	b, e := sourcePackage(context.Background(), file, m, tag)
	return b.files, e
}
func (n *network) core(ctx context.Context, d loader) (map[string][]byte, error) {
	files := map[string][]byte{marker: {}}
	for p, h := range d.Files {
		a := candidate{Name: p, URL: "https://raw.githubusercontent.com/" + loaderRepo + "/" + d.Commit + "/packages/core/files/" + p, Hash: h}
		file, e := n.download(ctx, a, "raw")
		if e != nil {
			return nil, e
		}
		b, e := os.ReadFile(file)
		if e != nil {
			return nil, e
		}
		files[p] = b
	}
	var games map[string]string
	if json.Unmarshal(files["dfl/games.json"], &games) != nil || games == nil {
		return nil, errors.New("游戏版本映射无效")
	}
	games["259065065-7501643356-c66472fd7fd0d08f"] = "v0.1.280, build 27745522"
	games["259065065-7501791964-eee0f7231a5b1f40"] = "v0.1.281, build 27745943"
	files["dfl/games.json"], _ = json.Marshal(games)
	return files, nil
}
func newer(tag, installed string) bool { return validTag(tag) && semver.Compare(tag, installed) > 0 }
