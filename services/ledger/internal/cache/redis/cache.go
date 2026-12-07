package redis

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/domain"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
)

const (
	defaultTTL = time.Minute
	timeout    = 150 * time.Millisecond
	maxPayload = 8 << 20
)

type Cache struct {
	addr string
	ttl  time.Duration
}

var _ usecase.ReportCache = (*Cache)(nil)

func FromEnv() (*Cache, error) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = "127.0.0.1:6379"
	}
	ttl := defaultTTL
	if value := os.Getenv("REPORT_CACHE_TTL"); value != "" {
		var err error
		ttl, err = time.ParseDuration(value)
		if err != nil || ttl < time.Millisecond {
			return nil, errors.New("REPORT_CACHE_TTL must be a Go duration of at least 1ms")
		}
	}
	return New(addr, ttl), nil
}

func New(addr string, ttl time.Duration) *Cache {
	return &Cache{addr: addr, ttl: ttl}
}

func (c *Cache) Get(ctx context.Context, key string) (domain.Summary, bool, error) {
	reader, close, err := c.command(ctx, "GET", key)
	if err != nil {
		return domain.Summary{}, false, err
	}
	defer close()
	return readSummary(reader)
}

func readSummary(reader *bufio.Reader) (domain.Summary, bool, error) {
	header, err := readLine(reader)
	if err != nil {
		return domain.Summary{}, false, err
	}
	if header == "$-1" {
		return domain.Summary{}, false, nil
	}
	if !strings.HasPrefix(header, "$") {
		return domain.Summary{}, false, errors.New("unexpected Redis GET response")
	}
	length, err := strconv.Atoi(header[1:])
	if err != nil || length < 0 || length > maxPayload {
		return domain.Summary{}, false, errors.New("invalid Redis bulk response length")
	}
	payload := make([]byte, length+2)
	if _, err := io.ReadFull(reader, payload); err != nil {
		return domain.Summary{}, false, err
	}
	if string(payload[length:]) != "\r\n" {
		return domain.Summary{}, false, errors.New("invalid Redis bulk response terminator")
	}
	var summary domain.Summary
	if err := json.Unmarshal(payload[:length], &summary); err != nil {
		return domain.Summary{}, false, err
	}
	if summary.Categories == nil {
		return domain.Summary{}, false, errors.New("invalid cached summary")
	}
	return summary, true, nil
}

func (c *Cache) Set(ctx context.Context, key string, summary domain.Summary) error {
	payload, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	if len(payload) > maxPayload {
		return errors.New("summary exceeds cache payload limit")
	}
	reader, close, err := c.command(ctx, "SET", key, string(payload), "PX", strconv.FormatInt(c.ttl.Milliseconds(), 10))
	if err != nil {
		return err
	}
	defer close()
	response, err := readLine(reader)
	if err != nil {
		return err
	}
	if response != "+OK" {
		return errors.New("unexpected Redis SET response")
	}
	return nil
}

// Only GET and SET with expiration are required. Each RESP command uses a
// single deadline for connection, write and read, with no retries on failure.
func (c *Cache) command(ctx context.Context, args ...string) (*bufio.Reader, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", c.addr)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	close := func() {
		stop()
		cancel()
		conn.Close()
	}
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		close()
		return nil, nil, err
	}

	writer := bufio.NewWriter(conn)
	fmt.Fprintf(writer, "*%d\r\n", len(args))
	for _, arg := range args {
		fmt.Fprintf(writer, "$%d\r\n%s\r\n", len(arg), arg)
	}
	if err := writer.Flush(); err != nil {
		close()
		return nil, nil, err
	}
	return bufio.NewReader(conn), close, nil
}

func readLine(reader *bufio.Reader) (string, error) {
	line, err := reader.ReadSlice('\n')
	if err != nil {
		return "", err
	}
	if len(line) < 2 || line[len(line)-2] != '\r' {
		return "", errors.New("invalid Redis response line")
	}
	return string(line[:len(line)-2]), nil
}
