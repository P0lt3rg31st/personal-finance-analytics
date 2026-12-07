package usecase

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
)

type versionedReaderStub struct {
	ReportReader
	version string
}

func (r *versionedReaderStub) ReportVersion(context.Context, string) (string, error) {
	return r.version, nil
}

type reportCacheStub struct {
	entries           map[string]domain.Summary
	readErr, writeErr error
}

func (c *reportCacheStub) Get(_ context.Context, key string) (domain.Summary, bool, error) {
	result, hit := c.entries[key]
	return result, hit, c.readErr
}

func (c *reportCacheStub) Set(_ context.Context, key string, result domain.Summary) error {
	if c.writeErr != nil {
		return c.writeErr
	}
	c.entries[key] = result
	return nil
}

func TestReportCache(t *testing.T) {
	alice, bob := "12345678-1111-2222-3333-000000000001", "12345678-1111-2222-3333-000000000002"
	start, end, next := "2024-02-01", "2024-02-29", "2024-03-01"
	cache := &reportCacheStub{entries: make(map[string]domain.Summary)}
	var log bytes.Buffer
	calls := 0
	reader := &versionedReaderStub{version: "0", ReportReader: reportReaderFunc(func(context.Context, string, time.Time, time.Time) ([]domain.CategorySpending, error) {
		calls++
		return []domain.CategorySpending{{Category: "private-category", SpentMinor: int64(calls)}}, nil
	})}
	reports := NewCachedReports(reader, cache, slog.New(slog.NewTextHandler(&log, nil)))
	check := func(user, from, to string, total int64) {
		t.Helper()
		got, err := reports.Summary(t.Context(), user, &from, &to)
		if err != nil || got.TotalMinor != total {
			t.Fatalf("summary = %+v, error = %v; want total %d", got, err, total)
		}
	}
	check(alice, start, end, 1)
	check(alice, start, end, 1)
	check(bob, start, end, 2)
	check(alice, end, end, 3)
	check(alice, start, next, 4)
	reader.version = "1"
	check(alice, start, end, 5)
	cache.readErr = errors.New("private Redis read error")
	check(alice, start, end, 6)
	cache.readErr = nil
	cache.writeErr = errors.New("private Redis write error")
	check(bob, start, end, 7)
	check(bob, start, end, 8)

	logs := log.String()
	if strings.Count(logs, "report cache hit") != 1 || strings.Count(logs, "report cache miss") != 7 ||
		strings.Count(logs, "report cache unavailable") != 3 {
		t.Fatalf("unexpected cache events: %s", logs)
	}
	for _, private := range []string{alice, bob, start, end, "private"} {
		if strings.Contains(logs, private) {
			t.Fatal("cache logs contain private input")
		}
	}
}
