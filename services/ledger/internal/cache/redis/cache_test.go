package redis

import (
	"bufio"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestCacheConfig(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  time.Duration
	}{
		{"", time.Minute},
		{"250ms", 250 * time.Millisecond},
		{"1ms", time.Millisecond},
		{"2m", 2 * time.Minute},
		{"60", 0},
		{"0s", 0},
		{"-1s", 0},
		{"999us", 0},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("REDIS_ADDR", "cache:6379")
			t.Setenv("REPORT_CACHE_TTL", tc.value)
			cache, err := FromEnv()
			if tc.want == 0 {
				if err == nil {
					t.Fatal("accepted invalid TTL")
				}
				return
			}
			if err != nil || cache.ttl != tc.want || cache.addr != "cache:6379" {
				t.Fatalf("config = %+v, error = %v", cache, err)
			}
		})
	}
}

func TestReadSummary(t *testing.T) {
	payload := `{"TotalMinor":9223372036854775807,"Categories":[{"Category":"транспорт","SpentMinor":9223372036854775807}]}`
	summary, hit, err := readSummary(bufio.NewReader(strings.NewReader(fmt.Sprintf("$%d\r\n%s\r\n", len(payload), payload))))
	if err != nil || !hit || summary.TotalMinor != math.MaxInt64 || len(summary.Categories) != 1 ||
		summary.Categories[0].Category != "транспорт" || summary.Categories[0].SpentMinor != math.MaxInt64 {
		t.Fatalf("cached summary = %+v, hit = %v, error = %v", summary, hit, err)
	}
	if _, hit, err := readSummary(bufio.NewReader(strings.NewReader("$-1\r\n"))); hit || err != nil {
		t.Fatalf("missing value: hit = %v, error = %v", hit, err)
	}
	for _, response := range []string{
		"-ERR response\r\n", "$-2\r\n", "$999999999\r\n", "$2\n{}\r\n",
		"$5\r\n{}", "$2\r\n{}xx", "$2\r\n{}\r\n", "$2\r\n--\r\n",
	} {
		if _, hit, err := readSummary(bufio.NewReader(strings.NewReader(response))); hit || err == nil {
			t.Fatalf("invalid Redis reply %q: hit = %v, error = %v", response, hit, err)
		}
	}
}
