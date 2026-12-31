package network

import (
	"fmt"
	"time"
)

func (v Measurement) Latency(enabled bool) string {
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

// BodyRate excludes the first chunk: it can already be buffered when Read starts.
func (v Measurement) BodyRate() string {
	if v.Err != "" || v.MS <= 0 || v.Bytes <= 0 {
		return "—"
	}
	p := v.Phases
	if p.BodyNS < int64(time.Millisecond) || p.BodyBytes < 1024 || p.BodyBytes >= v.Bytes {
		return "样本不足"
	}
	return ByteSize(int64(float64(p.BodyBytes)/time.Duration(p.BodyNS).Seconds())) + "/s"
}

func ByteSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	if n < 1<<20 {
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	}
	return fmt.Sprintf("%.2f MiB", float64(n)/(1<<20))
}
