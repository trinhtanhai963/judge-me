package bridge

import "time"

// Pointer constructors for sqlc's pointer-typed nullable columns.
func ptrString(v string) *string     { return &v }
func ptrInt32(v int32) *int32        { return &v }
func ptrInt64(v int64) *int64        { return &v }
func ptrFloat64(v float64) *float64  { return &v }
func ptrBool(v bool) *bool           { return &v }
func ptrTime(v time.Time) *time.Time { return &v }
