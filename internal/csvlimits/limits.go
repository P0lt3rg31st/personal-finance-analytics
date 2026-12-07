// Package csvlimits defines the upload limits shared by Gateway and Ledger.
package csvlimits

const (
	FileBytes      = 1 << 20
	Records        = 1000
	MultipartBytes = FileBytes + (64 << 10)
)
