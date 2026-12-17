package quota

// The quota rule on its own, with no database: the arithmetic every upload
// path and every screen depends on. Written before the build, from
// .scratch/drive/spec.md "The quota rule" and the stage 1 criteria; names not
// fixed by the spec are in .scratch/drive/stage-1-test-contract.md.

import (
	"strings"
	"testing"
)

func bytesPtr(n int64) *int64 { return &n }

// Q-1: the default quota is 5 GB as the screens count a gigabyte.
func TestQ1TheDefaultQuotaIsFiveGigabytes(t *testing.T) {
	if DefaultQuotaBytes != 5368709120 {
		t.Errorf("Q-1: the default quota is 5,368,709,120 bytes, got %d", DefaultQuotaBytes)
	}
	if got := HumanBytes(DefaultQuotaBytes); got != "5 GB" {
		t.Errorf("Q-1: shown as 5 GB, got %q", got)
	}
	if MaxQuotaBytes != 102400*1073741824 {
		t.Errorf("the largest quota is 100 TB (102,400 GB), got %d", MaxQuotaBytes)
	}
}

// Q-6: the warning starts at exactly 90% and full at exactly 100%, in whole
// numbers, with no rounding either way.
func TestQ6TheStateChangesAtExactlyNinetyAndOneHundredPercent(t *testing.T) {
	q := bytesPtr(1000)
	for _, c := range []struct {
		used int64
		want State
	}{
		{0, OK},
		{899, OK},
		{900, Warning},
		{999, Warning},
		{1000, Full},
		{1001, Full},
		{5000, Full},
	} {
		if got := StateOf(c.used, q); got != c.want {
			t.Errorf("Q-6: Q = 1,000 and U = %d: want %q, got %q", c.used, c.want, got)
		}
	}
	// 10 × U ≥ 9 × Q, not a float that rounds: at Q = 7, 90% is 6.3 bytes, so
	// 6 bytes is not yet a warning and 7 is full.
	if got := StateOf(6, bytesPtr(7)); got != OK {
		t.Errorf("Q-6: 6 of 7 bytes is under 90%%: %q", got)
	}
	// At Q = 11, 9.9 bytes is 90%: 10 bytes is a warning.
	if got := StateOf(10, bytesPtr(11)); got != Warning {
		t.Errorf("Q-6: 10 of 11 bytes is over 90%%: %q", got)
	}
	// Huge quotas do not overflow: 100 TB, used one byte short of 90%.
	big := MaxQuotaBytes
	if got := StateOf(big/10*9-1, &big); got != OK {
		t.Errorf("Q-6: just under 90%% of 100 TB: %q", got)
	}
	if got := StateOf(big/10*9, &big); got != Warning {
		t.Errorf("Q-6: exactly 90%% of 100 TB: %q", got)
	}
}

// Q-7: a person can reach exactly 100%.
func TestQ7AnUploadThatLandsExactlyOnTheQuotaFits(t *testing.T) {
	q := bytesPtr(1000)
	if !Fits(900, 100, q) {
		t.Errorf("Q-7: 900 + 100 = 1,000 fits a quota of 1,000")
	}
	if Fits(900, 101, q) {
		t.Errorf("Q-7: 900 + 101 does not fit a quota of 1,000")
	}
	if StateOf(900+100, q) != Full {
		t.Errorf("Q-7: afterwards the person is full")
	}
}

// Q-8, Q-13: nothing fits once the quota is used; two uploads that each fit
// alone do not both fit.
func TestQ8NothingFitsAFullQuota(t *testing.T) {
	q := bytesPtr(1000)
	if Fits(1000, 1, q) {
		t.Errorf("Q-8: one more byte does not fit a full quota")
	}
	if !Fits(0, 600, q) || !Fits(600, 400, q) || Fits(600, 600, q) {
		t.Errorf("Q-13: 600 fits an empty quota of 1,000, and a second 600 does not")
	}
}

