package handlers

import "time"

// Pointer constructors for sqlc's pointer-typed nullable columns.
func ptrString(v string) *string     { return &v }
func ptrInt32(v int32) *int32        { return &v }
func ptrInt64(v int64) *int64        { return &v }
func ptrFloat64(v float64) *float64  { return &v }
func ptrBool(v bool) *bool           { return &v }
func ptrTime(v time.Time) *time.Time { return &v }

// nullIfEmpty maps "" to NULL, for optional text columns.
func nullIfEmpty(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// Nil-safe dereference helpers.
func derefB(p *bool) bool { return p != nil && *p }

func derefS(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func derefI32(p *int32) int32 {
	if p == nil {
		return 0
	}
	return *p
}

func derefI64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

func derefF(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}
