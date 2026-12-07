package transport

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/csvlimits"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/ledger/internal/usecase"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func TestCSVImportGRPC(t *testing.T) {
	const header = "amount_minor,category,description,date\n"
	const row = "1,food,,2024-02-29\n"
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	uc := usecase.NewTransactions(nil, transactionRepo{exceeds: true})
	ledgerv1.RegisterLedgerServiceServer(server, NewLedgerServer(nil, uc, nil))
	go server.Serve(listener)
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///ledger",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := ledgerv1.NewLedgerServiceClient(conn)
	full := header + strings.Repeat("\n", csvlimits.FileBytes-len(header))
	for _, tc := range []struct {
		name, user, data, reason string
		code                     codes.Code
		total, rejected          int32
	}{
		{name: "mixed", user: budgetUser, data: header + row + "0,food,,2024-02-29\n", total: 2, rejected: 2},
		{name: "byte limit", user: budgetUser, data: full},
		{name: "byte limit plus one", user: budgetUser, data: full + "\n", code: codes.ResourceExhausted, reason: "CSV_TOO_LARGE"},
		{name: "record limit", user: budgetUser, data: header + strings.Repeat(row, csvlimits.Records), total: csvlimits.Records, rejected: csvlimits.Records},
		{name: "record limit plus one", user: budgetUser, data: header + strings.Repeat(row, csvlimits.Records+1), code: codes.ResourceExhausted, reason: "CSV_TOO_MANY_RECORDS"},
		{name: "transport receive limit", user: budgetUser, data: strings.Repeat("x", 4<<20), code: codes.ResourceExhausted},
		{name: "malformed", user: budgetUser, data: header + row + `1,food,"invalid`, code: codes.InvalidArgument, reason: "INVALID_CSV"},
		{name: "empty", user: budgetUser, code: codes.InvalidArgument, reason: "INVALID_CSV_HEADER"},
		{name: "invalid user", code: codes.Unauthenticated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			result, err := client.ImportCSV(ctx, &ledgerv1.ImportCSVRequest{UserId: tc.user, Csv: []byte(tc.data)})
			if status.Code(err) != tc.code {
				t.Fatalf("status = %v, want %s", err, tc.code)
			}
			if tc.reason != "" {
				details := status.Convert(err).Details()
				if len(details) != 1 {
					t.Fatalf("unexpected status details: %v", details)
				}
				if info, ok := details[0].(*errdetails.ErrorInfo); !ok || info.GetReason() != tc.reason {
					t.Fatalf("unexpected status details: %v", details)
				}
			}
			if tc.code != codes.OK {
				return
			}
			if result.GetTotal() != tc.total || result.GetImported() != 0 || result.GetRejected() != tc.rejected ||
				len(result.GetErrors()) != int(tc.rejected) {
				t.Fatalf("unexpected counts: %d/%d/%d", result.GetTotal(), result.GetImported(), result.GetRejected())
			}
			for i, row := range result.GetErrors() {
				reason := "BUDGET_EXCEEDED"
				if tc.name == "mixed" && i == 1 {
					reason = "INVALID_AMOUNT_MINOR"
				}
				if row.GetRecord() != int32(i+2) || row.GetCode() != reason || row.GetMessage() == "" {
					t.Fatalf("unexpected row error: %v", row)
				}
			}
		})
	}
}
