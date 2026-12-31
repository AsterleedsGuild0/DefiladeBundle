package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
	"github.com/egoist/mygo"
	"golang.org/x/mod/semver"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const githubAPI = "https://api.github.com/"
const tokenKey = "github-token"

// The form is prefilled without permissions: public releases need none.
const tokenPage = "https://github.com/settings/personal-access-tokens/new?name=Defilade+MOD+Manager&description=Read+public+releases.+No+permissions+needed.&expires_in=366"

var tokenPattern = regexp.MustCompile(`^[!-~]*$`)
var errToken = errors.New("GitHub 未接受令牌")

// quotaError reports that GitHub refuses API requests until Reset.
type quotaError struct{ Reset time.Time }

func (e *quotaError) Error() string {
	return "GitHub API 限额已用完，" + e.Reset.Local().Format("15:04") + " 恢复"
}

// refused names the API refusals that the manager can work around.
func refused(r *http.Response, token bool) error {
	switch r.StatusCode {
	case http.StatusForbidden, http.StatusTooManyRequests:
		if r.Header.Get("X-RateLimit-Remaining") == "0" {
			if at, e := strconv.ParseInt(r.Header.Get("X-RateLimit-Reset"), 10, 64); e == nil {
				return &quotaError{time.Unix(at, 0)}
			}
		}
		if wait, e := strconv.Atoi(r.Header.Get("Retry-After")); e == nil {
			return &quotaError{time.Now().Add(time.Duration(wait) * time.Second)}
		}
	case http.StatusUnauthorized:
	default:
		return nil
	}
	// Organizations may also refuse a valid token with 403.
	if token {
		return errToken
	}
	return nil
}
func releasesURL(repo string, page int) string {
	return fmt.Sprintf("%srepos/%s/releases?per_page=100&page=%d", githubAPI, repo, page)
}

// withoutAPI combines the stored release list with the latest release page. Neither costs API quota.
func (n *network) withoutAPI(ctx context.Context, m mod) candidate {
	var prev cached
	var list []release
	if storage.LoadJSON(cacheFile(releasesURL(m.Repo, 1)), &prev) == nil {
		_ = json.Unmarshal(prev.Body, &list)
	}
	best := choose(m, list)
	if c := n.published(ctx, m); semver.Compare(c.Version, best.Version) > 0 {
		best = c
	}
	return best
}

// published finds the latest full release through the file names in its SHA256SUMS.txt.
func (n *network) published(ctx context.Context, m mod) candidate {
	base := "https://github.com/" + m.Repo + "/releases/"
	b, e := n.metadata(ctx, base+"latest/download/SHA256SUMS.txt")
	if e != nil {
		return candidate{}
	}
	prefix, suffix, _ := strings.Cut(m.Archive, "{tag}")
	for line := range strings.Lines(string(b)) {
		fields := strings.Fields(line)
		if len(fields) != 2 || !storage.ValidHash(fields[0]) {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		rest, starts := strings.CutPrefix(name, prefix)
		tag, ends := strings.CutSuffix(rest, suffix)
		if starts && ends && validTag(tag) && (m.AllowPrerelease || semver.Prerelease(tag) == "") {
			return candidate{Version: tag, Name: name, URL: base + "download/" + tag + "/" + name, Hash: fields[0]}
		}
	}
	return candidate{}
}

const fallbackUnavailable = "发布页和本地缓存均未提供可用版本"

// notices explains reduced GitHub access once per job instead of once per request.
func (n *network) notices() []string {
	var out []string
	if n.badToken {
		out = append(out, errToken.Error()+"，已改用匿名请求，请在「网络设置」检查令牌是否过期")
	}
	if n.quota != nil {
		msg := n.quota.Error()
		switch {
		case n.fallbackUsed && n.fallbackFailed:
			msg += "，仅部分项目能从发布页或本地缓存取得可用版本"
		case n.fallbackUsed:
			msg += "，已改用发布页或本地缓存的版本信息"
		case n.fallbackFailed:
			msg += "，" + fallbackUnavailable
		}
		if n.cfg.Token == "" && !n.badToken {
			msg += "，可在「网络设置」填写令牌提高限额"
		}
		out = append(out, msg)
	}
	return out
}

// storeSecret keeps value in the system credential store; an empty value removes it.
func storeSecret(key, value string) error {
	if value != "" {
		return mygo.Secrets.Set(key, []byte(value))
	}
	if e := mygo.Secrets.Delete(key); !errors.Is(e, errors.ErrUnsupported) {
		return e
	}
	return nil // Without a credential store there is nothing to remove.
}
