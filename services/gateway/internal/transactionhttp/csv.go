package transactionhttp

import (
	"context"
	"errors"
	"io"
	"math"
	"mime"
	"net/http"

	ledgerv1 "github.com/P0lt3rg31st/personal-finance-analytics/api/gen/ledger/v1"
	"github.com/P0lt3rg31st/personal-finance-analytics/internal/csvlimits"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/authhttp"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httperror"
	"github.com/P0lt3rg31st/personal-finance-analytics/services/gateway/internal/httpjson"
	"google.golang.org/grpc"
)

type CSVClient interface {
	ExportCSV(context.Context, *ledgerv1.ExportCSVRequest, ...grpc.CallOption) (*ledgerv1.ExportCSVResponse, error)
	ImportCSV(context.Context, *ledgerv1.ImportCSVRequest, ...grpc.CallOption) (*ledgerv1.ImportCSVResponse, error)
}

type importResult struct {
	Total    int32            `json:"total"`
	Imported int32            `json:"imported"`
	Rejected int32            `json:"rejected"`
	Errors   []importRowError `json:"errors"`
}

type importRowError struct {
	Record  int32  `json:"record"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func RegisterCSVRoutes(mux *http.ServeMux, client CSVClient, verifier authhttp.TokenVerifier) {
	register := func(path, method string, handler http.HandlerFunc) {
		protected := authhttp.RequireBearer(verifier, handler)
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method != method {
				w.Header().Set("Allow", method)
				httperror.Write(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "Method not allowed")
				return
			}
			protected.ServeHTTP(w, r)
		})
	}

	register("/api/transactions/export.csv", http.MethodGet, func(w http.ResponseWriter, r *http.Request) {
		period, ok := readPeriod(w, r)
		if !ok {
			return
		}
		// Exports from the trusted Ledger can exceed gRPC's default 4 MiB receive limit.
		result, err := client.ExportCSV(r.Context(), &ledgerv1.ExportCSVRequest{
			UserId: authhttp.UserID(r.Context()), Period: period,
		}, grpc.MaxCallRecvMsgSize(math.MaxInt32))
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="transactions.csv"`)
		w.Write(result.GetCsv())
	})

	register("/api/transactions/import.csv", http.MethodPost, func(w http.ResponseWriter, r *http.Request) {
		if r.Context().Err() != nil {
			return
		}
		data, ok := readCSVFile(w, r)
		if !ok || r.Context().Err() != nil {
			return
		}
		result, err := client.ImportCSV(r.Context(), &ledgerv1.ImportCSVRequest{
			UserId: authhttp.UserID(r.Context()), Csv: data,
		})
		if err != nil {
			httperror.WriteGRPC(w, err)
			return
		}
		rows := make([]importRowError, 0, len(result.GetErrors()))
		for _, row := range result.GetErrors() {
			rows = append(rows, importRowError{Record: row.GetRecord(), Code: row.GetCode(), Message: row.GetMessage()})
		}
		httpjson.Write(w, http.StatusOK, importResult{
			Total: result.GetTotal(), Imported: result.GetImported(), Rejected: result.GetRejected(), Errors: rows,
		})
	})
}

func readCSVFile(w http.ResponseWriter, r *http.Request) ([]byte, bool) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "multipart/form-data" {
		httperror.Write(w, http.StatusUnsupportedMediaType, "UNSUPPORTED_MEDIA_TYPE", "Expected multipart/form-data")
		return nil, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, csvlimits.MultipartBytes)
	if err != nil {
		writeMultipartError(w, err)
		return nil, false
	}
	data, err := readMultipartFile(r)
	if err != nil {
		writeMultipartError(w, err)
		return nil, false
	}
	return data, true
}

var errCSVFileTooLarge = errors.New("CSV file exceeds 1048576 bytes")

func readMultipartFile(r *http.Request) ([]byte, error) {
	reader, err := r.MultipartReader()
	if err != nil {
		return nil, err
	}
	part, err := reader.NextRawPart()
	if err != nil {
		return nil, err
	}
	if part.FormName() != "file" || part.FileName() == "" {
		return nil, errors.New("expected a file part")
	}
	data, err := io.ReadAll(io.LimitReader(part, csvlimits.FileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > csvlimits.FileBytes {
		return nil, errCSVFileTooLarge
	}
	if _, err := reader.NextRawPart(); err != io.EOF {
		if err == nil {
			err = errors.New("unexpected additional multipart part")
		}
		return nil, err
	}

	// Count any bytes following the closing boundary against the request cap.
	_, err = io.Copy(io.Discard, r.Body)
	return data, err
}

func writeMultipartError(w http.ResponseWriter, err error) {
	var bodyLimit *http.MaxBytesError
	switch {
	case errors.Is(err, errCSVFileTooLarge):
		httperror.Write(w, http.StatusRequestEntityTooLarge, "CSV_TOO_LARGE", errCSVFileTooLarge.Error())
	case errors.As(err, &bodyLimit):
		httperror.Write(w, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", "Multipart request exceeds 1114112 bytes")
	default:
		httperror.Write(w, http.StatusBadRequest, "INVALID_MULTIPART", "Expected exactly one uploaded file in field file")
	}
}
