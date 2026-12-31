package app

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	transport "github.com/AsterleedsGuild0/DefiladeBundle/internal/network"
	"io"
	"net"
	"regexp"
	"slices"
	"strings"
)

func probeSummary(results map[string]transport.Measurement) (level, summary string) {
	good, failed := 0, 0
	for _, v := range results {
		if v.Err != "" {
			failed++
		} else if v.MS > 0 {
			good++
		}
	}
	level = "成功"
	summary = fmt.Sprintf("测速完成 · 成功 %d 项，失败 %d 项", good, failed)
	if failed > 0 {
		level = "提示"
		if good == 0 {
			level = "失败"
		}
	}
	return level, summary
}

// Mirror names also appear in single-line status and log messages.
var probeMirrorName = regexp.MustCompile(`^[\pL\pM\pN ._()（）·-]+$`)

func probeFailures(results map[string]transport.Measurement, mirrors []transport.Endpoint) []string {
	pending := make(map[string]string)
	for key, v := range results {
		if v.Err != "" {
			pending[key] = historicalProbeText(probeReason(v.Err))
		}
	}
	if len(pending) == 0 {
		return nil
	}

	failures := make([]string, 0, len(pending))
	add := func(key, label string) {
		if reason, ok := pending[key]; ok {
			failures = append(failures, label+"："+reason)
			delete(pending, key)
		}
	}
	route := func(name, label string) {
		add(name+"/release", label+" · 附件")
		add(name+"/raw", label+" · Raw")
	}
	add("api", "官方 API")
	route(transport.Only, transport.Only)
	for i, m := range mirrors {
		if len(pending) == 0 {
			break
		}
		label := m.Name
		if !probeMirrorName.MatchString(label) || githubCredential.MatchString(label) {
			label = fmt.Sprintf("镜像 %d", i+1)
		}
		route(m.Name, label)
	}

	// Saved keys may refer to removed mirrors or contain private URLs.
	known := len(failures)
	for key, reason := range pending {
		label := "未知测速项"
		switch {
		case strings.HasSuffix(key, "/release"):
			label = "未列出的镜像 · 附件"
		case strings.HasSuffix(key, "/raw"):
			label = "未列出的镜像 · Raw"
		}
		failures = append(failures, label+"："+reason)
	}
	slices.Sort(failures[known:])
	return failures
}

func probeFailureSummary(failures []string) string {
	if len(failures) == 0 {
		return ""
	}
	first, _, _ := strings.Cut(failures[0], "，")
	if len(failures) == 1 {
		return first
	}
	return fmt.Sprintf("%s（另有 %d 项失败）", first, len(failures)-1)
}

const proxyTLSEOF = "代理 TLS 握手提前关闭（EOF）"

var errProxyTLS = errors.New(proxyTLSEOF + "，请检查节点和 DNS")

// Only locally composed messages may bypass the legacy string filter.
type requestFailure string

func (e requestFailure) Error() string { return string(e) }

func probeError(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var networkErr net.Error
	var syntax *json.SyntaxError
	var field *json.UnmarshalTypeError
	var quota *quotaError
	var failure requestFailure
	switch {
	case errors.As(err, &quota):
		return quota.summary()
	case errors.As(err, &failure):
		return failure.Error()
	case errors.Is(err, context.Canceled):
		return "已取消"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkErr) && networkErr.Timeout():
		return "请求超时"
	case errors.As(err, &dns):
		return "域名解析失败"
	case errors.As(err, &cert):
		return "TLS 证书验证失败"
	case errors.Is(err, transport.ErrHTTPProxyAuth):
		return transport.ErrHTTPProxyAuth.Error()
	case errors.Is(err, transport.ErrSOCKSAuth):
		return transport.ErrSOCKSAuth.Error()
	case errors.Is(err, errProxyTLS):
		return errProxyTLS.Error()
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "连接提前关闭（EOF）"
	case errors.As(err, &syntax), errors.As(err, &field):
		return "版本信息格式错误"
	}
	return probeReason(err.Error())
}

var probeHTTPStatus = regexp.MustCompile(`\bHTTP [1-5][0-9]{2}\b`)
var probeQuota = regexp.MustCompile(`^(HTTP (403|429)：)?GitHub API (限额已用完|触发次级限流)，(请稍后重试|请在 ([01][0-9]|2[0-3]):[0-5][0-9] 后重试|([01][0-9]|2[0-3]):[0-5][0-9] 恢复)$`)

// Older settings may contain raw request errors, including URLs and response headers.
func probeReason(reason string) string {
	// Old proxy errors included advice to switch protocols, even on SOCKS5.
	if strings.Contains(reason, proxyTLSEOF) {
		return errProxyTLS.Error()
	}
	if reason == "EOF" || reason == "unexpected EOF" || strings.HasSuffix(reason, "：EOF") || strings.HasSuffix(reason, ": EOF") {
		return "连接提前关闭（EOF）"
	}
	switch reason {
	case "已取消", "请求超时", "域名解析失败", "TLS 证书验证失败", "连接提前关闭（EOF）", "版本信息格式错误",
		transport.ErrSOCKSAuth.Error(),
		"官方 API 不可用", fallbackUnavailable, "暂无兼容附件", "缺少可信 SHA256", "版本列表过长", "元数据响应异常", "文件过大", badHash.Error():
		return reason
	}
	if probeQuota.MatchString(reason) {
		return reason
	}
	if status := probeHTTPStatus.FindString(reason); status != "" {
		switch {
		case status == "HTTP 401":
			return status + "：认证失败"
		case status == "HTTP 407":
			return transport.ErrHTTPProxyAuth.Error()
		case strings.Contains(reason, "配额已用尽"):
			return status + "：API 配额已用尽"
		case strings.Contains(reason, "次级限流"):
			return status + "：触发次级限流"
		case status == "HTTP 403":
			return status + "：访问受限"
		case status == "HTTP 429":
			return status + "：请求过于频繁"
		}
		return status
	}
	return "请求失败，请检查网络或代理设置"
}
