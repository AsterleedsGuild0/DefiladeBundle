package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"strconv"
	"strings"
	"time"
)

func (v measurement) latency(enabled bool) string {
	switch {
	case !enabled:
		return "—"
	case v.Err != "":
		return "失败"
	case v.MS <= 0:
		return "未测速"
	default:
		return fmt.Sprintf("%d ms", v.MS)
	}
}

func (v measurement) sample(enabled bool) (rate, sample string) {
	if !enabled || v.Err != "" || v.MS <= 0 || v.Bytes <= 0 || v.ElapsedNS <= 0 {
		return "—", "—"
	}
	speed := float64(v.Bytes) / time.Duration(v.ElapsedNS).Seconds()
	rate = "<1 B/s"
	if speed >= 1 {
		rate = byteSize(int64(speed)) + "/s"
	}
	return rate, strconv.FormatInt(v.Bytes, 10)
}

func probeSummary(results map[string]measurement) (level, summary string) {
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
	if strings.HasSuffix(reason, "：EOF") {
		return "连接提前关闭（EOF）"
	}
	switch reason {
	case "已取消", "请求超时", "域名解析失败", "TLS 证书验证失败", "连接提前关闭（EOF）", "版本信息格式错误",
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
