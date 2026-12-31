package network

import (
	"fmt"
	"strconv"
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

func (v Measurement) Sample(enabled bool) (rate, sample string) {
	if !enabled || v.Err != "" || v.MS <= 0 || v.Bytes <= 0 || v.ElapsedNS <= 0 {
		return "—", "—"
	}
	speed := float64(v.Bytes) / time.Duration(v.ElapsedNS).Seconds()
	rate = "<1 B/s"
	if speed >= 1 {
		rate = ByteSize(int64(speed)) + "/s"
	}
	return rate, strconv.FormatInt(v.Bytes, 10)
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
