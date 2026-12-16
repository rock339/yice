package store

import (
	"crypto/sha256"
	"encoding/hex"
	"time"
)

func sha256Sum(b []byte) []byte {
	sum := sha256.Sum256(b)
	return sum[:]
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// SHA256Hex returns the lowercase hex SHA-256 digest.
func SHA256Hex(b []byte) string { return sha256Hex(b) }

// LoadLocationForExport exposes timezone loading to exporters.
func LoadLocationForExport(tz string) *time.Location { return loadLocation(tz) }

// AddDaysForExport exposes date arithmetic to exporters.
func AddDaysForExport(date string, days int) string { return addDaysDate(date, days) }

// ParseMillisForExport parses an RFC3339 instant to UTC milliseconds.
func ParseMillisForExport(s string) (int64, error) { return parseMillis(s) }
