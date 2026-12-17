// Package quota is how much each person and the organization store and may
// store, and the one check every upload path calls before it stores bytes.
//
// It depends only on the database and pkg/errors (and auth and httpx for its
// routes), so files, chat, tasks, calls and later Drive and Mail can all call
// it through a small interface without import cycles.
//
// Usage is never kept in a counter: it is summed from the rows that hold
// bytes, so it cannot drift. See .scratch/drive/spec.md, "The quota rule".
package quota

import (
	"fmt"
	"strconv"
	"strings"
)

// DefaultQuotaBytes is what a person may store when nobody set otherwise: 5 GB.
const DefaultQuotaBytes int64 = 5368709120

// MaxQuotaBytes is the largest a quota may be set to: 100 TB (102,400 GB).
const MaxQuotaBytes int64 = 102400 * 1073741824

// State is where somebody stands against their quota.
type State string

const (
	OK      State = "ok"
	Warning State = "warning"
	Full    State = "full"
)

// StateOf is the state of used bytes against quota; nil is no limit, which is
// always OK. Warning starts at exactly 90%, computed in whole numbers as
// 10 x used >= 9 x quota; full at used >= quota.
func StateOf(used int64, quota *int64) State {
	if quota == nil {
		return OK
	}
	q := *quota
	if used >= q {
		return Full
	}
	// 10 x used >= 9 x quota without overflowing for quotas near the maximum:
	// compare used with quota - quota/10, adjusting for the remainder.
	// 10u >= 9q  <=>  u >= 9q/10  <=>  u >= ceil(9q/10).
	threshold := q/10*9 + ceilDiv((q%10)*9, 10)
	if used >= threshold {
		return Warning
	}
	return OK
}

func ceilDiv(a, b int64) int64 {
	return (a + b - 1) / b
}

// Fits says whether size more bytes fit under quota with used already stored;
// a person may reach exactly 100%. Nil is no limit.
func Fits(used, size int64, quota *int64) bool {
	if quota == nil {
		return true
	}
	return used <= *quota-size
}

// HumanBytes writes a size the way files.HumanBytes does, so a refusal reads
// the same as the upload limit's own message: "1000 bytes", "1.5 KB", "5 GB".
func HumanBytes(n int64) string {
	for _, u := range []struct {
		size int64
		name string
	}{{1 << 30, "GB"}, {1 << 20, "MB"}, {1 << 10, "KB"}} {
		if n >= u.size {
			v := float64(n) / float64(u.size)
			if v >= 10 {
				return fmt.Sprintf("%.0f %s", v, u.name)
			}
			return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0") + " " + u.name
		}
	}
	return fmt.Sprintf("%d bytes", n)
}

const askForMoreSpace = " Delete files in Drive or empty its trash, or ask an administrator for more space."

// PersonRefusal is what a person reads when their own quota refuses a file.
func PersonRefusal(filename string, size, used, quota int64) string {
	if used >= quota {
		return "You have used all " + HumanBytes(quota) + " of your storage, so new files cannot be uploaded." + askForMoreSpace
	}
	return fmt.Sprintf("%s is %s, and you have %s of your %s left.", filename, HumanBytes(size), HumanBytes(quota-used), HumanBytes(quota)) + askForMoreSpace
}

// OrgRefusal is what everybody reads when the organization's total refuses a file.
func OrgRefusal(total int64) string {
	return "Your organization has used all of its " + HumanBytes(total) + " of storage, so new files cannot be uploaded. Ask an administrator."
}