// Q-15, Q-17: no limit is never warning or full, and anything fits.
func TestQ15NoLimitIsNeverWarningOrFull(t *testing.T) {
	for _, used := range []int64{0, 1, 900, 1 << 40, 1 << 62} {
		if got := StateOf(used, nil); got != OK {
			t.Errorf("Q-15/Q-17: with no limit, U = %d is %q", used, got)
		}
		if !Fits(used, 1<<40, nil) {
			t.Errorf("Q-15: with no limit, anything fits at U = %d", used)
		}
	}
}

// Q-18: a quota of 0 is allowed and means nothing can be uploaded.
func TestQ18AZeroQuotaIsFullAndRefusesEverything(t *testing.T) {
	zero := bytesPtr(0)
	if got := StateOf(0, zero); got != Full {
		t.Errorf("Q-18: a quota of 0 is full even with nothing stored: %q", got)
	}
	if Fits(0, 1, zero) {
		t.Errorf("Q-18: nothing fits a quota of 0")
	}
	// Below what they use: full, and nothing is said about deleting.
	if got := StateOf(5000, bytesPtr(1000)); got != Full {
		t.Errorf("Q-18: a quota below usage is full: %q", got)
	}
}

// Sizes read the way files.HumanBytes writes them, because the refusal is
// read next to the upload limit's own message.
func TestSizesReadAsTheUploadLimitWritesThem(t *testing.T) {
	for n, want := range map[int64]string{
		0:                   "0 bytes",
		50:                  "50 bytes",
		1000:                "1000 bytes",
		1024:                "1 KB",
		1536:                "1.5 KB",
		120 << 20:           "120 MB",
		800 << 20:           "800 MB",
		1288490189:          "1.2 GB",
		4939212390:          "4.6 GB",
		5368709120:          "5 GB",
		20 * 1073741824:     "20 GB",
		500 * 1073741824:    "500 GB",
		102400 * 1073741824: "102400 GB",
	} {
		if got := HumanBytes(n); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", n, got, want)
		}
	}
}

const askForSpace = " Delete files in Drive or empty its trash, or ask an administrator for more space."

// Q-8: the "used all" words, with the quota in them.
func TestQ8TheUsedAllRefusal(t *testing.T) {
	got := PersonRefusal("photo.png", 1, 1000, 1000)
	want := "You have used all 1000 bytes of your storage, so new files cannot be uploaded." + askForSpace
	if got != want {
		t.Errorf("Q-8:\n got %q\nwant %q", got, want)
	}
	// The spec's own example.
	if got := PersonRefusal("x.bin", 10, 5368709120, 5368709120); got != "You have used all 5 GB of your storage, so new files cannot be uploaded."+askForSpace {
		t.Errorf("Q-8: the spec's example: %q", got)
	}
	// Over the quota (it was lowered) reads the same.
	if got := PersonRefusal("x.bin", 10, 7000, 1000); !strings.HasPrefix(got, "You have used all 1000 bytes of your storage") {
		t.Errorf("Q-18: over a lowered quota: %q", got)
	}
}

// Q-9: a file that does not fit names itself, its size and what is left.
func TestQ9TheDoesNotFitRefusal(t *testing.T) {
	got := PersonRefusal("estimate.pdf", 100, 950, 1000)
	want := "estimate.pdf is 100 bytes, and you have 50 bytes of your 1000 bytes left." + askForSpace
	if got != want {
		t.Errorf("Q-9:\n got %q\nwant %q", got, want)
	}
	// The spec's own example: 800 MB with 120 MB of 5 GB left.
	got = PersonRefusal("report.mp4", 800<<20, 5368709120-120<<20, 5368709120)
	want = "report.mp4 is 800 MB, and you have 120 MB of your 5 GB left." + askForSpace
	if got != want {
		t.Errorf("Q-9: the spec's example:\n got %q\nwant %q", got, want)
	}
}

// Q-16: the organization's words.
func TestQ16TheOrganizationRefusal(t *testing.T) {
	got := OrgRefusal(500 * 1073741824)
	want := "Your organization has used all of its 500 GB of storage, so new files cannot be uploaded. Ask an administrator."
	if got != want {
		t.Errorf("Q-16:\n got %q\nwant %q", got, want)
	}
	if got := OrgRefusal(10000); !strings.Contains(got, "all of its 9.8 KB of storage") {
		t.Errorf("Q-16: a total of 10,000 bytes: %q", got)
	}
}
